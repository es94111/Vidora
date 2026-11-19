import Foundation
import Observation
import UIKit
import UserNotifications

/// Notification permission, the APNs token and its registration with the
/// server, plus routing for notification taps.
@MainActor
@Observable
final class PushManager {
    static let shared = PushManager()

    /// A notification that arrived while the app was open.
    struct ForegroundEvent: Equatable {
        let route: PushRoute
        let id = UUID()
    }

    private(set) var deviceToken: String?
    private(set) var authorization: UNAuthorizationStatus = .notDetermined
    private(set) var registered = false
    var openedRoute: PushRoute?
    private(set) var foregroundEvent: ForegroundEvent?
    @ObservationIgnored weak var app: AppModel?

    private static let primerKey = "pushPrimerShown"

    var isAllowed: Bool {
        authorization == .authorized || authorization == .provisional || authorization == .ephemeral
    }

    var statusLabel: String {
        guard app?.config.canPush == true else { return "伺服器未設定推播" }
        switch authorization {
        case .authorized, .provisional, .ephemeral: return registered ? "已開啟" : "已允許（等待註冊）"
        case .denied: return "已關閉"
        default: return "尚未設定"
        }
    }

    /// Whether to explain notifications before the first transcription or
    /// import — only once, and only when the server can actually send them.
    var shouldOfferPrimer: Bool {
        authorization == .notDetermined && app?.config.canPush == true
            && !UserDefaults.standard.bool(forKey: Self.primerKey)
    }

    func markPrimerShown() {
        UserDefaults.standard.set(true, forKey: Self.primerKey)
    }

    func refreshAuthorization() async {
        authorization = await Self.currentStatus()
        if isAllowed {
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    func requestPermission() async {
        markPrimerShown()
        _ = await Self.requestAlerts()
        await refreshAuthorization()
    }

    func didRegister(token: String) {
        deviceToken = token
        Task { await syncRegistration() }
    }

    func didFailToRegister() {
        registered = false
    }

    /// Registers this phone for the signed-in account. Called on every launch
    /// and sign-in, so the server always has the current token and session.
    func syncRegistration() async {
        await refreshAuthorization()
        guard let app, app.phase == .signedIn, app.config.canPush, isAllowed, let deviceToken else { return }
        do {
            try await app.client.registerPushDevice(token: deviceToken, environment: PushEnvironment.current)
            registered = true
        } catch {
            registered = false
        }
    }

    func unregister(using client: APIClient) async {
        guard let deviceToken, registered else { return }
        try? await client.unregisterPushDevice(token: deviceToken)
        registered = false
    }

    func receivedInForeground(_ route: PushRoute?) {
        guard let route else { return }
        foregroundEvent = ForegroundEvent(route: route)
    }

    func open(_ route: PushRoute?) {
        guard let route else { return }
        openedRoute = route
    }

    private nonisolated static func currentStatus() async -> UNAuthorizationStatus {
        await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
    }

    private nonisolated static func requestAlerts() async -> Bool {
        (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
    }
}
