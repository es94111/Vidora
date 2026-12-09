import SwiftUI

// MARK: Folder name prompt

/// Asks for a folder name: a new folder, or a new name for an existing one.
struct FolderPromptRequest: Identifiable, Equatable {
    enum Purpose: Equatable {
        case create
        case rename(Folder)
    }

    let id = UUID()
    let purpose: Purpose

    var title: String {
        switch purpose {
        case .create: "新增資料夾"
        case .rename: "重新命名資料夾"
        }
    }

    var confirmLabel: String {
        switch purpose {
        case .create: "新增"
        case .rename: "儲存"
        }
    }

    var pendingLabel: String {
        switch purpose {
        case .create: "正在建立資料夾…"
        case .rename: "正在儲存名稱…"
        }
    }

    var initialName: String {
        switch purpose {
        case .create: ""
        case .rename(let folder): folder.name
        }
    }
}

private struct FolderNameForm: View {
    let request: FolderPromptRequest
    let save: (FolderPromptRequest, String) async -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var name: String
    @State private var saving = false
    @FocusState private var nameFocused: Bool

    init(request: FolderPromptRequest, save: @escaping (FolderPromptRequest, String) async -> Void) {
        self.request = request
        self.save = save
        _name = State(initialValue: request.initialName)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if saving {
                        LabeledContent("資料夾名稱", value: FolderName.clean(name))
                        ProgressView(request.pendingLabel)
                    } else {
                        TextField("資料夾名稱", text: $name)
                            .focused($nameFocused)
                            .submitLabel(.done)
                            .onSubmit(submit)
                    }
                } footer: {
                    Text("名稱最多 \(FolderName.maxLength) 字，不能與其他資料夾重複。")
                }
            }
            .navigationTitle(request.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }.disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(request.confirmLabel, action: submit)
                        .disabled(saving || FolderName.clean(name).isEmpty)
                }
            }
            .onAppear { nameFocused = true }
        }
        .interactiveDismissDisabled(saving)
        .presentationDetents([.medium])
    }

    private func submit() {
        let submitted = FolderName.clean(name)
        guard !saving, !submitted.isEmpty else { return }
        saving = true
        Task {
            await save(request, submitted)
            dismiss()
        }
    }
}

extension View {
    func folderNamePrompt(_ request: Binding<FolderPromptRequest?>,
                          onDismiss: (() -> Void)? = nil,
                          save: @escaping (FolderPromptRequest, String) async -> Void) -> some View {
        sheet(item: request, onDismiss: onDismiss) { action in
            FolderNameForm(request: action, save: save)
        }
    }
}

// MARK: Moving videos

/// Videos waiting for a destination folder.
struct MoveRequest: Identifiable {
    let id = UUID()
    let videoIDs: [String]
    /// The folder the videos are in, when they all share one; it cannot be
    /// chosen as the destination.
    let currentFolderID: String?
}

/// Picks the folder to move videos into, or creates one and moves there.
struct MoveToFolderSheet: View {
    let request: MoveRequest
    let onMoved: ([VideoSummary]) -> Void

    @Environment(AppModel.self) private var app
    @Environment(LibraryModel.self) private var library
    @Environment(\.dismiss) private var dismiss
    @State private var moving = false
    @State private var prompt: FolderPromptRequest?
    @State private var createdDestination: Folder?
    @State private var moveError: String?

    var body: some View {
        NavigationStack {
            List {
                if let moveError {
                    Text(moveError).foregroundStyle(.red)
                }
                Section {
                    ForEach(library.activeFolders) { folder in
                        let current = folder.id == request.currentFolderID
                        Button {
                            guard !moving else { return }
                            moving = true
                            Task { await move(to: folder) }
                        } label: {
                            HStack {
                                Label(folder.displayName, systemImage: current ? "folder.fill" : "folder")
                                    .foregroundStyle(current ? .secondary : .primary)
                                Spacer()
                                if current {
                                    Text("目前位置").font(.caption).foregroundStyle(.secondary)
                                } else if let count = folder.videoCount {
                                    Text("\(count)").font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                        .disabled(current || moving)
                    }
                    Button {
                        prompt = FolderPromptRequest(purpose: .create)
                    } label: {
                        Label("新增資料夾…", systemImage: "folder.badge.plus")
                    }
                    .disabled(moving)
                } footer: {
                    Text("移到其他資料夾後，原資料夾的分享連結不再包含這支影片。")
                }
            }
            .navigationTitle(request.videoIDs.count > 1 ? "移動 \(request.videoIDs.count) 部影片" : "移動到資料夾")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }.disabled(moving)
                }
                if moving {
                    ToolbarItem(placement: .confirmationAction) { ProgressView("移動中…") }
                }
            }
            .folderNamePrompt($prompt, onDismiss: moveToCreatedFolder) { _, name in
                guard !moving else { return }
                moving = true
                moveError = nil
                createdDestination = await library.createFolder(named: name, app: app)
                if createdDestination == nil {
                    moveError = library.notice
                    moving = false
                }
            }
            .interactiveDismissDisabled(moving)
            .task { if !library.foldersLoaded { await library.reloadFolders(app: app) } }
        }
    }

    private func moveToCreatedFolder() {
        guard let folder = createdDestination else { return }
        createdDestination = nil
        Task { await move(to: folder) }
    }

    private func move(to folder: Folder) async {
        moveError = nil
        defer { moving = false }
        if let result = await library.move(request.videoIDs, to: folder, app: app) {
            onMoved(result.videos)
            dismiss()
        } else {
            moveError = library.notice
        }
    }
}

// MARK: Reordering a folder

/// Drags a folder's videos into a new order and saves the whole order at once.
/// The order is saved against the revision it was read at, so a change made
/// elsewhere in the meantime reloads the latest order instead of overwriting it.
struct ReorderFolderSheet: View {
    let folder: Folder
    let onSaved: ([VideoSummary]) -> Void

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var videos: [VideoSummary] = []
    @State private var revision = 0
    @State private var loaded = false
    @State private var saving = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            List {
                if let error {
                    Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                }
                ForEach(videos) { video in
                    Text(video.displayTitle).lineLimit(2)
                }
                .onMove { source, destination in
                    videos.move(fromOffsets: source, toOffset: destination)
                }
            }
            .environment(\.editMode, .constant(.active))
            .overlay {
                if !loaded {
                    ProgressView()
                } else if videos.isEmpty && error == nil {
                    ContentUnavailableView("資料夾是空的", systemImage: "folder")
                }
            }
            .navigationTitle("調整順序")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }.disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(saving ? "儲存中…" : "儲存") { Task { await save() } }
                        .disabled(saving || !loaded || videos.isEmpty)
                }
            }
            .interactiveDismissDisabled(saving)
            .task { await load() }
        }
    }

    private func load() async {
        do {
            let order = try await app.client.folderOrder(folder.id)
            videos = order.videos
            revision = order.revision
        } catch {
            self.error = app.message(for: error)
        }
        loaded = true
    }

    private func save() async {
        guard !saving else { return }
        let client = app.client
        saving = true
        defer { saving = false }
        do {
            let ordered = try await client.reorderFolder(folder.id, videoIDs: videos.map(\.id), expectedRevision: revision)
            guard client === app.client else { return }
            onSaved(ordered)
            dismiss()
        } catch let failure as APIError where failure.kind == .conflict || failure.kind == .invalidRequest {
            guard client === app.client else { return }
            await load()
            error = "資料夾已在其他地方變更，已載入最新順序，請再調整一次。"
        } catch {
            self.error = app.message(for: error)
        }
    }
}

// MARK: Library toasts

/// The last move that can be undone (8 seconds) and short library messages.
private struct LibraryToasts: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(LibraryModel.self) private var library

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .bottom) {
                Group {
                    if let undo = library.undo {
                        UndoToast(notice: undo) {
                            Task { await library.undoMove(app: app) }
                        } dismiss: {
                            if library.undo == undo { library.undo = nil }
                        }
                    } else if let notice = library.notice {
                        NoticeToast(text: notice) {
                            if library.notice == notice { library.notice = nil }
                        }
                    }
                }
                .padding()
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
            .animation(.default, value: library.undo)
            .animation(.default, value: library.notice)
    }
}

extension View {
    func libraryToasts() -> some View {
        modifier(LibraryToasts())
    }
}

struct UndoToast: View {
    let notice: MoveUndoNotice
    let undo: () -> Void
    let dismiss: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            Text(notice.message).font(.callout)
            Spacer(minLength: 8)
            Button("復原", action: undo)
                .font(.callout.weight(.semibold))
        }
        .padding(12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
        .shadow(radius: 4, y: 2)
        .task(id: notice.id) {
            try? await Task.sleep(for: .seconds(8))
            if !Task.isCancelled { dismiss() }
        }
    }
}
