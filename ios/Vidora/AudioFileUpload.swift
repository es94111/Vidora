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
    }
    let upload: Upload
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
        progress: @MainActor (AudioUploadCheckpoint, Double) -> Void
    ) async throws -> VideoRoute {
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
        do {
            var existing: AudioUploadEnvelope?
            if let path = current.uploadPath {
                do {
                    existing = try await get(path)
                } catch let error as APIError where error.kind == .notFound {
                    // A completed request may have lost its response. Confirm
                    // the audio before creating a replacement upload session.
                    let verified = try await video(id)
                    if verified.hasMedia, verified.playback?.background != nil {
                        return VideoRoute(id: id, title: verified.displayTitle)
                    }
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
            let completed: VideoDetailResponse
            do {
                completed = try await send("POST", path + "/complete", body: nil as EmptyBody?, timeout: 300)
            } catch let error as APIError {
                guard case .network = error, let verified = try? await video(id),
                      verified.hasMedia, verified.playback?.background != nil else { throw error }
                return VideoRoute(id: id, title: verified.displayTitle)
            }
            return VideoRoute(id: id, title: completed.video.displayTitle)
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
