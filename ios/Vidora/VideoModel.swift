import Foundation
import Observation
import UIKit

/// Everything one open video needs: its subtitles, the latest job, chapters
/// and the Ask AI conversation, plus the player.
@MainActor
@Observable
final class VideoModel {
    let videoID: String
    var title: String
    private(set) var detail: VideoDetail?
    var audioBackground: AudioBackground?
    private(set) var job: Job?
    private(set) var chapters: ChapterInfo?
    private(set) var chat: [ChatMessage] = []
    private(set) var chatLoaded = false
    private(set) var askingGenerationID: String?
    private(set) var pendingQuestion: String?
    private(set) var pendingFrame: Data?
    private(set) var capturingFrame = false
    private(set) var isLoading = true
    /// The subtitles to read and edit, and the ones to show while playing.
    private(set) var captionLines: [SubtitleLine] = []
    private(set) var playingLines: [SubtitleLine] = []
    private(set) var jobActionMessage: String?
    private(set) var proofreading: ProofreadingState?
    /// The report item whose answer is being saved.
    private(set) var decidingItemID: String?
    private(set) var preparingCopy = false
    /// How far the server has prepared the copy, 0–99, when it reports it.
    private(set) var copyProgress: Int?
    var captionMode: CaptionMode = .bilingual {
        didSet { syncCaptions() }
    }
    var includeFrame = true
    var error: String?
    var notice: String?
    var askError: String?
    var askNotice: String?
    var preview: TranslationPreview?
    private(set) var player = PlayerController()

    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var copyTask: Task<Void, Never>?
    @ObservationIgnored private var playerLoadTask: Task<Void, Never>?
    @ObservationIgnored private var playerLoaded = false
    @ObservationIgnored private var playbackVisitOpen = false
    @ObservationIgnored private var needsFreshPlayer = false
    @ObservationIgnored private var playerMediaKey: String?
    @ObservationIgnored private var playbackProgress: PlaybackProgressSession?
    @ObservationIgnored private var backgroundSave: UIBackgroundTaskIdentifier = .invalid
    @ObservationIgnored private var lastReportedJobID: String?
    @ObservationIgnored private var stopRequested = false
    @ObservationIgnored private var visitGeneration = 0
    @ObservationIgnored private var loadGeneration = 0
    @ObservationIgnored private var chapterGeneration = 0
    @ObservationIgnored private var proofreadingGeneration = 0
    @ObservationIgnored private var jobGeneration = 0
    @ObservationIgnored private var jobReadGeneration = 0

    init(route: VideoRoute) {
        videoID = route.id
        title = route.title
    }

    var hasCues: Bool { !(detail?.translationCues.isEmpty ?? true) }

    // MARK: Loading

    func load(app: AppModel) async {
        playbackVisitOpen = true
        if needsFreshPlayer {
            player = PlayerController()
            playbackProgress = nil
            needsFreshPlayer = false
        }
        loadGeneration += 1
        let load = loadGeneration
        let visit = visitGeneration
        let client = app.client
        isLoading = detail == nil
        defer { if load == loadGeneration { isLoading = false } }

        async let latest: Void = loadLatestJob(app: app)
        async let chapterUpdate: Void = loadChapters(app: app)
        async let report: Void = loadProofreading(app: app)
        await app.playbackProgress.waitFor(videoID: videoID, client: client)
        guard load == loadGeneration, isCurrent(visit, client: client, app: app) else { return }
        do {
            let loaded = try await client.video(videoID)
            guard load == loadGeneration, isCurrent(visit, client: client, app: app) else { return }
            apply(loaded, app: app)
            error = nil
        } catch {
            guard load == loadGeneration, isCurrent(visit, client: client, app: app) else { return }
            self.error = app.message(for: error)
        }
        isLoading = false
        _ = await (latest, chapterUpdate, report)
    }

    private func isCurrent(_ visit: Int, client: APIClient, app: AppModel) -> Bool {
        playbackVisitOpen && visit == visitGeneration && client === app.client && !Task.isCancelled
    }

    private func readLatestJob(app: AppModel) async -> (job: Job, read: Int, action: Int)? {
        guard jobActionMessage == nil else { return nil }
        let client = app.client
        let visit = visitGeneration
        let action = jobGeneration
        jobReadGeneration += 1
        let read = jobReadGeneration
        guard let latest = try? await client.latestJob(videoID: videoID),
              isCurrent(visit, client: client, app: app),
              read == jobReadGeneration, action == jobGeneration, jobActionMessage == nil else { return nil }
        return (latest, read, action)
    }

    private func loadLatestJob(app: AppModel) async {
        let load = loadGeneration
        guard let result = await readLatestJob(app: app), load == loadGeneration,
              result.read == jobReadGeneration, result.action == jobGeneration else { return }
        job = result.job
        if result.job.isActive { startPolling(app: app) }
    }

    private func apply(_ loaded: VideoDetail, app: AppModel) {
        detail = loaded
        audioBackground = loaded.playback?.background
        title = loaded.displayTitle
        syncCaptions()
        if playbackVisitOpen && loaded.hasMedia && !playerLoaded && playerLoadTask == nil {
            let client = app.client
            let controller = player
            playerLoadTask = Task {
                await controller.load(client: client, token: client.sessionToken)
                guard !Task.isCancelled else { return }
                playerLoadTask = nil
                guard playbackVisitOpen, player === controller, client === app.client else { return }
                playerLoaded = true
                startPlayback(client: client, writer: app.playbackProgress)
            }
        }
    }

    private func reloadDetail(app: AppModel) async {
        let controller = player
        let client = app.client
        let visit = visitGeneration
        let load = loadGeneration
        guard playbackVisitOpen, let loaded = try? await client.video(videoID),
              load == loadGeneration, player === controller, isCurrent(visit, client: client, app: app) else { return }
        apply(loaded, app: app)
    }

    func loadChapters(app: AppModel) async {
        chapterGeneration += 1
        let request = chapterGeneration
        let visit = visitGeneration
        let client = app.client
        let current = try? await client.chapters(videoID: videoID)
        guard request == chapterGeneration, isCurrent(visit, client: client, app: app) else { return }
        chapters = current
    }

    // MARK: Playback

    private func startPlayback(client: APIClient, writer: PlaybackProgressWriter) {
        guard let detail else { return }
        playerMediaKey = detail.mediaKey
        if let mediaKey = detail.mediaKey, !mediaKey.isEmpty {
            let videoID = self.videoID
            let progress = PlaybackProgressSession { position in
                writer.save(client: client, videoID: videoID, mediaKey: mediaKey, positionMs: position)
            }
            playbackProgress = progress
            player.onProgress = { [weak progress] position, checkpoint in
                progress?.update(position: position, checkpoint: checkpoint)
            }
        }
        player.play(sources: PlaybackPlan.sources(client: client, video: detail, canPlayWebM: player.canPlayWebM),
                    startMs: detail.lastPlayedMs)
        // The original may still play, but an MP4 copy that is not ready yet
        // is started now, so it is further along if the original fails.
        if let playback = detail.playback, !playback.isDirect, !playback.isReady, playback.isMP4Copy {
            Task { _ = try? await client.preparePlayback(videoID: videoID) }
        }
    }

    /// The original upload is often a format iPhone cannot decode. Ask the
    /// server for its playback copy and keep polling every three seconds until
    /// it is ready, it failed, or the video is closed.
    func handleUnplayable(app: AppModel) {
        guard playbackVisitOpen, copyTask == nil, playerMediaKey == detail?.mediaKey,
              let playback = detail?.playback, !playback.isDirect, !playback.isReady,
              playback.copyPlayable(canPlayWebM: player.canPlayWebM)
        else { return }
        preparingCopy = true
        copyProgress = nil
        let client = app.client
        let sourceID = playback.sourceId
        let controller = player
        copyTask = Task {
            defer {
                if playbackVisitOpen && player === controller {
                    preparingCopy = false
                    copyProgress = nil
                    copyTask = nil
                }
            }
            var failures = 0
            while !Task.isCancelled {
                do {
                    let playback = try await client.preparePlayback(videoID: videoID)
                    guard !Task.isCancelled, client === app.client, playerMediaKey == detail?.mediaKey else { return }
                    if let sourceID, playback.sourceId != sourceID { return }
                    failures = 0
                    if playback.isReady, let copy = playback.webmUrl.flatMap(client.resolve) {
                        controller.play(sources: [copy], startMs: nil)
                        return
                    }
                    if playback.state == "failed" { return }
                    copyProgress = playback.progress
                } catch {
                    failures += 1
                    if failures >= 5 { return }
                }
                try? await Task.sleep(for: .seconds(3))
            }
        }
    }

    func seek(to milliseconds: Int) {
        player.seek(to: milliseconds)
    }

    var chineseOnly: Bool { detail?.chineseOnly == true }

    /// Keeps the native fullscreen captions on the subtitles chosen here.
    private func syncCaptions() {
        let mode = SubtitleLines.mode(captionMode, chineseOnly: chineseOnly, hasCues: hasCues)
        captionLines = SubtitleLines.build(
            segments: detail?.segments ?? [], cues: detail?.translationCues ?? [], mode: mode)
        playingLines = SubtitleLines.build(
            segments: detail?.shownSegments ?? [], cues: detail?.shownCues ?? [], mode: mode)
        player.setCaptions(CaptionTrack.cues(lines: playingLines))
    }

    // MARK: Jobs

    func startPolling(app: AppModel) {
        pollTask?.cancel()
        let client = app.client
        let visit = visitGeneration
        pollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(3))
                guard isCurrent(visit, client: client, app: app) else { return }
                guard let result = await readLatestJob(app: app) else { continue }
                guard isCurrent(visit, client: client, app: app) else { return }
                guard result.read == jobReadGeneration, result.action == jobGeneration else { continue }
                let latest = result.job
                let wasActive = job?.isActive ?? false
                job = latest
                if !latest.isActive {
                    if wasActive { await jobFinished(latest, app: app) }
                    return
                }
            }
        }
    }

    func stop() {
        playbackVisitOpen = false
        visitGeneration += 1
        loadGeneration += 1
        jobActionMessage = nil
        needsFreshPlayer = needsFreshPlayer || playerLoaded || playerLoadTask != nil
        playerLoaded = false
        playerLoadTask?.cancel()
        playerLoadTask = nil
        pollTask?.cancel()
        pollTask = nil
        copyTask?.cancel()
        copyTask = nil
        preparingCopy = false
        copyProgress = nil
        playbackProgress?.isVisible = false
        playbackProgress?.flush()
        player.pause()
    }

    func savePlaybackInBackground() {
        guard let progress = playbackProgress, progress.isVisible, let pending = progress.flush(),
              backgroundSave == .invalid else { return }
        backgroundSave = UIApplication.shared.beginBackgroundTask(withName: "Save playback position") { [weak self] in
            Task { @MainActor in self?.endBackgroundSave() }
        }
        let identifier = backgroundSave
        Task {
            await pending.value
            if backgroundSave == identifier { endBackgroundSave() }
        }
    }

    private func endBackgroundSave() {
        guard backgroundSave != .invalid else { return }
        UIApplication.shared.endBackgroundTask(backgroundSave)
        backgroundSave = .invalid
    }

    private func jobFinished(_ finished: Job, app: AppModel) async {
        guard lastReportedJobID != finished.id else { return }
        lastReportedJobID = finished.id
        let client = app.client
        let visit = visitGeneration
        let request = jobGeneration
        async let reload: Void = reloadDetail(app: app)
        async let chapterUpdate: Void = loadChapters(app: app)
        async let report: Void = loadProofreading(app: app)
        _ = await (reload, chapterUpdate, report)
        guard isCurrent(visit, client: client, app: app), request == jobGeneration else { return }
        switch finished.status {
        case "completed":
            if finished.kind == "translate_preview", let previewID = finished.translationPreviewId {
                do {
                    let loaded = try await client.translationPreview(videoID: videoID, previewID: previewID)
                    guard isCurrent(visit, client: client, app: app), request == jobGeneration else { return }
                    preview = loaded
                } catch {
                    if isCurrent(visit, client: client, app: app) { notice = app.message(for: error) }
                }
            } else {
                notice = "\(finished.kindLabel)已完成。"
            }
        case "failed":
            notice = "\(finished.kindLabel)失敗：\(finished.error ?? "請稍後再試。")"
        default:
            break
        }
    }

    func transcribe(language: LanguageSelection, passes: Int?, app: AppModel) async {
        let audio = audioBackground != nil
        await startJob(app: app, pending: audio ? "正在送出音檔處理…" : "正在送出轉錄…",
                       success: audio ? "音檔已排入背景處理，進度可在「工作」查看。" : "已排入背景轉錄，進度可在「工作」查看。") { client in
            if audio { return try await client.startProcessing(videoID: videoID, language: language, passes: passes) }
            return try await client.startTranscription(videoID: videoID, language: language, passes: passes)
        }
    }

    func correct(passes: Int, app: AppModel) async {
        await startJob(app: app, pending: "正在送出校正…", success: "已開始校正，完成後逐字稿會自動更新。") { client in
            try await client.startCorrection(videoID: videoID, passes: passes)
        }
    }

    func retranslate(app: AppModel) async {
        await startJob(app: app, pending: "正在送出翻譯…",
                       success: "已在背景產生候選翻譯；完成後可逐段比較再決定是否套用。") { client in
            try await client.startTranslationPreview(videoID: videoID)
        }
    }

    private func startJob(app: AppModel, pending: String, success: String,
                          start: (APIClient) async throws -> Job?) async {
        guard jobActionMessage == nil else { return }
        let visit = visitGeneration
        let client = app.client
        jobGeneration += 1
        jobActionMessage = pending
        defer { if visit == visitGeneration { jobActionMessage = nil } }
        do {
            let started = try await start(client)
            guard isCurrent(visit, client: client, app: app) else { return }
            if let started { job = started }
            notice = success
            startPolling(app: app)
        } catch {
            if isCurrent(visit, client: client, app: app) { notice = app.message(for: error) }
        }
    }

    func cancelJob(app: AppModel) async {
        guard let job, job.isActive, jobActionMessage == nil else { return }
        let visit = visitGeneration
        let client = app.client
        jobGeneration += 1
        jobActionMessage = "正在送出取消…"
        defer { if visit == visitGeneration { jobActionMessage = nil } }
        do {
            try await client.perform(.cancel, jobID: job.id)
            let latest = try? await client.latestJob(videoID: videoID)
            guard isCurrent(visit, client: client, app: app) else { return }
            self.job = latest
        } catch {
            if isCurrent(visit, client: client, app: app) { notice = app.message(for: error) }
        }
    }

    func applyPreview(_ preview: TranslationPreview, app: AppModel) async -> Bool {
        do {
            try await app.client.applyTranslationPreview(videoID: videoID, previewID: preview.id)
            await reloadDetail(app: app)
            notice = "已套用候選翻譯。"
            return true
        } catch {
            notice = app.message(for: error)
            return false
        }
    }

    /// Opened from a notification while this video was on screen.
    func refreshAfterNotification(app: AppModel) async {
        let client = app.client
        let visit = visitGeneration
        let request = jobGeneration
        let result = await readLatestJob(app: app)
        guard isCurrent(visit, client: client, app: app),
              request == jobGeneration, jobActionMessage == nil else { return }
        if let result, result.read == jobReadGeneration, result.action == jobGeneration {
            let latest = result.job
            let wasActive = job?.isActive ?? false
            job = latest
            if latest.isActive && !wasActive { startPolling(app: app) }
            if wasActive && !latest.isActive {
                pollTask?.cancel()
                await jobFinished(latest, app: app)
                return
            }
        }
        await reloadDetail(app: app)
    }

    // MARK: Proofreading

    /// Older servers have no report; the screen then simply offers none.
    func loadProofreading(app: AppModel) async {
        proofreadingGeneration += 1
        let request = proofreadingGeneration
        let visit = visitGeneration
        let client = app.client
        let current = try? await client.proofreading(videoID: videoID)
        guard request == proofreadingGeneration, isCurrent(visit, client: client, app: app) else { return }
        proofreading = current
    }

    /// Saves one answer. Returns what to tell the person, or throws the
    /// message to show; subtitles changed elsewhere are loaded again first.
    func decide(_ item: ProofreadingItem, _ choice: ProofreadingDecision, app: AppModel) async throws -> String? {
        guard decidingItemID == nil else { return nil }
        let visit = visitGeneration
        let client = app.client
        var decision = choice
        decision.baseRevision = proofreading?.revision
        decidingItemID = item.id
        defer { decidingItemID = nil }
        do {
            let result = try await client.decideProofreading(videoID: videoID, itemID: item.id, decision: decision)
            guard isCurrent(visit, client: client, app: app) else { return nil }
            proofreadingGeneration += 1
            proofreading = result.state
            if result.changed > 0 { await reloadDetail(app: app) }
            switch decision.action {
            case .keep: return result.changed > 0 ? "已統一寫法，共 \(result.changed) 句" : "已確認，維持原文"
            case .reopen: return "已復原"
            case .revert: return "已改回原文"
            case .accept, .edit: return result.changed > 1 ? "已修改，共 \(result.changed) 句" : "已修改"
            }
        } catch let error as APIError where error.kind == .conflict {
            guard isCurrent(visit, client: client, app: app) else { return nil }
            async let reload: Void = reloadDetail(app: app)
            async let report: Void = loadProofreading(app: app)
            _ = await (reload, report)
            throw error
        }
    }

    // MARK: Subtitle edits

    func saveSegment(_ segment: Segment, sourceText: String, translatedText: String?, startMs: Int, endMs: Int, app: AppModel) async throws {
        try await app.client.updateSegment(
            videoID: videoID, segmentID: segment.id, sourceText: sourceText,
            translatedText: hasCues ? nil : translatedText, startMs: startMs, endMs: endMs)
        async let reload: Void = reloadDetail(app: app)
        async let report: Void = loadProofreading(app: app)
        _ = await (reload, report)
    }

    func saveCue(_ cue: TranslationCue, text: String, startMs: Int, endMs: Int, app: AppModel) async throws {
        try await app.client.updateCue(videoID: videoID, cueID: cue.id, text: text, startMs: startMs, endMs: endMs)
        await reloadDetail(app: app)
    }

    // MARK: Ask AI

    func loadChat(app: AppModel) async {
        guard !chatLoaded else { return }
        do {
            chat = try await app.client.chat(videoID: videoID)
            chatLoaded = true
        } catch {
            askError = app.message(for: error)
        }
    }

    /// Asks one question, optionally with the frame on screen when it is sent.
    /// Returns false when nothing was answered, so the question can be kept.
    func ask(_ question: String, includeFrame: Bool, app: AppModel) async -> Bool {
        let trimmed = question.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, askingGenerationID == nil else { return false }
        let generationID = UUID().uuidString.lowercased()
        askingGenerationID = generationID
        pendingQuestion = trimmed
        pendingFrame = nil
        askError = nil
        askNotice = nil
        stopRequested = false
        let history = chat.map { ChatTurn(role: $0.role, content: $0.content) }
        defer {
            askingGenerationID = nil
            pendingQuestion = nil
            pendingFrame = nil
            capturingFrame = false
        }
        var snapshotMs = player.currentMs
        var frame: CapturedFrame?
        if includeFrame {
            capturingFrame = true
            frame = try? await player.captureFrame()
            capturingFrame = false
            if stopRequested {
                askError = "已停止生成。"
                return false
            }
            guard let frame else {
                askError = "無法擷取目前畫面，問題尚未送出。請等影片載入完成後重試，或關閉「附上目前畫面」。"
                return false
            }
            snapshotMs = frame.ms
            pendingFrame = frame.image
        }
        do {
            let response = try await app.client.ask(
                videoID: videoID, question: trimmed, snapshotMs: snapshotMs, frameDataURL: frame?.dataURL ?? "",
                history: history, generationID: generationID)
            if response.cancelled == true {
                askError = response.notice ?? "已停止生成。"
                return false
            }
            if let saved = response.messages, !saved.isEmpty {
                chat.append(contentsOf: saved)
            } else {
                chat.append(ChatMessage(id: UUID().uuidString, role: "user", content: trimmed, frameImage: frame?.image))
                chat.append(ChatMessage(id: UUID().uuidString, role: "assistant", content: response.answer ?? "",
                                        sources: response.sources ?? [], webSources: response.webSources ?? []))
            }
            let notice = response.notice?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            askNotice = notice.isEmpty ? nil : notice
            return true
        } catch {
            askError = app.message(for: error)
            return false
        }
    }

    func stopAsking(app: AppModel) async {
        guard let generationID = askingGenerationID else { return }
        stopRequested = true
        // A question still waiting for its frame has not been sent yet.
        guard !capturingFrame else { return }
        try? await app.client.cancelGeneration(generationID)
    }

    func clearChat(app: AppModel) async {
        do {
            try await app.client.clearChat(videoID: videoID)
            chat = []
            askNotice = nil
        } catch {
            askError = app.message(for: error)
        }
    }

    // MARK: Chapters

    func generateChapters(app: AppModel) async {
        let revision = chapters?.revision ?? 0
        let overwrite = !(chapters?.chapters.isEmpty ?? true)
        await startJob(app: app, pending: "正在送出小節生成…", success: "已在背景產生 AI 小節。") { client in
            try await client.generateChapters(videoID: videoID, expectedRevision: revision, overwrite: overwrite)
        }
    }
}
