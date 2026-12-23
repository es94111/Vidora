import AuthenticationServices
import SwiftUI

struct VideoRoute: Hashable {
    let id: String
    let title: String
    /// Opened from "等你確認": start with the first question.
    var review = false
}

struct RootView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        Group {
            switch (app.phase, app.session) {
            case (.signedOut, _), (.launching, nil), (.unreachable, nil):
                GuestHomeView()
            case (.launching, _):
                ProgressView("正在連線到 \(ServerAddress.display(app.serverURL))…")
            case (.signedIn, _):
                MainTabs()
            case (.forbidden(let message), _):
                ProblemView(title: "沒有工作區權限", systemImage: "person.crop.circle.badge.xmark",
                            message: message, showReviews: true, retry: nil)
            case (.unreachable(let message), _):
                ProblemView(title: "無法連線", systemImage: "wifi.exclamationmark", message: message) {
                    await app.retryConnection()
                }
            }
        }
        .task { await app.bootstrap() }
        .task(id: app.sessionExpiresAt) {
            guard let expiresAt = app.sessionExpiresAt else { return }
            do {
                try await Task.sleep(for: .seconds(max(0, expiresAt.timeIntervalSinceNow)))
            } catch {
                return
            }
            app.expireSessionIfNeeded()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { app.expireSessionIfNeeded() }
        }
    }
}

struct VidoraMark: View {
    var size: CGFloat = 88

    var body: some View {
        RoundedRectangle(cornerRadius: size * 0.25, style: .continuous)
            .fill(Color(red: 8 / 255, green: 118 / 255, blue: 124 / 255))
            .frame(width: size, height: size)
            .overlay {
                Path { path in
                    path.move(to: CGPoint(x: 0.25, y: 0.31))
                    path.addLine(to: CGPoint(x: 0.44, y: 0.68))
                    path.addLine(to: CGPoint(x: 0.75, y: 0.25))
                }
                .applying(CGAffineTransform(scaleX: size, y: size))
                .stroke(.white, style: StrokeStyle(lineWidth: size * 0.11, lineCap: .round, lineJoin: .round))
            }
            .accessibilityHidden(true)
    }
}

struct LoginView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.webAuthenticationSession) private var webAuthenticationSession
    @State private var showServer = false

    var body: some View {
        ScrollView {
            VStack(spacing: 20) {
                VidoraMark()
                Text("Vidora").font(.largeTitle.bold())
                Text("以逐字稿為主的影片學習工作區")
                    .foregroundStyle(.secondary)

                connectionStatus

                Button {
                    Task {
                        await app.signIn { url, scheme in
                            try await webAuthenticationSession.authenticate(
                                using: url, callback: .customScheme(scheme),
                                preferredBrowserSession: .shared, additionalHeaderFields: [:])
                        }
                    }
                } label: {
                    HStack {
                        if app.isSigningIn { ProgressView().tint(.white) }
                        Text(app.isSigningIn ? "登入中…" : "使用 Google 登入")
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 6)
                }
                .prominentButton()
                .disabled(!app.canSignIn)

                Button("伺服器：\(ServerAddress.display(app.serverURL))") { showServer = true }
                    .disabled(app.isSigningIn)
                    .font(.footnote)
            }
            .multilineTextAlignment(.center)
            .padding(.horizontal, 32)
            .padding(.vertical, 24)
            .frame(maxWidth: 440)
            .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.center, for: .alignment)
        .sheet(isPresented: $showServer) { ServerSheet() }
    }

    @ViewBuilder
    private var connectionStatus: some View {
        switch app.phase {
        case .launching:
            ProgressView("正在連線到 \(ServerAddress.display(app.serverURL))…")
        case .unreachable(let message):
            errorLabel(message)
            Button("重試") { Task { await app.retryConnection() } }
                .disabled(app.isChangingServer)
        default:
            if let error = app.signInError { errorLabel(error) }
        }
    }

    private func errorLabel(_ message: String) -> some View {
        Label(message, systemImage: "exclamationmark.triangle.fill")
            .font(.callout)
            .foregroundStyle(.red)
    }
}

struct ServerSheet: View {
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var address = ""
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("t.shao.one", text: $address)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                } header: {
                    Text("Vidora 伺服器網址")
                } footer: {
                    Text("需為 Vidora \(AppConstants.minimumServerVersion) 以上並使用 HTTPS。變更伺服器會登出目前帳號。")
                }
                Section {
                    Button("改回預設（\(ServerAddress.display(AppConstants.defaultServer))）") {
                        address = AppConstants.defaultServer.absoluteString
                    }
                }
                if let error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("伺服器")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(app.isChangingServer)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(app.isChangingServer ? "檢查中…" : "儲存") {
                        Task {
                            do {
                                try await app.changeServer(to: address)
                                dismiss()
                            } catch {
                                self.error = error.localizedDescription
                            }
                        }
                    }
                    .disabled(!app.canChangeServer || address.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
            .onAppear { address = app.serverURL.absoluteString }
        }
        .interactiveDismissDisabled(app.isChangingServer)
    }
}

struct ProblemView: View {
    @Environment(AppModel.self) private var app
    let title: String
    let systemImage: String
    let message: String
    var showReviews = false
    let retry: (() async -> Void)?
    @State private var showServer = false

    var body: some View {
        ContentUnavailableView {
            Label(title, systemImage: systemImage)
        } description: {
            Text(message)
        } actions: {
            if let retry {
                Button("重試") { Task { await retry() } }
                    .prominentButton()
            }
            if showReviews { AskPromptReviewEntry() }
            if app.authEnabled && app.session != nil {
                Button("登出") { Task { await app.signOut() } }
            }
            Button("變更伺服器") { showServer = true }
        }
        .sheet(isPresented: $showServer) { ServerSheet() }
    }
}

struct ImportPresentation: Identifiable {
    let id = UUID()
    let initialURL: String
    /// The folder the sheet was opened from, preselected for the import.
    var folderID: String? = nil
}

struct MainTabs: View {
    enum TabID: Hashable { case library, jobs, settings }

    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @State private var tab: TabID = .library
    @State private var libraryPath: [LibraryRoute] = []
    @State private var jobsPath: [VideoRoute] = []
    @State private var importPresentation: ImportPresentation?
    @State private var library = LibraryModel()

    var body: some View {
        TabView(selection: $tab) {
            Tab("影片庫", systemImage: "play.rectangle.on.rectangle", value: TabID.library) {
                NavigationStack(path: $libraryPath) {
                    LibraryView(importPresentation: $importPresentation)
                        .navigationDestination(for: LibraryRoute.self) { route in
                            switch route {
                            case .videos(let scope):
                                FolderVideosView(scope: scope, importPresentation: $importPresentation)
                            case .video(let video):
                                VideoView(route: video)
                            }
                        }
                }
                .libraryToasts()
            }
            Tab("工作", systemImage: "list.bullet.rectangle", value: TabID.jobs) {
                NavigationStack(path: $jobsPath) {
                    JobsView()
                        .navigationDestination(for: VideoRoute.self) { VideoView(route: $0) }
                }
                .libraryToasts()
            }
            Tab("設定", systemImage: "gearshape", value: TabID.settings) {
                NavigationStack { SettingsView() }
            }
        }
        .environment(library)
        .sheet(item: $importPresentation) { presentation in
            ImportView(initialURL: presentation.initialURL, folders: library.activeFolders,
                       initialFolderID: presentation.folderID) { outcome in
                switch outcome {
                case .video(let route):
                    tab = .library
                    libraryPath.append(.video(route))
                case .audio(let route, let notice):
                    tab = .library
                    libraryPath.append(.video(route))
                    library.notice = notice
                case .playlist:
                    tab = .library
                }
                Task { await library.changed(app: app) }
            }
        }
        .onChange(of: PushManager.shared.openedRoute) { _, route in
            guard let route else { return }
            PushManager.shared.openedRoute = nil
            tab = .library
            libraryPath = [.video(VideoRoute(id: route.videoID, title: ""))]
        }
        .onChange(of: PushManager.shared.foregroundEvent) { _, _ in
            Task { await library.changed(app: app) }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { pickUpSharedLink() }
        }
        .task {
            pickUpSharedLink()
            if let route = PushManager.shared.openedRoute {
                PushManager.shared.openedRoute = nil
                libraryPath = [.video(VideoRoute(id: route.videoID, title: ""))]
            }
        }
        .task { await library.watchJobs(app: app) }
    }

    /// A playlist shared from another app waits in the App Group until the
    /// app opens and the person picks which videos to import.
    private func pickUpSharedLink() {
        guard importPresentation == nil, let pending = SharedDefaults.pendingImportURL else { return }
        SharedDefaults.pendingImportURL = nil
        tab = .library
        importPresentation = ImportPresentation(initialURL: pending)
    }
}

extension View {
    /// The main action of a screen. White on the lighter accent of dark mode is hard to read.
    func prominentButton() -> some View {
        buttonStyle(.borderedProminent).tint(.accentFill)
    }
}
