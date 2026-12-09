import SwiftUI

struct ChaptersView: View {
    @Environment(AppModel.self) private var app
    let model: VideoModel
    @State private var confirmRegenerate = false

    var body: some View {
        let chapters = model.chapters?.chapters ?? []
        Group {
            if chapters.isEmpty {
                ContentUnavailableView {
                    Label("尚無小節", systemImage: "list.bullet.indent")
                } description: {
                    Text("AI 會依字幕主題轉折整理小節名稱、重點與時間。")
                } actions: {
                    Button("產生小節") { Task { await model.generateChapters(app: app) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(!canGenerate || model.jobActionMessage != nil)
                }
            } else {
                List {
                    ForEach(chapters) { chapter in
                        Button {
                            model.seek(to: chapter.startMs)
                        } label: {
                            VStack(alignment: .leading, spacing: 4) {
                                HStack {
                                    Text(chapter.title.isEmpty ? "未命名小節" : chapter.title)
                                        .font(.body.weight(.semibold))
                                        .foregroundStyle(.primary)
                                    Spacer()
                                    Text("\(TimeFormat.clock(chapter.startMs))–\(TimeFormat.clock(chapter.endMs))")
                                        .font(.caption.monospacedDigit())
                                        .foregroundStyle(.secondary)
                                }
                                ForEach(chapter.points, id: \.self) { point in
                                    Text("• \(point)")
                                        .font(.callout)
                                        .foregroundStyle(.secondary)
                                        .multilineTextAlignment(.leading)
                                }
                            }
                            .padding(.vertical, 2)
                        }
                        .buttonStyle(.plain)
                        .listRowBackground(isCurrent(chapter) ? Color.accentColor.opacity(0.12) : Color.clear)
                    }
                    Section {
                        Button("重新產生小節") { confirmRegenerate = true }
                            .disabled(!canGenerate || model.jobActionMessage != nil)
                    }
                }
                .listStyle(.plain)
            }
        }
        .confirmationDialog("重新產生小節？", isPresented: $confirmRegenerate, titleVisibility: .visible) {
            Button("重新產生", role: .destructive) { Task { await model.generateChapters(app: app) } }
        } message: {
            Text("AI 會依目前字幕重新整理小節，取代現有小節。")
        }
    }

    private var canGenerate: Bool {
        app.config.canUseAI && !(model.detail?.segments.isEmpty ?? true) && !(model.job?.isActive ?? false)
    }

    private func isCurrent(_ chapter: Chapter) -> Bool {
        let now = model.player.currentMs
        return chapter.startMs <= now && now < chapter.endMs
    }
}

struct TranslationPreviewView: View {
    let preview: TranslationPreview
    let apply: () async -> Bool
    @Environment(\.dismiss) private var dismiss
    @State private var applying = false

    var body: some View {
        NavigationStack {
            List {
                if preview.stale {
                    Label("字幕在產生候選翻譯後已變更，套用前請重新產生。", systemImage: "exclamationmark.triangle")
                        .foregroundStyle(.orange)
                }
                ForEach(preview.items) { item in
                    VStack(alignment: .leading, spacing: 6) {
                        Text(TimeFormat.clock(item.startMs)).font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                        Text(item.sourceText).font(.callout)
                        if let current = item.currentText, !current.isEmpty {
                            Label(current, systemImage: "minus.circle")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        }
                        Label(item.candidateText, systemImage: "plus.circle.fill")
                            .font(.callout)
                            .foregroundStyle(.tint)
                    }
                    .padding(.vertical, 2)
                }
            }
            .navigationTitle("候選翻譯")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("捨棄") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(applying ? "套用中…" : "套用") {
                        Task {
                            applying = true
                            defer { applying = false }
                            if await apply() { dismiss() }
                        }
                    }
                    .disabled(applying || preview.stale || preview.items.isEmpty)
                }
            }
        }
    }
}
