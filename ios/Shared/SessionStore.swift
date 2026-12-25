import Foundation
import Security

/// One signed-in session: the server it belongs to and the token sent as the
/// vidora_session cookie.
struct StoredSession: Codable, Sendable, Equatable {
    let server: String
    let token: String
    let email: String
    let expiresAt: Date

    var isExpired: Bool { expiresAt <= Date() }
}

/// The session lives in the Keychain, shared with the share extension through
/// the App Group access group.
enum SessionStore {
    private static let account = "session"

    private static func query(accessGroup: Bool) -> [String: Any] {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: AppConstants.keychainService,
            kSecAttrAccount as String: account,
        ]
        if accessGroup {
            query[kSecAttrAccessGroup as String] = AppConstants.appGroup
        }
        return query
    }

    static func load() -> StoredSession? {
        for useGroup in [true, false] {
            var request = query(accessGroup: useGroup)
            request[kSecReturnData as String] = true
            request[kSecMatchLimit as String] = kSecMatchLimitOne
            var item: CFTypeRef?
            if SecItemCopyMatching(request as CFDictionary, &item) == errSecSuccess,
               let data = item as? Data,
               let session = try? JSONDecoder().decode(StoredSession.self, from: data) {
                return session
            }
        }
        return nil
    }

    static func save(_ session: StoredSession) throws {
        let data = try JSONEncoder().encode(session)
        clear()
        var lastStatus = errSecSuccess
        // Prefer the shared group; a build without the entitlement (some
        // simulator runs) falls back to the app's own keychain.
        for useGroup in [true, false] {
            var item = query(accessGroup: useGroup)
            item[kSecValueData as String] = data
            // Keep background access after first unlock, but never migrate this login to another device.
            item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            lastStatus = SecItemAdd(item as CFDictionary, nil)
            if lastStatus == errSecSuccess { return }
            if lastStatus != errSecMissingEntitlement { break }
        }
        throw NSError(domain: NSOSStatusErrorDomain, code: Int(lastStatus))
    }

    static func clear() {
        SecItemDelete(query(accessGroup: true) as CFDictionary)
        SecItemDelete(query(accessGroup: false) as CFDictionary)
    }
}
