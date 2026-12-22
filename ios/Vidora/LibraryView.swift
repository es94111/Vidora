import SwiftUI

/// The library home: "全部影片", every folder in use with its video count,
/// the archived folders folded away, and a search across all videos in use.
struct LibraryView: View {
    @Environment(AppModel.self) private var app
    @Environment(LibraryModel.self) private var library
    @Binding var importPresentation: ImportPresentation?
    @State private var search = VideoListModel(scope: .all)
    @State private var showArchived = false
    @State private var prompt: FolderPromptRequest?
    @State private var archiving: Folder?
    @State private var moving: MoveRequest?

    private var searching: Bool {
        !search.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        List {
            if library.creatingFolder {
                ProgressView("正在建立資料夾…")
            }
            if let error = library.error {
                Label(error, systemImage: "exclamationmark.triangle")
                    .foregroundStyle(.red)
            }
            if searching {
                searchResults
            } else {
                folderSections
            }
        }
        .overlay { emptyState }
        .navigationTitle("影片庫")
        .searchable(text: $search.query, prompt: "搜尋所有影片")
        .refreshable {
            await library.changed(app: app)
            if searching { await search.reload(app: app) }
        }
        .task(id: search.query) {
            guard searching else {
                search.clear()
                return
            }
            try? await Task.sleep(for: .milliseconds(350))
            if Task.isCancelled { return }
            await search.reload(app: app)
        }
        .task { await library.reloadFolders(app: app) }
        .onChange(of: library.revision) { _, _ in
            if searching { Task { await search.reload(app: app) } }
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    Button {
                        importPresentation = ImportPresentation(initialURL: "")
                    } label: {
                        Label("新增影片", systemImage: "link.badge.plus")
                    }
                    Button {
                        prompt = FolderPromptRequest(purpose: .create)
                    } label: {
                        Label("新增資料夾", systemImage: "folder.badge.plus")
                    }
                } label: {
                    Label("新增", systemImage: "plus")
                }
            }
        }
        .folderNamePrompt($prompt) { request, name in
            switch request.purpose {
            case .create:
                _ = await library.createFolder(named: name, app: app)
            case .rename(let folder):
                await library.rename(folder, to: name, app: app)
            }
        }
        .archiveConfirmation($archiving)
        .sheet(item: $moving) { request in
            MoveToFolderSheet(request: request) { search.applyMoved($0) }
        }
    }

    @ViewBuilder
    private var folderSections: some View {
        if !library.resumable.isEmpty {
            // A header, because list rows clip their content to the card shape.
            Section {
            } header: {
                VStack(alignment: .leading, spacing: 10) {
                    Text("繼續觀看")
                    ScrollView(.horizontal) {
                        LazyHStack(alignment: .top, spacing: 14) {
                            ForEach(library.resumable) { video in
                                NavigationLink(value: LibraryRoute.video(VideoRoute(id: video.id, title: video.displayTitle))) {
                                    ResumeCard(video: video)
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }
                    .scrollIndicators(.hidden)
                    .scrollClipDisabled()
                    .foregroundStyle(Color.primary)
                }
            }
        }
        if !library.waiting.isEmpty {
            Section {
                ForEach(library.waiting.prefix(4)) { video in
                    NavigationLink(value: LibraryRoute.video(
                        VideoRoute(id: video.id, title: video.displayTitle, review: true))) {
                        LabeledContent(video.displayTitle) {
                            Text("\(video.proofreadingOpen) 處").foregroundStyle(.orange)
                        }
                    }
                }
            } header: {
                Text("等你確認")
            } footer: {
                Text("AI 拿不準的人名和用字，聽一下就能決定。")
            }
        }
        Section {
            NavigationLink(value: LibraryRoute.videos(.all)) {
                FolderRow(name: VideoScope.all.title, systemImage: "play.rectangle.on.rectangle",
                          count: library.foldersLoaded ? library.folders.activeVideoTotal : nil)
            }
        }
        if !library.activeFolders.isEmpty {
            Section("資料夾") {
                ForEach(library.activeFolders) { folder in
                    NavigationLink(value: LibraryRoute.videos(.folder(folder))) {
                        FolderRow(name: folder.displayName, systemImage: "folder", count: folder.videoCount,
                                  pending: library.folderActionLabel(folder.id))
                    }
                    .swipeActions(edge: .trailing) {
                        Button("封存") { archiving = folder }
                            .tint(.orange)
                        Button("改名") { prompt = FolderPromptRequest(purpose: .rename(folder)) }
                            .tint(.blue)
                    }
                    .contextMenu {
                        Button {
                            prompt = FolderPromptRequest(purpose: .rename(folder))
                        } label: {
                            Label("重新命名", systemImage: "pencil")
                        }
                        Button(role: .destructive) {
                            archiving = folder
                        } label: {
                            Label("封存", systemImage: "archivebox")
                        }
                    }
                }
            }
        }
        if !library.archivedFolders.isEmpty {
            Section {
                DisclosureGroup(isExpanded: $showArchived) {
                    ForEach(library.archivedFolders) { folder in
                        NavigationLink(value: LibraryRoute.videos(.folder(folder))) {
                            FolderRow(name: folder.displayName, systemImage: "archivebox", count: folder.videoCount,
                                  pending: library.folderActionLabel(folder.id))
                        }
                        .swipeActions(edge: .trailing) {
                            Button("還原") { Task { await library.setArchived(folder, false, app: app) } }
                                .tint(.green)
                        }
                        .contextMenu {
                            Button {
                                Task { await library.setArchived(folder, false, app: app) }
                            } label: {
                                Label("還原", systemImage: "arrow.uturn.backward")
                            }
                            Button {
                                prompt = FolderPromptRequest(purpose: .rename(folder))
                            } label: {
                                Label("重新命名", systemImage: "pencil")
                            }
                        }
                    }
                } label: {
                    Label("已封存（\(library.archivedFolders.count)）", systemImage: "archivebox")
                        .foregroundStyle(.secondary)
                }
            }
        }
    }

    @ViewBuilder
    private var searchResults: some View {
        ForEach(search.videos) { video in
            VideoLinkRow(video: video, job: library.activeJobs[video.id], showsFolder: true) {
                moving = MoveRequest(videoIDs: [video.id], currentFolderID: video.folderId)
            }
            .onAppear {
                if video.id == search.videos.last?.id {
                    Task { await search.loadMore(app: app) }
                }
            }
        }
        if search.isLoading {
            HStack { Spacer(); ProgressView(); Spacer() }
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        if searching {
            if search.loaded && search.videos.isEmpty && search.error == nil {
                ContentUnavailableView.search(text: search.query)
            }
        } else if library.foldersLoaded && library.folders.isEmpty && library.error == nil {
            ContentUnavailableView {
                Label("尚無影片", systemImage: "film")
            } description: {
                Text("點右上角的「＋」貼上影片連結或新增資料夾，或在 YouTube、Safari 按「分享」選擇 Vidora。")
            }
        } else if !library.foldersLoaded && library.error == nil {
            ProgressView()
        }
    }
}

/// The videos of one scope: a folder (in its manual order) or "全部影片".
struct FolderVideosView: View {
    let scope: VideoScope
    @Binding var importPresentation: ImportPresentation?

    @Environment(AppModel.self) private var app
    @Environment(LibraryModel.self) private var library
    @Environment(\.dismiss) private var dismiss
    @State private var model: VideoListModel
    @State private var selecting = false
    @State private var selection = Set<String>()
    @State private var moving: MoveRequest?
    @State private var reordering: Folder?
    @State private var prompt: FolderPromptRequest?
    @State private var archiving: Folder?

    init(scope: VideoScope, importPresentation: Binding<ImportPresentation?>) {
        self.scope = scope
        _importPresentation = importPresentation
        _model = State(initialValue: VideoListModel(scope: scope))
    }

    private var folder: Folder? { library.folder(scope.folderID) }
    private var isArchived: Bool { folder?.archived ?? false }
    private var searching: Bool {
        !model.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        List(selection: selecting ? $selection : nil) {
            if let id = scope.folderID, let pending = library.folderActionLabel(id) {
                ProgressView(pending)
            }
            if isArchived, let folder {
                Section {
                    Label("這個資料夾已封存，裡面的影片不會出現在影片庫與「全部影片」。", systemImage: "archivebox")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                    Button("還原資料夾") {
                        Task { await library.setArchived(folder, false, app: app) }
                    }
                    .disabled(library.folderActionLabel(folder.id) != nil)
                }
            }
            if let error = model.error {
                Label(error, systemImage: "exclamationmark.triangle")
                    .foregroundStyle(.red)
            }
            ForEach(model.videos) { video in
                Group {
                    if selecting {
                        VideoRow(video: video, job: library.activeJobs[video.id], showsFolder: scope.folderID == nil)
                    } else {
                        VideoLinkRow(video: video, job: library.activeJobs[video.id],
                                     showsFolder: scope.folderID == nil) {
                            moving = MoveRequest(videoIDs: [video.id], currentFolderID: scope.folderID ?? video.folderId)
                        }
                    }
                }
                .tag(video.id)
                .onAppear {
                    if video.id == model.videos.last?.id {
                        Task { await model.loadMore(app: app) }
                    }
                }
            }
            if model.isLoading && !model.videos.isEmpty {
                HStack { Spacer(); ProgressView(); Spacer() }
            }
        }
        .environment(\.editMode, .constant(selecting ? .active : .inactive))
        .overlay { emptyState }
        .navigationTitle(selecting ? "已選取 \(selection.count) 部" : (folder?.displayName ?? scope.title))
        .navigationBarTitleDisplayMode(selecting ? .inline : .large)
        .navigationBarBackButtonHidden(selecting)
        .searchable(text: $model.query, prompt: scope.folderID == nil ? "搜尋所有影片" : "在此資料夾中搜尋")
        .refreshable {
            await model.reload(app: app)
            await library.reloadFolders(app: app)
        }
        .task(id: model.query) {
            if searching {
                try? await Task.sleep(for: .milliseconds(350))
                if Task.isCancelled { return }
            }
            await model.reload(app: app)
        }
        .onChange(of: library.revision) { _, _ in
            Task { await model.reload(app: app) }
        }
        .toolbar { toolbar }
        .safeAreaInset(edge: .bottom) {
            if selecting { selectionBar }
        }
        .folderNamePrompt($prompt) { request, name in
            if case .rename(let target) = request.purpose {
                await library.rename(target, to: name, app: app)
            }
        }
        .archiveConfirmation($archiving) { dismiss() }
        .sheet(item: $moving) { request in
            MoveToFolderSheet(request: request) { moved in
                model.applyMoved(moved)
                selection = []
                selecting = false
            }
        }
        .sheet(item: $reordering) { folder in
            ReorderFolderSheet(folder: folder, onSaved: model.applySavedOrder)
        }
    }

    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
        if selecting {
            ToolbarItem(placement: .confirmationAction) {
                Button("完成") {
                    selecting = false
                    selection = []
                }
            }
        } else {
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    Button {
                        selecting = true
                    } label: {
                        Label("選取", systemImage: "checkmark.circle")
                    }
                    .disabled(model.videos.isEmpty)
                    if let folder, !folder.archived {
                        Button {
                            reordering = folder
                        } label: {
                            Label("調整順序", systemImage: "arrow.up.arrow.down")
                        }
                        .disabled(searching || model.total < 2)
                    }
                    if !isArchived {
                        Button {
                            importPresentation = ImportPresentation(initialURL: "", folderID: scope.folderID)
                        } label: {
                            Label("新增影片", systemImage: "link.badge.plus")
                        }
                    }
                    if let folder {
                        Divider()
                        Button {
                            prompt = FolderPromptRequest(purpose: .rename(folder))
                        } label: {
                            Label("重新命名", systemImage: "pencil")
                        }
                        if folder.archived {
                            Button {
                                Task { await library.setArchived(folder, false, app: app) }
                            } label: {
                                Label("還原資料夾", systemImage: "arrow.uturn.backward")
                            }
                        } else {
                            Button(role: .destructive) {
                                archiving = folder
                            } label: {
                                Label("封存資料夾", systemImage: "archivebox")
                            }
                        }
                    }
                } label: {
                    Label("更多", systemImage: "ellipsis.circle")
                }
            }
        }
    }

    private var selectionBar: some View {
        let allSelected = !model.videos.isEmpty && selection.count == model.videos.count
        return HStack {
            Button(allSelected ? "全部取消" : "全選") {
                selection = allSelected ? [] : Set(model.videos.map(\.id))
            }
            Spacer()
            Button {
                let chosen = model.videos.filter { selection.contains($0.id) }
                let sources = Set(chosen.compactMap(\.folderId))
                moving = MoveRequest(
                    videoIDs: chosen.map(\.id),
                    currentFolderID: scope.folderID ?? (sources.count == 1 ? sources.first : nil))
            } label: {
                Label("移動（\(selection.count)）", systemImage: "folder")
            }
            .buttonStyle(.borderedProminent)
            .disabled(selection.isEmpty || library.activeFolders.isEmpty)
        }
        .padding(.horizontal)
        .padding(.vertical, 10)
        .background(.bar)
    }

    @ViewBuilder
    private var emptyState: some View {
        if model.loaded && model.videos.isEmpty && model.error == nil {
            if searching {
                ContentUnavailableView.search(text: model.query)
            } else if scope.folderID == nil {
                ContentUnavailableView {
                    Label("尚無影片", systemImage: "film")
                } description: {
                    Text("回到影片庫按右上角的「＋」新增影片。")
                }
            } else {
                ContentUnavailableView {
                    Label("資料夾是空的", systemImage: "folder")
                } description: {
                    Text(isArchived ? "這個已封存的資料夾沒有影片。" : "從其他資料夾把影片移過來，或按「更多」→「新增影片」。")
                }
            }
        } else if !model.loaded && model.error == nil {
            ProgressView()
        }
    }
}

/// Confirms archiving a folder, which hides it and its videos until restored.
private struct ArchiveConfirmation: ViewModifier {
    @Binding var folder: Folder?
    let archived: () -> Void

    @Environment(AppModel.self) private var app
    @Environment(LibraryModel.self) private var library

    func body(content: Content) -> some View {
        content.confirmationDialog(
            "封存資料夾？",
            isPresented: Binding(get: { folder != nil }, set: { if !$0 { folder = nil } }),
            titleVisibility: .visible,
            presenting: folder
        ) { target in
            Button("封存", role: .destructive) {
                Task {
                    if await library.setArchived(target, true, app: app) { archived() }
                }
            }
        } message: { target in
            Text("「\(target.displayName)」和裡面的影片會從影片庫隱藏，不會刪除任何資料，之後可在「已封存」還原。")
        }
    }
}

extension View {
    fileprivate func archiveConfirmation(_ folder: Binding<Folder?>, archived: @escaping () -> Void = {}) -> some View {
        modifier(ArchiveConfirmation(folder: folder, archived: archived))
    }
}

struct FolderRow: View {
    let name: String
    let systemImage: String
    let count: Int?
    var pending: String?

    var body: some View {
        HStack {
            Label(name, systemImage: systemImage)
            Spacer()
            if let pending {
                Text(pending).font(.caption).foregroundStyle(.secondary)
            } else if let count {
                Text("\(count)")
                    .font(.callout.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
        }
    }
}

/// A video row that opens the video and offers "移動到資料夾…" by swipe or
/// long press.
struct VideoLinkRow: View {
    let video: VideoSummary
    let job: Job?
    let showsFolder: Bool
    let move: () -> Void

    var body: some View {
        NavigationLink(value: LibraryRoute.video(VideoRoute(id: video.id, title: video.displayTitle))) {
            VideoRow(video: video, job: job, showsFolder: showsFolder)
        }
        .swipeActions(edge: .trailing) {
            Button("移動", action: move)
                .tint(.indigo)
        }
        .contextMenu {
            Button(action: move) {
                Label("移動到資料夾…", systemImage: "folder")
            }
        }
    }
}

struct VideoRow: View {
    let video: VideoSummary
    let job: Job?
    var showsFolder = false

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            VideoPoster(video: video)
                .frame(width: 112)
            VStack(alignment: .leading, spacing: 4) {
                Text(video.displayTitle)
                    .font(.body.weight(.medium))
                    .lineLimit(2)
                VideoStatusText(video: video, job: job, showsFolder: showsFolder)
                    .font(.caption)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 2)
    }
}
