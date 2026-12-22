import Observation
import SwiftUI

/// Which videos a list shows: every video in a folder still in use, or the
/// videos of one folder (archived or not).
struct VideoScope: Hashable {
    let folderID: String?
    let title: String

    static let all = VideoScope(folderID: nil, title: "全部影片")

    static func folder(_ folder: Folder) -> VideoScope {
        VideoScope(folderID: folder.id, title: folder.displayName)
    }
}

/// Where the library tab navigates: a list of videos, or one video.
enum LibraryRoute: Hashable {
    case videos(VideoScope)
    case video(VideoRoute)
}

/// A finished move the person can still take back from the toast.
struct MoveUndoNotice: Identifiable, Equatable {
    let id: String
    let message: String
}

/// The library every screen shares: the folders and their counts, the jobs
/// still running, and the last move that can be undone. `revision` advances
/// whenever the videos a list holds may have changed, so open lists reload.
@MainActor
@Observable
final class LibraryModel {
    private enum FolderAction {
        case rename(String), archive, restore
    }

    private var savedFolders: [Folder] = []
    private var folderActions: [String: FolderAction] = [:]
    private(set) var creatingFolder = false
    @ObservationIgnored private var folderGeneration = 0
    @ObservationIgnored private var jobsGeneration = 0
    @ObservationIgnored private var movingIDs: Set<String> = []
    private(set) var foldersLoaded = false
    private(set) var recentVideos: [VideoSummary] = []
    /// Poster frames already fetched, so scrolling back shows them at once.
    @ObservationIgnored let posters = NSCache<NSString, UIImage>()
    private(set) var activeJobs: [String: Job] = [:]
    private(set) var revision = 0
    var error: String?
    var notice: String?
    var undo: MoveUndoNotice?

    var folders: [Folder] {
        savedFolders.map { folder in
            guard case .rename(let name) = folderActions[folder.id] else { return folder }
            return Folder(id: folder.id, name: name, archived: folder.archived, videoCount: folder.videoCount)
        }
    }

    var activeFolders: [Folder] { folders.activeFolders }
    var archivedFolders: [Folder] { folders.archivedFolders }

    var resumable: [VideoSummary] { LibraryOverview.resumable(recentVideos) }
    var waiting: [VideoSummary] { recentVideos.filter { $0.proofreadingOpen > 0 } }

    func folder(_ id: String?) -> Folder? {
        guard let id else { return nil }
        return folders.first { $0.id == id }
    }

    func folderActionLabel(_ id: String) -> String? {
        switch folderActions[id] {
        case .rename: "正在儲存名稱…"
        case .archive: "正在封存…"
        case .restore: "正在還原…"
        case nil: nil
        }
    }

    func reloadFolders(app: AppModel) async {
        let client = app.client
        folderGeneration += 1
        let request = folderGeneration
        do {
            let fetched = try await client.folders()
            guard request == folderGeneration, client === app.client, !Task.isCancelled else { return }
            savedFolders = fetched
            foldersLoaded = true
            error = nil
            // The overview is a convenience: without it the folders still work.
            guard let page = try? await client.videos(search: "", folderID: nil, offset: 0, limit: 200),
                  request == folderGeneration, client === app.client, !Task.isCancelled else { return }
            recentVideos = page.videos
        } catch {
            guard request == folderGeneration, client === app.client, !Task.isCancelled else { return }
            if let message = app.message(for: error) { self.error = message }
        }
    }

    private func applyFolder(_ folder: Folder) {
        folderGeneration += 1
        if let index = savedFolders.firstIndex(where: { $0.id == folder.id }) {
            savedFolders[index] = Folder(id: folder.id, name: folder.name, archived: folder.archived,
                                         videoCount: folder.videoCount ?? savedFolders[index].videoCount)
        } else {
            savedFolders.append(folder)
        }
        savedFolders.sort { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    private func updateLists(app: AppModel) {
        revision += 1
        Task { await reloadFolders(app: app) }
    }

    /// Tells every open list to reload and refreshes the folder counts.
    func changed(app: AppModel) async {
        revision += 1
        await reloadFolders(app: app)
    }

    /// Returns true when a job that was running has finished since the last call.
    @discardableResult
    func refreshJobs(app: AppModel) async -> Bool {
        let client = app.client
        jobsGeneration += 1
        let request = jobsGeneration
        guard let jobs = try? await client.jobs(activeOnly: true),
              request == jobsGeneration, client === app.client, !Task.isCancelled else { return false }
        var latest: [String: Job] = [:]
        for job in jobs where latest[job.videoId] == nil {
            latest[job.videoId] = job
        }
        let finished = !Set(activeJobs.keys).subtracting(latest.keys).isEmpty
        activeJobs = latest
        return finished
    }

    /// Keeps the "處理中" badges current while anything is running.
    func watchJobs(app: AppModel) async {
        await refreshJobs(app: app)
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(5))
            if Task.isCancelled || activeJobs.isEmpty { continue }
            if await refreshJobs(app: app) {
                await changed(app: app)
            }
        }
    }

    // MARK: Folders

    func createFolder(named input: String, app: AppModel) async -> Folder? {
        let name = FolderName.clean(input)
        guard !name.isEmpty else {
            notice = "請輸入資料夾名稱。"
            return nil
        }
        guard !creatingFolder else { return nil }
        let client = app.client
        creatingFolder = true
        defer { creatingFolder = false }
        do {
            let folder = try await client.createFolder(name: name)
            guard client === app.client else { return nil }
            applyFolder(folder)
            Task { await reloadFolders(app: app) }
            return folder
        } catch {
            if client === app.client { notice = app.message(for: error) }
            return nil
        }
    }

    func rename(_ folder: Folder, to input: String, app: AppModel) async {
        let name = FolderName.clean(input)
        guard !name.isEmpty else {
            notice = "資料夾名稱不能空白。"
            return
        }
        guard name != folder.name, folderActions[folder.id] == nil else { return }
        let client = app.client
        folderActions[folder.id] = .rename(name)
        defer { folderActions[folder.id] = nil }
        do {
            let updated = try await client.renameFolder(folder.id, to: name)
            guard client === app.client else { return }
            applyFolder(updated)
            updateLists(app: app)
        } catch {
            if client === app.client { notice = app.message(for: error) }
        }
    }

    /// Archives or restores a folder. Archiving only hides it and its videos
    /// from the library; nothing is deleted.
    @discardableResult
    func setArchived(_ folder: Folder, _ archived: Bool, app: AppModel) async -> Bool {
        guard folderActions[folder.id] == nil else { return false }
        let client = app.client
        folderActions[folder.id] = archived ? .archive : .restore
        defer { folderActions[folder.id] = nil }
        do {
            let updated = try await client.setFolderArchived(folder.id, archived: archived)
            guard client === app.client else { return false }
            applyFolder(updated)
            notice = archived
                ? "已封存「\(folder.displayName)」，可在「已封存」還原。"
                : "已還原「\(folder.displayName)」。"
            updateLists(app: app)
            return true
        } catch {
            if client === app.client { notice = app.message(for: error) }
            return false
        }
    }

    // MARK: Moving videos

    @discardableResult
    func move(_ videoIDs: [String], to folder: Folder, app: AppModel) async -> MoveResult? {
        let ids = Set(videoIDs)
        guard !ids.isEmpty, movingIDs.isDisjoint(with: ids) else { return nil }
        let client = app.client
        movingIDs.formUnion(ids)
        defer { movingIDs.subtract(ids) }
        do {
            let result = try await client.moveVideos(videoIDs, to: folder.id)
            guard client === app.client else { return nil }
            if let pending = result.undo, !pending.id.isEmpty {
                undo = MoveUndoNotice(
                    id: pending.id, message: "已將 \(max(pending.videoCount, 1)) 部影片移到「\(folder.displayName)」")
            } else {
                notice = "影片已經在「\(folder.displayName)」。"
            }
            updateLists(app: app)
            return result
        } catch {
            if client === app.client { notice = app.message(for: error) }
            return nil
        }
    }

    func undoMove(app: AppModel) async {
        guard let pending = undo else { return }
        undo = nil
        do {
            try await app.client.undoMove(pending.id)
            notice = "已復原移動。"
        } catch {
            notice = app.message(for: error)
        }
        await changed(app: app)
    }
}

/// One page-by-page list of videos for a scope, with its own search text.
@MainActor
@Observable
final class VideoListModel {
    let scope: VideoScope
    private(set) var videos: [VideoSummary] = []
    private(set) var total = 0
    private(set) var isLoading = false
    private(set) var loaded = false
    var query = ""
    var error: String?

    private let pageSize = 40
    private var generation = 0

    init(scope: VideoScope) {
        self.scope = scope
    }

    func reload(app: AppModel) async {
        generation += 1
        let current = generation
        let client = app.client
        isLoading = true
        defer { if current == generation { isLoading = false } }
        do {
            let page = try await client.videos(search: query, folderID: scope.folderID, offset: 0, limit: pageSize)
            guard current == generation, client === app.client, !Task.isCancelled else { return }
            videos = page.videos
            total = page.total ?? page.videos.count
            loaded = true
            error = nil
        } catch {
            guard current == generation, client === app.client, !Task.isCancelled else { return }
            if let message = app.message(for: error) { self.error = message }
        }
    }

    func loadMore(app: AppModel) async {
        guard !isLoading, videos.count < total else { return }
        let current = generation
        let client = app.client
        isLoading = true
        defer { if current == generation { isLoading = false } }
        do {
            let page = try await client.videos(
                search: query, folderID: scope.folderID, offset: videos.count, limit: pageSize)
            guard current == generation, client === app.client, !Task.isCancelled else { return }
            let known = Set(videos.map(\.id))
            videos.append(contentsOf: page.videos.filter { !known.contains($0.id) })
            total = page.total ?? total
        } catch {
            guard current == generation, client === app.client, !Task.isCancelled else { return }
            if let message = app.message(for: error) { self.error = message }
        }
    }

    func applySavedOrder(_ ordered: [VideoSummary]) {
        guard scope.folderID != nil, query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        generation += 1
        total = ordered.count
        videos = Array(ordered.prefix(max(pageSize, videos.count)))
        loaded = true
        isLoading = false
        error = nil
    }

    func applyMoved(_ moved: [VideoSummary]) {
        guard !moved.isEmpty else { return }
        generation += 1
        isLoading = false
        let changes = Dictionary(moved.map { ($0.id, $0) }, uniquingKeysWith: { _, newer in newer })
        let previousCount = videos.count
        videos = videos.compactMap { video in
            guard let updated = changes[video.id] else { return video }
            return scope.folderID == nil || updated.folderId == scope.folderID ? updated : nil
        }
        total -= previousCount - videos.count
    }

    /// Forgets the results, e.g. when a search is cleared.
    func clear() {
        generation += 1
        videos = []
        total = 0
        loaded = false
        isLoading = false
        error = nil
    }
}
