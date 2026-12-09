import SwiftUI

struct JobsView: View {
    @Environment(AppModel.self) private var app
    @State private var jobs: [Job] = []
    @State private var error: String?
    @State private var loaded = false
    @State private var pending: [String: String] = [:]
    @State private var actionError: String?
    @State private var loadGeneration = 0

    var body: some View {
        List {
            if let error = actionError ?? error {
                Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
            }
            ForEach(jobs) { job in
                NavigationLink(value: VideoRoute(id: job.videoId, title: job.displayVideoTitle)) {
                    VStack(alignment: .leading) {
                        JobRow(job: job)
                        if let message = pending[job.id] {
                            ProgressView(message).font(.caption)
                        }
                    }
                }
                .swipeActions(edge: .trailing) {
                    if pending[job.id] != nil {
                        EmptyView()
                    } else if job.isActive {
                        Button("取消", role: .destructive) { Task { await perform(.cancel, job) } }
                    } else if job.status == "failed" || job.status == "cancelled" {
                        Button("重試") { Task { await perform(.retry, job) } }
                            .tint(.accentColor)
                    }
                }
            }
        }
        .overlay {
            if loaded && jobs.isEmpty && error == nil {
                ContentUnavailableView("沒有背景工作", systemImage: "checkmark.circle",
                                       description: Text("下載、轉錄、翻譯等工作會顯示在這裡。"))
            } else if !loaded {
                ProgressView()
            }
        }
        .navigationTitle("工作")
        .refreshable { await load() }
        .task {
            await load()
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(jobs.contains(where: \.isActive) ? 3 : 15))
                if !Task.isCancelled { await load() }
            }
        }
    }

    private func load() async {
        loadGeneration += 1
        let request = loadGeneration
        let client = app.client
        do {
            let fetched = try await client.jobs(activeOnly: false)
            guard request == loadGeneration, client === app.client, !Task.isCancelled else { return }
            jobs = fetched
            error = nil
        } catch {
            guard request == loadGeneration, client === app.client, !Task.isCancelled else { return }
            self.error = app.message(for: error)
        }
        loaded = true
    }

    private func perform(_ action: JobAction, _ job: Job) async {
        guard pending[job.id] == nil else { return }
        let client = app.client
        pending[job.id] = action == .cancel ? "正在送出取消…" : "正在重試…"
        actionError = nil
        defer { pending[job.id] = nil }
        do {
            try await client.perform(action, jobID: job.id)
            guard client === app.client else { return }
            await load()
        } catch {
            if client === app.client { actionError = app.message(for: error) }
        }
    }
}

struct JobRow: View {
    let job: Job

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(job.displayVideoTitle)
                .font(.body.weight(.medium))
                .lineLimit(2)
            HStack(spacing: 6) {
                Image(systemName: icon).foregroundStyle(color)
                Text("\(job.kindLabel)・\(job.statusLabel)")
            }
            .font(.caption)
            if job.isActive {
                ProgressView(value: Double(job.progress), total: 100)
                if let step = job.step, !step.isEmpty {
                    Text(step).font(.caption2).foregroundStyle(.secondary)
                }
            } else if let error = job.error, job.status == "failed" {
                Text(error).font(.caption2).foregroundStyle(.red).lineLimit(3)
            }
        }
        .padding(.vertical, 2)
    }

    private var icon: String {
        switch job.status {
        case "completed": "checkmark.circle.fill"
        case "failed": "xmark.octagon.fill"
        case "cancelled": "slash.circle"
        case "running": "arrow.triangle.2.circlepath"
        default: "clock"
        }
    }

    private var color: Color {
        switch job.status {
        case "completed": .green
        case "failed": .red
        case "running": .accentColor
        default: .secondary
        }
    }
}
