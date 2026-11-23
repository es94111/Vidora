import SwiftUI

struct AskView: View {
    @Environment(AppModel.self) private var app
    let model: VideoModel
    @State private var question = ""
    @State private var confirmClear = false
    @FocusState private var focused: Bool

    private let templates = ["請簡介這部影片的核心內容與重點", "這個時間點在講什麼？", "列出影片中的關鍵名詞與解釋"]

    var body: some View {
        VStack(spacing: 0) {
            if !app.config.canUseAI {
                ContentUnavailableView("AI 尚未設定", systemImage: "sparkles",
                                       description: Text("伺服器尚未設定 AI 服務，請聯絡管理員。"))
            } else {
                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 14) {
                            if model.chat.isEmpty && model.pendingQuestion == nil {
                                VStack(alignment: .leading, spacing: 8) {
                                    Text("針對這部影片提問，回答會附上字幕時間，點一下即可跳轉。")
                                        .font(.callout)
                                        .foregroundStyle(.secondary)
                                    ForEach(templates, id: \.self) { template in
                                        Button(template) {
                                            question = template
                                            focused = true
                                        }
                                        .buttonStyle(.bordered)
                                        .font(.callout)
                                    }
                                }
                            }
                            ForEach(model.chat) { message in
                                ChatBubble(message: message, durationMs: durationMs, seek: seek)
                                    .id(message.id)
                            }
                            if let pending = model.pendingQuestion {
                                ChatBubble(message: ChatMessage(id: "pending", role: "user", content: pending,
                                                                frameImage: model.pendingFrame)) { _ in }
                                HStack(spacing: 8) {
                                    ProgressView()
                                    Text(model.capturingFrame ? "正在擷取畫面…" : "AI 正在回答…").foregroundStyle(.secondary)
                                    Button("停止") { Task { await model.stopAsking(app: app) } }
                                        .buttonStyle(.bordered)
                                }
                                .id("thinking")
                            }
                            if let notice = model.askNotice {
                                Text(notice).font(.footnote).foregroundStyle(.secondary)
                            }
                            if let error = model.askError {
                                Text(error).font(.callout).foregroundStyle(.red)
                            }
                        }
                        .padding()
                    }
                    .onChange(of: model.chat.count) { _, _ in
                        if let last = model.chat.last { withAnimation { proxy.scrollTo(last.id, anchor: .top) } }
                    }
                    .onChange(of: model.pendingQuestion) { _, pending in
                        if pending != nil { withAnimation { proxy.scrollTo("thinking", anchor: .bottom) } }
                    }
                }
                inputBar
            }
        }
        .task { await model.loadChat(app: app) }
        .confirmationDialog("清除這部影片的 AI 對話？", isPresented: $confirmClear, titleVisibility: .visible) {
            Button("清除對話", role: .destructive) { Task { await model.clearChat(app: app) } }
        }
    }

    private var durationMs: Int? {
        if model.player.state == .ready, model.player.durationMs > 0 {
            return model.player.durationMs
        }
        return model.detail?.durationMs
    }

    private func seek(_ milliseconds: Int) {
        guard model.player.state == .ready else {
            model.notice = "請先載入可播放的影片，再點擊時間跳轉。"
            return
        }
        model.seek(to: milliseconds)
    }

    /// The frame toggle works only for a model that reads pictures and a
    /// video that is ready to give one.
    private var frameAvailable: Bool {
        app.config.canAttachFrame && model.detail?.hasMedia == true && model.player.state == .ready
    }

    private var inputBar: some View {
        let attachFrame = model.includeFrame && frameAvailable
        return HStack(alignment: .bottom, spacing: 8) {
            Menu {
                Button("清除對話", systemImage: "trash", role: .destructive) { confirmClear = true }
                    .disabled(model.chat.isEmpty)
            } label: {
                Image(systemName: "ellipsis.circle").font(.title3)
            }
            Toggle(isOn: Bindable(model).includeFrame) {
                Label("附上目前畫面", systemImage: attachFrame ? "camera.fill" : "camera")
            }
            .toggleStyle(.button)
            .labelStyle(.iconOnly)
            .disabled(!frameAvailable)
            .accessibilityLabel("附上目前畫面")
            TextField("在 \(TimeFormat.clock(model.player.currentMs)) 提問…", text: $question, axis: .vertical)
                .lineLimit(1...5)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
            Button {
                let text = question
                question = ""
                focused = false
                Task {
                    let answered = await model.ask(text, includeFrame: attachFrame, app: app)
                    if !answered && question.isEmpty { question = text }
                }
            } label: {
                Image(systemName: "arrow.up.circle.fill").font(.title2)
            }
            .disabled(question.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || model.askingGenerationID != nil)
            .accessibilityLabel("送出問題")
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
        .background(.bar)
    }
}

struct ChatBubble: View {
    let message: ChatMessage
    var durationMs: Int? = nil
    let seek: (Int) -> Void

    var body: some View {
        if message.isUser {
            HStack {
                Spacer(minLength: 40)
                VStack(alignment: .leading, spacing: 8) {
                    Text(message.content)
                    if let frame = message.frameImage {
                        FrameThumbnail(data: frame)
                    }
                }
                .padding(10)
                .background(Color.accentColor.opacity(0.15), in: RoundedRectangle(cornerRadius: 12))
            }
        } else {
            VStack(alignment: .leading, spacing: 10) {
                MarkdownText(markdown: message.content, durationMs: durationMs, seek: seek)
                if !message.sources.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("字幕來源").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        ForEach(Array(message.sources.enumerated()), id: \.offset) { _, source in
                            if let start = source.startMs {
                                Button {
                                    seek(start)
                                } label: {
                                    HStack(alignment: .top, spacing: 6) {
                                        Text(TimeFormat.clock(start))
                                            .font(.caption.monospacedDigit().weight(.semibold))
                                        Text(source.translatedText.isEmpty ? source.sourceText : source.translatedText)
                                            .font(.caption)
                                            .lineLimit(2)
                                            .multilineTextAlignment(.leading)
                                    }
                                }
                                .buttonStyle(.bordered)
                            }
                        }
                    }
                }
                if !message.webSources.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("網路來源").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        ForEach(Array(message.webSources.enumerated()), id: \.offset) { _, source in
                            if let url = source.url {
                                Link(source.title, destination: url).font(.caption)
                            }
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// The video frame a question carried. Tapping it opens the full picture.
struct FrameThumbnail: View {
    let data: Data
    @State private var image: UIImage?
    @State private var showFull = false

    var body: some View {
        Group {
            if let image {
                Button {
                    showFull = true
                } label: {
                    Image(uiImage: image)
                        .resizable()
                        .scaledToFit()
                        .frame(maxWidth: 160)
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("提問當下的影片畫面")
            } else {
                RoundedRectangle(cornerRadius: 8)
                    .fill(Color.secondary.opacity(0.15))
                    .frame(width: 160, height: 90)
            }
        }
        .task {
            let decoded = UIImage(data: data)
            image = await decoded?.byPreparingForDisplay() ?? decoded
        }
        .fullScreenCover(isPresented: $showFull) {
            if let image { FrameViewer(image: image) }
        }
    }
}

struct FrameViewer: View {
    let image: UIImage
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ZStack(alignment: .topTrailing) {
            Color.black.ignoresSafeArea()
            Image(uiImage: image)
                .resizable()
                .scaledToFit()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .accessibilityLabel("提問當下的影片畫面")
            Button {
                dismiss()
            } label: {
                Image(systemName: "xmark.circle.fill")
                    .font(.title)
                    .symbolRenderingMode(.hierarchical)
                    .foregroundStyle(.white)
            }
            .padding()
            .accessibilityLabel("關閉")
        }
    }
}

/// Renders the block structure Ask AI answers use — headings, lists, quotes,
/// rules and code — with inline Markdown inside each block.
struct MarkdownText: View {
    let markdown: String
    var durationMs: Int? = nil
    var seek: ((Int) -> Void)? = nil

    var body: some View {
        if let seek {
            blocks.environment(\.openURL, OpenURLAction { url in
                guard AskTimestampLinks.isTimestampURL(url) else { return .systemAction }
                guard let milliseconds = AskTimestampLinks.milliseconds(from: url) else { return .discarded }
                seek(milliseconds)
                return .handled
            })
        } else {
            blocks
        }
    }

    private var blocks: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(MarkdownBlocks.parse(markdown).enumerated()), id: \.offset) { _, block in
                view(for: block)
            }
        }
        .textSelection(.enabled)
    }

    @ViewBuilder
    private func view(for block: MarkdownBlocks.Block) -> some View {
        switch block {
        case .heading(let level, let text):
            inline(text).font(level == 1 ? .title3.bold() : level == 2 ? .headline : .subheadline.bold())
        case .bullet(let marker, let text):
            HStack(alignment: .top, spacing: 6) {
                Text(marker).foregroundStyle(.secondary)
                inline(text)
            }
        case .quote(let text):
            inline(text)
                .padding(.leading, 10)
                .overlay(alignment: .leading) { Rectangle().fill(Color.accentColor).frame(width: 3) }
        case .rule:
            Divider()
        case .code(let text):
            Text(text)
                .font(.callout.monospaced())
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.secondary.opacity(0.1), in: RoundedRectangle(cornerRadius: 8))
        case .paragraph(let text):
            inline(text)
        }
    }

    private func inline(_ text: String) -> Text {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        guard let attributed = try? AttributedString(markdown: text, options: options) else { return Text(text) }
        guard seek != nil else { return Text(attributed) }
        return Text(AskTimestampLinks.decorate(attributed, durationMs: durationMs))
    }
}

enum AskTimestampLinks {
    private static let scheme = "vidora-ask-timestamp"
    // Match the web renderer's clock formats and number boundaries.
    private static let pattern = try! NSRegularExpression(pattern: #"(?<![0-9:.])(?:[0-9]{1,2}:)?[0-9]{1,2}:[0-9]{2}(?![0-9:])"#)

    static func decorate(_ markdown: AttributedString, durationMs: Int?) -> AttributedString {
        var rendered = markdown
        for run in markdown.runs {
            if let link = run.link, isTimestampURL(link) {
                rendered[run.range].link = nil
            }
        }

        let text = String(markdown.characters)
        for match in pattern.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
            guard let range = Range<AttributedString.Index>(match.range, in: markdown) else { continue }
            let timestamp = markdown[range]
            guard timestamp.runs.allSatisfy({ $0.link == nil && $0.inlinePresentationIntent?.contains(.code) != true })
            else { continue }
            let seconds = String(timestamp.characters).split(separator: ":").compactMap { Int($0) }
                .reduce(0) { $0 * 60 + $1 }
            let milliseconds = seconds * 1000
            if let durationMs, durationMs > 0, milliseconds > durationMs { continue }
            rendered[range].link = url(for: milliseconds)
        }
        return rendered
    }

    static func isTimestampURL(_ url: URL) -> Bool {
        url.scheme?.lowercased() == scheme
    }

    static func milliseconds(from url: URL) -> Int? {
        guard let milliseconds = Int(url.lastPathComponent), milliseconds >= 0,
              url.absoluteString == Self.url(for: milliseconds)?.absoluteString else { return nil }
        return milliseconds
    }

    private static func url(for milliseconds: Int) -> URL? {
        URL(string: "\(scheme)://seek/\(milliseconds)")
    }
}

enum MarkdownBlocks {
    enum Block: Equatable {
        case heading(Int, String)
        case bullet(String, String)
        case quote(String)
        case rule
        case code(String)
        case paragraph(String)
    }

    static func parse(_ markdown: String) -> [Block] {
        var blocks: [Block] = []
        var paragraph: [String] = []
        var code: [String]?

        func flush() {
            if !paragraph.isEmpty {
                blocks.append(.paragraph(paragraph.joined(separator: "\n")))
                paragraph = []
            }
        }

        for rawLine in markdown.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n") {
            let line = rawLine.trimmingCharacters(in: .whitespaces)
            if line.hasPrefix("```") {
                if let lines = code {
                    blocks.append(.code(lines.joined(separator: "\n")))
                    code = nil
                } else {
                    flush()
                    code = []
                }
                continue
            }
            if code != nil {
                code?.append(rawLine)
                continue
            }
            if line.isEmpty {
                flush()
            } else if line == "---" || line == "***" || line == "___" {
                flush()
                blocks.append(.rule)
            } else if let heading = headingLevel(line) {
                flush()
                blocks.append(.heading(heading.level, heading.text))
            } else if line.hasPrefix("> ") || line == ">" {
                flush()
                blocks.append(.quote(String(line.dropFirst()).trimmingCharacters(in: .whitespaces)))
            } else if line.hasPrefix("- ") || line.hasPrefix("* ") || line.hasPrefix("• ") {
                flush()
                blocks.append(.bullet("•", String(line.dropFirst(2))))
            } else if let numbered = numberedItem(line) {
                flush()
                blocks.append(.bullet(numbered.marker, numbered.text))
            } else {
                paragraph.append(line)
            }
        }
        if let lines = code { blocks.append(.code(lines.joined(separator: "\n"))) }
        flush()
        return blocks
    }

    private static func headingLevel(_ line: String) -> (level: Int, text: String)? {
        let hashes = line.prefix { $0 == "#" }.count
        guard (1...6).contains(hashes), line.dropFirst(hashes).first == " " else { return nil }
        return (min(hashes, 3), String(line.dropFirst(hashes + 1)))
    }

    private static func numberedItem(_ line: String) -> (marker: String, text: String)? {
        let digits = line.prefix { $0.isNumber }
        guard !digits.isEmpty, digits.count <= 3 else { return nil }
        let rest = line.dropFirst(digits.count)
        guard rest.hasPrefix(". ") || rest.hasPrefix(") ") else { return nil }
        return ("\(digits).", String(rest.dropFirst(2)))
    }
}
