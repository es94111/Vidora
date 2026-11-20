import Foundation
import Observation

/// Everything one open video needs: its subtitles, the latest job, chapters
/// and the Ask AI conversation, plus the player.
@MainActor
@Observable
final class VideoModel {
    let videoID: String
    var title: String
    private(set) var detail: VideoDetail?
    private(set) var job: Job?
    private(set) var chapters: ChapterInfo?
    private(set) var chat: [ChatMessage] = []
    private(set) var chatLoaded = false
    private(set) var askingGenerationID: String?
    private(set) var pendingQuestion: String?
    private(set) var pendingFrame: Data?
    private(set) var capturingFrame = false
    private(set) var isLoading = false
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
    let player = PlayerController()

    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var copyTask: Task<Void, Never>?
    @ObservationIgnored private var playerLoaded = false
    @ObservationIgnored private var lastReportedJobID: String?
    @ObservationIgnored private var stopRequested = false

    init(route: VideoRoute) {
        videoID = route.id
        title = route.title
    }

    var hasCues: Bool { !(detail?.translationCues.isEmpty ?? true) }

    // MARK: Loading

    func load(app: AppModel) async {
        isLoading = detail == nil
        defer { isLoading = false }
        do {
            let loaded = try await app.client.video(videoID)
            apply(loaded, app: app)
            error = nil
        } catch {
            self.error = app.message(for: error)
        }
        if let latest = try? await app.client.latestJob(videoID: videoID) {
            job = latest
            if latest.isActive { startPolling(app: app) }
        }
        await loadChapters(app: app)
    }

    private func apply(_ loaded: VideoDetail, app: AppModel) {
        detail = loaded
        title = loaded.displayTitle
        syncCaptions()
        if loaded.hasMedia && !playerLoaded {
            playerLoaded = true
            Task {
                await player.load(client: app.client, token: app.session?.token)
                startPlayback(app: app)
            }
        }
    }

    private func reloadDetail(app: AppModel) async {
        if let loaded = try? await app.client.video(videoID) {
            apply(loaded, app: app)
        }
    }

    func loadChapters(app: AppModel) async {
        chapters = try? await app.client.chapters(videoID: videoID)
    }

    // MARK: Playback

    private func startPlayback(app: AppModel) {
        guard let detail else { return }
        player.play(sources: PlaybackPlan.sources(client: app.client, video: detail, canPlayWebM: player.canPlayWebM))
        // The original may still play, but an MP4 copy that is not ready yet
        // is started now, so it is further along if the original fails.
        if let playback = detail.playback, !playback.isDirect, !playback.isReady, playback.isMP4Copy {
            Task { _ = try? await app.client.preparePlayback(videoID: videoID) }
        }
    }

    /// The original upload is often a format iPhone cannot decode. Ask the
    /// server for its playback copy and keep polling every three seconds until
    /// it is ready, it failed, or the video is closed.
    func handleUnplayable(app: AppModel) {
        guard copyTask == nil, let playback = detail?.playback, !playback.isDirect, !playback.isReady,
              playback.copyPlayable(canPlayWebM: player.canPlayWebM)
        else { return }
        preparingCopy = true
        copyProgress = nil
        copyTask = Task {
            defer {
                preparingCopy = false
                copyProgress = nil
                copyTask = nil
            }
            var failures = 0
            while !Task.isCancelled {
                do {
                    let playback = try await app.client.preparePlayback(videoID: videoID)
                    failures = 0
                    if playback.isReady, let copy = playback.webmUrl.flatMap(app.client.resolve) {
                        player.play(sources: [copy], startMs: player.currentMs)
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

    /// Keeps the native fullscreen captions on the subtitles chosen here.
    private func syncCaptions() {
        let lines = SubtitleLines.build(
            segments: detail?.segments ?? [], cues: detail?.translationCues ?? [], mode: captionMode)
        player.setCaptions(CaptionTrack.cues(lines: lines))
    }

    // MARK: Jobs

    func startPolling(app: AppModel) {
        pollTask?.cancel()
        pollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(3))
                guard !Task.isCancelled else { return }
                guard let latest = try? await app.client.latestJob(videoID: videoID) else { continue }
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
        pollTask?.cancel()
        pollTask = nil
        copyTask?.cancel()
        copyTask = nil
        player.pause()
    }

    private func jobFinished(_ finished: Job, app: AppModel) async {
        guard lastReportedJobID != finished.id else { return }
        lastReportedJobID = finished.id
        await reloadDetail(app: app)
        await loadChapters(app: app)
        switch finished.status {
        case "completed":
            if finished.kind == "translate_preview", let previewID = finished.translationPreviewId {
                do {
                    preview = try await app.client.translationPreview(videoID: videoID, previewID: previewID)
                } catch {
                    notice = app.message(for: error)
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

    func transcribe(language: LanguageSelection, app: AppModel) async {
        do {
            if let started = try await app.client.startTranscription(videoID: videoID, language: language) {
                job = started
            }
            notice = "已在背景開始轉錄；完成後字幕會自動更新。"
            startPolling(app: app)
        } catch {
            notice = app.message(for: error)
        }
    }

    func retranslate(app: AppModel) async {
        do {
            if let started = try await app.client.startTranslationPreview(videoID: videoID) {
                job = started
            }
            notice = "已在背景產生候選翻譯；完成後可逐段比較再決定是否套用。"
            startPolling(app: app)
        } catch {
            notice = app.message(for: error)
        }
    }

    func cancelJob(app: AppModel) async {
        guard let job, job.isActive else { return }
        do {
            try await app.client.perform(.cancel, jobID: job.id)
            self.job = try? await app.client.latestJob(videoID: videoID)
        } catch {
            notice = app.message(for: error)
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
        if let latest = try? await app.client.latestJob(videoID: videoID) {
            let wasActive = job?.isActive ?? false
            job = latest
            if wasActive && !latest.isActive {
                pollTask?.cancel()
                await jobFinished(latest, app: app)
                return
            }
        }
        await reloadDetail(app: app)
    }

    // MARK: Subtitle edits

    func saveSegment(_ segment: Segment, sourceText: String, translatedText: String?, startMs: Int, endMs: Int, app: AppModel) async throws {
        try await app.client.updateSegment(
            videoID: videoID, segmentID: segment.id, sourceText: sourceText,
            translatedText: hasCues ? nil : translatedText, startMs: startMs, endMs: endMs)
        await reloadDetail(app: app)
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
        do {
            let revision = chapters?.revision ?? 0
            let overwrite = !(chapters?.chapters.isEmpty ?? true)
            if let started = try await app.client.generateChapters(videoID: videoID, expectedRevision: revision, overwrite: overwrite) {
                job = started
            }
            notice = "已在背景產生 AI 小節。"
            startPolling(app: app)
        } catch {
            notice = app.message(for: error)
        }
    }
}
