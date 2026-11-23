import Foundation

enum PlaybackSaveResult: Equatable, Sendable {
    case saved, retry, stop
}

/// Serializes writes for each file within one signed-in server connection.
@MainActor
final class PlaybackProgressWriter {
    private struct Key: Hashable {
        let client: ObjectIdentifier
        let videoID: String
        let mediaKey: String
    }

    private struct Write {
        var positionMs: Int
        let task: Task<PlaybackSaveResult, Never>
    }

    private var writes: [Key: Write] = [:]

    func save(client: APIClient, videoID: String, mediaKey: String, positionMs: Int) -> Task<PlaybackSaveResult, Never> {
        let key = Key(client: ObjectIdentifier(client), videoID: videoID, mediaKey: mediaKey)
        if let task = writes[key]?.task {
            writes[key]?.positionMs = positionMs
            return task
        }
        let task = Task { await writeLatest(key: key, client: client) }
        writes[key] = Write(positionMs: positionMs, task: task)
        return task
    }

    func waitFor(videoID: String, client: APIClient) async {
        let active = writes.filter { $0.key.videoID == videoID && $0.key.client == ObjectIdentifier(client) }
        for write in active.values { _ = await write.task.value }
    }

    private func writeLatest(key: Key, client: APIClient) async -> PlaybackSaveResult {
        defer { writes[key] = nil }
        while let position = writes[key]?.positionMs {
            let result: PlaybackSaveResult
            do {
                try await client.savePlaybackPosition(videoID: key.videoID, mediaKey: key.mediaKey, positionMs: position)
                result = .saved
            } catch let error as APIError where (400..<500).contains(error.status)
                && error.status != 408 && error.status != 429 {
                return .stop
            } catch {
                result = .retry
            }
            if writes[key]?.positionMs == position { return result }
        }
        return .stop
    }
}

/// Stores only user-driven positions reported by the media element.
@MainActor
final class PlaybackProgressSession {
    private let save: (Int) -> Task<PlaybackSaveResult, Never>
    private var positionMs: Int?
    private var offeredMs: Int?
    private var retry = false
    private var disabled = false
    private var timer: Task<Void, Never>?
    private var pending: Task<Void, Never>?
    var isVisible = true

    init(save: @escaping (Int) -> Task<PlaybackSaveResult, Never>) {
        self.save = save
    }

    func update(position: Int?, checkpoint: Bool) {
        if let position { positionMs = position }
        if checkpoint {
            flush()
        } else if positionMs != offeredMs {
            schedule()
        }
    }

    @discardableResult
    func flush() -> Task<Void, Never>? {
        timer?.cancel()
        timer = nil
        guard !disabled, let positionMs, positionMs != offeredMs || retry else { return pending }
        offeredMs = positionMs
        retry = false
        let write = save(positionMs)
        let observer = Task { [weak self] in
            let result = await write.value
            guard let self, offeredMs == positionMs else { return }
            pending = nil
            disabled = result == .stop
            retry = result == .retry
            if retry { schedule() }
        }
        pending = observer
        return observer
    }

    private func schedule() {
        guard isVisible, !disabled, timer == nil else { return }
        timer = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(5)) } catch { return }
            self?.flush()
        }
    }
}
