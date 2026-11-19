import Foundation

/// Identifiers shared by the app, the share extension and the server contract.
enum AppConstants {
    static let appGroup = "group.one.shao.vidora"
    static let defaultServer = URL(string: "https://tt.shao.one")!
    /// The first server release with the iPhone login exchange and push API.
    static let minimumServerVersion = "1.87.0"
    static let callbackScheme = "vidora"
    static let callbackURI = "vidora://auth/callback"
    static let keychainService = "one.shao.vidora.session"
    static let sessionCookieName = "vidora_session"
}
