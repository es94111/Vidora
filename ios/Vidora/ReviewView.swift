import SwiftUI

/// The state of the transcript above the list: answer what is open, or see
/// what the AI changed.
struct ProofreadingBanner: View {
    let state: ProofreadingState
    let onReview: () -> Void
    let onReport: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            Label(state.open > 0 ? "還有 \(state.open) 處等你確認" : "AI 校正完成",
                  systemImage: state.open > 0 ? "questionmark.circle" : "checkmark.circle")
                .foregroundStyle(state.open > 0 ? Color.attention : .secondary)
            Spacer(minLength: 0)
            Button("報告", action: onReport)
                .buttonStyle(.borderless)
            if state.open > 0 {
                Button("開始確認", action: onReview)
                    .prominentButton()
                    .controlSize(.small)
            }
        }
        .font(.callout)
        .padding(.horizontal)
        .padding(.vertical, 6)
    }
}

/// Asks about the places the AI could not settle, one at a time.
struct ReviewView: View {
    let model: VideoModel
    /// Go through the minor doubts instead of the open questions.
    var minor = false

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var index = 0
    @State private var answered = 0
    @State private var editing = false
    @State private var draft = ""
    @State private var everywhere = true
    @State private var remember = false
    @State private var notice: String?
    @State private var error: String?
    /// The last "維持原文", which can be taken back.
    @State private var undoable: ProofreadingItem?
    @FocusState private var typing: Bool

    private var waiting: [ProofreadingItem] { (minor ? model.proofreading?.minor : model.proofreading?.waiting) ?? [] }
    private var item: ProofreadingItem? { index < waiting.count ? waiting[index] : nil }
    private var saving: Bool { model.decidingItemID != nil }

    var body: some View {
        NavigationStack {
            Group {
                if let item { card(item) } else { finished }
            }
            .safeAreaInset(edge: .bottom) { footer }
            .navigationTitle(item == nil ? "確認校正" : "第 \(answered + index + 1) 處，共 \(answered + waiting.count) 處")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("關閉") { dismiss() } }
                if item != nil && !editing {
                    ToolbarItem(placement: .primaryAction) {
                        Button("略過") { move(1) }.disabled(saving)
                    }
                }
            }
        }
        .interactiveDismissDisabled(saving || (editing && draft != base(item)))
        .onChange(of: item?.id, initial: true) { _, _ in reset() }
        .sensoryFeedback(.success, trigger: answered) { old, new in new > old }
    }

    private func card(_ item: ProofreadingItem) -> some View {
        Form {
            Section {
                Text(item.question).font(.headline)
                ForEach(places(item)) { segment in
                    Button {
                        model.player.playClip(startMs: segment.startMs, endMs: segment.endMs)
                    } label: {
                        HStack(alignment: .firstTextBaseline, spacing: 10) {
                            Image(systemName: "speaker.wave.2").foregroundStyle(.tint)
                            Text(ReviewText.marked(segment.sourceText, words: item.marked))
                                .foregroundStyle(.primary)
                        }
                    }
                    .accessibilityLabel("聽這句：\(segment.sourceText)")
                }
                if item.segmentIds.count > 3 && item.isName {
                    Text(item.guess ? "這一題包含 \(item.segmentIds.count) 處" : "這個名字共出現 \(item.segmentIds.count) 處").font(.footnote).foregroundStyle(.secondary)
                }
            } footer: {
                if !item.choices.isEmpty {
                    Text(item.guess ? item.reason : "讀音分不出哪個才對。選一個，全片會一起改。")
                } else if !item.reason.isEmpty {
                    Text(item.reason)
                }
            }
            if !item.suggestion.isEmpty && !editing {
                Section("建議") { Text(ReviewText.difference(item.parts)) }
            }
            if !item.heard.isEmpty { Section("重聽結果") { Text(item.heard) } }
            if editing {
                Section(item.isName ? "正確的寫法" : "正確的句子") {
                    TextField(item.isName ? "正確的寫法" : "正確的句子", text: $draft, axis: item.isName ? .horizontal : .vertical)
                        .focused($typing)
                }
            }
            // The next speaker may well say the other word.
            if !item.guess && (editing || !item.suggestion.isEmpty || !item.choices.isEmpty) {
                Section {
                    if !item.isName && (editing || item.elsewhere > 0) {
                        Toggle("這支影片同樣的寫法一起改", isOn: $everywhere)
                    }
                    Toggle("加入 AI 校正辭典，供日後校正參考", isOn: $remember)
                }
            }
            Section { actions(item) }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            if let error {
                Section { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            }
        }
        .disabled(saving)
    }

    @ViewBuilder
    private func actions(_ item: ProofreadingItem) -> some View {
        VStack(spacing: 10) {
            if editing {
                wide(item.guess ? "改成這個詞" : item.isName ? "全片改成這個寫法" : "儲存", prominent: true) { submit(item) }
                    .disabled(draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                wide("取消") { reset() }
            } else if !item.choices.isEmpty {
                ForEach(item.choices, id: \.self) { name in
                    wide(name) { choose(name, for: item) }
                }
                Button("都不對，自己改") { edit(item) }
                    .buttonStyle(.borderless)
                    .frame(minHeight: 44)
            } else {
                wide(item.suggestion.isEmpty ? (item.isName ? "寫對了" : "這樣沒錯") : "採用建議", prominent: true) {
                    if item.suggestion.isEmpty {
                        decide(item, ProofreadingDecision(action: .keep))
                    } else {
                        decide(item, ProofreadingDecision(
                            action: .accept, everywhere: item.elsewhere > 0 && everywhere, remember: remember))
                    }
                }
                if !item.suggestion.isEmpty {
                    wide("維持原文") { decide(item, ProofreadingDecision(action: .keep)) }
                }
                wide(item.isName ? "改寫法" : "自己改") { edit(item) }
            }
        }
    }

    @ViewBuilder
    private func wide(_ title: String, prominent: Bool = false, action: @escaping () -> Void) -> some View {
        let label = Text(title).frame(maxWidth: .infinity, minHeight: 32)
        if prominent {
            Button(action: action) { label }.prominentButton()
        } else {
            Button(action: action) { label }.buttonStyle(.bordered)
        }
    }

    private var finished: some View {
        ContentUnavailableView {
            Label(waiting.isEmpty ? (minor ? "小疑問都看完了" : "都確認完了") : "還有 \(waiting.count) 處沒有\(minor ? "看" : "確認")",
                  systemImage: waiting.isEmpty ? "checkmark.circle" : "questionmark.circle")
        } description: {
            Text(waiting.isEmpty ? "逐字稿已經是你確認過的版本。" : "略過的地方會留著，之後再回來看也可以。")
        } actions: {
            if !waiting.isEmpty { Button("從頭再看一次") { index = 0 } }
            Button("回到逐字稿") { dismiss() }.prominentButton()
        }
    }

    @ViewBuilder
    private var footer: some View {
        if notice != nil || undoable != nil {
            HStack {
                Text(notice ?? "").foregroundStyle(.secondary)
                Spacer()
                if let undoable {
                    Button("復原", systemImage: "arrow.uturn.backward") { undo(undoable) }.disabled(saving)
                }
            }
            .font(.callout)
            .padding(.horizontal)
            .padding(.vertical, 10)
            .background(.bar)
        }
    }

    /// The first places to listen to. With several spellings, one of each.
    private func places(_ item: ProofreadingItem) -> [Segment] {
        let ids = Set(item.segmentIds)
        let all = model.detail?.segments.filter { ids.contains($0.id) } ?? []
        var chosen = item.choices.compactMap { name in
            all.first { !ReviewText.places(of: [name], in: $0.sourceText).isEmpty }?.id
        }
        chosen += all.map(\.id)
        var shown = Set<String>()
        for id in chosen where shown.count < 3 { shown.insert(id) }
        return all.filter { shown.contains($0.id) }
    }

    private func base(_ item: ProofreadingItem?) -> String {
        guard let item else { return "" }
        return item.isName ? item.quote : item.text
    }

    private func reset() {
        editing = false
        typing = false
        error = nil
        everywhere = true
        // Another spelling of a name can be an ordinary word in the next video.
        remember = item.map { $0.isName && $0.choices.isEmpty } ?? false
        draft = base(item)
    }

    private func edit(_ item: ProofreadingItem) {
        editing = true
        everywhere = false
        draft = item.suggestion.isEmpty ? base(item) : item.suggestion
        typing = true
    }

    /// Settles a name that was written in several ways.
    private func choose(_ name: String, for item: ProofreadingItem) {
        decide(item, name == item.quote
            ? ProofreadingDecision(action: .keep, remember: remember)
            : ProofreadingDecision(action: .edit, text: name, remember: remember))
    }

    private func move(_ offset: Int) {
        notice = nil
        index = min(waiting.count, max(0, index + offset))
    }

    private func submit(_ item: ProofreadingItem) {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        if !item.choices.isEmpty && text == item.quote {
            choose(text, for: item)
        } else if text == base(item) {
            decide(item, ProofreadingDecision(action: .keep))
        } else {
            decide(item, ProofreadingDecision(
                action: .edit, text: text, everywhere: item.isName ? nil : everywhere, remember: remember))
        }
    }

    private func decide(_ item: ProofreadingItem, _ decision: ProofreadingDecision) {
        error = nil
        Task {
            do {
                guard let done = try await model.decide(item, decision, app: app) else { return }
                notice = done
                answered += 1
                // Choosing a spelling rewrote other lines; reopening would not bring them back.
                undoable = decision.action == .keep && item.choices.isEmpty ? item : nil
            } catch {
                self.error = app.message(for: error)
            }
        }
    }

    private func undo(_ item: ProofreadingItem) {
        error = nil
        Task {
            do {
                guard let done = try await model.decide(item, ProofreadingDecision(action: .reopen), app: app) else { return }
                notice = done
                undoable = nil
                answered = max(0, answered - 1)
                if let back = waiting.firstIndex(where: { $0.id == item.id }) { index = back }
            } catch {
                self.error = app.message(for: error)
            }
        }
    }
}

enum ReviewText {
    /// The sentence with the words in question underlined wherever they occur.
    static func marked(_ text: String, words: [String]) -> AttributedString {
        var result = AttributedString(text)
        let standing = places(of: words, in: text)
        // A doubt quoted by a model may be half a word.
        for place in standing.isEmpty ? places(of: words, in: text, whole: false) : standing {
            guard let range = Range(place, in: result) else { continue }
            result[range].underlineStyle = Text.LineStyle(pattern: .solid, color: .attention)
            result[range].foregroundColor = .primary
            result[range].inlinePresentationIntent = .stronglyEmphasized
        }
        return result
    }

    /// Where the words stand, the longest first. In Latin letters each has to be a
    /// word of its own: REM is no part of remove.
    static func places(of words: [String], in text: String, whole: Bool = true) -> [Range<String.Index>] {
        // Chinese has no spaces, so there any place will do.
        func spelledOut(_ character: Character?) -> Bool {
            character.map { String($0).range(of: "[\\p{Latin}\\p{Greek}\\p{Cyrillic}\\p{Nd}]", options: .regularExpression) != nil } ?? false
        }
        var found: [Range<String.Index>] = []
        for word in words.filter({ !$0.isEmpty }).sorted(by: { $0.count > $1.count }) {
            var from = text.startIndex
            while from < text.endIndex, let range = text.range(of: word, range: from..<text.endIndex) {
                from = range.upperBound
                let before = range.lowerBound > text.startIndex ? text[text.index(before: range.lowerBound)] : nil
                let after = range.upperBound < text.endIndex ? text[range.upperBound] : nil
                let part = spelledOut(before) && spelledOut(word.first) || spelledOut(after) && spelledOut(word.last)
                if !(whole && part) && !found.contains(where: { $0.overlaps(range) }) { found.append(range) }
            }
        }
        return found
    }

    /// Old wording struck through, new wording emphasised.
    static func difference(_ parts: [ProofreadingItem.Part]) -> AttributedString {
        parts.reduce(into: AttributedString()) { line, part in
            guard part.changed else {
                line += AttributedString(part.text)
                return
            }
            var was = AttributedString(part.was)
            was.strikethroughStyle = .single
            was.foregroundColor = .secondary
            var now = AttributedString(part.text)
            now.foregroundColor = .accentColor
            now.inlinePresentationIntent = .stronglyEmphasized
            line += was + now
        }
    }
}

/// What every round improved and each sentence that was changed.
struct ProofreadingReportView: View {
    let model: VideoModel
    /// Starts the questions, or with true the minor doubts.
    let onReview: (Bool) -> Void

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var error: String?

    var body: some View {
        NavigationStack {
            List {
                if let state = model.proofreading, let report = state.report {
                    Section {
                        Text(state.headline).font(.headline)
                        if !report.ending.isEmpty { Text(report.ending).foregroundStyle(.secondary) }
                        if let names = state.namesNote { Text(names).foregroundStyle(.secondary) }
                        if state.open > 0 { Button("開始確認") { onReview(false) } }
                        if let error {
                            Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                        }
                    }
                    if !report.rounds.isEmpty {
                        Section {
                            round("校正前", sound: report.startSound, detail: nil)
                            ForEach(report.rounds) { entry in
                                round("第 \(entry.round) 輪", sound: entry.sound,
                                      detail: "修正 \(entry.fixed)・存疑 \(entry.doubts)")
                            }
                        } header: {
                            Text("沒有問題的句子")
                        } footer: {
                            Text("用校正結束時的結果回頭計算：到最後都不必再改、也沒有存疑的句子佔全片多少。")
                        }
                    }
                    if let minor = state.minorNote {
                        Section {
                            Text(minor).foregroundStyle(.secondary)
                            Button("看小疑問") { onReview(true) }
                        }
                    }
                    Section("改過的句子（\(state.changes.count)）") {
                        ForEach(state.changes) { change($0) }
                        if state.changes.isEmpty { Text("這次校正沒有改動任何字。").foregroundStyle(.secondary) }
                    }
                } else {
                    ContentUnavailableView("還沒有校正報告", systemImage: "text.badge.checkmark")
                }
            }
            .navigationTitle("校正報告")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } } }
        }
    }

    private func round(_ label: String, sound: Double, detail: String?) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(label)
                Spacer()
                if let detail { Text(detail).font(.caption).foregroundStyle(.secondary) }
                Text(ProofreadingReport.percent(sound)).monospacedDigit()
            }
            ProgressView(value: min(100, max(0, sound)), total: 100).accessibilityHidden(true)
        }
        .accessibilityElement(children: .combine)
    }

    private func change(_ item: ProofreadingItem) -> some View {
        let reverted = item.status == "reverted"
        return VStack(alignment: .leading, spacing: 6) {
            Text(item.status == "edited" ? AttributedString(item.text) : ReviewText.difference(item.parts))
            HStack {
                Button {
                    model.player.playClip(startMs: item.startMs, endMs: item.endMs)
                } label: {
                    Label(TimeFormat.clock(item.startMs), systemImage: "speaker.wave.2")
                }
                .accessibilityLabel("聽 \(TimeFormat.clock(item.startMs)) 這句")
                Spacer()
                if item.status == "edited" {
                    Text("你後來又改過這一句").foregroundStyle(.secondary)
                } else {
                    Button(reverted ? "重新採用" : "改回原文") { toggle(item, to: reverted ? .accept : .revert) }
                        .disabled(model.decidingItemID != nil)
                }
            }
            .font(.footnote)
            .buttonStyle(.borderless)
        }
        .opacity(reverted ? 0.6 : 1)
    }

    private func toggle(_ item: ProofreadingItem, to action: ProofreadingDecision.Action) {
        error = nil
        Task {
            do {
                _ = try await model.decide(item, ProofreadingDecision(action: action), app: app)
            } catch {
                self.error = app.message(for: error)
            }
        }
    }
}

struct CorrectionQualitySection: View {
    @Binding var quality: CorrectionQuality
    var allowsOff = true

    var body: some View {
        Section {
            Picker("AI 校正", selection: $quality) {
                ForEach(CorrectionQuality.allCases.filter { allowsOff || $0 != .off }) { Text($0.label).tag($0) }
            }
        } footer: {
            Text(quality.hint)
        }
    }
}

struct CorrectionSheet: View {
    let start: (Int) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var quality = CorrectionQuality.best

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text("AI 會逐輪找出可能聽錯的字，重聽存疑的片段後再修改。改過的地方都看得到原文，也能逐一改回。")
                }
                CorrectionQualitySection(quality: $quality, allowsOff: false)
            }
            .navigationTitle("AI 校正逐字稿")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("開始") {
                        start(quality.rawValue)
                        dismiss()
                    }
                }
            }
        }
    }
}
