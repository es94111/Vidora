import Observation
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// "Share → Vidora" from YouTube, Safari or any app that shares a link: one
/// video is imported straight away; a playlist is handed to the app so the
/// person can choose which videos to import.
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
        case importing
        case done(String)
        case failed(String)
    }

    private(set) var state: State = .loading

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

    func importLink(_ url: URL) async {
        guard let session = SessionStore.load() else {
            state = .failed("請先開啟 Vidora App 登入。")
            return
        }
        state = .importing
        let client = APIClient(baseURL: SharedDefaults.serverURL, sessionToken: session.token)
        do {
            let result = try await client.importURL(
                url.absoluteString, folderID: nil, language: .automatic, singleVideo: SharedLink.isVideoInPlaylist(url))
            if result.isPlaylistPreview {
                if let previewID = result.previewId {
                    try? await client.cancelPlaylist(previewID: previewID)
                }
                SharedDefaults.pendingImportURL = url.absoluteString
                state = .done("這是播放清單。請開啟 Vidora App，選擇要匯入的影片。")
            } else {
                state = .done("已加入 Vidora，正在背景下載與轉錄；完成後會通知你。")
            }
        } catch let error as APIError {
            switch error.kind {
            case .unauthorized:
                state = .failed("登入已過期，請開啟 Vidora App 重新登入。")
            case .forbidden:
                state = .failed("此帳號沒有工作區權限。")
            default:
                state = .failed(error.message)
            }
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct ShareView: View {
    let model: ShareModel
    let close: () -> Void

    var body: some View {
        NavigationStack {
            VStack(spacing: 16) {
                switch model.state {
                case .loading:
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
                        Task { await model.importLink(url) }
                    } label: {
                        Text("匯入").frame(maxWidth: .infinity).padding(.vertical, 4)
                    }
                    .buttonStyle(.borderedProminent)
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
            .navigationTitle("Vidora")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", action: close)
                }
            }
        }
    }
}
