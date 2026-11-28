import AuthenticationServices
import Foundation
import Observation

/// Who is signed in to which server, and what that server can do.
@MainActor
@Observable
final class AppModel {
    enum Phase: Equatable {
        case launching
        case signedOut
        case signedIn
        case forbidden(String)
        case unreachable(String)
    }

    private(set) var phase: Phase = .launching
    private(set) var serverURL: URL
    private(set) var session: StoredSession?
    private(set) var authEnabled = true
    private(set) var config = AppConfig()
    private(set) var serverVersion: String?
    private(set) var languages: [Language] = []
    private(set) var client: APIClient
    let playbackProgress = PlaybackProgressWriter()
    private(set) var isSigningIn = false
    private(set) var isChangingServer = false
    var signInError: String?

    init() {
        let server = SharedDefaults.serverURL
        let stored = SessionStore.load()
        let usable = stored.flatMap { $0.server == server.absoluteString && !$0.isExpired ? $0 : nil }
        serverURL = server
        session = usable
        client = APIClient(baseURL: server, sessionToken: usable?.token)
    }

    var accountLabel: String {
        if !authEnabled { return "本機模式（伺服器未啟用登入）" }
        return session?.email ?? "未登入"
    }

    var canSignIn: Bool {
        phase == .signedOut && !isSigningIn && !isChangingServer
    }

    var canChangeServer: Bool {
        phase != .launching && !isSigningIn && !isChangingServer
    }

    var sessionExpiresAt: Date? {
        guard authEnabled, phase != .launching, phase != .signedOut else { return nil }
        return session?.expiresAt
    }

    // MARK: Startup

    func bootstrap() async {
        phase = .launching
        do {
            try await checkServerVersion(using: client)
            let info = try await client.sessionInfo()
            authEnabled = info.authEnabled
            if !info.authEnabled {
                session = nil
                client = APIClient(baseURL: serverURL, sessionToken: nil)
                await finishSignIn()
            } else if info.authenticated == true, session != nil {
                await finishSignIn()
            } else {
                dropSession()
                phase = .signedOut
            }
        } catch let error as VersionError {
            dropSession()
            signInError = error.message
            phase = .signedOut
        } catch let error as APIError {
            phase = .unreachable(error.message)
        } catch {
            phase = .unreachable(error.localizedDescription)
        }
    }

    func retryConnection() async {
        guard case .unreachable = phase, !isChangingServer else { return }
        await bootstrap()
    }

    /// The app needs the mobile login exchange and push API (1.87.0+).
    struct VersionError: Error {
        let message: String
    }

    private func checkServerVersion(using client: APIClient) async throws {
        let version = try await client.appVersion().version
        serverVersion = version
        guard SemanticVersion.serverSupported(version) else {
            throw VersionError(message: "伺服器版本 \(version) 過舊，請先將 Vidora 升級到 \(AppConstants.minimumServerVersion) 以上。")
        }
    }

    private func finishSignIn() async {
        let connectingClient = client
        let workspaceConfig: AppConfig
        do {
            workspaceConfig = try await connectingClient.config()
        } catch {
            guard client === connectingClient else { return }
            let apiError = error as? APIError
            switch apiError?.kind {
            case .unauthorized where authEnabled && session != nil:
                expireSession()
            case .forbidden:
                phase = .forbidden("此帳號沒有工作區權限。請聯絡管理員，或改用其他 Google 帳號登入。")
            default:
                phase = .unreachable(apiError?.message ?? error.localizedDescription)
            }
            return
        }
        guard client === connectingClient else { return }
        if authEnabled, session?.isExpired == true {
            expireSession()
            return
        }
        config = workspaceConfig
        signInError = nil
        phase = .signedIn
        let supportedLanguages = (try? await connectingClient.languages()) ?? []
        guard client === connectingClient else { return }
        languages = supportedLanguages
        await PushManager.shared.syncRegistration()
    }

    // MARK: Sign in and out

    /// Runs the system-browser Google login and trades the returned code for
    /// this app's own session.
    func signIn(authenticate: (URL, String) async throws -> URL) async {
        guard canSignIn else { return }
        signInError = nil
        isSigningIn = true
        defer { isSigningIn = false }
        let anonymous = APIClient(baseURL: serverURL, sessionToken: nil)
        do {
            try await checkServerVersion(using: anonymous)
            let pkce = PKCE.generate()
            let callback = try await authenticate(
                MobileLogin.startURL(server: serverURL, challenge: pkce.challenge), AppConstants.callbackScheme)
            switch MobileLogin.parse(callback) {
            case .code(let code):
                let token = try await anonymous.exchangeMobileCode(code, verifier: pkce.verifier)
                let stored = StoredSession(
                    server: serverURL.absoluteString, token: token.sessionToken, email: token.email,
                    expiresAt: Date(timeIntervalSince1970: TimeInterval(token.expiresAt)))
                try? SessionStore.save(stored)
                session = stored
                authEnabled = true
                client = APIClient(baseURL: serverURL, sessionToken: stored.token)
                await finishSignIn()
            case .failure(let message):
                signInError = message
            case nil:
                signInError = MobileLogin.message(for: "failed")
            }
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            return
        } catch let error as VersionError {
            signInError = error.message
        } catch {
            signInError = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    /// Signs this phone out: its push registration goes first, then the
    /// session itself (or every session of the account).
    func signOut(everywhere: Bool = false) async {
        await PushManager.shared.unregister(using: client)
        if authEnabled, session != nil {
            try? await client.logout(everywhere: everywhere)
        }
        dropSession()
        config = AppConfig()
        phase = authEnabled ? .signedOut : .launching
        if !authEnabled { await bootstrap() }
    }

    func changeServer(to input: String) async throws {
        guard canChangeServer else {
            throw APIError(kind: .unavailable, status: 0, message: "正在連線，請稍後再試。")
        }
        isChangingServer = true
        defer { isChangingServer = false }
        let url = try ServerAddress.normalize(input)
        let probe = APIClient(baseURL: url, sessionToken: nil)
        do {
            try await checkServerVersion(using: probe)
        } catch let error as VersionError {
            throw APIError(kind: .invalidRequest, status: 0, message: error.message)
        }
        if url != serverURL {
            await PushManager.shared.unregister(using: client)
            if authEnabled, session != nil { try? await client.logout(everywhere: false) }
            dropSession()
        }
        SharedDefaults.serverURL = url
        serverURL = url
        signInError = nil
        client = APIClient(baseURL: url, sessionToken: session?.token)
        await bootstrap()
    }

    private func dropSession() {
        SessionStore.clear()
        session = nil
        client = APIClient(baseURL: serverURL, sessionToken: nil)
    }

    /// A 401 ends the app's current sign-in session.
    func expireSession() {
        guard authEnabled, session != nil else { return }
        dropSession()
        signInError = "登入已過期，請重新登入。"
        phase = .signedOut
    }

    /// The message to show for a failed request, signing out on a 401.
    func message(for error: Error) -> String? {
        if error is CancellationError { return nil }
        if let api = error as? APIError {
            if api.kind == .unauthorized && authEnabled {
                expireSession()
            }
            return api.message
        }
        return error.localizedDescription
    }

    func expireSessionIfNeeded() {
        if let expiresAt = sessionExpiresAt, expiresAt <= Date() {
            expireSession()
        }
    }
}
