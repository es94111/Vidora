import Foundation

// Request bodies. Property names are camelCase; the encoder writes the
// server's snake_case keys.
private struct MobileTokenRequest: Encodable, Sendable {
    let code: String
    let codeVerifier: String
}

private struct ImportRequest: Encodable, Sendable {
    let url: String
    let folderId: String?
    let languageSelection: LanguageSelection
    let importMode: String?
}

private struct PlaylistConfirmRequest: Encodable, Sendable {
    let previewId: String
    let selectedIds: [String]
    let folderId: String?
    let languageSelection: LanguageSelection
}

private struct PreviewRequest: Encodable, Sendable {
    let previewId: String
}

private struct TranscribeRequest: Encodable, Sendable {
    let languageSelection: LanguageSelection
}

private struct SegmentUpdate: Encodable, Sendable {
    let sourceText: String
    let translatedText: String?
    let startMs: Int
    let endMs: Int
}

private struct CueUpdate: Encodable, Sendable {
    let text: String
    let startMs: Int
    let endMs: Int
}

private struct AskRequest: Encodable, Sendable {
    let question: String
    let frameDataUrl: String
    let googleSearch: Bool
    let snapshotTimeMs: Int
    let history: [ChatTurn]
    let generationId: String
}

private struct ChapterGenerateRequest: Encodable, Sendable {
    let expectedRevision: Int
    let overwriteConfirmed: Bool
}

private struct PushDeviceRequest: Encodable, Sendable {
    let token: String
    let environment: String?
}

enum JobAction: String, Sendable {
    case cancel
    case retry
}

extension APIClient {
    // MARK: Server and session

    func appVersion() async throws -> AppVersionInfo {
        try await get("/api/app-version", timeout: 15)
    }

    func sessionInfo() async throws -> SessionInfo {
        try await get("/api/session", timeout: 15)
    }

    func config() async throws -> AppConfig {
        try await get("/api/config")
    }

    func exchangeMobileCode(_ code: String, verifier: String) async throws -> MobileTokenResponse {
        try await send("POST", "/auth/mobile/token", body: MobileTokenRequest(code: code, codeVerifier: verifier))
    }

    func logout(everywhere: Bool) async throws {
        let query = everywhere ? [URLQueryItem(name: "all", value: "1")] : []
        let _: EmptyResponse = try await send("POST", "/auth/logout", query: query, body: EmptyBody())
    }

    // MARK: Library

    func folders() async throws -> [Folder] {
        let list: FolderList = try await get("/api/folders", query: [URLQueryItem(name: "archived", value: "0")])
        return list.folders
    }

    func videos(search: String, folderID: String?, offset: Int, limit: Int) async throws -> VideoPage {
        var query = [
            URLQueryItem(name: "archived", value: "0"),
            URLQueryItem(name: "limit", value: String(limit)),
            URLQueryItem(name: "offset", value: String(offset)),
        ]
        let trimmed = search.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { query.append(URLQueryItem(name: "q", value: trimmed)) }
        if let folderID { query.append(URLQueryItem(name: "folder_id", value: folderID)) }
        return try await get("/api/videos", query: query)
    }

    func video(_ id: String) async throws -> VideoDetail {
        let response: VideoDetailResponse = try await get("/api/videos/\(id)")
        return response.video
    }

    /// Asks the server for the WebM copy, starting the transcode when needed.
    func preparePlayback(videoID: String) async throws -> Playback {
        let response: PlaybackResponse = try await get("/api/videos/\(videoID)/playback")
        return response.playback
    }

    func languages() async throws -> [Language] {
        let catalogue: LanguageCatalogue = try await get("/api/languages")
        return catalogue.languages
    }

    // MARK: Import

    func importURL(_ url: String, folderID: String?, language: LanguageSelection, singleVideo: Bool) async throws -> URLImportResult {
        try await send("POST", "/api/videos/import-url", body: ImportRequest(
            url: url, folderId: folderID, languageSelection: language, importMode: singleVideo ? "single" : nil))
    }

    func confirmPlaylist(previewID: String, selectedIDs: [String], folderID: String?, language: LanguageSelection) async throws -> ImportConfirmResult {
        try await send("POST", "/api/videos/import-url/confirm", body: PlaylistConfirmRequest(
            previewId: previewID, selectedIds: selectedIDs, folderId: folderID, languageSelection: language))
    }

    func cancelPlaylist(previewID: String) async throws {
        let _: EmptyResponse = try await send("POST", "/api/videos/import-url/cancel", body: PreviewRequest(previewId: previewID))
    }

    // MARK: Jobs

    func latestJob(videoID: String) async throws -> Job? {
        let response: JobResponse = try await get("/api/videos/\(videoID)/job")
        return response.job
    }

    func jobs(activeOnly: Bool) async throws -> [Job] {
        let query = activeOnly ? [URLQueryItem(name: "active", value: "1")] : []
        let list: JobList = try await get("/api/jobs", query: query)
        return list.jobs
    }

    func perform(_ action: JobAction, jobID: String) async throws {
        let _: EmptyResponse = try await send("POST", "/api/jobs/\(jobID)/\(action.rawValue)", body: EmptyBody())
    }

    func startTranscription(videoID: String, language: LanguageSelection) async throws -> Job? {
        let response: JobResponse = try await send("POST", "/api/videos/\(videoID)/jobs",
            query: [URLQueryItem(name: "kind", value: "transcribe")], body: TranscribeRequest(languageSelection: language))
        return response.job
    }

    func startTranslationPreview(videoID: String) async throws -> Job? {
        let response: JobResponse = try await send("POST", "/api/videos/\(videoID)/jobs",
            query: [URLQueryItem(name: "kind", value: "translate_preview")], body: EmptyBody())
        return response.job
    }

    func translationPreview(videoID: String, previewID: String) async throws -> TranslationPreview {
        let response: TranslationPreviewResponse = try await get("/api/videos/\(videoID)/translation-previews/\(previewID)")
        return response.preview
    }

    func applyTranslationPreview(videoID: String, previewID: String) async throws {
        let _: EmptyResponse = try await send("POST", "/api/videos/\(videoID)/translation-previews/\(previewID)/apply", body: EmptyBody())
    }

    // MARK: Subtitles

    /// Saves one transcript segment. A changed source text drops the old
    /// translation on the server unless a new one is sent.
    func updateSegment(videoID: String, segmentID: String, sourceText: String, translatedText: String?, startMs: Int, endMs: Int) async throws {
        let _: EmptyResponse = try await send("PUT", "/api/videos/\(videoID)/transcript/\(segmentID)", body: SegmentUpdate(
            sourceText: sourceText, translatedText: translatedText, startMs: startMs, endMs: endMs))
    }

    func updateCue(videoID: String, cueID: String, text: String, startMs: Int, endMs: Int) async throws {
        let _: EmptyResponse = try await send("PUT", "/api/videos/\(videoID)/translation-cues/\(cueID)", body: CueUpdate(
            text: text, startMs: startMs, endMs: endMs))
    }

    // MARK: Ask AI

    func chat(videoID: String) async throws -> [ChatMessage] {
        let history: ChatHistory = try await get("/api/videos/\(videoID)/chat")
        return history.messages
    }

    func clearChat(videoID: String) async throws {
        let _: EmptyResponse = try await send("DELETE", "/api/videos/\(videoID)/chat", body: nil as EmptyBody?)
    }

    /// Answers can take minutes, so this request waits up to 300 seconds. An
    /// empty `frameDataURL` asks without a picture.
    func ask(videoID: String, question: String, snapshotMs: Int, frameDataURL: String, history: [ChatTurn],
             generationID: String) async throws -> AskResponse {
        try await send("POST", "/api/videos/\(videoID)/ask", body: AskRequest(
            question: question, frameDataUrl: frameDataURL, googleSearch: false,
            snapshotTimeMs: max(0, snapshotMs), history: Array(history.suffix(10)), generationId: generationID),
            timeout: 300)
    }

    func cancelGeneration(_ generationID: String) async throws {
        let _: EmptyResponse = try await send("POST", "/api/chat/generations/\(generationID)/cancel", body: EmptyBody())
    }

    // MARK: Chapters

    func chapters(videoID: String) async throws -> ChapterInfo {
        try await get("/api/videos/\(videoID)/chapters")
    }

    func generateChapters(videoID: String, expectedRevision: Int, overwrite: Bool) async throws -> Job? {
        let response: JobResponse = try await send("POST", "/api/videos/\(videoID)/chapters/generate", body: ChapterGenerateRequest(
            expectedRevision: expectedRevision, overwriteConfirmed: overwrite))
        return response.job
    }

    // MARK: Push

    func registerPushDevice(token: String, environment: String) async throws {
        let _: EmptyResponse = try await send("PUT", "/api/push-device", body: PushDeviceRequest(token: token, environment: environment))
    }

    func unregisterPushDevice(token: String) async throws {
        let _: EmptyResponse = try await send("DELETE", "/api/push-device", body: PushDeviceRequest(token: token, environment: nil))
    }
}
