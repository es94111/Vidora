import Foundation

enum TimeFormat {
    /// "02:03" or "1:02:03".
    static func clock(_ milliseconds: Int) -> String {
        let total = max(0, milliseconds) / 1000
        let hours = total / 3600
        let minutes = (total % 3600) / 60
        let seconds = total % 60
        if hours > 0 {
            return String(format: "%d:%02d:%02d", hours, minutes, seconds)
        }
        return String(format: "%02d:%02d", minutes, seconds)
    }

    /// "02:03.4" — the precision the subtitle time editor works in.
    static func precise(_ milliseconds: Int) -> String {
        let clamped = max(0, milliseconds)
        let tenths = (clamped % 1000) / 100
        return clock(clamped) + "." + String(tenths)
    }
}

enum SharedLink {
    /// The first http(s) link in shared text, e.g. "看這個 https://youtu.be/x".
    static func firstWebURL(in text: String) -> URL? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if let direct = URL(string: trimmed), isWeb(direct) { return direct }
        guard let detector = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue) else {
            return nil
        }
        let range = NSRange(trimmed.startIndex..., in: trimmed)
        for match in detector.matches(in: trimmed, options: [], range: range) {
            if let url = match.url, isWeb(url) { return url }
        }
        return nil
    }

    static func isWeb(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), let host = url.host(), !host.isEmpty else { return false }
        return scheme == "http" || scheme == "https"
    }

    /// A YouTube link to one video inside a playlist (`watch?v=…&list=…`).
    /// Sharing it means "this video", so the import asks for single mode.
    static func isVideoInPlaylist(_ url: URL) -> Bool {
        guard let host = url.host()?.lowercased(), host.contains("youtube.com") || host.contains("youtu.be"),
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
        else { return false }
        let hasList = items.contains { $0.name == "list" && !($0.value ?? "").isEmpty }
        let hasVideo = host.contains("youtu.be") || items.contains { $0.name == "v" && !($0.value ?? "").isEmpty }
        return hasList && hasVideo
    }
}

enum FrameImage {
    /// The bytes of a `data:image/jpeg;base64,…` (or PNG) URL. Anything else —
    /// a remote address, another image type or broken base64 — is nil.
    static func data(fromDataURL text: String, allowPNG: Bool = true) -> Data? {
        let prefixes = allowPNG ? ["data:image/jpeg;base64,", "data:image/png;base64,"] : ["data:image/jpeg;base64,"]
        guard let prefix = prefixes.first(where: text.hasPrefix) else { return nil }
        let encoded = text.dropFirst(prefix.count)
        guard !encoded.isEmpty, let data = Data(base64Encoded: String(encoded)), !data.isEmpty else { return nil }
        return data
    }
}
