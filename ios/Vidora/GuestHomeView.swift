import SwiftUI
import WebKit

private enum GuestHomeTheme: String {
    case system = "auto"
    case light
    case dark

    var colorScheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

struct GuestHomeView: View {
    @Environment(AppModel.self) private var app
    @AppStorage("guestHomeTheme") private var theme = GuestHomeTheme.system
    @ScaledMetric(relativeTo: .body) private var textSizePercent = 100.0
    @State private var showLogin = false
    @State private var homeUnavailable = false

    var body: some View {
        Group {
            if !homeUnavailable, let url = Bundle.main.url(forResource: "home", withExtension: "html", subdirectory: "GuestHome") {
                GuestHomePage(url: url, theme: $theme, textSizePercent: Int(textSizePercent.rounded())) {
                    showLogin = true
                } onLoadFailure: {
                    homeUnavailable = true
                }
                .ignoresSafeArea(.container)
            } else {
                LoginView()
            }
        }
        .preferredColorScheme(theme.colorScheme)
        .fullScreenCover(isPresented: $showLogin) {
            NavigationStack {
                LoginView()
                    .navigationTitle("登入")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("返回首頁") { showLogin = false }
                                .disabled(app.isSigningIn || app.isChangingServer)
                        }
                    }
            }
        }
    }
}

private struct GuestHomePage: UIViewRepresentable {
    let url: URL
    @Binding var theme: GuestHomeTheme
    let textSizePercent: Int
    let onSignIn: () -> Void
    let onLoadFailure: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator(page: self) }

    func makeUIView(context: Context) -> WKWebView {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.defaultWebpagePreferences.preferredContentMode = .mobile
        configuration.userContentController.add(context.coordinator, name: "guestHomeTheme")
        configuration.userContentController.addUserScript(WKUserScript(
            source: appearanceScript, injectionTime: .atDocumentStart, forMainFrameOnly: true))

        let webView = WKWebView(frame: .zero, configuration: configuration)
        webView.navigationDelegate = context.coordinator
        webView.scrollView.contentInsetAdjustmentBehavior = .never
        webView.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
        return webView
    }

    func updateUIView(_ webView: WKWebView, context: Context) {
        let previousSize = context.coordinator.page.textSizePercent
        context.coordinator.page = self
        if textSizePercent != previousSize {
            webView.evaluateJavaScript(textSizeScript, completionHandler: nil)
        }
    }

    private var textSizeScript: String {
        """
        document.documentElement.style.setProperty("--guest-home-text-size", "\(textSizePercent)%");
        document.documentElement.style.setProperty("--guest-home-chapter-text-size", "\(min(textSizePercent, 150))%");
        document.documentElement.toggleAttribute("data-large-text", \(textSizePercent > 100));
        """
    }

    // Render the saved theme before first paint and use the same three-state control as the website.
    private var appearanceScript: String {
        """
        (() => {
            \(textSizeScript)
            const root = document.documentElement;
            const light = window.matchMedia("(prefers-color-scheme: light)");
            const next = { auto: "light", light: "dark", dark: "auto" };
            const labels = { auto: "跟隨系統", light: "亮色", dark: "暗色" };
            let mode = "\(theme.rawValue)";
            const apply = () => {
                root.dataset.theme = mode === "auto" ? (light.matches ? "light" : "dark") : mode;
                const button = document.querySelector("[data-theme-toggle]");
                if (button) {
                    const label = "切換顯示主題，目前：" + labels[mode] + "，點擊切換為" + labels[next[mode]];
                    button.dataset.mode = mode;
                    button.setAttribute("aria-label", label);
                    button.title = label;
                }
            };
            apply();
            light.addEventListener("change", () => { if (mode === "auto") apply(); });
            document.addEventListener("DOMContentLoaded", () => {
                apply();
                document.querySelector("[data-theme-toggle]")?.addEventListener("click", () => {
                    mode = next[mode];
                    apply();
                    window.webkit.messageHandlers.guestHomeTheme.postMessage(mode);
                });
            }, { once: true });
        })();
        """
    }

    @MainActor
    final class Coordinator: NSObject, WKNavigationDelegate, WKScriptMessageHandler {
        var page: GuestHomePage

        init(page: GuestHomePage) { self.page = page }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
            guard action.targetFrame?.isMainFrame == true, let destination = action.request.url else {
                return .cancel
            }
            if destination.isFileURL, destination.path == page.url.path, destination.query == nil {
                return .allow
            }
            if action.navigationType == .linkActivated, destination.absoluteString == "vidora-home://sign-in" {
                page.onSignIn()
            }
            return .cancel
        }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            if message.frameInfo.isMainFrame, let value = message.body as? String, let theme = GuestHomeTheme(rawValue: value) {
                page.theme = theme
            }
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            webView.evaluateJavaScript(page.textSizeScript, completionHandler: nil)
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            if (error as? URLError)?.code != .cancelled { page.onLoadFailure() }
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            self.webView(webView, didFail: navigation, withError: error)
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            page.onLoadFailure()
        }
    }
}
