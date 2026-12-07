import Foundation

struct AudioBackground: Decodable, Sendable, Identifiable, Equatable {
    let id: String
    let category: String
    let name: String
    let imageUrl: String
    let thumbnailUrl: String
}

struct AudioBackgroundLibrary: Decodable, Sendable {
    let presets: [AudioBackground]
    let personal: [AudioBackground]
    let defaultId: String
}

struct AudioBackgroundResult: Decodable, Sendable {
    let background: AudioBackground
}

private struct AudioBackgroundChoice: Encodable, Sendable {
    let id: String
}

extension APIClient {
    func audioBackgrounds() async throws -> AudioBackgroundLibrary {
        try await get("/api/audio-backgrounds")
    }

    func uploadBackground(_ data: Data, filename: String) async throws -> AudioBackground {
        let result: AudioBackgroundResult = try await sendBytes("POST", "/api/audio-backgrounds",
            query: [.init(name: "filename", value: filename)], bytes: data, contentType: "application/octet-stream")
        return result.background
    }

    func applyAudioBackground(_ id: String, videoID: String) async throws -> AudioBackground {
        let result: AudioBackgroundResult = try await send("PUT", "/api/videos/\(videoID)/audio-background",
            body: AudioBackgroundChoice(id: id))
        return result.background
    }
}
