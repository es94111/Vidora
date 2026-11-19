import Foundation

enum ServerAddressError: LocalizedError, Equatable {
    case empty
    case invalid
    case insecure

    var errorDescription: String? {
        switch self {
        case .empty: "請輸入伺服器網址。"
        case .invalid: "伺服器網址格式不正確。"
        case .insecure: "伺服器必須使用 HTTPS；只有本機開發伺服器可以使用 HTTP。"
        }
    }
}

/// Turns what a person types into the base URL every request is built on.
enum ServerAddress {
    static func normalize(_ input: String) throws -> URL {
        var text = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { throw ServerAddressError.empty }
        if !text.contains("://") {
            text = "https://" + text
        }
        guard var components = URLComponents(string: text),
              let scheme = components.scheme?.lowercased(),
              let host = components.host?.lowercased(), !host.isEmpty,
              scheme == "https" || scheme == "http"
        else { throw ServerAddressError.invalid }
        if scheme == "http" && !isLocalHost(host) {
            throw ServerAddressError.insecure
        }
        components.scheme = scheme
        components.host = host
        components.path = ""
        components.query = nil
        components.fragment = nil
        components.user = nil
        components.password = nil
        guard let url = components.url else { throw ServerAddressError.invalid }
        return url
    }

    static func isLocalHost(_ host: String) -> Bool {
        let host = host.lowercased()
        return host == "localhost" || host == "127.0.0.1" || host == "::1" || host.hasSuffix(".local")
    }

    /// The host shown in the interface, e.g. "tt.shao.one".
    static func display(_ url: URL) -> String {
        guard let host = url.host() else { return url.absoluteString }
        if let port = url.port { return "\(host):\(port)" }
        return host
    }
}

/// A dotted release number such as "1.87.0" (a leading "v" and any suffix
/// after "-" or "+" are ignored).
struct SemanticVersion: Comparable, Sendable, CustomStringConvertible {
    let parts: [Int]

    init?(_ text: String) {
        var core = text.trimmingCharacters(in: .whitespaces)
        if core.hasPrefix("v") || core.hasPrefix("V") { core.removeFirst() }
        if let cut = core.firstIndex(where: { $0 == "-" || $0 == "+" }) { core = String(core[..<cut]) }
        let pieces = core.split(separator: ".", omittingEmptySubsequences: false)
        guard !pieces.isEmpty else { return nil }
        var parts: [Int] = []
        for piece in pieces {
            guard let value = Int(piece), value >= 0 else { return nil }
            parts.append(value)
        }
        self.parts = parts
    }

    var description: String { parts.map(String.init).joined(separator: ".") }

    static func < (lhs: SemanticVersion, rhs: SemanticVersion) -> Bool {
        let count = max(lhs.parts.count, rhs.parts.count)
        for index in 0..<count {
            let left = index < lhs.parts.count ? lhs.parts[index] : 0
            let right = index < rhs.parts.count ? rhs.parts[index] : 0
            if left != right { return left < right }
        }
        return false
    }

    static func == (lhs: SemanticVersion, rhs: SemanticVersion) -> Bool {
        !(lhs < rhs) && !(rhs < lhs)
    }

    /// Whether a server reporting `version` supports this app.
    static func serverSupported(_ version: String) -> Bool {
        guard let current = SemanticVersion(version),
              let minimum = SemanticVersion(AppConstants.minimumServerVersion)
        else { return false }
        return current >= minimum
    }
}
