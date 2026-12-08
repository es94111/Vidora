import SwiftUI
import UniformTypeIdentifiers

enum ImportOutcome {
    case video(VideoRoute)
    case audio(VideoRoute, notice: String)
    case playlist(Int)
}

/// Explains notifications once, right before the first long-running task.
struct PushPrimer: ViewModifier {
    @Binding var isPresented: Bool
    let proceed: () -> Void

    func body(content: Content) -> some View {
        content.alert("轉錄完成時通知你？", isPresented: $isPresented) {
            Button("允許通知") {
                Task {
                    await PushManager.shared.requestPermission()
                    proceed()
                }
            }
            Button("以後再說", role: .cancel) {
                PushManager.shared.markPrimerShown()
                proceed()
            }
        } message: {
            Text("影片轉錄可能需要幾分鐘。允許通知後，完成或失敗時 Vidora 會通知你，點通知即可開啟影片。")
        }
    }
}

extension View {
    func pushPrimer(isPresented: Binding<Bool>, proceed: @escaping () -> Void) -> some View {
        modifier(PushPrimer(isPresented: isPresented, proceed: proceed))
    }
}

struct LanguagePicker: View {
    @Environment(AppModel.self) private var app
    @Binding var languageID: String?

    var body: some View {
        Picker("語音語言", selection: $languageID) {
            Text("自動偵測").tag(String?.none)
            ForEach(app.languages) { language in
                Text(language.label).tag(String?.some(language.id))
            }
        }
    }
}

extension Optional where Wrapped == String {
    var languageSelection: LanguageSelection {
        if let self { return .fixed(self) }
        return .automatic
    }
}

struct ImportView: View {
    private struct ImportIntent: Identifiable {
        enum Source {
            case url(URL, singleVideo: Bool)
            case playlist(previewID: String, selectedIDs: [String])
        }

        let id = UUID()
        let source: Source
        let folderID: String?
        let language: LanguageSelection
        let client: APIClient
    }

    private struct ResolutionPrompt: Identifiable {
        let intent: ImportIntent
        let shortEdges: [Int]?
        var id: UUID { intent.id }
    }

    let initialURL: String
    /// The folders a video may be imported into (only folders in use).
    let folders: [Folder]
    let onFinished: (ImportOutcome) -> Void

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var address = ""
    @State private var pickingAudio = false
    @State private var audioFile: URL?
    @State private var audioTask: Task<Void, Never>?
    @State private var audioProgress: Double?
    @State private var audioCheckpoint: AudioUploadCheckpoint?
    @State private var folderID: String?
    @State private var languageID: String?
    @State private var singleVideo = true
    @State private var submitting = false
    @State private var error: String?
    @State private var preview: URLImportResult?
    @State private var selected: Set<String> = []
    @State private var showPrimer = false
    @State private var resolutionPrompt: ResolutionPrompt?
    @State private var resolutionLookup: Task<Void, Never>?
    @State private var failedPlaylistConfirmation: (intent: ImportIntent, quality: ImportResolutionChoice?)?

    /// Opening the sheet inside a folder picks that folder; anywhere else the
    /// server's default folder is used.
    init(initialURL: String, folders: [Folder], initialFolderID: String? = nil,
         onFinished: @escaping (ImportOutcome) -> Void) {
        self.initialURL = initialURL
        self.folders = folders
        self.onFinished = onFinished
        let usable = initialFolderID.flatMap { id in folders.contains { $0.id == id } ? id : nil }
        _folderID = State(initialValue: usable)
    }

    private var parsedURL: URL? { SharedLink.firstWebURL(in: address) }

    var body: some View {
        NavigationStack {
            Group {
                if let preview {
                    playlistPicker(preview)
                } else {
                    form
                }
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") {
                        if let audioTask {
                            audioTask.cancel()
                        } else {
                            cancel()
                        }
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if let preview {
                        Button(submitting ? "匯入中…" : "匯入 \(selected.count) 部") { preparePlaylist(preview) }
                            .disabled(submitting || selected.isEmpty)
                    } else {
                        Button(submitting ? "匯入中…" : "匯入") { beginImport() }
                            .disabled(submitting || audioTask != nil || parsedURL == nil)
                    }
                }
            }
            .pushPrimer(isPresented: $showPrimer) { prepareURL() }
            .sheet(item: $resolutionPrompt) { prompt in
                NavigationStack {
                    ImportResolutionPicker(shortEdges: prompt.shortEdges) { quality in
                        guard resolutionPrompt?.id == prompt.id else { return }
                        resolutionPrompt = nil
                        submit(prompt.intent, quality: quality)
                    }
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("返回") { resolutionPrompt = nil }
                        }
                    }
                }
            }
            .fileImporter(isPresented: $pickingAudio, allowedContentTypes: [.mp3, .mpeg4Audio, .wav]) { result in
                switch result {
                case .success(let file):
                    if audioFile != file { cancelPendingAudio() }
                    audioFile = file
                    uploadAudio(file)
                case .failure(let error):
                    self.error = app.message(for: error)
                }
            }
            .interactiveDismissDisabled(submitting || audioTask != nil)
        }
        .onAppear { if address.isEmpty { address = initialURL } }
        .onDisappear {
            cancelResolutionLookup()
            audioTask?.cancel()
        }
        .onChange(of: address) { _, _ in resetSourceResolution() }
        .onChange(of: singleVideo) { _, _ in resetSourceResolution() }
    }

    private var form: some View {
        Form {
            Section {
                TextField("https://www.youtube.com/watch?v=…", text: $address, axis: .vertical)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                PasteButton(payloadType: String.self) { strings in
                    if let first = strings.first { address = first }
                }
            } header: {
                Text("影片連結")
            } footer: {
                Text("支援 YouTube 等公開影片網址。匯入後伺服器會在背景下載、轉錄與翻譯。")
            }
            if let url = parsedURL, SharedLink.isVideoInPlaylist(url) {
                Section("匯入範圍") {
                    Picker("匯入範圍", selection: $singleVideo) {
                        Text("只匯入這部影片").tag(true)
                        Text("選擇播放清單中的影片").tag(false)
                    }
                    .pickerStyle(.inline)
                    .labelsHidden()
                }
            }
            Section("設定") {
                Picker("資料夾", selection: $folderID) {
                    Text("預設資料夾").tag(String?.none)
                    ForEach(folders) { folder in
                        Text(folder.displayName).tag(String?.some(folder.id))
                    }
                }
                LanguagePicker(languageID: $languageID)
            }
            .disabled(submitting)
            if app.config.audioBackgroundsAvailable == true {
                Section {
                    Button {
                        pickingAudio = true
                    } label: {
                        Label("從檔案上傳音檔", systemImage: "waveform")
                    }
                    .disabled(submitting || audioTask != nil)
                    if let audioProgress {
                        ProgressView(value: audioProgress) {
                            Text("上傳音檔中")
                        }
                        .accessibilityIdentifier("audio-upload-progress")
                    } else if let audioFile, error != nil {
                        Button("重試上傳") { uploadAudio(audioFile) }
                    }
                } header: {
                    Text("音檔")
                } footer: {
                    Text("支援 MP3、M4A、WAV。")
                }
            }
            if resolutionLookup != nil {
                Section { ProgressView("正在讀取可下載的解析度…") }
            } else if let error {
                Section { Text(error).foregroundStyle(.red) }
            }
        }
        .navigationTitle(app.config.audioBackgroundsAvailable == true ? "新增媒體" : "新增影片")
    }

    private func uploadAudio(_ file: URL) {
        guard audioTask == nil else { return }
        let client = app.client
        let folder = folderID
        let language = app.config.canTranscribe && app.config.canUseAI ? languageID.languageSelection : nil
        error = nil
        audioProgress = 0
        audioTask = Task {
            defer {
                audioTask = nil
                audioProgress = nil
            }
            do {
                let result = try await client.uploadAudioFile(file, folderID: folder, checkpoint: audioCheckpoint,
                                                              language: language) { checkpoint, progress in
                    audioCheckpoint = checkpoint
                    audioProgress = progress
                }
                guard !Task.isCancelled, client === app.client else { return }
                audioCheckpoint = nil
                let route = VideoRoute(id: result.video.id, title: result.video.displayTitle)
                let notice: String
                if result.job != nil {
                    notice = "音檔已排入背景處理，結果可在「工作」查看。"
                } else if language != nil {
                    notice = "音檔已儲存，尚未確認排程。請查看「工作」或從播放器開始處理。"
                } else {
                    notice = "音檔已儲存。語音轉錄或聊天服務尚未就緒，可稍後開始處理。"
                }
                onFinished(.audio(route, notice: notice))
                dismiss()
            } catch is CancellationError {
                error = "音檔上傳已取消。"
            } catch {
                self.error = app.message(for: error)
            }
        }
    }

    private func cancelPendingAudio() {
        guard let checkpoint = audioCheckpoint else { return }
        audioCheckpoint = nil
        let client = app.client
        Task { await client.cancelAudioUpload(checkpoint) }
    }

    private func playlistPicker(_ preview: URLImportResult) -> some View {
        let entries = preview.entries ?? []
        return List {
            Section {
                ForEach(entries) { entry in
                    Button {
                        if selected.contains(entry.id) { selected.remove(entry.id) } else { selected.insert(entry.id) }
                    } label: {
                        HStack {
                            Image(systemName: selected.contains(entry.id) ? "checkmark.circle.fill" : "circle")
                                .foregroundStyle(selected.contains(entry.id) ? Color.accentColor : .secondary)
                            VStack(alignment: .leading) {
                                Text(entry.title.isEmpty ? "未命名影片" : entry.title)
                                    .foregroundStyle(.primary)
                                if let duration = entry.durationMs, duration > 0 {
                                    Text(TimeFormat.clock(duration)).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
            } header: {
                HStack {
                    Text("\(entries.count) 部影片")
                    Spacer()
                    Button(selected.count == entries.count ? "全部取消" : "全選") {
                        selected = selected.count == entries.count ? [] : Set(entries.map(\.id))
                    }
                    .font(.caption)
                }
            } footer: {
                if let skipped = preview.skippedCount, skipped > 0 {
                    Text("另有 \(skipped) 部影片無法匯入（私人、已移除或無法存取）。")
                }
            }
            .disabled(submitting)
            if let error {
                Section { Text(error).foregroundStyle(.red) }
            }
        }
        .navigationTitle(preview.playlistTitle ?? "播放清單")
    }

    private func beginImport() {
        if PushManager.shared.shouldOfferPrimer {
            showPrimer = true
        } else {
            prepareURL()
        }
    }

    private func prepareURL() {
        guard !submitting, resolutionPrompt == nil, let url = parsedURL else { return }
        let single = SharedLink.isVideoInPlaylist(url) && singleVideo
        let intent = ImportIntent(source: .url(url, singleVideo: single),
                                  folderID: folderID, language: languageID.languageSelection, client: app.client)
        if SharedLink.isYouTubePlaylist(url) && !single {
            submit(intent)
        } else {
            chooseResolution(for: intent)
        }
    }

    private func preparePlaylist(_ preview: URLImportResult) {
        guard !submitting, resolutionPrompt == nil, let previewID = preview.previewId else { return }
        let ordered = (preview.entries ?? []).map(\.id).filter { selected.contains($0) }
        guard !ordered.isEmpty else { return }
        let intent = ImportIntent(source: .playlist(previewID: previewID, selectedIDs: ordered),
                                  folderID: folderID, language: languageID.languageSelection, client: app.client)
        if let failed = failedPlaylistConfirmation,
           case .playlist(let pastPreview, let pastIDs) = failed.intent.source,
           pastPreview == previewID, pastIDs == ordered, failed.intent.client === intent.client {
            submit(failed.intent, quality: failed.quality)
            return
        }
        chooseResolution(for: intent)
    }

    private func chooseResolution(for intent: ImportIntent) {
        submitting = true
        error = nil
        resolutionLookup = Task {
            do {
                let config = try await intent.client.config()
                try Task.checkCancellation()
                var prompt: ResolutionPrompt?
                switch intent.source {
                case .url(let url, let single):
                    if config.urlImportResolutionPreviewAvailable == true {
                        let edges = try await intent.client.importSourceResolutions(url.absoluteString, singleVideo: single)
                        prompt = ResolutionPrompt(intent: intent, shortEdges: edges)
                    } else if config.urlImportResolutionAvailable == true {
                        prompt = ResolutionPrompt(intent: intent, shortEdges: nil)
                    }
                case .playlist:
                    if config.urlImportResolutionAvailable == true {
                        prompt = ResolutionPrompt(intent: intent, shortEdges: nil)
                    }
                }
                guard !Task.isCancelled else { return }
                resolutionLookup = nil
                submitting = false
                guard app.client === intent.client else { return }
                if case .url(let url, let single) = intent.source {
                    guard parsedURL == url, (SharedLink.isVideoInPlaylist(url) && singleVideo) == single else { return }
                }
                if let prompt {
                    resolutionPrompt = prompt
                } else {
                    submit(intent)
                }
            } catch {
                guard !Task.isCancelled else { return }
                resolutionLookup = nil
                submitting = false
                if app.client === intent.client {
                    self.error = app.message(for: error)
                }
            }
        }
    }

    private func submit(_ intent: ImportIntent, quality: ImportResolutionChoice? = nil) {
        guard !submitting else { return }
        guard app.client === intent.client else {
            error = "伺服器連線已變更，請重新匯入。"
            return
        }
        submitting = true
        error = nil
        failedPlaylistConfirmation = nil
        Task {
            defer { submitting = false }
            do {
                switch intent.source {
                case .url(let url, let single):
                    let result = try await intent.client.importURL(
                        url.absoluteString, folderID: intent.folderID, language: intent.language,
                        singleVideo: single, quality: quality)
                    if result.isPlaylistPreview {
                        selected = Set((result.entries ?? []).map(\.id))
                        preview = result
                    } else if let video = result.video {
                        dismiss()
                        onFinished(.video(VideoRoute(id: video.id, title: video.displayTitle)))
                    } else {
                        error = "伺服器沒有建立影片，請稍後再試。"
                    }
                case .playlist(let previewID, let ordered):
                    let result = try await intent.client.confirmPlaylist(
                        previewID: previewID, selectedIDs: ordered, folderID: intent.folderID,
                        language: intent.language, resolution: quality?.preset)
                    dismiss()
                    onFinished(.playlist(result.importedCount ?? ordered.count))
                }
            } catch {
                self.error = app.message(for: error)
                if case .playlist = intent.source,
                   let apiError = error as? APIError,
                   [.network, .decoding, .server, .unavailable].contains(apiError.kind) {
                    failedPlaylistConfirmation = (intent, quality)
                    self.error = apiError.message + " 重試時會保留這次的匯入設定。"
                }
            }
        }
    }

    private func cancelResolutionLookup() {
        guard let resolutionLookup else { return }
        resolutionLookup.cancel()
        self.resolutionLookup = nil
        submitting = false
    }

    private func resetSourceResolution() {
        cancelResolutionLookup()
        resolutionPrompt = nil
        error = nil
    }

    private func cancel() {
        resetSourceResolution()
        cancelPendingAudio()
        if let previewID = preview?.previewId {
            let client = app.client
            Task { try? await client.cancelPlaylist(previewID: previewID) }
        }
        dismiss()
    }
}
