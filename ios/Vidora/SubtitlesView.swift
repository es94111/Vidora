import SwiftUI

struct SubtitlesView: View {
    @Environment(AppModel.self) private var app
    let model: VideoModel
    @Binding var mode: CaptionMode
    let onReview: () -> Void
    let onReport: () -> Void
    @State private var follow = true
    @State private var editing: SubtitleLine?

    var body: some View {
        let lines = model.captionLines
        let active = SubtitleLines.activeIndex(in: lines, at: model.player.currentMs)
        let activeID = active.map { lines[$0].id }
        let doubtful = Set(model.proofreading?.waiting.flatMap(\.segmentIds) ?? [])
        VStack(spacing: 0) {
            HStack {
                if !model.chineseOnly {
                    Picker("字幕", selection: $mode) {
                        ForEach(CaptionMode.allCases) { Text($0.label).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    .frame(maxWidth: 220)
                }
                Spacer()
                Toggle(isOn: $follow) {
                    Label("跟隨播放", systemImage: "text.line.first.and.arrowtriangle.forward")
                }
                .toggleStyle(.button)
                .labelStyle(.iconOnly)
                .accessibilityLabel("跟隨播放")
            }
            .padding(.horizontal)
            .padding(.bottom, 6)
            if let state = model.proofreading, state.report != nil {
                ProofreadingBanner(state: state, onReview: onReview, onReport: onReport)
            }
            if lines.isEmpty {
                ContentUnavailableView {
                    Label(mode == .translation && !model.chineseOnly ? "尚無譯文" : "尚無字幕", systemImage: "captions.bubble")
                } description: {
                    Text(model.job?.isActive == true ? "背景工作完成後會自動更新。" : "可從右上角選單「重新轉錄」產生字幕。")
                }
            } else {
                ScrollViewReader { proxy in
                    List {
                        ForEach(lines) { line in
                            SubtitleRow(line: line, isActive: activeID == line.id, isDoubtful: isDoubtful(line, doubtful)) {
                                model.seek(to: line.startMs)
                            } edit: {
                                editing = line
                            }
                            .id(line.id)
                        }
                    }
                    .listStyle(.plain)
                    .onChange(of: active) { _, index in
                        guard follow, editing == nil, let index, index < lines.count else { return }
                        withAnimation { proxy.scrollTo(lines[index].id, anchor: .center) }
                    }
                }
            }
        }
        .sheet(item: $editing) { line in
            editor(for: line)
        }
    }

    private func isDoubtful(_ line: SubtitleLine, _ doubtful: Set<String>) -> Bool {
        switch line.target {
        case .segment(let id): doubtful.contains(id)
        case .cue(let id):
            model.detail?.translationCues.first { $0.id == id }?.sourceSegmentIds.contains(where: doubtful.contains) ?? false
        }
    }

    @ViewBuilder
    private func editor(for line: SubtitleLine) -> some View {
        switch line.target {
        case .segment(let id):
            if let segment = model.detail?.segments.first(where: { $0.id == id }) {
                SegmentEditor(segment: segment, hasCues: model.hasCues, chineseOnly: model.chineseOnly, player: model.player) { source, translation, start, end in
                    try await model.saveSegment(segment, sourceText: source, translatedText: translation, startMs: start, endMs: end, app: app)
                }
            }
        case .cue(let id):
            if let cue = model.detail?.translationCues.first(where: { $0.id == id }) {
                CueEditor(cue: cue, chineseOnly: model.chineseOnly, player: model.player) { text, start, end in
                    try await model.saveCue(cue, text: text, startMs: start, endMs: end, app: app)
                }
            }
        }
    }
}

struct SubtitleRow: View {
    let line: SubtitleLine
    let isActive: Bool
    var isDoubtful = false
    let seek: () -> Void
    let edit: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Button(action: seek) {
                HStack(alignment: .top, spacing: 10) {
                    Text(TimeFormat.clock(line.startMs))
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(isActive ? Color.accentColor : .secondary)
                        .frame(width: 52, alignment: .leading)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(line.primary)
                            .foregroundStyle(.primary)
                        if isDoubtful {
                            Text("\(Image(systemName: "questionmark.circle")) 等你確認")
                                .font(.caption)
                                .foregroundStyle(.attention)
                        }
                        if let secondary = line.secondary {
                            Text(secondary)
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .buttonStyle(.plain)
            Button(action: edit) {
                Image(systemName: "pencil")
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("編輯這段字幕")
        }
        .padding(.vertical, 4)
        .listRowBackground(isActive ? Color.accentColor.opacity(0.12) : Color.clear)
        .contextMenu {
            Button("跳到這裡", systemImage: "play", action: seek)
            Button("編輯", systemImage: "pencil", action: edit)
        }
    }
}

/// Start/end times edited in 0.1-second steps, or set from the player.
struct TimeRangeEditor: View {
    @Binding var startMs: Int
    @Binding var endMs: Int
    let player: PlayerController

    var body: some View {
        timeRow("開始", value: $startMs)
        timeRow("結束", value: $endMs)
        Button {
            player.seek(to: startMs)
        } label: {
            Label("從開始時間播放", systemImage: "play.circle")
        }
    }

    private func timeRow(_ label: String, value: Binding<Int>) -> some View {
        HStack {
            Text(label)
            Spacer()
            Button { value.wrappedValue = max(0, value.wrappedValue - 100) } label: { Image(systemName: "minus.circle") }
                .buttonStyle(.borderless)
                .accessibilityLabel("\(label)提前 0.1 秒")
            Text(TimeFormat.precise(value.wrappedValue))
                .font(.body.monospacedDigit())
                .frame(minWidth: 72)
            Button { value.wrappedValue += 100 } label: { Image(systemName: "plus.circle") }
                .buttonStyle(.borderless)
                .accessibilityLabel("\(label)延後 0.1 秒")
            Button("目前") { value.wrappedValue = player.currentMs }
                .buttonStyle(.bordered)
                .font(.caption)
                .accessibilityLabel("把\(label)設為目前播放位置")
        }
    }
}

struct SegmentEditor: View {
    let segment: Segment
    let hasCues: Bool
    let chineseOnly: Bool
    let player: PlayerController
    let save: (String, String?, Int, Int) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var source = ""
    @State private var translation = ""
    @State private var startMs = 0
    @State private var endMs = 0
    @State private var saving = false
    @State private var error: String?

    private var sourceChanged: Bool { source != segment.sourceText }
    private var timeChanged: Bool { startMs != segment.startMs || endMs != segment.endMs }
    private var hasOwnTranslation: Bool { !hasCues && !chineseOnly }
    private var valid: Bool { endMs > startMs && !source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    var body: some View {
        NavigationStack {
            Form {
                Section(chineseOnly ? "字幕" : "原文") {
                    TextField(chineseOnly ? "字幕" : "原文", text: $source, axis: .vertical)
                        .lineLimit(2...8)
                }
                if hasOwnTranslation {
                    Section("譯文") {
                        TextField("譯文", text: $translation, axis: .vertical)
                            .lineLimit(1...8)
                    }
                }
                if !chineseOnly && sourceChanged && (hasCues || translation == segment.translatedText) && !segment.translatedText.isEmpty {
                    Section {
                        Label("修改原文會清除這段的舊譯文。", systemImage: "exclamationmark.triangle")
                            .foregroundStyle(.attention)
                    }
                }
                Section {
                    TimeRangeEditor(startMs: $startMs, endMs: $endMs, player: player)
                } header: {
                    Text("時間")
                } footer: {
                    if !(endMs > startMs) {
                        Text("結束時間必須晚於開始時間。").foregroundStyle(.red)
                    } else if hasCues && timeChanged {
                        Text("調整時間後，這段的譯文會依原文重新對應。")
                    }
                }
                if let error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("編輯字幕")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(saving ? "儲存中…" : "儲存") {
                        Task {
                            saving = true
                            defer { saving = false }
                            do {
                                try await save(source, hasOwnTranslation ? translation : nil, startMs, endMs)
                                dismiss()
                            } catch {
                                self.error = (error as? APIError)?.message ?? error.localizedDescription
                            }
                        }
                    }
                    .disabled(saving || !valid)
                }
            }
            .onAppear {
                source = segment.sourceText
                translation = segment.translatedText
                startMs = segment.startMs
                endMs = segment.endMs
            }
        }
    }
}

struct CueEditor: View {
    let cue: TranslationCue
    let chineseOnly: Bool
    let player: PlayerController
    let save: (String, Int, Int) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var startMs = 0
    @State private var endMs = 0
    @State private var saving = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section(chineseOnly ? "字幕" : "譯文") {
                    TextField(chineseOnly ? "字幕" : "譯文", text: $text, axis: .vertical)
                        .lineLimit(2...8)
                }
                Section {
                    TimeRangeEditor(startMs: $startMs, endMs: $endMs, player: player)
                } header: {
                    Text("時間")
                } footer: {
                    if !(endMs > startMs) {
                        Text("結束時間必須晚於開始時間。").foregroundStyle(.red)
                    }
                }
                if let error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle(chineseOnly ? "編輯字幕" : "編輯譯文")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(saving ? "儲存中…" : "儲存") {
                        Task {
                            saving = true
                            defer { saving = false }
                            do {
                                try await save(text, startMs, endMs)
                                dismiss()
                            } catch {
                                self.error = (error as? APIError)?.message ?? error.localizedDescription
                            }
                        }
                    }
                    .disabled(saving || !(endMs > startMs) || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                text = cue.text
                startMs = cue.startMs
                endMs = cue.endMs
            }
        }
    }
}
