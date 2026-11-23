import Observation
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// "Share → Vidora" lets the person choose a single video's resolution.
/// The app handles playlist selection.
final class ShareViewController: UIViewController {
    private let model = ShareModel()

    override func viewDidLoad() {
        super.viewDidLoad()
        let host = UIHostingController(rootView: ShareView(model: model) { [weak self] in
            self?.extensionContext?.completeRequest(returningItems: [], completionHandler: nil)
        })
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
        loadSharedLink()
    }

    private func loadSharedLink() {
        let providers = (extensionContext?.inputItems as? [NSExtensionItem] ?? [])
            .flatMap { $0.attachments ?? [] }
        let urlType = UTType.url.identifier
        let textType = UTType.plainText.identifier
        if let provider = providers.first(where: { $0.hasItemConformingToTypeIdentifier(urlType) }) {
            provider.loadItem(forTypeIdentifier: urlType, options: nil) { [weak self] item, _ in
                let text = Self.text(from: item)
                Task { @MainActor in self?.model.received(text) }
            }
        } else if let provider = providers.first(where: { $0.hasItemConformingToTypeIdentifier(textType) }) {
            provider.loadItem(forTypeIdentifier: textType, options: nil) { [weak self] item, _ in
                let text = Self.text(from: item)
                Task { @MainActor in self?.model.received(text) }
            }
        } else {
            model.received(nil)
        }
    }

    private nonisolated static func text(from item: NSSecureCoding?) -> String? {
        if let url = item as? URL { return url.absoluteString }
        if let text = item as? String { return text }
        if let data = item as? Data { return String(data: data, encoding: .utf8) }
        return nil
    }
}

@MainActor
@Observable
final class ShareModel {
    enum State: Equatable {
        case loading
        case ready(URL)
        case checking
        case choosing(URL)
        case importing
        case done(String)
        case failed(String)
    }

    private(set) var state: State = .loading
    private var resolutionClient: APIClient?

    func received(_ text: String?) {
        guard let text, let url = SharedLink.firstWebURL(in: text) else {
            state = .failed("沒有找到可匯入的影片連結。")
            return
        }
        guard let session = SessionStore.load(), session.server == SharedDefaults.serverURL.absoluteString else {
            state = .failed("請先開啟 Vidora App 登入，再從這裡分享。")
            return
        }
        guard !session.isExpired else {
            state = .failed("登入已過期，請開啟 Vidora App 重新登入。")
            return
        }
        state = .ready(url)
    }

    func beginImport(_ url: URL) async {
        guard case .ready(let readyURL) = state, readyURL == url, let client = sessionClient() else { return }
        if SharedLink.isYouTubePlaylist(url) && !SharedLink.isVideoInPlaylist(url) {
            handOffPlaylist(url)
            return
        }
        state = .checking
        do {
            let config = try await client.config()
            guard state == .checking else { return }
            if config.urlImportResolutionAvailable == true {
                resolutionClient = client
                state = .choosing(url)
                return
            }
        } catch {
            if state == .checking { showError(error) }
            return
        }
        guard sessionMatches(client) else { return }
        state = .importing
        await importLink(url, client: client, resolution: nil)
    }

    func chooseResolution(_ resolution: ImportResolution) async {
        guard case .choosing(let url) = state, let client = resolutionClient else { return }
        resolutionClient = nil
        guard sessionMatches(client) else { return }
        state = .importing
        await importLink(url, client: client, resolution: resolution)
    }

    func backFromResolution() {
        resolutionClient = nil
        if case .choosing(let url) = state { state = .ready(url) }
    }

    func cancel() {
        resolutionClient = nil
        state = .loading
    }

    private func sessionClient() -> APIClient? {
        let server = SharedDefaults.serverURL
        guard let session = SessionStore.load(), session.server == server.absoluteString, !session.isExpired else {
            state = .failed("請先開啟 Vidora App 重新登入。")
            return nil
        }
        return APIClient(baseURL: server, sessionToken: session.token)
    }

    private func sessionMatches(_ client: APIClient) -> Bool {
        guard let session = SessionStore.load(), !session.isExpired,
              SharedDefaults.serverURL == client.baseURL, session.server == client.baseURL.absoluteString,
              session.token == client.sessionToken else {
            state = .failed("伺服器或登入已變更，請重新分享。")
            return false
        }
        return true
    }

    private func importLink(_ url: URL, client: APIClient, resolution: ImportResolution?) async {
        do {
            let result = try await client.importURL(
                url.absoluteString, folderID: nil, language: .automatic,
                singleVideo: SharedLink.isVideoInPlaylist(url), resolution: resolution)
            if result.isPlaylistPreview {
                if let previewID = result.previewId {
                    try? await client.cancelPlaylist(previewID: previewID)
                }
                guard state == .importing else { return }
                handOffPlaylist(url)
            } else if state == .importing {
                guard result.video != nil else { throw APIError.decoding }
                state = .done("已加入 Vidora，正在背景下載與轉錄；完成後會通知你。")
            }
        } catch {
            if state == .importing { showError(error) }
        }
    }

    private func handOffPlaylist(_ url: URL) {
        SharedDefaults.pendingImportURL = url.absoluteString
        state = .done("這是播放清單。請開啟 Vidora App，選擇要匯入的影片。")
    }

    private func showError(_ error: Error) {
        switch (error as? APIError)?.kind {
        case .unauthorized:
            state = .failed("登入已過期，請開啟 Vidora App 重新登入。")
        case .forbidden:
            state = .failed("此帳號沒有工作區權限。")
        default:
            state = .failed(error.localizedDescription)
        }
    }
}

struct ShareView: View {
    let model: ShareModel
    let close: () -> Void

    var body: some View {
        NavigationStack {
            Group {
                if case .choosing = model.state {
                    ImportResolutionPicker(waitsForActiveScene: false) { resolution in
                        Task { await model.chooseResolution(resolution) }
                    }
                } else {
                    summary
                        .navigationTitle("Vidora")
                        .navigationBarTitleDisplayMode(.inline)
                }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") {
                        model.cancel()
                        close()
                    }
                }
                if case .choosing = model.state {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("返回", action: model.backFromResolution)
                    }
                }
            }
        }
    }

    private var summary: some View {
        VStack(spacing: 16) {
            switch model.state {
            case .loading, .choosing:
                ProgressView()
            case .ready(let url):
                Image(systemName: "film.stack").font(.largeTitle).foregroundStyle(.tint)
                Text("匯入到 Vidora").font(.headline)
                Text(url.absoluteString)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                    .multilineTextAlignment(.center)
                Text("伺服器：\(ServerAddress.display(SharedDefaults.serverURL))")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Button {
                    Task { await model.beginImport(url) }
                } label: {
                    Text("匯入").frame(maxWidth: .infinity).padding(.vertical, 4)
                }
                .buttonStyle(.borderedProminent)
            case .checking:
                ProgressView("正在確認伺服器功能…")
            case .importing:
                ProgressView("匯入中…")
            case .done(let message):
                Image(systemName: "checkmark.circle.fill").font(.largeTitle).foregroundStyle(.green)
                Text(message).multilineTextAlignment(.center)
                Button("完成", action: close).buttonStyle(.borderedProminent)
            case .failed(let message):
                Image(systemName: "exclamationmark.triangle.fill").font(.largeTitle).foregroundStyle(.orange)
                Text(message).multilineTextAlignment(.center)
                Button("關閉", action: close).buttonStyle(.bordered)
            }
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
