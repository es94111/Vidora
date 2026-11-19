import SwiftUI

struct JobsView: View {
    @Environment(AppModel.self) private var app
    @State private var jobs: [Job] = []
    @State private var error: String?
    @State private var loaded = false

    var body: some View {
        List {
            if let error {
                Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
            }
            ForEach(jobs) { job in
                NavigationLink(value: VideoRoute(id: job.videoId, title: job.videoTitle ?? "")) {
                    JobRow(job: job)
                }
                .swipeActions(edge: .trailing) {
                    if job.isActive {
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
                await load()
            }
        }
    }

    private func load() async {
        do {
            jobs = try await app.client.jobs(activeOnly: false)
            error = nil
        } catch {
            self.error = app.message(for: error)
        }
        loaded = true
    }

    private func perform(_ action: JobAction, _ job: Job) async {
        do {
            try await app.client.perform(action, jobID: job.id)
            await load()
        } catch {
            self.error = app.message(for: error)
        }
    }
}

struct JobRow: View {
    let job: Job

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(job.videoTitle?.isEmpty == false ? job.videoTitle! : "影片")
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
