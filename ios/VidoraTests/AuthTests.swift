import Foundation
import Testing
@testable import Vidora

struct PKCETests {
    @Test func matchesRFC7636AppendixB() {
        #expect(PKCE.challenge(for: "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk") == "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
    }

    @Test func generatesAServerAcceptablePair() {
        let pkce = PKCE.generate()
        #expect(pkce.verifier.count == 43)
        #expect(pkce.challenge.count == 43)
        #expect(pkce.verifier.allSatisfy { $0.isLetter || $0.isNumber || $0 == "-" || $0 == "_" })
        #expect(PKCE.challenge(for: pkce.verifier) == pkce.challenge)
        #expect(PKCE.generate().verifier != pkce.verifier)
    }
}

struct MobileLoginTests {
    @Test func startURLCarriesTheChallengeAndFixedRedirect() throws {
        let url = MobileLogin.startURL(server: URL(string: "https://t.shao.one")!, challenge: "abc")
        let items = try #require(URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems)
        #expect(url.path() == "/auth/mobile/start")
        #expect(items.first { $0.name == "code_challenge" }?.value == "abc")
        #expect(items.first { $0.name == "code_challenge_method" }?.value == "S256")
        #expect(items.first { $0.name == "redirect_uri" }?.value == "vidora://auth/callback")
    }

    @Test func parsesTheAppCallback() {
        #expect(MobileLogin.parse(URL(string: "vidora://auth/callback?code=xyz")!) == .code("xyz"))
        #expect(MobileLogin.parse(URL(string: "vidora://auth/callback?error=not_allowed")!)
            == .failure("此 Google 帳號尚未獲准使用 Vidora，請聯絡管理員。"))
        #expect(MobileLogin.parse(URL(string: "vidora://auth/callback?error=weird")!) == .failure("登入失敗，請稍後再試。"))
        #expect(MobileLogin.parse(URL(string: "vidora://other/callback?code=xyz")!) == nil)
        #expect(MobileLogin.parse(URL(string: "https://auth/callback?code=xyz")!) == nil)
    }
}

struct GuestHomeResourceTests {
    @Test func bundlesWebsiteHomeWithBothNativeLoginEntrances() throws {
        let page = try #require(Bundle.main.url(forResource: "home", withExtension: "html", subdirectory: "GuestHome"))
        let html = try String(contentsOf: page, encoding: .utf8)
        #expect(html.components(separatedBy: "href=\"vidora-home://sign-in\"").count == 3)
        #expect(!html.contains("<script"))
        for asset in ["app.css", "home.css", "theme.css", "guest-home.css", "favicon.svg"] {
            #expect(html.contains("href=\"\(asset)\""))
            let url = page.deletingLastPathComponent().appending(path: asset)
            #expect(FileManager.default.isReadableFile(atPath: url.path()))
        }
    }
}

struct ServerAddressTests {
    @Test func defaultsToTheProjectServer() {
        #expect(AppConstants.defaultServer.absoluteString == "https://t.shao.one")
    }

    @Test func normalisesTypedAddresses() throws {
        #expect(try ServerAddress.normalize("t.shao.one").absoluteString == "https://t.shao.one")
        #expect(try ServerAddress.normalize(" https://T.shao.one/workspace?x=1 ").absoluteString == "https://t.shao.one")
        #expect(try ServerAddress.normalize("http://localhost:8000").absoluteString == "http://localhost:8000")
        #expect(try ServerAddress.normalize("http://vidora.local").absoluteString == "http://vidora.local")
    }

    @Test func refusesInsecureOrEmptyAddresses() {
        #expect(throws: ServerAddressError.insecure) { try ServerAddress.normalize("http://t.shao.one") }
        #expect(throws: ServerAddressError.empty) { try ServerAddress.normalize("   ") }
        #expect(throws: ServerAddressError.invalid) { try ServerAddress.normalize("ftp://t.shao.one") }
    }

    @Test func permitsSameServerRedirectsAndMediaPaths() throws {
        let server = try ServerAddress.normalize("https://vidora.example")
        let policy = ServerRedirectPolicy(server: server)
        let target = try #require(URL(string: "https://VIDORA.example:443/api/videos"))
        #expect(policy.allows(target))
        let client = APIClient(baseURL: server, sessionToken: nil)
        #expect(client.resolve("/media/v?v=1")?.absoluteString == "https://vidora.example/media/v?v=1")
        let local = try ServerAddress.normalize("http://localhost:8000")
        #expect(ServerRedirectPolicy(server: local).allows(local.appending(path: "api/videos")))
    }

    @Test func requiresTheMobileServerRelease() {
        #expect(SemanticVersion.serverSupported("1.87.0"))
        #expect(SemanticVersion.serverSupported("v1.90.2"))
        #expect(SemanticVersion.serverSupported("2.0"))
        #expect(!SemanticVersion.serverSupported("1.86.9"))
        #expect(!SemanticVersion.serverSupported("garbage"))
        #expect(SemanticVersion("1.87.0-rc.1")! == SemanticVersion("1.87.0")!)
    }
}

struct PushTests {
    @Test func notificationPayloadOpensTheVideo() {
        let route = PushRoute(userInfo: ["aps": ["alert": ["title": "轉錄完成"]], "video_id": "v-1", "job_id": "j-1"])
        #expect(route == PushRoute(videoID: "v-1", jobID: "j-1"))
        #expect(PushRoute(userInfo: ["video_id": "v-2", "job_id": ""])?.jobID == nil)
        #expect(PushRoute(userInfo: ["job_id": "j-1"]) == nil)
    }

    @Test func debugBuildsUseTheSandbox() {
        #expect(PushEnvironment.current == "development")
    }

    @Test func deviceTokensAreLowerHex() {
        #expect(Data([0x0A, 0xFF, 0x01]).hexString == "0aff01")
    }
}
