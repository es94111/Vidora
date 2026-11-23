import SwiftUI

private struct AskPromptReviewIdentity: Equatable {
    let server: URL
    let token: String?
    let active: Bool

    @MainActor
    init(_ app: AppModel, phase: ScenePhase) {
        server = app.serverURL
        token = app.session?.token
        active = phase == .active
    }

    @MainActor
    func matches(_ app: AppModel) -> Bool {
        !Task.isCancelled && server == app.serverURL && token == app.session?.token
    }
}

struct AskPromptReviewEntry: View {
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @State private var presented = false
    @State private var invitations: [AskPromptInvitation] = []

    var body: some View {
        let identity = AskPromptReviewIdentity(app, phase: scenePhase)
        Group {
            if identity.token != nil && !invitations.isEmpty {
                Button {
                    presented = true
                } label: {
                    Label("Ask AI 回答評選", systemImage: "checklist")
                }
            }
        }
        .task(id: identity) {
            guard identity.active else { return }
            await refresh(identity)
        }
        .onChange(of: identity.token) { _, _ in clear() }
        .onChange(of: identity.server) { _, _ in clear() }
        .sheet(isPresented: $presented, onDismiss: {
            Task { await refresh(identity) }
        }) {
            NavigationStack {
                List {
                    if invitations.isEmpty {
                        Text("目前沒有可參與的評選。")
                    }
                    ForEach(invitations) { invitation in
                        NavigationLink {
                            AskPromptReviewRoundView(roundID: invitation.id)
                        } label: {
                            VStack(alignment: .leading, spacing: 5) {
                                Text(invitation.createdAt.prefix(10))
                                Text("已評選 \(invitation.votes) 題").font(.subheadline).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                .refreshable { await refresh(identity) }
                .navigationTitle("Ask AI 回答評選")
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("關閉") { presented = false } }
                }
            }
        }
    }

    private func clear() {
        invitations = []
        presented = false
    }

    private func refresh(_ identity: AskPromptReviewIdentity) async {
        guard identity.token != nil, identity.matches(app) else { return }
        let client = app.client
        do {
            let info = try await client.sessionInfo()
            guard identity.matches(app) else { return }
            guard info.authenticated == true else {
                clear()
                app.expireSession()
                return
            }
            guard info.askPromptReviewsAvailable == true else { clear(); return }
            let result = try await client.askPromptInvitations()
            guard identity.matches(app) else { return }
            invitations = result
        } catch {
            guard identity.matches(app) else { return }
            if (error as? APIError)?.kind == .unauthorized { clear(); app.expireSession() }
        }
    }
}

private struct AskPromptReviewRoundView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    let roundID: String
    @State private var review: AskPromptReview?
    @State private var index = 0
    @State private var error: String?
    @State private var unavailable = false
    @State private var savedVotes: [String: AskPromptReviewVote] = [:]

    var body: some View {
        let identity = AskPromptReviewIdentity(app, phase: scenePhase)
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if let review, review.cases.indices.contains(index), identity.token != nil {
                        let item = review.cases[index]
                        Text("第 \(index + 1) 題，共 \(review.cases.count) 題").foregroundStyle(.secondary).id("top")
                        AskPromptReviewQuestion(item: item, saved: savedVotes[item.id]) { choice, reason in
                            try await save(identity, item: item, choice: choice, reason: reason)
                        }
                        .id(item.id)
                        HStack {
                            Button("上一題") { index -= 1 }.disabled(index == 0)
                            Spacer()
                            Button("下一題") { index += 1 }.disabled(index + 1 >= review.cases.count)
                        }
                        .buttonStyle(.bordered)
                    } else if error == nil {
                        ProgressView("正在載入評選…")
                    }
                    if let error {
                        Text(error).foregroundStyle(.secondary)
                        if !unavailable { Button("重新整理") { Task { await load(identity) } } }
                    }
                }
                .frame(maxWidth: 650, alignment: .leading)
                .padding()
            }
            .onChange(of: index) { _, _ in proxy.scrollTo("top", anchor: .top) }
        }
        .navigationTitle("比較回答")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: identity) {
            if identity.active { await load(identity) }
        }
        .refreshable { await load(identity) }
    }

    private func load(_ identity: AskPromptReviewIdentity) async {
        guard identity.token != nil, identity.matches(app) else { return }
        do {
            let updated = try await app.client.askPromptReview(roundID)
            guard identity.matches(app) else { return }
            unavailable = false
            if review == nil {
                index = updated.cases.firstIndex(where: { $0.choice == nil }) ?? 0
            } else {
                index = min(index, max(0, updated.cases.count - 1))
            }
            review = updated
            savedVotes = [:]
            error = nil
        } catch {
            if identity.matches(app) { report(error) }
        }
    }

    private func save(_ identity: AskPromptReviewIdentity, item: AskPromptReviewCase, choice: AskPromptChoice,
                      reason: String) async throws {
        guard identity.matches(app), identity.token != nil else { return }
        do {
            let vote = try await app.client.saveAskPromptVote(roundID: roundID, caseID: item.id, choice: choice, reason: reason)
            if identity.matches(app) { savedVotes[item.id] = vote }
        } catch {
            if identity.matches(app), let failure = error as? APIError,
               [.notFound, .forbidden, .unauthorized].contains(failure.kind) { report(error) }
            throw error
        }
    }

    private func report(_ failure: Error) {
        if let failure = failure as? APIError, [.notFound, .forbidden].contains(failure.kind) {
            review = nil
            savedVotes = [:]
            unavailable = true
            error = "這輪評選目前無法使用。"
        } else {
            error = app.message(for: failure)
        }
    }
}

private struct AskPromptReviewQuestion: View {
    let item: AskPromptReviewCase
    let saved: AskPromptReviewVote?
    let onSave: (AskPromptChoice, String) async throws -> Void
    @State private var choice: AskPromptChoice?
    @State private var reason = ""
    @State private var dirty = false
    @State private var sending = false
    @State private var status: String?

    private var storedChoice: AskPromptChoice? { saved?.choice ?? item.choice }
    private var storedReason: String { saved?.reason ?? item.reason ?? "" }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text(item.question).font(.title3.bold()).accessibilityAddTraits(.isHeader)
            DisclosureGroup("題目逐字稿與前文") {
                Text(item.transcript).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, 6)
                ForEach(Array((item.history ?? []).enumerated()), id: \.offset) { _, turn in
                    LabeledContent(turn.role == "assistant" ? "Ask AI" : "使用者") { Text(turn.content) }
                }
            }
            answer("回答 A", item.a)
            answer("回答 B", item.b)
            Picker("你偏好哪個回答？", selection: Binding(
                get: { choice },
                set: { choice = $0; dirty = true; status = nil }
            )) {
                Text("請選擇").tag(nil as AskPromptChoice?)
                ForEach(AskPromptChoice.allCases) { value in
                    Text(value.label).tag(Optional(value))
                }
            }
            .pickerStyle(.menu)
            .disabled(sending)
            TextField("理由（選填）", text: Binding(
                get: { reason },
                set: { reason = $0; dirty = true; status = nil }
            ), axis: .vertical)
                .textFieldStyle(.roundedBorder)
                .lineLimit(2...5)
                .disabled(sending)
            Button(sending ? "正在儲存…" : "儲存選擇") {
                guard let choice else { return }
                Task {
                    sending = true
                    defer { sending = false }
                    do {
                        try await onSave(choice, reason)
                        dirty = false
                        status = "已儲存選擇"
                    } catch {
                        status = error.localizedDescription
                    }
                }
            }
            .buttonStyle(.borderedProminent)
            .disabled(choice == nil || sending || reason.unicodeScalars.count > 1000)
            if reason.unicodeScalars.count > 1000 {
                Text("理由最多 1000 字。").foregroundStyle(.secondary)
            } else if let status {
                Text(status).foregroundStyle(.secondary)
            }
        }
        .task {
            choice = storedChoice
            reason = storedReason
            dirty = false
            status = storedChoice == nil ? nil : "已儲存選擇"
        }
        .onChange(of: storedChoice) { _, value in if !dirty { choice = value } }
        .onChange(of: storedReason) { _, value in if !dirty { reason = value } }
    }

    private func answer(_ label: String, _ content: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(label).font(.headline).accessibilityAddTraits(.isHeader)
            MarkdownText(markdown: content.isEmpty ? "這個回答沒有可顯示的內容。" : content)
            if content.contains("$") || content.contains("\\(") || content.contains("\\[") {
                DisclosureGroup("查看公式原文") { Text(content).textSelection(.enabled) }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding()
        .background(.background, in: RoundedRectangle(cornerRadius: 12))
        .overlay { RoundedRectangle(cornerRadius: 12).strokeBorder(.quaternary) }
    }
}
