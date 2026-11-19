import CryptoKit
import Foundation

/// RFC 7636 proof key: the app keeps the verifier and sends only the S256
/// challenge, so a stolen login code is useless without this app instance.
struct PKCE: Sendable, Equatable {
    let verifier: String
    let challenge: String

    static func generate() -> PKCE {
        var generator = SystemRandomNumberGenerator()
        let bytes = (0..<32).map { _ in UInt8.random(in: .min ... .max, using: &generator) }
        let verifier = Data(bytes).base64URLEncodedString()
        return PKCE(verifier: verifier, challenge: challenge(for: verifier))
    }

    static func challenge(for verifier: String) -> String {
        Data(SHA256.hash(data: Data(verifier.utf8))).base64URLEncodedString()
    }
}

extension Data {
    func base64URLEncodedString() -> String {
        base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}

/// The app side of the server's /auth/mobile/* flow.
enum MobileLogin {
    enum Callback: Equatable, Sendable {
        case code(String)
        case failure(String)
    }

    static func startURL(server: URL, challenge: String) -> URL {
        var components = URLComponents(url: server.appending(path: "auth/mobile/start"), resolvingAgainstBaseURL: false)!
        components.queryItems = [
            URLQueryItem(name: "code_challenge", value: challenge),
            URLQueryItem(name: "code_challenge_method", value: "S256"),
            URLQueryItem(name: "redirect_uri", value: AppConstants.callbackURI),
        ]
        return components.url!
    }

    /// Reads `vidora://auth/callback?code=…` or `?error=…`; nil for anything else.
    static func parse(_ url: URL) -> Callback? {
        guard url.scheme?.lowercased() == AppConstants.callbackScheme,
              url.host()?.lowercased() == "auth", url.path() == "/callback",
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
        else { return nil }
        if let code = items.first(where: { $0.name == "code" })?.value, !code.isEmpty {
            return .code(code)
        }
        let reason = items.first(where: { $0.name == "error" })?.value ?? "failed"
        return .failure(message(for: reason))
    }

    static func message(for reason: String) -> String {
        switch reason {
        case "cancelled": "已取消 Google 登入。"
        case "missing_code": "Google 沒有回傳登入碼，請再試一次。"
        case "not_allowed": "此 Google 帳號尚未獲准使用 Vidora，請聯絡管理員。"
        default: "登入失敗，請稍後再試。"
        }
    }
}
