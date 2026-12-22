import Observation
import SwiftUI
import WebKit

/// Picks what the in-app player tries, in order: the server's playback copy
/// when it is ready and this device plays it — always for the MP4 copy of
/// server 1.91.0, only with WebM support for an older server's WebM copy —
/// then the original upload. An original the server marks as directly
/// playable (an H.264/AAC MP4) is the only source: it plays as it is and has
/// no copy.
enum PlaybackPlan {
    static func sources(client: APIClient, video: VideoDetail, canPlayWebM: Bool) -> [URL] {
        if video.playback?.isDirect == true, let original = originalURL(client: client, video: video) {
            return [original]
        }
        var urls: [URL] = []
        if let playback = video.playback, playback.isReady, playback.copyPlayable(canPlayWebM: canPlayWebM),
           let copy = playback.webmUrl.flatMap(client.resolve) {
            urls.append(copy)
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

/// One video frame taken for an Ask AI question.
struct CapturedFrame: Sendable {
    let dataURL: String
    let image: Data
    let ms: Int
}

enum FrameCaptureError: Error {
    case unavailable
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
    @ObservationIgnored var onProgress: ((Int?, Bool) -> Void)?
    @ObservationIgnored private var pageReady = false
    @ObservationIgnored private var pendingPlayback: (sources: [URL], startMs: Int?)?
    @ObservationIgnored private var captions: [CaptionCue]?
    @ObservationIgnored private var sentCaptions: [CaptionCue]?
    @ObservationIgnored private var handler: MessageProxy?
    /// Where a single sentence being listened to ends.
    @ObservationIgnored private var clipEndMs: Int?

    @ObservationIgnored lazy var webView: WKWebView = {
        let configuration = WKWebViewConfiguration()
        configuration.allowsInlineMediaPlayback = true
        configuration.mediaTypesRequiringUserActionForPlayback = []
        configuration.websiteDataStore = .nonPersistent()
        let webView = WKWebView(frame: .zero, configuration: configuration)
        webView.isOpaque = false
        webView.backgroundColor = .black
        webView.scrollView.isScrollEnabled = false
        webView.scrollView.contentInsetAdjustmentBehavior = .never
        let proxy = MessageProxy()
        handler = proxy
        configuration.userContentController.add(proxy, name: "vidora")
        proxy.owner = self
        return webView
    }()

    /// Loads the player page on the server's origin, so the session cookie
    /// set here travels with every media request.
    func load(client: APIClient, token: String?) async {
        state = .loading
        pageReady = false
        sentCaptions = nil
        if let token, let host = client.baseURL.host() {
            var properties: [HTTPCookiePropertyKey: Any] = [
                .name: AppConstants.sessionCookieName, .value: token, .domain: host, .path: "/",
            ]
            if client.baseURL.scheme == "https" { properties[.secure] = "TRUE" }
            if let cookie = HTTPCookie(properties: properties) {
                await webView.configuration.websiteDataStore.httpCookieStore.setCookie(cookie)
            }
        }
        guard !Task.isCancelled else { return }
        guard let page = Bundle.main.url(forResource: "player", withExtension: "html"),
              let html = try? String(contentsOf: page, encoding: .utf8)
        else {
            state = .unplayable
            return
        }
        webView.loadHTMLString(html, baseURL: client.baseURL)
    }

    /// A nil start keeps the playhead when a compatible copy replaces a source.
    func play(sources: [URL], startMs: Int? = 0) {
        guard !sources.isEmpty else {
            state = .unplayable
            return
        }
        guard pageReady else {
            pendingPlayback = (sources, startMs)
            return
        }
        state = .loading
        let list = sources.map(\.absoluteString)
        guard let data = try? JSONSerialization.data(withJSONObject: list),
              let json = String(data: data, encoding: .utf8)
        else { return }
        let start = startMs.map { String(max(0, $0)) } ?? "null"
        webView.evaluateJavaScript("window.vidoraPlayer.load(\(json), \(start))")
    }

    /// Plays one sentence with a little room around it, then stops.
    func playClip(startMs: Int, endMs: Int) {
        seek(to: startMs - 400)
        clipEndMs = endMs + 400
    }

    func seek(to milliseconds: Int, play: Bool = true) {
        clipEndMs = nil
        currentMs = max(0, milliseconds)
        guard pageReady else { return }
        webView.evaluateJavaScript("window.vidoraPlayer.seek(\(currentMs), \(play))")
    }

    func pause() {
        guard pageReady else { return }
        webView.evaluateJavaScript("window.vidoraPlayer.pause()")
    }

    func resume() {
        webView.evaluateJavaScript("window.vidoraPlayer.resume()")
    }

    func setRate(_ rate: Double) {
        guard rate.isFinite, (0.5...3).contains(rate) else { return }
        webView.evaluateJavaScript("window.vidoraPlayer.rate(\(rate))")
    }

    /// Replaces the cues of the native text track. Cues set before the
    /// player page is ready are sent once it is.
    func setCaptions(_ cues: [CaptionCue]) {
        captions = cues
        guard pageReady, cues != sentCaptions else { return }
        sendCaptions()
    }

    private func sendCaptions() {
        guard let captions else { return }
        let list: [[String: Any]] = captions.map { ["start": $0.startMs, "end": $0.endMs, "text": $0.text] }
        guard let data = try? JSONSerialization.data(withJSONObject: list),
              let json = String(data: data, encoding: .utf8)
        else { return }
        sentCaptions = captions
        webView.evaluateJavaScript("window.vidoraPlayer.setCaptions(\(json))")
    }

    /// Takes the frame on screen as a small JPEG, waiting up to five seconds
    /// for the video to have one.
    func captureFrame() async throws -> CapturedFrame {
        guard pageReady, state == .ready else { throw FrameCaptureError.unavailable }
        let result = try await webView.callAsyncJavaScript(
            "return await window.vidoraPlayer.capture();", arguments: [:], in: nil, contentWorld: .page)
        guard let object = result as? [String: Any],
              let dataURL = object["dataUrl"] as? String,
              let image = FrameImage.data(fromDataURL: dataURL, allowPNG: false)
        else { throw FrameCaptureError.unavailable }
        let ms = (object["ms"] as? NSNumber)?.intValue ?? currentMs
        return CapturedFrame(dataURL: dataURL, image: image, ms: max(0, ms))
    }

    fileprivate func receive(_ body: Any) {
        guard let message = body as? [String: Any], let type = message["type"] as? String else { return }
        switch type {
        case "ready":
            canPlayWebM = message["webm"] as? Bool ?? false
            pageReady = true
            sendCaptions()
            if let pending = pendingPlayback {
                pendingPlayback = nil
                play(sources: pending.sources, startMs: pending.startMs)
            }
        case "time":
            if let ms = (message["ms"] as? NSNumber)?.intValue {
                currentMs = ms
                // A position reported before the jump took effect is not the end.
                if let end = clipEndMs, ms >= end, ms < end + 2_000 {
                    clipEndMs = nil
                    pause()
                }
                let changed = message["progress"] as? Bool == true
                let checkpoint = message["checkpoint"] as? Bool == true
                if changed || checkpoint { onProgress?(changed ? ms : nil, checkpoint) }
            }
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
