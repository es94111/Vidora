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

extension APIClient {
    @MainActor
    func uploadAudioFile(
        _ file: URL,
        folderID: String?,
        draftID: String?,
        progress: @MainActor (String, Double) -> Void
    ) async throws -> VideoRoute {
        let scoped = file.startAccessingSecurityScopedResource()
        defer { if scoped { file.stopAccessingSecurityScopedResource() } }
        let title = file.deletingPathExtension().lastPathComponent
        let filename = file.lastPathComponent
        let size = Int64(try file.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0)
        guard size > 0 else { throw CocoaError(.fileReadCorruptFile) }
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }

        let id: String
        if let draftID {
            id = draftID
        } else {
            let created: VideoDetailResponse = try await send("POST", "/api/videos",
                body: AudioDraft(title: title, folderId: folderID))
            id = created.video.id
        }
        progress(id, 0)
        let base = "/api/videos/\(id)/uploads"
        let started: AudioUploadEnvelope = try await send("POST", base,
            body: AudioUploadRequest(filename: filename, contentType: "application/octet-stream", size: size))
        let path = "\(base)/\(started.upload.uploadId)"
        let chunk = max(1, min(started.upload.chunkSize ?? 4 * 1024 * 1024, 8 * 1024 * 1024))
        var offset = started.upload.offset
        var retries = 0
        do {
            while offset < size {
                try Task.checkCancellation()
                guard offset >= 0 else { throw APIError.decoding }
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
                    guard case .network = error, retries < 3 else { throw error }
                    retries += 1
                    try await Task.sleep(for: .milliseconds(350 * retries))
                    let current: AudioUploadEnvelope = try await get(path)
                    offset = current.upload.offset
                }
                progress(id, Double(offset) / Double(size))
            }
            guard offset == size else { throw APIError.decoding }
            let completed: VideoDetailResponse
            do {
                completed = try await send("POST", path + "/complete", body: nil as EmptyBody?, timeout: 60)
            } catch let error as APIError {
                guard case .network = error, let verified = try? await video(id),
                      verified.hasMedia, verified.playback?.background != nil else { throw error }
                return VideoRoute(id: id, title: verified.displayTitle)
            }
            return VideoRoute(id: id, title: completed.video.displayTitle)
        } catch {
            Task.detached {
                let _: EmptyResponse? = try? await self.send("DELETE", path, body: nil as EmptyBody?)
            }
            throw error
        }
    }
}
