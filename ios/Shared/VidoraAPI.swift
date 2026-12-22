import Foundation

// Request bodies. Property names are camelCase; the encoder writes the
// server's snake_case keys.
private struct MobileTokenRequest: Encodable, Sendable {
    let code: String
    let codeVerifier: String
}

struct PlaybackPositionRequest: Encodable, Sendable {
    let lastPlayedMs: Int
    let playbackMediaKey: String
}

private struct ImportRequest: Encodable, Sendable {
    let url: String
    let folderId: String?
    let languageSelection: LanguageSelection
    let importMode: String?
    let downloadResolution: ImportResolution?
    let downloadShortEdge: Int?
}

private struct ImportSourceResolutionsRequest: Encodable, Sendable {
    let url: String
    let importMode: String?
}

struct ImportSourceResolutionsResponse: Decodable, Sendable {
    let resolutions: [Int]

    func confirmedResolutions() throws -> [Int] {
        guard resolutions.allSatisfy({ $0 > 0 }) else { throw APIError.decoding }
        return Set(resolutions).sorted(by: >)
    }
}

private struct PlaylistConfirmRequest: Encodable, Sendable {
    let previewId: String
    let selectedIds: [String]
    let folderId: String?
    let languageSelection: LanguageSelection
    let downloadResolution: ImportResolution?
}

private struct PreviewRequest: Encodable, Sendable {
    let previewId: String
}

struct TranscribeRequest: Encodable, Sendable {
    let languageSelection: LanguageSelection
    /// Left out for servers that do not offer the choice.
    let correctionPasses: Int?
}

/// A proofreading job names its limit `passes`; jobs that also transcribe
/// call it `correction_passes`.
struct CorrectionRequest: Encodable, Sendable {
    let passes: Int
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

private struct FolderNameRequest: Encodable, Sendable {
    let name: String
}

private struct FolderArchiveRequest: Encodable, Sendable {
    let archived: Bool
}

/// POST /api/videos/move: `{"video_ids": […], "folder_id": "…"}`.
struct MoveVideosRequest: Encodable, Sendable, Equatable {
    let videoIds: [String]
    let folderId: String
}

/// PUT /api/folders/{id}/order: the folder's complete new order and the
/// revision it was read at, so a concurrent change is refused (409).
struct ReorderFolderRequest: Encodable, Sendable, Equatable {
    let videoIds: [String]
    let expectedRevision: Int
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

    /// Every folder of the account, archived ones included.
    func folders() async throws -> [Folder] {
        let list: FolderList = try await get("/api/folders")
        return list.folders
    }

    func createFolder(name: String) async throws -> Folder {
        let response: FolderResponse = try await send("POST", "/api/folders", body: FolderNameRequest(name: name))
        return response.folder
    }

    func renameFolder(_ folderID: String, to name: String) async throws -> Folder {
        let response: FolderResponse = try await send("PUT", "/api/folders/\(folderID)", body: FolderNameRequest(name: name))
        return response.folder
    }

    /// Archiving hides the folder and its videos from the library; restoring
    /// brings both back. Nothing is deleted either way.
    func setFolderArchived(_ folderID: String, archived: Bool) async throws -> Folder {
        let response: FolderResponse = try await send("PUT", "/api/folders/\(folderID)",
            body: FolderArchiveRequest(archived: archived))
        return response.folder
    }

    /// One page of videos. Without a folder this lists every video in a folder
    /// that is still in use; a folder lists its own videos in their manual
    /// order, whether or not the folder is archived.
    func videos(search: String, folderID: String?, offset: Int, limit: Int) async throws -> VideoPage {
        var query = [
            URLQueryItem(name: "limit", value: String(limit)),
            URLQueryItem(name: "offset", value: String(offset)),
        ]
        let trimmed = search.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { query.append(URLQueryItem(name: "q", value: trimmed)) }
        if let folderID {
            query.append(URLQueryItem(name: "folder_id", value: folderID))
        } else {
            query.insert(URLQueryItem(name: "archived", value: "0"), at: 0)
        }
        return try await get("/api/videos", query: query)
    }

    func folderOrder(_ folderID: String) async throws -> FolderOrder {
        try await get("/api/folders/\(folderID)/order")
    }

    func reorderFolder(_ folderID: String, videoIDs: [String], expectedRevision: Int) async throws -> [VideoSummary] {
        let list: VideoList = try await send("PUT", "/api/folders/\(folderID)/order",
            body: ReorderFolderRequest(videoIds: videoIDs, expectedRevision: expectedRevision))
        return list.videos
    }

    func moveVideos(_ videoIDs: [String], to folderID: String) async throws -> MoveResult {
        try await send("POST", "/api/videos/move", body: MoveVideosRequest(videoIds: videoIDs, folderId: folderID))
    }

    func undoMove(_ undoID: String) async throws {
        let _: EmptyResponse = try await send("POST", "/api/videos/move-undos/\(undoID)/undo", body: EmptyBody())
    }

    func video(_ id: String) async throws -> VideoDetail {
        let response: VideoDetailResponse = try await get("/api/videos/\(id)")
        return response.video
    }

    func savePlaybackPosition(videoID: String, mediaKey: String, positionMs: Int) async throws {
        let _: EmptyResponse = try await send("PUT", "/api/videos/\(videoID)",
            body: PlaybackPositionRequest(lastPlayedMs: positionMs, playbackMediaKey: mediaKey), timeout: 5)
    }

    /// Asks the server for the playback copy (an MP4 from server 1.91.0),
    /// starting the transcode when needed.
    func preparePlayback(videoID: String) async throws -> Playback {
        let response: PlaybackResponse = try await get("/api/videos/\(videoID)/playback")
        return response.playback
    }

    func languages() async throws -> [Language] {
        let catalogue: LanguageCatalogue = try await get("/api/languages")
        return catalogue.languages
    }

    // MARK: Import

    func importSourceResolutions(_ url: String, singleVideo: Bool) async throws -> [Int] {
        let response: ImportSourceResolutionsResponse = try await send("POST", "/api/videos/import-url/resolutions",
            body: ImportSourceResolutionsRequest(url: url, importMode: singleVideo ? "single" : nil))
        return try response.confirmedResolutions()
    }

    func importURL(_ url: String, folderID: String?, language: LanguageSelection, singleVideo: Bool, quality: ImportResolutionChoice? = nil) async throws -> URLImportResult {
        try await send("POST", "/api/videos/import-url", body: ImportRequest(
            url: url, folderId: folderID, languageSelection: language, importMode: singleVideo ? "single" : nil,
            downloadResolution: quality?.preset, downloadShortEdge: quality?.shortEdge))
    }

    func confirmPlaylist(previewID: String, selectedIDs: [String], folderID: String?, language: LanguageSelection, resolution: ImportResolution? = nil) async throws -> ImportConfirmResult {
        let result: ImportConfirmResult = try await send("POST", "/api/videos/import-url/confirm", body: PlaylistConfirmRequest(
            previewId: previewID, selectedIds: selectedIDs, folderId: folderID, languageSelection: language,
            downloadResolution: resolution))
        guard (result.importedCount ?? 0) > 0 || !(result.videos?.isEmpty ?? true) else {
            throw APIError.decoding
        }
        return result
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

    func startTranscription(videoID: String, language: LanguageSelection, passes: Int?) async throws -> Job? {
        let response: JobResponse = try await send("POST", "/api/videos/\(videoID)/jobs",
            query: [URLQueryItem(name: "kind", value: "transcribe")],
            body: TranscribeRequest(languageSelection: language, correctionPasses: passes))
        return response.job
    }

    func startProcessing(videoID: String, language: LanguageSelection, passes: Int?) async throws -> Job? {
        let response: JobResponse = try await send("POST", "/api/videos/\(videoID)/process",
            body: TranscribeRequest(languageSelection: language, correctionPasses: passes))
        return response.job
    }

    func startCorrection(videoID: String, passes: Int) async throws -> Job? {
        let response: JobResponse = try await send("POST", "/api/videos/\(videoID)/jobs",
            query: [URLQueryItem(name: "kind", value: "ai_correct")], body: CorrectionRequest(passes: passes))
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

    // MARK: Proofreading

    func proofreading(videoID: String) async throws -> ProofreadingState {
        try await get("/api/videos/\(videoID)/proofreading")
    }

    func decideProofreading(videoID: String, itemID: String,
                            decision: ProofreadingDecision) async throws -> ProofreadingDecisionResult {
        try await send("POST", "/api/videos/\(videoID)/proofreading/\(itemID)", body: decision)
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

    // MARK: Reading

    func reading(videoID: String) async throws -> VideoReading {
        try await get("/api/videos/\(videoID)/reading")
    }

    func readingVoiceOptions(videoID: String, provider: ReadingVoice) async throws -> ReadingVoiceOptions {
        try await get("/api/videos/\(videoID)/reading/voices",
            query: [URLQueryItem(name: "provider", value: provider.rawValue)])
    }

    func readingSpeech(videoID: String, request: ReadingSpeechRequest) async throws -> ReadingSpeechPart {
        let (data, response) = try await sendData("POST", "/api/videos/\(videoID)/reading/speech",
            body: request, accept: "audio/mpeg, application/json", timeout: 70)
        guard response.mimeType == "audio/mpeg", !data.isEmpty,
              let count = response.value(forHTTPHeaderField: "X-Reading-Speech-Parts").flatMap(Int.init),
              count > request.part else { throw APIError.decoding }
        return ReadingSpeechPart(data: data, total: count,
            resolvedVoiceID: response.value(forHTTPHeaderField: "X-Reading-Voice-Id"))
    }

    // MARK: Push

    func registerPushDevice(token: String, environment: String) async throws {
        let _: EmptyResponse = try await send("PUT", "/api/push-device", body: PushDeviceRequest(token: token, environment: environment))
    }

    func unregisterPushDevice(token: String) async throws {
        let _: EmptyResponse = try await send("DELETE", "/api/push-device", body: PushDeviceRequest(token: token, environment: nil))
    }
}
