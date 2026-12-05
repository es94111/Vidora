import SwiftUI

struct ReadingView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var speech = ReadingSpeech()
    @State private var reading: VideoReading?
    @State private var kind = ""
    @State private var voice: ReadingVoice = .system
    @State private var cloudVoiceID = ""
    @State private var cloudVoiceOptions: ReadingVoiceOptions?
    @State private var loadError: String?
    @State private var isLoading = false

    let videoID: String
    let onStartSpeech: () -> Void

    private var cloudVoiceProvider: ReadingVoice? {
        voice != .system && reading?.speechVoiceChoices == true ? voice : nil
    }

    var body: some View {
        NavigationStack {
            Group {
                if let loadError {
                    ContentUnavailableView {
                        Label("無法載入閱讀內容", systemImage: "book.closed")
                    } description: {
                        Text(loadError)
                    } actions: {
                        Button("重新載入") { Task { await load() } }
                    }
                } else if let reading {
                    if let document = reading.availableDocuments.first(where: { $0.kind == kind }) {
                        documentView(document, in: reading)
                    } else {
                        ContentUnavailableView("尚無摘要或逐字稿", systemImage: "book.closed",
                            description: Text("匯入或轉錄字幕後，即可在這裡閱讀。"))
                    }
                } else {
                    ProgressView("載入閱讀內容…")
                }
            }
            .navigationTitle("閱讀摘要與逐字稿")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
        }
        .task(id: videoID) { await load() }
        .task(id: cloudVoiceProvider) { [provider = cloudVoiceProvider] in await loadVoiceOptions(for: provider) }
        .onChange(of: kind) { _, _ in speech.stop() }
        .onChange(of: voice) { _, _ in
            cloudVoiceID = ""
            speech.stop()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .background { speech.stop() }
        }
        .onDisappear { speech.stop() }
    }

    private func documentView(_ document: ReadingDocument, in reading: VideoReading) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Picker("閱讀文件", selection: $kind) {
                    ForEach(reading.availableDocuments) { item in Text(item.title).tag(item.kind) }
                }
                .pickerStyle(.menu)
                .accessibilityIdentifier("reading-document")

                if reading.staleKinds?.contains(document.kind) == true {
                    Label("這份摘要是依較舊的字幕產生。", systemImage: "clock.arrow.circlepath")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                if reading.invalidFormatKinds?.isEmpty == false {
                    Text("部分完整總結格式不正確。請重新生成後再閱讀。")
                        .font(.footnote).foregroundStyle(.secondary)
                }

                speechControls(document, voices: reading.voices)

                if document.isTranscript {
                    Text(verbatim: document.body).textSelection(.enabled)
                } else {
                    MarkdownText(markdown: document.body)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding()
        }
        .refreshable { await load() }
    }

    private func speechControls(_ document: ReadingDocument, voices: [ReadingVoice]) -> some View {
        let canSpeak = voice == .system ? !ReadingSpeech.systemVoiceText(document).isEmpty : document.speechRevision != nil
        return VStack(alignment: .leading, spacing: 8) {
            if voices.count > 1 {
                Picker("朗讀服務", selection: $voice) {
                    ForEach(voices) { option in Text(option.title).tag(option) }
                }
                .pickerStyle(.menu)
                .disabled(speech.isActive || isLoading)
                .accessibilityIdentifier("reading-voice")
            }
            if voice != .system {
                if cloudVoiceProvider != nil {
                    Picker("音色", selection: $cloudVoiceID) {
                        Text("預設音色").tag("")
                        ForEach(cloudVoiceOptions?.voices ?? []) { option in
                            Text(option.name).tag(option.id)
                        }
                    }
                    .pickerStyle(.menu)
                    .disabled(speech.isActive || cloudVoiceOptions == nil)
                    .accessibilityIdentifier("reading-cloud-voice")
                    if let notice = cloudVoiceOptions?.notice {
                        Text(notice).font(.footnote).foregroundStyle(.secondary)
                    } else if cloudVoiceOptions == nil {
                        Text("載入音色…").font(.footnote).foregroundStyle(.secondary)
                    }
                }
                Text("朗讀時會將此文件逐段送至 \(voice.title)。語音由 AI 生成。")
                    .font(.footnote).foregroundStyle(.secondary)
            }
            ViewThatFits(in: .horizontal) {
                HStack { playbackButton(document, enabled: canSpeak); stopButton }
                VStack(alignment: .leading) { playbackButton(document, enabled: canSpeak); stopButton }
            }
            if let message = speech.state.message {
                Text(message).font(.footnote).foregroundStyle(.secondary)
            } else if !canSpeak {
                Text("目前文件沒有可朗讀的文字。").font(.footnote).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(.thinMaterial, in: RoundedRectangle(cornerRadius: 12))
    }

    private func playbackButton(_ document: ReadingDocument, enabled: Bool) -> some View {
        Button {
            switch speech.state {
            case .speaking: speech.pause()
            case .paused, .retry: speech.resume()
            case .loading, .waiting: break
            case .idle, .failed:
                onStartSpeech()
                speech.start(client: app.client, videoID: videoID, document: document, provider: voice,
                    voiceID: cloudVoiceProvider != nil && !cloudVoiceID.isEmpty ? cloudVoiceID : nil,
                    errorMessage: app.message(for:))
            }
        } label: {
            switch speech.state {
            case .loading: Label("正在生成語音…", systemImage: "waveform")
            case .speaking: Label("暫停", systemImage: "pause.fill")
            case .paused: Label("繼續朗讀", systemImage: "play.fill")
            case .waiting: Label("等待重試", systemImage: "clock")
            case .retry: Label("重試目前段落", systemImage: "arrow.clockwise")
            case .idle, .failed: Label("開始朗讀", systemImage: "play.fill")
            }
        }
        .buttonStyle(.borderedProminent)
        .disabled(speech.isWaiting || isLoading || !enabled)
        .accessibilityIdentifier("reading-play")
    }

    private var stopButton: some View {
        Button("停止", systemImage: "stop.fill") { speech.stop() }
            .buttonStyle(.bordered)
            .disabled(!speech.isActive)
    }

    private func loadVoiceOptions(for provider: ReadingVoice?) async {
        guard !Task.isCancelled else { return }
        cloudVoiceID = ""
        cloudVoiceOptions = nil
        guard let provider else { return }
        do {
            let options = try await app.client.readingVoiceOptions(videoID: videoID, provider: provider)
            guard !Task.isCancelled, cloudVoiceProvider == provider else { return }
            cloudVoiceOptions = options
        } catch {
            guard !Task.isCancelled, cloudVoiceProvider == provider else { return }
            cloudVoiceOptions = ReadingVoiceOptions(voices: [], notice: "無法載入音色清單，可先使用預設音色。")
        }
    }

    private func load() async {
        guard !isLoading else { return }
        isLoading = true
        defer { isLoading = false }
        speech.stop()
        loadError = nil
        do {
            let result = try await app.client.reading(videoID: videoID)
            try Task.checkCancellation()
            if !result.availableDocuments.contains(where: { $0.kind == kind }) {
                kind = result.availableDocuments.first?.kind ?? ""
            }
            if !result.voices.contains(voice) { voice = .system }
            reading = result
        } catch {
            if !Task.isCancelled { loadError = app.message(for: error) }
        }
    }
}
