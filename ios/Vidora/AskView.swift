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
                                ChatBubble(message: message) { model.seek(to: $0) }
                                    .id(message.id)
                            }
                            if let pending = model.pendingQuestion {
                                ChatBubble(message: ChatMessage(id: "pending", role: "user", content: pending)) { _ in }
                                HStack(spacing: 8) {
                                    ProgressView()
                                    Text("AI 正在回答…").foregroundStyle(.secondary)
                                    Button("停止") { Task { await model.stopAsking(app: app) } }
                                        .buttonStyle(.bordered)
                                }
                                .id("thinking")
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

    private var inputBar: some View {
        HStack(alignment: .bottom, spacing: 8) {
            Menu {
                Button("清除對話", systemImage: "trash", role: .destructive) { confirmClear = true }
                    .disabled(model.chat.isEmpty)
            } label: {
                Image(systemName: "ellipsis.circle").font(.title3)
            }
            TextField("在 \(TimeFormat.clock(model.player.currentMs)) 提問…", text: $question, axis: .vertical)
                .lineLimit(1...5)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
            Button {
                let text = question
                question = ""
                focused = false
                Task { await model.ask(text, app: app) }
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
    let seek: (Int) -> Void

    var body: some View {
        if message.isUser {
            HStack {
                Spacer(minLength: 40)
                Text(message.content)
                    .padding(10)
                    .background(Color.accentColor.opacity(0.15), in: RoundedRectangle(cornerRadius: 12))
            }
        } else {
            VStack(alignment: .leading, spacing: 10) {
                MarkdownText(markdown: message.content)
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

/// Renders the block structure Ask AI answers use — headings, lists, quotes,
/// rules and code — with inline Markdown inside each block.
struct MarkdownText: View {
    let markdown: String

    var body: some View {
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
        if let attributed = try? AttributedString(markdown: text, options: options) {
            return Text(attributed)
        }
        return Text(text)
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
