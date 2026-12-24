import SwiftUI

struct VideoView: View {
    private struct OriginalDownload: Identifiable {
        let file: URL
        var id: URL { file }
    }

    enum Panel: String, CaseIterable, Identifiable {
        case subtitles
        case ask
        case chapters

        var id: String { rawValue }

        var label: String {
            switch self {
            case .subtitles: "逐字稿"
            case .ask: "AI 問答"
            case .chapters: "小節"
            }
        }
    }

    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @State private var model: VideoModel
    @State private var panel: Panel = .subtitles
    @State private var showTranscribe = false
    @State private var showReading = false
    @State private var showBackgrounds = false
    @State private var originalDownload: OriginalDownload?
    @State private var downloadTask: Task<Void, Never>?
    @State private var showPrimer = false
    @State private var confirmRetranslate = false
    @State private var moving: MoveRequest?
    @State private var showReview = false
    @State private var reviewsMinor = false
    @State private var showReport = false
    @State private var showCorrection = false
    @State private var wantsReview: Bool

    init(route: VideoRoute) {
        _wantsReview = State(initialValue: route.review)
        _model = State(initialValue: VideoModel(route: route))
    }

    private var processingTitle: String {
        guard model.audioBackground != nil else { return "重新轉錄" }
        return model.detail?.segments.isEmpty == true ? "開始處理" : "重新處理音檔"
    }

    private var processingDisabled: Bool {
        model.jobActionMessage != nil || !(model.detail?.hasMedia ?? false) || !app.config.canTranscribe
            || (model.audioBackground != nil && !app.config.canUseAI) || (model.job?.isActive ?? false)
    }

    var body: some View {
        VStack(spacing: 0) {
            playerArea
            if model.audioBackground != nil {
                AudioTransportControls(player: model.player, onBackgrounds: { showBackgrounds = true })
            }
            // The transcript already marks the sentence being spoken.
            if panel != .subtitles { captionStrip }
            if model.audioBackground != nil, model.detail?.segments.isEmpty == true, !(model.job?.isActive ?? false) {
                Button("開始處理") { showTranscribe = true }
                    .buttonStyle(.bordered)
                    .disabled(processingDisabled)
            }
            if let pending = model.jobActionMessage {
                ProgressView(pending).font(.callout).padding(.horizontal)
            }
            if let job = model.job, job.isActive {
                JobBanner(job: job) { Task { await model.cancelJob(app: app) } }
                    .disabled(model.jobActionMessage != nil)
            }
            Picker("檢視", selection: $panel) {
                ForEach(Panel.allCases) { Text($0.label).tag($0) }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)
            .padding(.vertical, 8)
            Group {
                switch panel {
                case .subtitles:
                    SubtitlesView(model: model, mode: $model.captionMode,
                                  onReview: { startReview() }, onReport: { showReport = true })
                case .ask:
                    AskView(model: model)
                case .chapters:
                    ChaptersView(model: model)
                }
            }
            .frame(maxHeight: .infinity)
        }
        .navigationTitle(model.title.isEmpty ? "影片" : model.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button("閱讀摘要與逐字稿", systemImage: "book") { showReading = true }
                    .disabled(model.detail == nil)
                    .accessibilityIdentifier("video-reading")
            }
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    if model.audioBackground != nil {
                        Button(action: downloadOriginal) {
                            Label(downloadTask == nil ? "下載原始音檔" : "正在下載原始音檔…", systemImage: "arrow.down.to.line")
                        }
                        .disabled(downloadTask != nil)
                    }
                    Button {
                        if PushManager.shared.shouldOfferPrimer { showPrimer = true } else { showTranscribe = true }
                    } label: {
                        Label(processingTitle, systemImage: "waveform")
                    }
                    .disabled(processingDisabled)
                    if app.config.canChooseCorrection {
                        Button {
                            showCorrection = true
                        } label: {
                            Label("AI 校正逐字稿", systemImage: "text.badge.checkmark")
                        }
                        .disabled(model.jobActionMessage != nil || (model.detail?.segments.isEmpty ?? true)
                                  || (model.job?.isActive ?? false))
                    }
                    if !model.chineseOnly {
                        Button {
                            confirmRetranslate = true
                        } label: {
                            Label("重新翻譯（先比較）", systemImage: "character.bubble")
                        }
                        .disabled(model.jobActionMessage != nil || (model.detail?.segments.isEmpty ?? true)
                                  || !app.config.canUseAI || (model.job?.isActive ?? false))
                    }
                    Divider()
                    Button {
                        moving = MoveRequest(videoIDs: [model.videoID], currentFolderID: model.detail?.folderId)
                    } label: {
                        Label("移動到資料夾…", systemImage: "folder")
                    }
                    .disabled(model.detail == nil)
                    Button {
                        Task { await model.load(app: app) }
                    } label: {
                        Label("重新整理", systemImage: "arrow.clockwise")
                    }
                } label: {
                    Label("更多", systemImage: "ellipsis.circle")
                }
            }
        }
        .overlay(alignment: .bottom) {
            if let notice = model.notice {
                NoticeToast(text: notice) { model.notice = nil }
                    .padding()
                    .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(.default, value: model.notice)
        .pushPrimer(isPresented: $showPrimer) { showTranscribe = true }
        .sheet(isPresented: $showTranscribe) {
            TranscribeSheet(title: processingTitle, replacingSubtitles: model.detail?.segments.isEmpty == false) { language, passes in
                Task { await model.transcribe(language: language, passes: passes, app: app) }
            }
            .presentationDetents([.medium, .large])
        }
        .sheet(isPresented: $showCorrection) {
            CorrectionSheet { passes in
                Task { await model.correct(passes: passes, app: app) }
            }
            .presentationDetents([.medium])
        }
        .sheet(isPresented: $showReview) {
            ReviewView(model: model, minor: reviewsMinor)
                // The video stays in sight above the questions.
                .presentationDetents([.fraction(0.6), .large])
                .presentationBackgroundInteraction(.enabled(upThrough: .fraction(0.6)))
                .presentationBackground(Color(.systemGroupedBackground))
        }
        .sheet(isPresented: $showReport) {
            ProofreadingReportView(model: model) { minor in
                showReport = false
                startReview(minor: minor)
            }
        }
        .sheet(isPresented: $showBackgrounds) {
            if let background = model.audioBackground {
                AudioBackgroundPicker(videoID: model.videoID, current: background) { model.audioBackground = $0 }
            }
        }
        .sheet(item: $originalDownload) { download in
            AudioOriginalExporter(file: download.file) { originalDownload = nil }
                .onDisappear { try? FileManager.default.removeItem(at: download.file.deletingLastPathComponent()) }
        }
        .sheet(isPresented: $showReading) {
            ReadingView(videoID: model.videoID, onStartSpeech: model.player.pause)
        }
        .confirmationDialog("重新翻譯", isPresented: $confirmRetranslate, titleVisibility: .visible) {
            Button("產生候選翻譯") { Task { await model.retranslate(app: app) } }
        } message: {
            Text("會先產生候選譯文，完成後可逐段比較，再決定是否套用；目前的譯文不會被直接覆蓋。")
        }
        .sheet(item: $model.preview) { preview in
            TranslationPreviewView(preview: preview) {
                await model.applyPreview(preview, app: app)
            }
        }
        .sheet(item: $moving) { request in
            MoveToFolderSheet(request: request) { _ in
                Task { await model.load(app: app) }
            }
        }
        .task {
            await model.load(app: app)
            if wantsReview, model.proofreading?.waiting.isEmpty == false { startReview() }
            wantsReview = false
        }
        .onDisappear {
            downloadTask?.cancel()
            model.stop()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .background { model.savePlaybackInBackground() }
        }
        .onChange(of: model.player.state) { _, state in
            if state == .unplayable { model.handleUnplayable(app: app) }
        }
        .onChange(of: PushManager.shared.foregroundEvent) { _, event in
            guard let event, event.route.videoID == model.videoID else { return }
            Task { await model.refreshAfterNotification(app: app) }
        }
    }

    private func startReview(minor: Bool = false) {
        reviewsMinor = minor
        showReview = true
    }

    private func downloadOriginal() {
        guard downloadTask == nil else { return }
        let client = app.client
        downloadTask = Task {
            defer { downloadTask = nil }
            do {
                let file = try await client.downloadOriginalAudio(model.videoID)
                guard !Task.isCancelled, client === app.client else {
                    try? FileManager.default.removeItem(at: file.deletingLastPathComponent())
                    return
                }
                originalDownload = OriginalDownload(file: file)
            } catch is CancellationError {
                return
            } catch {
                model.notice = app.message(for: error)
            }
        }
    }

    private var playerArea: some View {
        ZStack {
            Color.black
            if model.detail?.hasMedia == true {
                PlayerSurface(controller: model.player)
                    .id(ObjectIdentifier(model.player))
                    .opacity(model.detail?.playback?.background == nil ? 1 : 0.01)
                    .allowsHitTesting(model.detail?.playback?.background == nil)
                    .accessibilityHidden(model.detail?.playback?.background != nil)
            }
            if let background = model.audioBackground {
                AudioBackgroundArtwork(path: background.imageUrl)
                    .accessibilityHidden(true)
            }
            switch playerMessage {
            case .some(let message):
                VStack(spacing: 8) {
                    if model.isLoading || model.preparingCopy || playerPreparing { ProgressView().tint(.white) }
                    Text(message)
                        .font(.callout)
                        .multilineTextAlignment(.center)
                        .foregroundStyle(.white.opacity(0.85))
                        .padding()
                }
                .allowsHitTesting(false)
            case .none:
                EmptyView()
            }
        }
        .aspectRatio(16 / 9, contentMode: .fit)
        .frame(maxWidth: .infinity)
    }

    private var playerPreparing: Bool {
        model.detail?.hasMedia == true && (model.player.state == .idle || model.player.state == .loading)
    }

    private var playerMessage: String? {
        if model.isLoading { return "正在載入影片…" }
        guard let detail = model.detail else { return model.error }
        if !detail.hasMedia {
            return model.job?.isActive == true ? "影片下載中，完成後即可播放。" : "這部影片還沒有影片檔。"
        }
        if playerPreparing { return "正在準備播放…" }
        if model.player.state == .unplayable {
            return model.preparingCopy
                ? "正在準備 iPhone 可播放的版本…" + (model.copyProgress.map { " \($0)%" } ?? "")
                : "此影片格式無法在 iPhone 播放，請改用電腦網頁版觀看。字幕、AI 問答與小節仍可使用。"
        }
        return nil
    }

    @ViewBuilder
    private var captionStrip: some View {
        let lines = model.playingLines
        if let index = SubtitleLines.activeIndex(in: lines, at: model.player.currentMs) {
            VStack(spacing: 2) {
                Text(lines[index].primary)
                    .font(.callout.weight(.medium))
                if let secondary = lines[index].secondary {
                    Text(secondary).font(.footnote).foregroundStyle(.secondary)
                }
            }
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity)
            .padding(.horizontal)
            .padding(.vertical, 6)
            .background(.bar)
        }
    }
}

private struct AudioOriginalExporter: UIViewControllerRepresentable {
    let file: URL
    let onDone: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator(onDone: onDone) }

    func makeUIViewController(context: Context) -> UIDocumentPickerViewController {
        let picker = UIDocumentPickerViewController(forExporting: [file], asCopy: true)
        picker.delegate = context.coordinator
        return picker
    }

    func updateUIViewController(_ controller: UIDocumentPickerViewController, context: Context) {}

    final class Coordinator: NSObject, UIDocumentPickerDelegate {
        let onDone: () -> Void

        init(onDone: @escaping () -> Void) { self.onDone = onDone }

        func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) { onDone() }
        func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) { onDone() }
    }
}

struct JobBanner: View {
    let job: Job
    let cancel: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            ProgressView(value: Double(job.progress), total: 100)
                .frame(width: 60)
            VStack(alignment: .leading, spacing: 2) {
                Text("\(job.kindLabel)・\(job.statusLabel)").font(.footnote.weight(.medium))
                if let step = job.step, !step.isEmpty {
                    Text(step).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            Spacer()
            Button("取消", role: .destructive, action: cancel)
                .font(.footnote)
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
        .background(Color.accentColor.opacity(0.08))
    }
}

struct NoticeToast: View {
    let text: String
    let dismiss: () -> Void

    var body: some View {
        HStack(alignment: .top) {
            Text(text).font(.callout)
            Spacer(minLength: 8)
            Button(action: dismiss) {
                Image(systemName: "xmark").font(.caption.weight(.bold))
            }
            .accessibilityLabel("關閉")
        }
        .padding(12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
        .shadow(radius: 4, y: 2)
        .task {
            try? await Task.sleep(for: .seconds(6))
            dismiss()
        }
    }
}

struct TranscribeSheet: View {
    let title: String
    let replacingSubtitles: Bool
    let start: (LanguageSelection, Int?) -> Void
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var languageID: String?
    @State private var quality: CorrectionQuality?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    LanguagePicker(languageID: $languageID)
                } footer: {
                    if replacingSubtitles {
                        Text("重新處理會以新的逐字稿取代目前字幕（舊版本可在網頁版的「版本」檢視），人工修改過的小節會保留。")
                    }
                }
                if app.config.canChooseCorrection {
                    CorrectionQualitySection(quality: Binding(
                        get: { quality ?? app.config.defaultCorrection }, set: { quality = $0 }))
                }
            }
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("開始") {
                        // Not picking anything keeps the server's own setting.
                        start(languageID.languageSelection, quality?.rawValue)
                        dismiss()
                    }
                }
            }
        }
    }
}
