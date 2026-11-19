import Observation
import SwiftUI

@MainActor
@Observable
final class LibraryModel {
    private(set) var videos: [VideoSummary] = []
    private(set) var folders: [Folder] = []
    private(set) var total = 0
    private(set) var isLoading = false
    private(set) var activeJobs: [String: Job] = [:]
    var folderID: String?
    var search = ""
    var error: String?

    private let pageSize = 40
    private var generation = 0

    var folderName: String {
        guard let folderID else { return "全部影片" }
        return folders.first { $0.id == folderID }?.name ?? "資料夾"
    }

    func reload(app: AppModel) async {
        generation += 1
        let current = generation
        isLoading = true
        defer { if current == generation { isLoading = false } }
        do {
            async let folderList = app.client.folders()
            async let page = app.client.videos(search: search, folderID: folderID, offset: 0, limit: pageSize)
            let (loadedFolders, loadedPage) = try await (folderList, page)
            guard current == generation else { return }
            folders = loadedFolders
            videos = loadedPage.videos
            total = loadedPage.total ?? loadedPage.videos.count
            error = nil
            await refreshJobs(app: app)
        } catch {
            guard current == generation else { return }
            self.error = app.message(for: error)
        }
    }

    func loadMore(app: AppModel) async {
        guard !isLoading, videos.count < total else { return }
        let current = generation
        isLoading = true
        defer { isLoading = false }
        do {
            let page = try await app.client.videos(search: search, folderID: folderID, offset: videos.count, limit: pageSize)
            guard current == generation else { return }
            let known = Set(videos.map(\.id))
            videos.append(contentsOf: page.videos.filter { !known.contains($0.id) })
            total = page.total ?? total
        } catch {
            self.error = app.message(for: error)
        }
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
}

struct LibraryView: View {
    @Environment(AppModel.self) private var app
    @Bindable var model: LibraryModel
    @Binding var importPresentation: ImportPresentation?

    var body: some View {
        List {
            if let error = model.error {
                Label(error, systemImage: "exclamationmark.triangle")
                    .foregroundStyle(.red)
            }
            ForEach(model.videos) { video in
                NavigationLink(value: VideoRoute(id: video.id, title: video.displayTitle)) {
                    VideoRow(video: video, job: model.activeJobs[video.id])
                }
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
        .listStyle(.plain)
        .overlay {
            if model.videos.isEmpty && !model.isLoading && model.error == nil {
                if model.search.isEmpty {
                    ContentUnavailableView {
                        Label("尚無影片", systemImage: "film")
                    } description: {
                        Text("點右上角的「＋」貼上影片連結，或在 YouTube、Safari 按「分享」選擇 Vidora。")
                    }
                } else {
                    ContentUnavailableView.search(text: model.search)
                }
            } else if model.videos.isEmpty && model.isLoading {
                ProgressView()
            }
        }
        .navigationTitle(model.folderName)
        .searchable(text: $model.search, prompt: "搜尋標題、檔名或來源網址")
        .refreshable { await model.reload(app: app) }
        .task(id: "\(model.search)|\(model.folderID ?? "")") {
            if !model.search.isEmpty {
                try? await Task.sleep(for: .milliseconds(350))
                if Task.isCancelled { return }
            }
            await model.reload(app: app)
        }
        .task {
            // Keep the "處理中" badges current while anything is running.
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(5))
                if model.activeJobs.isEmpty { continue }
                if await model.refreshJobs(app: app) {
                    await model.reload(app: app)
                }
            }
        }
        .onChange(of: PushManager.shared.foregroundEvent) { _, _ in
            Task { await model.reload(app: app) }
        }
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Menu {
                    Picker("資料夾", selection: $model.folderID) {
                        Text("全部影片").tag(String?.none)
                        ForEach(model.folders) { folder in
                            Text(folder.name).tag(String?.some(folder.id))
                        }
                    }
                } label: {
                    Label("資料夾", systemImage: model.folderID == nil ? "folder" : "folder.fill")
                }
            }
            ToolbarItem(placement: .primaryAction) {
                Button {
                    importPresentation = ImportPresentation(initialURL: "")
                } label: {
                    Label("新增影片", systemImage: "plus")
                }
            }
        }
    }
}

struct VideoRow: View {
    let video: VideoSummary
    let job: Job?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(video.displayTitle)
                .font(.body.weight(.medium))
                .lineLimit(2)
            HStack(spacing: 8) {
                if let duration = video.durationMs, duration > 0 {
                    Label(TimeFormat.clock(duration), systemImage: "clock")
                }
                if let count = video.segmentCount, count > 0 {
                    Label("\(count) 段字幕", systemImage: "captions.bubble")
                } else if !video.hasMedia {
                    Label("尚未下載", systemImage: "arrow.down.circle")
                }
                if let job {
                    Text("\(job.kindLabel)・\(job.statusLabel)")
                        .foregroundStyle(.tint)
                }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            .labelStyle(.titleAndIcon)
        }
        .padding(.vertical, 2)
    }
}
