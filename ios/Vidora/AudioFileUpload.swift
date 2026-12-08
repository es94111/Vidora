import Foundation

private struct AudioDraft: Encodable, Sendable {
    let title: String
    let folderId: String?
}

private struct AudioUploadRequest: Encodable, Sendable {
    let filename: String
    let contentType: String
    let size: Int64
}

private struct AudioUploadEnvelope: Decodable, Sendable {
    struct Upload: Decodable, Sendable {
        let uploadId: String
        let offset: Int64
        let chunkSize: Int?
        let finalizing: Bool?
    }
    let upload: Upload
}

struct AudioUploadResult: Decodable, Sendable {
    let video: VideoDetail
    let job: Job?
}

struct AudioUploadCheckpoint: Sendable {
    let videoID: String
    var uploadID: String?

    var uploadPath: String? {
        uploadID.map { "/api/videos/\(videoID)/uploads/\($0)" }
    }
}

extension APIClient {
    @MainActor
    func uploadAudioFile(
        _ file: URL,
        folderID: String?,
        checkpoint: AudioUploadCheckpoint?,
        language: LanguageSelection?,
        progress: @MainActor (AudioUploadCheckpoint, Double) -> Void
    ) async throws -> AudioUploadResult {
        let scoped = file.startAccessingSecurityScopedResource()
        defer { if scoped { file.stopAccessingSecurityScopedResource() } }
        let title = file.deletingPathExtension().lastPathComponent
        let filename = file.lastPathComponent
        let size = Int64(try file.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0)
        guard size > 0 else { throw CocoaError(.fileReadCorruptFile) }
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }

        var current: AudioUploadCheckpoint
        if let checkpoint {
            current = checkpoint
        } else {
            let created: VideoDetailResponse = try await send("POST", "/api/videos",
                body: AudioDraft(title: title, folderId: folderID))
            current = AudioUploadCheckpoint(videoID: created.video.id)
        }
        let id = current.videoID
        progress(current, 0)
        let base = "/api/videos/\(id)/uploads"
        var completionQuery: [URLQueryItem] = []
        if let language {
            let selection = String(decoding: try JSONEncoder().encode(language), as: UTF8.self)
            completionQuery = [.init(name: "auto_process", value: "1"),
                               .init(name: "language_selection", value: selection)]
        }

        func completedAudio() async throws -> AudioUploadResult? {
            let saved = try await video(id)
            guard saved.hasMedia, saved.playback?.background != nil else { return nil }
            let job = language == nil ? nil : try? await latestJob(videoID: id)
            return AudioUploadResult(video: saved, job: job?.kind == "pipeline" ? job : nil)
        }

        func confirmedStatus(_ path: String) async throws -> AudioUploadEnvelope {
            let query = [URLQueryItem(name: "include_finalizing", value: "1")]
            let deadline = Date().addingTimeInterval(300)
            while Date() < deadline {
                var delay = 3
                do {
                    let current: AudioUploadEnvelope = try await get(path, query: query)
                    if current.upload.finalizing != true { return current }
                } catch let error as APIError {
                    switch error.kind {
                    case .network, .unavailable, .server, .decoding:
                        break
                    case .rateLimited:
                        delay = min(60, max(1, error.retryAfter ?? 5))
                    default:
                        throw error
                    }
                }
                try await Task.sleep(for: .seconds(delay))
            }
            throw APIError(kind: .network, status: 0, message: "暫時無法確認音檔是否已儲存。請稍後查看媒體庫與處理工作。")
        }

        do {
            var existing: AudioUploadEnvelope?
            if let path = current.uploadPath {
                do {
                    existing = try await confirmedStatus(path)
                } catch let error as APIError where error.kind == .notFound {
                    // A completed request may have lost its response. Confirm
                    // the audio before creating a replacement upload session.
                    if let completed = try await completedAudio() { return completed }
                }
            }
            let started: AudioUploadEnvelope
            if let existing {
                started = existing
            } else {
                started = try await send("POST", base,
                    body: AudioUploadRequest(filename: filename, contentType: "application/octet-stream", size: size))
            }
            current.uploadID = started.upload.uploadId
            guard let path = current.uploadPath, (0...size).contains(started.upload.offset) else { throw APIError.decoding }
            let chunk = max(1, min(started.upload.chunkSize ?? 4 * 1024 * 1024, 8 * 1024 * 1024))
            var offset = started.upload.offset
            var retries = 0
            progress(current, Double(offset) / Double(size))
            while offset < size {
                try Task.checkCancellation()
                try handle.seek(toOffset: UInt64(offset))
                let length = Int(min(Int64(chunk), size - offset))
                guard let bytes = try handle.read(upToCount: length), bytes.count == length else {
                    throw CocoaError(.fileReadCorruptFile)
                }
                do {
                    let result: AudioUploadEnvelope = try await sendBytes(
                        "PUT", path, query: [.init(name: "offset", value: String(offset))],
                        bytes: bytes, contentType: "application/octet-stream")
                    guard result.upload.offset > offset, result.upload.offset <= size else { throw APIError.decoding }
                    offset = result.upload.offset
                    retries = 0
                } catch let error as APIError {
                    guard [.network, .conflict].contains(error.kind), retries < 3 else { throw error }
                    retries += 1
                    try await Task.sleep(for: .milliseconds(350 * retries))
                    let status: AudioUploadEnvelope = try await get(path)
                    guard (0...size).contains(status.upload.offset) else { throw APIError.decoding }
                    offset = status.upload.offset
                }
                progress(current, Double(offset) / Double(size))
            }
            try Task.checkCancellation()
            let confirmUntil = Date().addingTimeInterval(300)
            while true {
                do {
                    return try await send("POST", path + "/complete", query: completionQuery,
                                          body: nil as EmptyBody?, timeout: 300)
                } catch let error as APIError {
                    switch error.kind {
                    case .rateLimited:
                        break
                    case .network, .notFound, .conflict, .unavailable, .server, .decoding:
                        do {
                            let active = try await confirmedStatus(path)
                            guard active.upload.offset == size else { throw error }
                        } catch let statusError as APIError where statusError.kind == .notFound {
                            guard let completed = try await completedAudio() else { throw error }
                            return completed
                        }
                    default:
                        throw error
                    }
                    guard Date() < confirmUntil else { throw error }
                    try await Task.sleep(for: .seconds(min(15, max(1, error.retryAfter ?? 3))))
                }
            }
        } catch is CancellationError {
            let canceled = current
            Task.detached { await self.cancelAudioUpload(canceled) }
            current.uploadID = nil
            progress(current, 0)
            throw CancellationError()
        }
    }

    func cancelAudioUpload(_ checkpoint: AudioUploadCheckpoint) async {
        guard let path = checkpoint.uploadPath else { return }
        let _: EmptyResponse? = try? await send("DELETE", path, body: nil as EmptyBody?)
    }
}
