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
    private(set) var folders: [Folder] = []
    private(set) var foldersLoaded = false
    private(set) var activeJobs: [String: Job] = [:]
    private(set) var revision = 0
    var error: String?
    var notice: String?
    var undo: MoveUndoNotice?

    var activeFolders: [Folder] { folders.activeFolders }
    var archivedFolders: [Folder] { folders.archivedFolders }

    func folder(_ id: String?) -> Folder? {
        guard let id else { return nil }
        return folders.first { $0.id == id }
    }

    func reloadFolders(app: AppModel) async {
        do {
            folders = try await app.client.folders()
            foldersLoaded = true
            error = nil
        } catch {
            if let message = app.message(for: error) { self.error = message }
        }
    }

    /// Tells every open list to reload and refreshes the folder counts.
    func changed(app: AppModel) async {
        revision += 1
        await reloadFolders(app: app)
    }

    /// Returns true when a job that was running has finished since the last call.
    @discardableResult
    func refreshJobs(app: AppModel) async -> Bool {
        guard let jobs = try? await app.client.jobs(activeOnly: true) else { return false }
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
        do {
            let folder = try await app.client.createFolder(name: name)
            await reloadFolders(app: app)
            return folder
        } catch {
            notice = app.message(for: error)
            return nil
        }
    }

    func rename(_ folder: Folder, to input: String, app: AppModel) async {
        let name = FolderName.clean(input)
        guard !name.isEmpty else {
            notice = "資料夾名稱不能空白。"
            return
        }
        guard name != folder.name else { return }
        do {
            _ = try await app.client.renameFolder(folder.id, to: name)
            await changed(app: app)
        } catch {
            notice = app.message(for: error)
        }
    }

    /// Archives or restores a folder. Archiving only hides it and its videos
    /// from the library; nothing is deleted.
    @discardableResult
    func setArchived(_ folder: Folder, _ archived: Bool, app: AppModel) async -> Bool {
        do {
            _ = try await app.client.setFolderArchived(folder.id, archived: archived)
            notice = archived
                ? "已封存「\(folder.displayName)」，可在「已封存」還原。"
                : "已還原「\(folder.displayName)」。"
            await changed(app: app)
            return true
        } catch {
            notice = app.message(for: error)
            return false
        }
    }

    // MARK: Moving videos

    @discardableResult
    func move(_ videoIDs: [String], to folder: Folder, app: AppModel) async -> Bool {
        guard !videoIDs.isEmpty else { return false }
        do {
            let result = try await app.client.moveVideos(videoIDs, to: folder.id)
            if let pending = result.undo, !pending.id.isEmpty {
                undo = MoveUndoNotice(
                    id: pending.id, message: "已將 \(max(pending.videoCount, 1)) 部影片移到「\(folder.displayName)」")
            } else {
                notice = "影片已經在「\(folder.displayName)」。"
            }
            await changed(app: app)
            return true
        } catch {
            notice = app.message(for: error)
            return false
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
        isLoading = true
        defer { if current == generation { isLoading = false } }
        do {
            let page = try await app.client.videos(search: query, folderID: scope.folderID, offset: 0, limit: pageSize)
            guard current == generation else { return }
            videos = page.videos
            total = page.total ?? page.videos.count
            loaded = true
            error = nil
        } catch {
            guard current == generation else { return }
            if let message = app.message(for: error) { self.error = message }
        }
    }

    func loadMore(app: AppModel) async {
        guard !isLoading, videos.count < total else { return }
        let current = generation
        isLoading = true
        defer { isLoading = false }
        do {
            let page = try await app.client.videos(
                search: query, folderID: scope.folderID, offset: videos.count, limit: pageSize)
            guard current == generation else { return }
            let known = Set(videos.map(\.id))
            videos.append(contentsOf: page.videos.filter { !known.contains($0.id) })
            total = page.total ?? total
        } catch {
            if let message = app.message(for: error) { self.error = message }
        }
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
