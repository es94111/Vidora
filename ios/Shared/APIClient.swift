import Foundation

/// A failed request, already phrased for the person using the app.
struct APIError: LocalizedError, Sendable, Equatable {
    enum Kind: Sendable, Equatable {
        case unauthorized
        case forbidden
        case notFound
        case conflict
        case rateLimited
        case unavailable
        case invalidRequest
        case server
        case network
        case decoding
    }

    let kind: Kind
    let status: Int
    let message: String
    var retryAfter: Int? = nil

    var errorDescription: String? { message }

    static func from(status: Int, body: Data) -> APIError {
        let envelope = try? APIClient.decoder.decode(ErrorEnvelope.self, from: body)
        let serverMessage = envelope?.error
        let kind: Kind
        let fallback: String
        switch status {
        case 400, 413, 415, 422:
            kind = .invalidRequest; fallback = "請求內容不正確。"
        case 401:
            kind = .unauthorized; fallback = "登入已過期，請重新登入。"
        case 403:
            kind = .forbidden; fallback = "此帳號沒有工作區權限。"
        case 404:
            kind = .notFound; fallback = "找不到這個項目。"
        case 409:
            kind = .conflict; fallback = "資料已變更，請重新整理後再試。"
        case 429:
            kind = .rateLimited; fallback = "請求過於頻繁，請稍後再試。"
        case 503:
            kind = .unavailable; fallback = "伺服器暫時無法提供這項功能。"
        default:
            kind = .server; fallback = "伺服器發生錯誤（\(status)），請稍後再試。"
        }
        let message = (serverMessage?.isEmpty == false) ? serverMessage! : fallback
        return APIError(kind: kind, status: status, message: message, retryAfter: envelope?.retryAfter)
    }

    static let network = APIError(kind: .network, status: 0, message: "無法連線到伺服器，請檢查網路後再試。")
    static let decoding = APIError(kind: .decoding, status: 0, message: "伺服器回應格式不正確，請確認伺服器版本。")
}

struct ErrorEnvelope: Decodable, Sendable {
    let error: String?
    let retryAfter: Int?
}

/// Decodes and ignores any successful body.
struct EmptyResponse: Decodable, Sendable {}

/// API calls and original downloads belong to the configured server.
/// Presigned playback redirects are handled separately by the player.
final class ServerRedirectPolicy: NSObject, URLSessionTaskDelegate {
    private let server: URL

    init(server: URL) {
        self.server = server
    }

    func allows(_ target: URL) -> Bool {
        guard let scheme = server.scheme?.lowercased(), let host = server.host(),
              target.scheme?.lowercased() == scheme, target.host()?.lowercased() == host.lowercased(),
              target.user() == nil, target.password() == nil else { return false }
        let defaultPort = scheme == "https" ? 443 : 80
        return (target.port ?? defaultPort) == (server.port ?? defaultPort)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        completionHandler(request.url.map(allows) == true ? request : nil)
    }
}

/// Talks to one Vidora server as one signed-in account. The session token is
/// sent as the vidora_session cookie, exactly like the web workspace.
final class APIClient: Sendable {
    let baseURL: URL
    let sessionToken: String?
    private let session: URLSession
    private let redirects: ServerRedirectPolicy

    static let decoder: JSONDecoder = {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return decoder
    }()

    static let encoder: JSONEncoder = {
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        return encoder
    }()

    init(baseURL: URL, sessionToken: String?, configuration: URLSessionConfiguration = .ephemeral) {
        self.baseURL = baseURL
        self.redirects = ServerRedirectPolicy(server: baseURL)
        self.sessionToken = sessionToken
        // The session cookie is set by hand on every request; nothing the
        // server sends back should be stored or replayed by URLSession.
        configuration.httpShouldSetCookies = false
        configuration.httpCookieAcceptPolicy = .never
        configuration.httpCookieStorage = nil
        configuration.urlCredentialStorage = nil
        configuration.timeoutIntervalForRequest = 30
        configuration.timeoutIntervalForResource = 330
        configuration.waitsForConnectivity = false
        self.session = URLSession(configuration: configuration)
    }

    func url(_ path: String, query: [URLQueryItem] = []) -> URL {
        var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false)!
        components.path = path.hasPrefix("/") ? path : "/" + path
        components.queryItems = query.isEmpty ? nil : query
        return components.url!
    }

    /// Resolves a server-relative path such as "/media/x?v=y".
    func resolve(_ relative: String) -> URL? {
        guard let target = URL(string: relative, relativeTo: baseURL)?.absoluteURL,
              redirects.allows(target) else { return nil }
        return target
    }

    func get<T: Decodable & Sendable>(_ path: String, query: [URLQueryItem] = [], timeout: TimeInterval = 30) async throws -> T {
        try await send("GET", path, query: query, body: nil as EmptyBody?, timeout: timeout)
    }

    func send<T: Decodable & Sendable, Body: Encodable & Sendable>(
        _ method: String,
        _ path: String,
        query: [URLQueryItem] = [],
        body: Body?,
        timeout: TimeInterval = 30
    ) async throws -> T {
        let (data, _) = try await sendData(method, path, query: query, body: body,
            accept: "application/json", timeout: timeout)
        if T.self == EmptyResponse.self, let empty = EmptyResponse() as? T {
            return empty
        }
        do {
            return try APIClient.decoder.decode(T.self, from: data)
        } catch {
            throw APIError.decoding
        }
    }

    func sendData<Body: Encodable & Sendable>(
        _ method: String,
        _ path: String,
        query: [URLQueryItem] = [],
        body: Body?,
        accept: String,
        timeout: TimeInterval
    ) async throws -> (Data, HTTPURLResponse) {
        var request = URLRequest(url: url(path, query: query), timeoutInterval: timeout)
        request.httpMethod = method
        request.setValue(accept, forHTTPHeaderField: "Accept")
        setSession(on: &request)
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try APIClient.encoder.encode(body)
        }
        return try await perform(request)
    }

    func sendBytes<T: Decodable & Sendable>(
        _ method: String, _ path: String, query: [URLQueryItem] = [],
        bytes: Data, contentType: String
    ) async throws -> T {
        var request = URLRequest(url: url(path, query: query), timeoutInterval: 45)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(contentType, forHTTPHeaderField: "Content-Type")
        request.setValue(String(bytes.count), forHTTPHeaderField: "Content-Length")
        setSession(on: &request)
        request.httpBody = bytes
        let (body, _) = try await perform(request)
        guard let value = try? Self.decoder.decode(T.self, from: body) else { throw APIError.decoding }
        return value
    }

    func backgroundImage(_ relative: String) async throws -> Data {
        guard relative.hasPrefix("/"), !relative.hasPrefix("//"),
              let target = resolve(relative) else { throw APIError.decoding }
        var request = URLRequest(url: target, timeoutInterval: 30)
        request.setValue("image/*", forHTTPHeaderField: "Accept")
        setSession(on: &request)
        let (body, response) = try await perform(request)
        guard response.mimeType?.hasPrefix("image/") == true else { throw APIError.decoding }
        return body
    }

    func downloadOriginalAudio(_ videoID: String) async throws -> URL {
        var request = URLRequest(url: url("/api/videos/\(videoID)/download"), timeoutInterval: 300)
        setSession(on: &request)
        let temporary: URL
        let response: URLResponse
        do {
            (temporary, response) = try await session.download(for: request, delegate: redirects)
        } catch is CancellationError {
            throw CancellationError()
        } catch let error as URLError where error.code == .cancelled {
            throw CancellationError()
        } catch {
            throw APIError.network
        }
        defer { try? FileManager.default.removeItem(at: temporary) }
        guard let http = response as? HTTPURLResponse else { throw APIError.network }
        guard (200..<300).contains(http.statusCode) else {
            let handle = try? FileHandle(forReadingFrom: temporary)
            defer { try? handle?.close() }
            let body = (try? handle?.read(upToCount: 8192)) ?? Data()
            throw APIError.from(status: http.statusCode, body: body)
        }
        try Task.checkCancellation()
        guard let suggested = http.suggestedFilename else { throw APIError.decoding }
        let filename = URL(filePath: suggested).lastPathComponent
        guard !filename.isEmpty, filename != ".", filename != "..", filename != "/" else { throw APIError.decoding }
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false)
        let destination = folder.appending(path: filename, directoryHint: .notDirectory)
        do {
            try FileManager.default.moveItem(at: temporary, to: destination)
        } catch {
            try? FileManager.default.removeItem(at: folder)
            throw error
        }
        return destination
    }

    private func setSession(on request: inout URLRequest) {
        if let sessionToken, !sessionToken.isEmpty {
            request.setValue("\(AppConstants.sessionCookieName)=\(sessionToken)", forHTTPHeaderField: "Cookie")
        }
    }

    private func perform(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request, delegate: redirects)
        } catch is CancellationError {
            throw CancellationError()
        } catch let error as URLError where error.code == .cancelled {
            throw CancellationError()
        } catch {
            throw APIError.network
        }
        guard let http = response as? HTTPURLResponse else { throw APIError.network }
        guard (200..<300).contains(http.statusCode) else {
            throw APIError.from(status: http.statusCode, body: data)
        }
        return (data, http)
    }
}

/// Stands in for "no request body".
struct EmptyBody: Encodable, Sendable {}
