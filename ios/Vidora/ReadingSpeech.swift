import AVFoundation
import NaturalLanguage
import Observation

@MainActor
@Observable
final class ReadingSpeech: NSObject, AVAudioPlayerDelegate, AVSpeechSynthesizerDelegate {
    enum State: Equatable {
        case idle, loading, speaking, paused, waiting(String), retry(String), failed(String)

        var message: String? {
            switch self {
            case .waiting(let message), .retry(let message), .failed(let message): message
            default: nil
            }
        }
    }

    private(set) var state: State = .idle
    @ObservationIgnored private var pending: Task<Void, Never>?
    @ObservationIgnored private var cloud: CloudPlayback?
    @ObservationIgnored private var audio: AVAudioPlayer?
    @ObservationIgnored private let synthesizer = AVSpeechSynthesizer()
    @ObservationIgnored private var lastUtterance: ObjectIdentifier?
    @ObservationIgnored private var previousSession: AudioSessionSettings?

    private struct CloudPlayback {
        let id = UUID()
        let client: APIClient
        let videoID: String
        let document: ReadingDocument
        let revision: String
        let provider: ReadingVoice
        var voiceID: String?
        let errorMessage: (Error) -> String?
        var part = 0
        var total = 0
    }

    private struct AudioSessionSettings {
        let category: AVAudioSession.Category
        let mode: AVAudioSession.Mode
        let options: AVAudioSession.CategoryOptions
    }

    override init() {
        super.init()
        synthesizer.delegate = self
    }

    var isActive: Bool {
        switch state {
        case .idle, .failed: false
        default: true
        }
    }

    var isWaiting: Bool {
        switch state {
        case .loading, .waiting: true
        default: false
        }
    }

    func start(client: APIClient, videoID: String, document: ReadingDocument, provider: ReadingVoice,
               voiceID: String?, errorMessage: @escaping (Error) -> String?) {
        stop()
        if provider == .system {
            startSystemVoice(document)
        } else if let revision = document.speechRevision {
            cloud = CloudPlayback(client: client, videoID: videoID, document: document, revision: revision,
                provider: provider, voiceID: voiceID, errorMessage: errorMessage)
            loadPart()
        }
    }

    func pause() {
        guard state == .speaking else { return }
        if let audio {
            audio.pause()
        } else if !synthesizer.pauseSpeaking(at: .immediate) {
            return
        }
        state = .paused
    }

    func resume() {
        if case .retry = state {
            loadPart()
            return
        }
        guard state == .paused else { return }
        if let audio {
            guard audio.play() else { offerRetry("音訊無法播放，請重試。"); return }
        } else if !synthesizer.continueSpeaking() {
            return
        }
        state = .speaking
    }

    func stop() {
        pending?.cancel()
        pending = nil
        cloud = nil
        audio?.stop()
        audio = nil
        lastUtterance = nil
        if synthesizer.isSpeaking || synthesizer.isPaused { synthesizer.stopSpeaking(at: .immediate) }
        restoreAudioSession()
        state = .idle
    }

    private func fail(_ message: String) {
        stop()
        state = .failed(message)
    }

    private func offerRetry(_ message: String, after seconds: Int? = nil) {
        guard let id = cloud?.id else { return }
        audio?.stop()
        audio = nil
        restoreAudioSession()
        if let seconds, seconds > 0 {
            let delay = min(seconds, 86_400)
            state = .waiting("\(message) \(delay) 秒後可接續朗讀。")
            pending = Task { [weak self] in
                do { try await Task.sleep(for: .seconds(delay)) } catch { return }
                guard let self, self.cloud?.id == id else { return }
                self.pending = nil
                self.state = .retry(message)
            }
        } else {
            state = .retry(message)
        }
    }

    private func loadPart() {
        guard let active = cloud else { return }
        state = .loading
        let request = ReadingSpeechRequest(kind: active.document.kind, provider: active.provider.rawValue,
            voice: active.voiceID, revision: active.revision, part: active.part, requestId: active.id.uuidString)
        pending = Task { [weak self] in
            do {
                let part = try await active.client.readingSpeech(videoID: active.videoID, request: request)
                try Task.checkCancellation()
                guard let self, self.cloud?.id == active.id else { return }
                self.pending = nil
                self.cloud?.total = part.total
                if active.provider == .elevenlabs, active.voiceID == nil {
                    self.cloud?.voiceID = part.resolvedVoiceID
                }
                try self.activateAudioSession()
                let audio = try AVAudioPlayer(data: part.data, fileTypeHint: AVFileType.mp3.rawValue)
                self.audio = audio
                audio.delegate = self
                guard audio.play() else { self.offerRetry("音訊無法播放，請重試。"); return }
                self.state = .speaking
            } catch {
                guard let self, !Task.isCancelled, self.cloud?.id == active.id else { return }
                self.pending = nil
                let message = active.errorMessage(error) ?? "音訊無法播放，請重試。"
                if let apiError = error as? APIError {
                    if apiError.kind == .network || apiError.kind == .decoding || apiError.kind == .rateLimited ||
                        apiError.status >= 500 {
                        self.offerRetry(message, after: apiError.retryAfter)
                    } else {
                        self.fail(message)
                    }
                } else {
                    self.offerRetry(message)
                }
            }
        }
    }

    nonisolated func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        let id = ObjectIdentifier(player)
        Task { @MainActor [weak self] in
            guard let self, let audio = self.audio, ObjectIdentifier(audio) == id, let active = self.cloud else { return }
            self.audio = nil
            if !flag {
                self.offerRetry("音訊無法播放，請重試。")
            } else if active.part + 1 < active.total {
                self.cloud?.part += 1
                self.loadPart()
            } else {
                self.stop()
            }
        }
    }

    nonisolated func audioPlayerDecodeErrorDidOccur(_ player: AVAudioPlayer, error: (any Error)?) {
        audioPlayerDidFinishPlaying(player, successfully: false)
    }

    private func startSystemVoice(_ document: ReadingDocument) {
        let text = Self.systemVoiceText(document)
        guard !text.isEmpty else { fail("目前文件沒有可朗讀的文字。"); return }
        do {
            try activateAudioSession()
        } catch {
            fail("無法啟動 iPhone 語音。")
            return
        }
        let language = document.kind.hasSuffix("_zh") ? "zh-TW"
            : NLLanguageRecognizer.dominantLanguage(for: String(text.prefix(1_500)))?.rawValue
        let voice = language.flatMap(AVSpeechSynthesisVoice.init(language:))
        let utterances = Self.chunks(text).map { part in
            let utterance = AVSpeechUtterance(string: part)
            utterance.voice = voice
            return utterance
        }
        lastUtterance = utterances.last.map(ObjectIdentifier.init)
        state = .speaking
        utterances.forEach(synthesizer.speak)
    }

    nonisolated func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        let id = ObjectIdentifier(utterance)
        Task { @MainActor [weak self] in
            if self?.lastUtterance == id { self?.stop() }
        }
    }

    static func systemVoiceText(_ document: ReadingDocument) -> String {
        if document.isTranscript {
            return document.body.replacingOccurrences(of: #"(?m)^\[\d{2,}:\d{2}:\d{2}\.\d{3}\][ \t]+"#,
                with: "", options: .regularExpression)
                .components(separatedBy: .newlines)
                .filter { $0.trimmingCharacters(in: .whitespaces) != "（尚未翻譯）" }
                .joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let text = MarkdownBlocks.parse(document.body).compactMap { block -> String? in
            switch block {
            case let .heading(_, text), let .bullet(_, text), let .quote(text), let .paragraph(text):
                let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
                return (try? AttributedString(markdown: text, options: options)).map { String($0.characters) } ?? text
            case let .code(text): return text
            case .rule: return nil
            }
        }
        return text.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func chunks(_ text: String) -> [String] {
        var parts: [String] = []
        var rest = text[...]
        while let limit = rest.index(rest.startIndex, offsetBy: 460, limitedBy: rest.endIndex), limit < rest.endIndex {
            let range = rest[..<limit]
            let cut = range.dropFirst(230).lastIndex { $0.isWhitespace || "。！？.!?".contains($0) }
                .map { rest.index(after: $0) } ?? limit
            let part = rest[..<cut].trimmingCharacters(in: .whitespacesAndNewlines)
            if !part.isEmpty { parts.append(part) }
            rest = rest[cut...]
        }
        let last = rest.trimmingCharacters(in: .whitespacesAndNewlines)
        if !last.isEmpty { parts.append(last) }
        return parts
    }

    private func activateAudioSession() throws {
        guard previousSession == nil else { return }
        let session = AVAudioSession.sharedInstance()
        let original = AudioSessionSettings(category: session.category, mode: session.mode, options: session.categoryOptions)
        try session.setCategory(.playback, mode: .spokenAudio)
        previousSession = original
        try session.setActive(true)
    }

    private func restoreAudioSession() {
        guard let previousSession else { return }
        self.previousSession = nil
        let session = AVAudioSession.sharedInstance()
        try? session.setActive(false, options: .notifyOthersOnDeactivation)
        try? session.setCategory(previousSession.category, mode: previousSession.mode, options: previousSession.options)
    }
}
