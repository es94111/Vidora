import SwiftUI

/// What the library home picks out of the videos, and how it says it.
enum LibraryOverview {
    static let resumeLimit = 6

    /// Within the last 1.5 seconds, the same rule the website uses.
    static func isFinished(_ video: VideoSummary) -> Bool {
        guard let duration = video.durationMs, duration > 0 else { return false }
        return duration - video.lastPlayedMs <= 1_500
    }

    /// Started, with something left worth coming back for, latest first.
    static func resumable(_ videos: [VideoSummary]) -> [VideoSummary] {
        let started = videos.filter { video in
            guard video.hasMedia, video.lastPlayedMs >= 5_000, !isFinished(video) else { return false }
            guard let duration = video.durationMs, duration > 0 else { return true }
            let ending = min(60_000, max(15_000, duration / 50))
            return duration - video.lastPlayedMs > ending
        }
        func seen(_ video: VideoSummary) -> String {
            if let played = video.lastPlayedAt, !played.isEmpty { return played }
            return video.createdAt ?? ""
        }
        return Array(started.sorted { seen($0) > seen($1) }.prefix(resumeLimit))
    }

    static func length(_ milliseconds: Int) -> String {
        let seconds = max(0, milliseconds) / 1000
        if seconds < 60 { return "\(seconds) 秒" }
        let minutes = Int((Double(seconds) / 60).rounded())
        if minutes < 60 { return "\(minutes) 分鐘" }
        return minutes % 60 == 0 ? "\(minutes / 60) 小時" : "\(minutes / 60) 小時 \(minutes % 60) 分"
    }

    static func progress(_ video: VideoSummary) -> Double {
        guard let duration = video.durationMs, duration > 0 else { return 0 }
        return isFinished(video) ? 1 : min(1, Double(video.lastPlayedMs) / Double(duration))
    }
}

/// The video's poster frame with its length and how far it was watched. The
/// server makes the frame on first use, so a missing one is asked for again.
struct VideoPoster: View {
    let video: VideoSummary

    @Environment(AppModel.self) private var app
    @Environment(LibraryModel.self) private var library
    @State private var image: UIImage?

    var body: some View {
        Color(.secondarySystemFill)
            .aspectRatio(16 / 9, contentMode: .fit)
            .overlay {
                if let image {
                    Image(uiImage: image).resizable().scaledToFill()
                } else {
                    Image(systemName: video.hasMedia ? "film" : "captions.bubble")
                        .foregroundStyle(.secondary)
                }
            }
            .overlay(alignment: .bottomTrailing) {
                if let duration = video.durationMs, duration > 0 {
                    Text(TimeFormat.clock(duration))
                        .font(.caption2.weight(.medium).monospacedDigit())
                        .foregroundStyle(.white)
                        .padding(.horizontal, 4)
                        .padding(.vertical, 1)
                        .background(.black.opacity(0.75), in: .rect(cornerRadius: 4))
                        .padding(5)
                }
            }
            .overlay(alignment: .bottomLeading) {
                let progress = LibraryOverview.progress(video)
                if progress > 0 {
                    GeometryReader { proxy in
                        Rectangle().fill(Color.accentColor)
                            .frame(width: proxy.size.width * progress, height: 3)
                            .frame(maxHeight: .infinity, alignment: .bottom)
                    }
                }
            }
            .clipShape(.rect(cornerRadius: 8))
            .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(.primary.opacity(0.1)) }
            .accessibilityHidden(true)
            .task(id: video.posterUrl) { await load() }
    }

    private func load() async {
        guard let path = video.posterUrl, !path.isEmpty else {
            image = nil
            return
        }
        let key = path as NSString
        if let known = library.posters.object(forKey: key) {
            image = known
            return
        }
        image = nil
        for delay in [0, 2, 5, 12] {
            if delay > 0 { try? await Task.sleep(for: .seconds(delay)) }
            if Task.isCancelled { return }
            if let data = try? await app.client.backgroundImage(path), let loaded = UIImage(data: data) {
                library.posters.setObject(loaded, forKey: key)
                if !Task.isCancelled { image = loaded }
                return
            }
        }
    }
}

struct ResumeCard: View {
    let video: VideoSummary

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            VideoPoster(video: video)
            Text(video.displayTitle)
                .font(.subheadline.weight(.medium))
                .lineLimit(2)
                .multilineTextAlignment(.leading)
            if let duration = video.durationMs, duration > 0 {
                Text("剩 \(LibraryOverview.length(duration - video.lastPlayedMs))")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .frame(width: 220, alignment: .leading)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }
}

/// One line on where a video stands, the most pressing first.
struct VideoStatusText: View {
    let video: VideoSummary
    let job: Job?
    var showsFolder = false

    var body: some View {
        parts.enumerated().reduce(Text(verbatim: "")) { line, part in
            part.offset == 0 ? part.element : Text("\(line)\(Text(verbatim: " · ").foregroundStyle(.secondary))\(part.element)")
        }
    }

    private var parts: [Text] {
        var parts: [Text] = []
        if let job { parts.append(Text(job.statusLabel).foregroundStyle(.tint)) }
        if !video.hasMedia { parts.append(quiet("尚未下載")) }
        if LibraryOverview.isFinished(video) {
            parts.append(quiet("已看完"))
        } else if video.lastPlayedMs > 0 {
            parts.append(quiet("看到 \(TimeFormat.clock(video.lastPlayedMs))"))
        }
        if video.proofreadingOpen > 0 {
            parts.append(Text("\(video.proofreadingOpen) 處待確認").foregroundStyle(.attention))
        }
        if parts.isEmpty {
            parts.append(quiet((video.segmentCount ?? 0) > 0 ? "\(video.segmentCount ?? 0) 段字幕" : "尚無逐字稿"))
        }
        if showsFolder, let folder = video.folderName, !folder.isEmpty { parts.insert(quiet(folder), at: 0) }
        return parts
    }

    private func quiet(_ text: String) -> Text { Text(text).foregroundStyle(.secondary) }
}
