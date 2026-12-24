import Foundation

// Server payloads. Every decoder is tolerant: missing fields become nil, and
// ids that are integers in SQLite (segments, cues) arrive as strings here.

extension KeyedDecodingContainer {
    func flexibleString(_ key: Key) -> String? {
        if let text = try? decodeIfPresent(String.self, forKey: key) { return text }
        if let number = try? decodeIfPresent(Int64.self, forKey: key) { return String(number) }
        if let number = try? decodeIfPresent(Double.self, forKey: key) { return String(Int64(number)) }
        return nil
    }

    func flexibleInt(_ key: Key) -> Int? {
        if let number = try? decodeIfPresent(Int.self, forKey: key) { return number }
        if let number = try? decodeIfPresent(Double.self, forKey: key), number.isFinite { return Int(number) }
        if let text = try? decodeIfPresent(String.self, forKey: key) { return Int(text) }
        return nil
    }

    func flexibleStrings(_ key: Key) -> [String] {
        if let texts = try? decodeIfPresent([String].self, forKey: key) { return texts }
        if let numbers = try? decodeIfPresent([Int64].self, forKey: key) { return numbers.map(String.init) }
        return []
    }
}

struct AppVersionInfo: Decodable, Sendable {
    let version: String
}

struct SessionInfo: Decodable, Sendable {
    let authEnabled: Bool
    let authenticated: Bool?
    let email: String?
    let displayName: String?
    let membershipRole: String?
    let askPromptReviewsAvailable: Bool?
}

struct AppConfig: Decodable, Sendable, Equatable {
    var version: String?
    var aiAvailable: Bool?
    var visionAvailable: Bool?
    var transcriptionAvailable: Bool?
    var audioBackgroundsAvailable: Bool?
    var pushAvailable: Bool?
    var urlImportResolutionAvailable: Bool?
    var urlImportResolutionPreviewAvailable: Bool?
    /// Rounds a transcript is proofread when the request does not say. Servers
    /// without multi-round proofreading leave it out.
    var correctionPasses: Int?

    var canUseAI: Bool { aiAvailable ?? false }
    /// Ask AI can carry a video frame only when the model reads pictures.
    var canAttachFrame: Bool { canUseAI && (visionAvailable ?? false) }
    var canTranscribe: Bool { transcriptionAvailable ?? false }
    var canPush: Bool { pushAvailable ?? false }
    var canChooseCorrection: Bool { canUseAI && correctionPasses != nil }
    var defaultCorrection: CorrectionQuality {
        correctionPasses.flatMap(CorrectionQuality.init(rawValue:)) ?? .best
    }
}

struct MobileTokenResponse: Decodable, Sendable {
    let sessionToken: String
    let expiresAt: Int64
    let email: String
}

struct Folder: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let name: String
    let archived: Bool
    let videoCount: Int?

    private enum CodingKeys: String, CodingKey { case id, name, archived, videoCount }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        name = (try? container.decodeIfPresent(String.self, forKey: .name)) ?? ""
        if let flag = try? container.decodeIfPresent(Bool.self, forKey: .archived) {
            archived = flag
        } else {
            archived = (container.flexibleInt(.archived) ?? 0) != 0
        }
        videoCount = container.flexibleInt(.videoCount)
    }

    init(id: String, name: String, archived: Bool = false, videoCount: Int? = nil) {
        self.id = id
        self.name = name
        self.archived = archived
        self.videoCount = videoCount
    }

    var displayName: String { name.isEmpty ? "未命名資料夾" : name }
}

struct FolderList: Decodable, Sendable {
    let folders: [Folder]
}

/// POST /api/folders and PUT /api/folders/{id}.
struct FolderResponse: Decodable, Sendable {
    let folder: Folder
}

extension Array where Element == Folder {
    /// Folders in use, in the server's name order.
    var activeFolders: [Folder] { filter { !$0.archived } }
    var archivedFolders: [Folder] { filter(\.archived) }
    /// What "全部影片" holds: every video in a folder that is still in use.
    var activeVideoTotal: Int { activeFolders.reduce(0) { $0 + ($1.videoCount ?? 0) } }
}

/// Folder names as the server stores them: no surrounding whitespace and at
/// most 120 characters, so the app never sends a name it would reject.
enum FolderName {
    static let maxLength = 120

    static func clean(_ input: String) -> String {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        let scalars = trimmed.unicodeScalars
        guard scalars.count > maxLength else { return trimmed }
        var limited = String.UnicodeScalarView()
        limited.append(contentsOf: scalars.prefix(maxLength))
        return String(limited).trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

private func preferredVideoTitle(original: String?, translated: String?) -> String? {
    if let translated = translated?.trimmingCharacters(in: .whitespacesAndNewlines), !translated.isEmpty {
        return translated
    }
    if let original = original?.trimmingCharacters(in: .whitespacesAndNewlines), !original.isEmpty {
        return original
    }
    return nil
}

struct VideoSummary: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let title: String
    let translatedTitle: String?
    let hasMedia: Bool
    let durationMs: Int?
    let segmentCount: Int?
    let sourceUrl: String?
    let folderId: String?
    let folderName: String?
    var lastPlayedMs = 0
    var lastPlayedAt: String?
    var createdAt: String?
    var posterUrl: String?
    /// Places the AI could not settle and that wait for a person.
    var proofreadingOpen = 0

    private enum CodingKeys: String, CodingKey {
        case id, title, translatedTitle, hasMedia, durationMs, segmentCount, sourceUrl, folderId, folderName
        case lastPlayedMs, lastPlayedAt, createdAt, posterUrl, proofreadingOpen
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        translatedTitle = try? container.decodeIfPresent(String.self, forKey: .translatedTitle)
        hasMedia = (try? container.decodeIfPresent(Bool.self, forKey: .hasMedia)) ?? false
        durationMs = container.flexibleInt(.durationMs)
        segmentCount = container.flexibleInt(.segmentCount)
        sourceUrl = try? container.decodeIfPresent(String.self, forKey: .sourceUrl)
        folderId = container.flexibleString(.folderId)
        folderName = try? container.decodeIfPresent(String.self, forKey: .folderName)
        lastPlayedMs = container.flexibleInt(.lastPlayedMs) ?? 0
        lastPlayedAt = try? container.decodeIfPresent(String.self, forKey: .lastPlayedAt)
        createdAt = try? container.decodeIfPresent(String.self, forKey: .createdAt)
        posterUrl = try? container.decodeIfPresent(String.self, forKey: .posterUrl)
        proofreadingOpen = container.flexibleInt(.proofreadingOpen) ?? 0
    }

    init(id: String, title: String, folderId: String? = nil, folderName: String? = nil) {
        self.id = id
        self.title = title
        translatedTitle = nil
        hasMedia = false
        durationMs = nil
        segmentCount = nil
        sourceUrl = nil
        self.folderId = folderId
        self.folderName = folderName
    }

    var displayTitle: String { preferredVideoTitle(original: title, translated: translatedTitle) ?? "未命名影片" }
}

struct VideoPage: Decodable, Sendable {
    let videos: [VideoSummary]
    let total: Int?
}

/// GET /api/folders/{id}/order: the folder's whole manual order and the
/// revision a new order must be saved against.
struct FolderOrder: Decodable, Sendable {
    let revision: Int
    let videos: [VideoSummary]

    private enum CodingKeys: String, CodingKey { case revision, videos }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        revision = container.flexibleInt(.revision) ?? 0
        videos = ((try? container.decodeIfPresent([VideoSummary].self, forKey: .videos)) ?? nil) ?? []
    }
}

/// PUT /api/folders/{id}/order answers with the reordered folder.
struct VideoList: Decodable, Sendable {
    let videos: [VideoSummary]
}

/// One move that can still be undone (for 24 hours).
struct MoveUndo: Decodable, Sendable, Equatable {
    let id: String
    let videoCount: Int
    let expiresAt: String?

    private enum CodingKeys: String, CodingKey { case id, videoCount, expiresAt }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        videoCount = container.flexibleInt(.videoCount) ?? 0
        expiresAt = try? container.decodeIfPresent(String.self, forKey: .expiresAt)
    }
}

/// POST /api/videos/move. `undo` is null when nothing actually moved.
struct MoveResult: Decodable, Sendable {
    let videos: [VideoSummary]
    let undo: MoveUndo?

    private enum CodingKeys: String, CodingKey { case videos, undo }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        videos = ((try? container.decodeIfPresent([VideoSummary].self, forKey: .videos)) ?? nil) ?? []
        undo = (try? container.decodeIfPresent(MoveUndo.self, forKey: .undo)) ?? nil
    }
}

struct Segment: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    var startMs: Int
    var endMs: Int
    var sourceText: String
    var translatedText: String

    private enum CodingKeys: String, CodingKey { case id, startMs, endMs, sourceText, translatedText }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        startMs = container.flexibleInt(.startMs) ?? 0
        endMs = container.flexibleInt(.endMs) ?? 0
        sourceText = (try? container.decodeIfPresent(String.self, forKey: .sourceText)) ?? ""
        translatedText = (try? container.decodeIfPresent(String.self, forKey: .translatedText)) ?? ""
    }

    init(id: String, startMs: Int, endMs: Int, sourceText: String, translatedText: String) {
        self.id = id
        self.startMs = startMs
        self.endMs = endMs
        self.sourceText = sourceText
        self.translatedText = translatedText
    }
}

struct TranslationCue: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    var startMs: Int
    var endMs: Int
    var text: String
    let sourceSegmentIds: [String]
    let sourceText: String?

    private enum CodingKeys: String, CodingKey { case id, startMs, endMs, text, sourceSegmentIds, sourceText }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        startMs = container.flexibleInt(.startMs) ?? 0
        endMs = container.flexibleInt(.endMs) ?? 0
        text = (try? container.decodeIfPresent(String.self, forKey: .text)) ?? ""
        sourceSegmentIds = container.flexibleStrings(.sourceSegmentIds)
        sourceText = try? container.decodeIfPresent(String.self, forKey: .sourceText)
    }

    init(id: String, startMs: Int, endMs: Int, text: String, sourceSegmentIds: [String]) {
        self.id = id
        self.startMs = startMs
        self.endMs = endMs
        self.text = text
        self.sourceSegmentIds = sourceSegmentIds
        sourceText = nil
    }
}

struct Playback: Decodable, Sendable, Equatable {
    let state: String?
    let sourceId: String?
    /// The playback copy's URL. The name is historical: from server 1.91.0 it
    /// points at an H.264/AAC MP4 copy, which every iPhone plays.
    let webmUrl: String?
    let originalUrl: String?
    let retryAfter: Double?
    /// The original is an H.264/AAC MP4 that plays as it is (server 1.88.0+);
    /// there is no separate copy to wait for.
    let direct: Bool?
    /// The copy's type: `video/mp4` from server 1.91.0, WebM before.
    let mimeType: String?
    var background: AudioBackground? = nil
    /// How far the copy is prepared, 0–99, while it is being made (1.91.0+).
    let progress: Int?

    var isReady: Bool { state == "ready" }
    var isDirect: Bool { direct ?? false }
    /// The server makes MP4 copies, which play on every iPhone.
    var isMP4Copy: Bool {
        let type = mimeType?.lowercased() ?? ""
        return type.hasPrefix("video/mp4") || type.hasPrefix("audio/mp4")
    }

    /// Whether this device can play the server's copy: always for an MP4,
    /// and for an older server's WebM only when WebKit plays WebM.
    func copyPlayable(canPlayWebM: Bool) -> Bool { isMP4Copy || canPlayWebM }
}

struct VideoDetail: Decodable, Sendable {
    let id: String
    let title: String
    let translatedTitle: String?
    let hasMedia: Bool
    let mediaKey: String?
    let durationMs: Int?
    let lastPlayedMs: Int
    let sourceUrl: String?
    let folderId: String?
    /// The stored subtitles, which are what can be edited.
    let segments: [Segment]
    let translationCues: [TranslationCue]
    /// The same subtitles as every player of the server shows them: a few seconds
    /// at a time, each translation next to its own words.
    let shownSegments: [Segment]
    let shownCues: [TranslationCue]
    /// The video is in Chinese, so there is one version of everything: no original
    /// beside a translation.
    let chineseOnly: Bool
    let playback: Playback?

    private enum CodingKeys: String, CodingKey {
        case id, title, translatedTitle, hasMedia, mediaKey, durationMs, lastPlayedMs, sourceUrl, folderId, segments, translationCues
        case captionTimeline, chineseOnly, playback
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        translatedTitle = try? container.decodeIfPresent(String.self, forKey: .translatedTitle)
        hasMedia = (try? container.decodeIfPresent(Bool.self, forKey: .hasMedia)) ?? false
        mediaKey = try? container.decodeIfPresent(String.self, forKey: .mediaKey)
        durationMs = container.flexibleInt(.durationMs)
        lastPlayedMs = max(0, container.flexibleInt(.lastPlayedMs) ?? 0)
        sourceUrl = try? container.decodeIfPresent(String.self, forKey: .sourceUrl)
        folderId = container.flexibleString(.folderId)
        segments = ((try? container.decodeIfPresent([Segment].self, forKey: .segments)) ?? nil) ?? []
        translationCues = ((try? container.decodeIfPresent([TranslationCue].self, forKey: .translationCues)) ?? nil) ?? []
        // The server leaves the timeline out when it equals the stored rows.
        if let timeline = try? container.nestedContainer(keyedBy: CodingKeys.self, forKey: .captionTimeline),
           let rows = try? timeline.decode([Segment].self, forKey: .segments) {
            shownSegments = rows
            shownCues = (try? timeline.decode([TranslationCue].self, forKey: .translationCues)) ?? []
        } else {
            shownSegments = segments
            shownCues = translationCues
        }
        chineseOnly = (try? container.decodeIfPresent(Bool.self, forKey: .chineseOnly)) ?? false
        playback = try? container.decodeIfPresent(Playback.self, forKey: .playback)
    }

    var displayTitle: String { preferredVideoTitle(original: title, translated: translatedTitle) ?? "未命名影片" }
}

struct VideoDetailResponse: Decodable, Sendable {
    let video: VideoDetail
}

struct PlaybackResponse: Decodable, Sendable {
    let playback: Playback
}

struct Job: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let kind: String
    let status: String
    let videoId: String
    let videoTitle: String?
    let videoTranslatedTitle: String?
    let step: String?
    let progress: Int
    let error: String?
    let createdAt: String?
    let translationPreviewId: String?

    private enum CodingKeys: String, CodingKey {
        case id, kind, status, videoId, videoTitle, videoTranslatedTitle, step, progress, error, createdAt, checkpoint
    }

    private enum CheckpointKeys: String, CodingKey { case translationPreviewId }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        kind = (try? container.decodeIfPresent(String.self, forKey: .kind)) ?? "pipeline"
        status = (try? container.decodeIfPresent(String.self, forKey: .status)) ?? ""
        videoId = container.flexibleString(.videoId) ?? ""
        videoTitle = try? container.decodeIfPresent(String.self, forKey: .videoTitle)
        videoTranslatedTitle = try? container.decodeIfPresent(String.self, forKey: .videoTranslatedTitle)
        step = try? container.decodeIfPresent(String.self, forKey: .step)
        progress = container.flexibleInt(.progress) ?? 0
        let message = try? container.decodeIfPresent(String.self, forKey: .error)
        error = (message?.isEmpty ?? true) ? nil : message
        createdAt = try? container.decodeIfPresent(String.self, forKey: .createdAt)
        if let checkpoint = try? container.nestedContainer(keyedBy: CheckpointKeys.self, forKey: .checkpoint) {
            translationPreviewId = checkpoint.flexibleString(.translationPreviewId)
        } else {
            translationPreviewId = nil
        }
    }

    var displayVideoTitle: String { preferredVideoTitle(original: videoTitle, translated: videoTranslatedTitle) ?? "影片" }

    var isActive: Bool { status == "queued" || status == "running" }

    var kindLabel: String {
        switch kind {
        case "pipeline": "匯入與處理"
        case "transcribe": "重新轉錄"
        case "translate": "翻譯"
        case "translate_preview": "候選翻譯"
        case "summarize": "摘要"
        case "chapters": "AI 小節"
        case "ai_correct": "AI 校正"
        case "refetch": "重新下載"
        case "export", "embed": "影片輸出"
        case "audio-export": "音訊匯出"
        default: kind
        }
    }

    var statusLabel: String {
        switch status {
        case "queued": "排隊中"
        case "running": "處理中 \(progress)%"
        case "completed": "已完成"
        case "failed": "失敗"
        case "cancelled": "已取消"
        default: status
        }
    }
}

struct JobResponse: Decodable, Sendable {
    let job: Job?
}

struct JobList: Decodable, Sendable {
    let jobs: [Job]
}

struct Language: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let label: String

    private enum CodingKeys: String, CodingKey { case id, label }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        label = (try? container.decodeIfPresent(String.self, forKey: .label)) ?? id
    }
}

struct LanguageCatalogue: Decodable, Sendable {
    let languages: [Language]
}

/// The `language_selection` wire object: automatic detection, or one fixed
/// spoken language.
struct LanguageSelection: Encodable, Sendable, Equatable {
    let mode: String
    let ids: [String]

    static let automatic = LanguageSelection(mode: "auto", ids: [])

    static func fixed(_ id: String) -> LanguageSelection {
        LanguageSelection(mode: "fixed", ids: [id])
    }
}

struct PlaylistEntry: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let title: String
    let durationMs: Int?

    private enum CodingKeys: String, CodingKey { case id, title, durationMs }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        durationMs = container.flexibleInt(.durationMs)
    }
}

/// POST /api/videos/import-url: a single video (202, `video` + `job`) or a
/// playlist preview to choose from (200, `preview_id` + `entries`).
struct URLImportResult: Decodable, Sendable {
    let video: VideoSummary?
    let job: Job?
    let previewId: String?
    let playlistTitle: String?
    let entries: [PlaylistEntry]?
    let skippedCount: Int?
    let truncated: Bool?

    var isPlaylistPreview: Bool { video == nil && previewId != nil }
}

struct ImportConfirmResult: Decodable, Sendable {
    let videos: [VideoSummary]?
    let importedCount: Int?
    let skippedCount: Int?
}

struct ChatSource: Decodable, Sendable, Hashable {
    let startMs: Int?
    let sourceText: String
    let translatedText: String

    private enum CodingKeys: String, CodingKey { case startMs, sourceText, translatedText }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        startMs = container.flexibleInt(.startMs)
        sourceText = (try? container.decodeIfPresent(String.self, forKey: .sourceText)) ?? ""
        translatedText = (try? container.decodeIfPresent(String.self, forKey: .translatedText)) ?? ""
    }
}

struct WebSource: Decodable, Sendable, Hashable {
    let url: URL?
    let title: String

    private enum CodingKeys: String, CodingKey { case url, link, title }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let text = (try? container.decodeIfPresent(String.self, forKey: .url))
            ?? (try? container.decodeIfPresent(String.self, forKey: .link)) ?? nil
        url = text.flatMap { URL(string: $0) }.flatMap { SharedLink.isWeb($0) ? $0 : nil }
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? url?.host() ?? "網路來源"
    }
}

struct ChatMessage: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let role: String
    let content: String
    let sources: [ChatSource]
    let webSources: [WebSource]
    /// The video frame a question carried, from `context.frame_thumbnail`.
    let frameImage: Data?

    private enum CodingKeys: String, CodingKey { case id, role, content, sources, webSources, context }

    private struct Context: Decodable {
        let frameThumbnail: String?

        private enum CodingKeys: String, CodingKey { case frameThumbnail }

        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            frameThumbnail = try? container.decodeIfPresent(String.self, forKey: .frameThumbnail)
        }
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? UUID().uuidString
        role = (try? container.decodeIfPresent(String.self, forKey: .role)) ?? "assistant"
        content = (try? container.decodeIfPresent(String.self, forKey: .content)) ?? ""
        sources = ((try? container.decodeIfPresent([ChatSource].self, forKey: .sources)) ?? nil) ?? []
        webSources = ((try? container.decodeIfPresent([WebSource].self, forKey: .webSources)) ?? nil) ?? []
        let context = (try? container.decodeIfPresent(Context.self, forKey: .context)) ?? nil
        frameImage = context?.frameThumbnail.flatMap { FrameImage.data(fromDataURL: $0) }
    }

    init(id: String, role: String, content: String, sources: [ChatSource] = [], webSources: [WebSource] = [],
         frameImage: Data? = nil) {
        self.id = id
        self.role = role
        self.content = content
        self.sources = sources
        self.webSources = webSources
        self.frameImage = frameImage
    }

    var isUser: Bool { role == "user" }
}

struct ChatHistory: Decodable, Sendable {
    let messages: [ChatMessage]
}

struct AskResponse: Decodable, Sendable {
    let answer: String?
    let cancelled: Bool?
    let notice: String?
    let messages: [ChatMessage]?
    let sources: [ChatSource]?
    let webSources: [WebSource]?
}

/// One prior turn sent back as conversation context.
struct ChatTurn: Encodable, Sendable, Equatable {
    let role: String
    let content: String
}

struct Chapter: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let title: String
    let points: [String]
    let startMs: Int
    let endMs: Int

    private enum CodingKeys: String, CodingKey { case id, title, points, startMs, endMs }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        startMs = container.flexibleInt(.startMs) ?? 0
        endMs = container.flexibleInt(.endMs) ?? 0
        id = container.flexibleString(.id) ?? "\(startMs)"
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        points = ((try? container.decodeIfPresent([String].self, forKey: .points)) ?? nil) ?? []
    }
}

struct ChapterInfo: Decodable, Sendable {
    let revision: Int
    let chapters: [Chapter]

    private enum CodingKeys: String, CodingKey { case revision, chapters }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        revision = container.flexibleInt(.revision) ?? 0
        chapters = ((try? container.decodeIfPresent([Chapter].self, forKey: .chapters)) ?? nil) ?? []
    }
}

struct TranslationPreviewItem: Decodable, Sendable, Identifiable, Hashable {
    let id: String
    let startMs: Int
    let endMs: Int
    let sourceText: String
    let currentText: String?
    let candidateText: String

    private enum CodingKeys: String, CodingKey { case id, startMs, endMs, sourceText, currentText, candidateText }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        startMs = container.flexibleInt(.startMs) ?? 0
        endMs = container.flexibleInt(.endMs) ?? 0
        id = container.flexibleString(.id) ?? "\(startMs)-\(endMs)"
        sourceText = (try? container.decodeIfPresent(String.self, forKey: .sourceText)) ?? ""
        currentText = try? container.decodeIfPresent(String.self, forKey: .currentText)
        candidateText = (try? container.decodeIfPresent(String.self, forKey: .candidateText)) ?? ""
    }
}

struct TranslationPreview: Decodable, Sendable, Identifiable {
    let id: String
    let videoId: String
    let stale: Bool
    var items: [TranslationPreviewItem]

    private enum CodingKeys: String, CodingKey { case id, videoId, stale, items }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        videoId = container.flexibleString(.videoId) ?? ""
        stale = (try? container.decodeIfPresent(Bool.self, forKey: .stale)) ?? false
        items = ((try? container.decodeIfPresent([TranslationPreviewItem].self, forKey: .items)) ?? nil) ?? []
    }
}

struct TranslationPreviewResponse: Decodable, Sendable {
    let preview: TranslationPreview

    private enum CodingKeys: String, CodingKey { case preview, comparisonItems }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        var decoded = try container.decode(TranslationPreview.self, forKey: .preview)
        if let comparison = try? container.decodeIfPresent([TranslationPreviewItem].self, forKey: .comparisonItems) {
            decoded.items = comparison
        }
        preview = decoded
    }
}
