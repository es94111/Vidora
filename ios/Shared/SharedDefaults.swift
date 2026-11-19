import Foundation

/// Settings both the app and the share extension read, kept in the App Group.
enum SharedDefaults {
    private static var defaults: UserDefaults {
        UserDefaults(suiteName: AppConstants.appGroup) ?? .standard
    }

    private static let serverKey = "serverURL"
    private static let pendingImportKey = "pendingImportURL"

    static var serverURL: URL {
        get {
            if let text = defaults.string(forKey: serverKey), let url = try? ServerAddress.normalize(text) {
                return url
            }
            return AppConstants.defaultServer
        }
        set { defaults.set(newValue.absoluteString, forKey: serverKey) }
    }

    /// A playlist link the share extension could not import on its own; the
    /// app picks it up and lets the person choose the videos.
    static var pendingImportURL: String? {
        get { defaults.string(forKey: pendingImportKey) }
        set {
            if let newValue { defaults.set(newValue, forKey: pendingImportKey) } else { defaults.removeObject(forKey: pendingImportKey) }
        }
    }
}
