import Observation
import SwiftUI
import WebKit

/// Picks what the in-app player tries, in order: the WebM copy when this
/// device plays WebM and the copy is ready, then the original upload.
enum PlaybackPlan {
    static func sources(client: APIClient, video: VideoDetail, canPlayWebM: Bool) -> [URL] {
        var urls: [URL] = []
        if canPlayWebM, let playback = video.playback, playback.isReady,
           let webm = playback.webmUrl.flatMap(client.resolve) {
            urls.append(webm)
        }
        if let original = originalURL(client: client, video: video), !urls.contains(original) {
            urls.append(original)
        }
        return urls
    }

    static func originalURL(client: APIClient, video: VideoDetail) -> URL? {
        if let relative = video.playback?.originalUrl, let url = client.resolve(relative) {
            return url
        }
        guard let key = video.mediaKey, !key.isEmpty else { return nil }
        return client.url("/media/\(video.id)", query: [URLQueryItem(name: "v", value: key)])
    }
}

/// Drives the WKWebView video player and mirrors its playback position.
@MainActor
@Observable
final class PlayerController {
    enum State: Equatable {
        case idle
        case loading
        case ready
        case unplayable
    }

    private(set) var state: State = .idle
    private(set) var currentMs = 0
    private(set) var durationMs = 0
    private(set) var isPlaying = false
    private(set) var canPlayWebM = false
    @ObservationIgnored let webView: WKWebView
    @ObservationIgnored private var pageReady = false
    @ObservationIgnored private var pendingSources: [URL]?
    @ObservationIgnored private var handler: MessageProxy?

    init() {
        let configuration = WKWebViewConfiguration()
        configuration.allowsInlineMediaPlayback = true
        configuration.mediaTypesRequiringUserActionForPlayback = []
        configuration.websiteDataStore = .nonPersistent()
        webView = WKWebView(frame: .zero, configuration: configuration)
        webView.isOpaque = false
        webView.backgroundColor = .black
        webView.scrollView.isScrollEnabled = false
        webView.scrollView.contentInsetAdjustmentBehavior = .never
        let proxy = MessageProxy()
        handler = proxy
        configuration.userContentController.add(proxy, name: "vidora")
        proxy.owner = self
    }

    /// Loads the player page on the server's origin, so the session cookie
    /// set here travels with every media request.
    func load(client: APIClient, token: String?) async {
        state = .loading
        pageReady = false
        if let token, let host = client.baseURL.host() {
            var properties: [HTTPCookiePropertyKey: Any] = [
                .name: AppConstants.sessionCookieName, .value: token, .domain: host, .path: "/",
            ]
            if client.baseURL.scheme == "https" { properties[.secure] = "TRUE" }
            if let cookie = HTTPCookie(properties: properties) {
                await webView.configuration.websiteDataStore.httpCookieStore.setCookie(cookie)
            }
        }
        guard let page = Bundle.main.url(forResource: "player", withExtension: "html"),
              let html = try? String(contentsOf: page, encoding: .utf8)
        else {
            state = .unplayable
            return
        }
        webView.loadHTMLString(html, baseURL: client.baseURL)
    }

    func play(sources: [URL], startMs: Int = 0) {
        guard !sources.isEmpty else {
            state = .unplayable
            return
        }
        guard pageReady else {
            pendingSources = sources
            return
        }
        state = .loading
        let list = sources.map(\.absoluteString)
        guard let data = try? JSONSerialization.data(withJSONObject: list),
              let json = String(data: data, encoding: .utf8)
        else { return }
        webView.evaluateJavaScript("window.vidoraPlayer.load(\(json), \(max(0, startMs)))")
    }

    func seek(to milliseconds: Int, play: Bool = true) {
        currentMs = max(0, milliseconds)
        webView.evaluateJavaScript("window.vidoraPlayer.seek(\(currentMs), \(play))")
    }

    func pause() {
        webView.evaluateJavaScript("window.vidoraPlayer.pause()")
    }

    fileprivate func receive(_ body: Any) {
        guard let message = body as? [String: Any], let type = message["type"] as? String else { return }
        switch type {
        case "ready":
            canPlayWebM = message["webm"] as? Bool ?? false
            pageReady = true
            if let pending = pendingSources {
                pendingSources = nil
                play(sources: pending)
            }
        case "time":
            if let ms = (message["ms"] as? NSNumber)?.intValue { currentMs = ms }
        case "duration":
            if let ms = (message["ms"] as? NSNumber)?.intValue { durationMs = ms }
        case "loaded":
            state = .ready
        case "state":
            isPlaying = message["playing"] as? Bool ?? false
        case "unplayable":
            state = .unplayable
            isPlaying = false
        default:
            break
        }
    }
}

/// Breaks the WKUserContentController → handler retain cycle.
@MainActor
private final class MessageProxy: NSObject, WKScriptMessageHandler {
    weak var owner: PlayerController?

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        owner?.receive(message.body)
    }
}

struct PlayerSurface: UIViewRepresentable {
    let controller: PlayerController

    func makeUIView(context: Context) -> WKWebView { controller.webView }

    func updateUIView(_ uiView: WKWebView, context: Context) {}
}
