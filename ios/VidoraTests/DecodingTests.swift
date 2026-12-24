import Foundation
import Synchronization
import Testing
@testable import Vidora

private final class AudioUploadProtocol: URLProtocol, @unchecked Sendable {
    private static let finalizingPolls = Mutex(0)

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        guard let url = request.url else { return }
        let job = #"{"id":"queued-audio","kind":"pipeline","video_id":"a","status":"queued","progress":0}"#
        let audio = #"{"id":"a","title":"Recording","has_media":true,"playback":{"state":"ready","webm_url":"/media/a","background":{"id":"misty-lake","name":"Lake","category":"landscape","image_url":"/static/audio-backgrounds/misty-lake.webp","thumbnail_url":"/static/audio-backgrounds/misty-lake-thumb.webp"}}}"#
        let draft = #"{"video":{"id":"a","title":"Recording","has_media":false}}"#
        let initial = #"{"upload":{"upload_id":"u","offset":0,"chunk_size":4}}"#
        let chunk = #"{"upload":{"upload_id":"u","offset":4,"chunk_size":4}}"#
        let status: Int
        let body: String
        switch (request.httpMethod, url.path) {
        case ("POST", "/api/videos"):
            if url.host == "finalizing.example.test" { Self.finalizingPolls.withLock { $0 = 0 } }
            (status, body) = (201, draft)
        case ("POST", "/api/videos/a/uploads"):
            (status, body) = (201, initial)
        case ("PUT", "/api/videos/a/uploads/u"):
            (status, body) = (200, chunk)
        case ("POST", "/api/videos/a/uploads/u/complete"):
            let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
            let automatic = query.first { $0.name == "auto_process" }?.value
            let language = query.first { $0.name == "language_selection" }?.value
            if url.host == "media-only.example.test" {
                (status, body) = query.isEmpty ? (201, "{\"video\":\(audio),\"job\":null}") : (422, "{}")
            } else if automatic == "1", let language,
                      let selection = try? JSONSerialization.jsonObject(with: Data(language.utf8)) as? [String: Any],
                      selection["mode"] as? String == "fixed", selection["ids"] as? [String] == ["ja"] {
                if url.host == "lost-response.example.test" {
                    (status, body) = (409, #"{"error":"processing already active"}"#)
                } else if url.host == "finalizing.example.test" {
                    (status, body) = (507, #"{"error":"missing temporary file"}"#)
                } else {
                    (status, body) = (201, "{\"video\":\(audio),\"job\":\(job)}")
                }
            } else {
                (status, body) = (422, #"{"error":"missing audio pipeline language"}"#)
            }
        case ("GET", "/api/videos/a/uploads/u") where url.host == "finalizing.example.test":
            let optedIn = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?
                .contains(URLQueryItem(name: "include_finalizing", value: "1")) == true
            if optedIn {
                let poll = Self.finalizingPolls.withLock { count in
                    count += 1
                    return count
                }
                switch poll {
                case 2:
                    (status, body) = (200, #"{"upload":{"upload_id":"u","offset":4,"chunk_size":4,"finalizing":true}}"#)
                case 1, 3:
                    (status, body) = (503, "{}")
                default:
                    (status, body) = (404, "{}")
                }
            } else {
                (status, body) = (422, #"{"error":"missing finalizing opt-in"}"#)
            }
        case ("GET", "/api/videos/a") where url.host == "lost-response.example.test" || url.host == "finalizing.example.test":
            (status, body) = (200, "{\"video\":\(audio)}")
        case ("GET", "/api/videos/a/job") where url.host == "lost-response.example.test" || url.host == "finalizing.example.test":
            (status, body) = (200, "{\"job\":\(job)}")
        default:
            (status, body) = (404, "{}")
        }
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1",
                                       headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }
}

struct AudioUploadTests {
    @MainActor @Test(arguments: ["processed.example.test", "media-only.example.test", "lost-response.example.test", "finalizing.example.test"])
    func completesAudioUploads(host: String) async throws {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [AudioUploadProtocol.self]
        let client = APIClient(baseURL: URL(string: "https://\(host)")!, sessionToken: nil, configuration: configuration)
        let file = FileManager.default.temporaryDirectory.appending(path: "\(UUID().uuidString).mp3")
        try Data([1, 2, 3, 4]).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        let language: LanguageSelection? = host == "media-only.example.test" ? nil : .fixed("ja")
        let result = try await client.uploadAudioFile(file, folderID: nil, checkpoint: nil,
                                                      language: language) { _, _ in }
        #expect(result.video.hasMedia)
        #expect(result.job?.id == (language == nil ? nil : "queued-audio"))
    }
}

struct DecodingTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try APIClient.decoder.decode(T.self, from: Data(json.utf8))
    }

    @Test func readingSupportsOlderServersAndConfiguredVoices() throws {
        let older = try decode(VideoReading.self, """
        {"documents":[{"kind":"transcript_original","title":"原文逐字稿","body":"原文","available":true}]}
        """)
        #expect(older.voices == [.system])
        #expect(older.speechVoiceChoices == nil)
        #expect(older.availableDocuments.first?.speechRevision == nil)

        let newer = try decode(VideoReading.self, """
        {"speech_providers":["openai","elevenlabs","future"],"speech_voice_choices":true,
         "documents":[{"kind":"summary_zh","title":"中文總結","body":"摘要","available":true,"speech_revision":"revision"},
         {"kind":"transcript_zh","title":"中文逐字稿","body":"","available":false}]}
        """)
        #expect(newer.voices == [.system, .openai, .elevenlabs])
        #expect(newer.speechVoiceChoices == true)
        #expect(newer.availableDocuments.map(\.kind) == ["summary_zh"])
        #expect(newer.availableDocuments.first?.speechRevision == "revision")
        let limited = APIError.from(status: 429, body: Data(#"{"error":"語音服務忙碌","retry_after":30}"#.utf8))
        #expect(limited.kind == .rateLimited)
        #expect(limited.retryAfter == 30)
    }

    @Test func readingSpeechSendsOnlyAnExplicitVoice() throws {
        let options = try decode(ReadingVoiceOptions.self, #"{"voices":[{"id":"marin","name":"Marin"}]}"#)
        #expect(options.voices.first?.name == "Marin")
        for voice in [nil, options.voices.first?.id] {
            let request = ReadingSpeechRequest(kind: "summary_zh", provider: "openai", voice: voice,
                revision: "revision", part: 1)
            let data = try APIClient.encoder.encode(request)
            let object = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
            #expect(object["voice"] as? String == voice)
        }
    }

    @Test func readingSpeechSendsPlaybackIDAcrossParts() throws {
        let playbackID = UUID().uuidString
        for part in 0..<2 {
            let request = ReadingSpeechRequest(kind: "summary_zh", provider: "openai", voice: nil,
                revision: "revision", part: part, requestId: playbackID)
            let data = try APIClient.encoder.encode(request)
            let object = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
            #expect(object["request_id"] as? String == playbackID)
            #expect(object["part"] as? Int == part)
        }
    }

    @Test func readingVoiceOptionsDecodeAccountPresetsAndServerFallback() throws {
        let options = try decode(ReadingVoiceOptions.self, """
        {"voices":[{"id":"PersonalVoice","name":"我的音色"},{"id":"SiteVoice","name":"伺服器預設音色"}],
         "default_voice_id":"PersonalVoice"}
        """)
        #expect(options.voices.map(\.id) == ["PersonalVoice", "SiteVoice"])
        #expect(options.voices.first?.name == "我的音色")
        #expect(options.notice == nil)

        let noDefault = try decode(ReadingVoiceOptions.self, """
        {"voices":[],"notice":"請到「設定 → 朗讀語音」新增 ElevenLabs 音色。"}
        """)
        #expect(noDefault.voices.isEmpty)
        #expect(noDefault.notice?.contains("新增 ElevenLabs 音色") == true)
    }

    @Test @MainActor func readingVoicePreservesCodeLiterals() {
        let document = ReadingDocument(kind: "summary_original", title: "Summary", body: """
            ## Code
            ```swift
            let value = "*literal*"
            ```
            """, available: true, speechRevision: nil)
        #expect(ReadingSpeech.systemVoiceText(document) == "Code\nlet value = \"*literal*\"")
    }

    @Test func decodesAskPromptReviewsAndLegacySessions() throws {
        let older = try decode(SessionInfo.self, """
        {"auth_enabled":true,"authenticated":true,"membership_role":"guest"}
        """)
        #expect(older.askPromptReviewsAvailable == nil)
        let current = try decode(SessionInfo.self, """
        {"auth_enabled":true,"authenticated":true,"ask_prompt_reviews_available":true}
        """)
        #expect(current.askPromptReviewsAvailable == true)

        let round = try decode(AskPromptReview.self, """
        {"id":"r1","cases":[
          {"id":"d01","question":"影片說了什麼？","transcript":"上課內容","a":"甲","b":"乙",
           "history":[{"role":"user","content":"上一題"}],"choice":"b","reason":"較有依據"},
          {"id":"d02","question":"影片有公式嗎？","transcript":"影片內容","a":"有","b":"沒有"}
        ]}
        """)
        #expect(round.cases.first?.a == "甲")
        #expect(round.cases.first?.history?.first?.content == "上一題")
        #expect(round.cases.first?.choice == .b)
        #expect(round.cases.first?.reason == "較有依據")
        #expect(round.cases.last?.choice == nil)
        let vote = try decode(AskPromptReviewVote.self, """
        {"case_id":"d02","choice":"tie","reason":""}
        """)
        #expect(vote.caseId == "d02")
        #expect(vote.choice == .tie)
    }

    @Test func videoListTitlesPreferNonblankTranslations() throws {
        let page = try decode(VideoPage.self, """
        {"videos":[
          {"id":"v1","title":"Final Presentation","translated_title":" 期末簡報 "},
          {"id":"v2","title":"New Upload","translated_title":"   "},
          {"id":"v3","title":"Older Video"},
          {"id":"v4","translated_title":"只有譯名"},
          {"id":"v5","title":" ","translated_title":null}
        ]}
        """)

        #expect(page.videos.map(\.displayTitle) == ["期末簡報", "New Upload", "Older Video", "只有譯名", "未命名影片"])
        #expect(page.videos.first?.title == "Final Presentation")
    }

    @Test func decodesAVideoWithIntegerIdsAndPlayback() throws {
        let response = try decode(VideoDetailResponse.self, """
        {"video":{"id":"3f9b1c2e-0000-4000-8000-000000000001","title":"Final Presentation","translated_title":"期末簡報","has_media":true,
         "media_key":"owner/a.mp4","duration_ms":61000,"last_played_ms":23010,
         "segments":[{"id":12,"start_ms":0,"end_ms":1500,"source_text":"Hello","translated_text":"你好","speaker":null}],
         "translation_cues":[{"id":3,"start_ms":0,"end_ms":1500,"text":"你好","source_segment_ids":[12]}],
         "playback":{"state":"ready","webm_url":"/media/x/playback/abc.webm","original_url":"/media/x?v=k","retry_after":0},
         "settings":{"anything":1}}}
        """)
        let video = response.video
        #expect(video.displayTitle == "期末簡報")
        #expect(video.title == "Final Presentation")
        #expect(video.lastPlayedMs == 23010)
        #expect(video.segments.first?.id == "12")
        #expect(video.segments.first?.translatedText == "你好")
        #expect(video.translationCues.first?.sourceSegmentIds == ["12"])
        #expect(video.playback?.isReady == true)
        #expect(video.playback?.progress == nil)
    }

    @Test func decodesTheMP4CopyTypeAndProgress() throws {
        let response = try decode(PlaybackResponse.self, """
        {"playback":{"state":"preparing","source_id":"abc","direct":false,"progress":42,
         "mime_type":"video/mp4; codecs=\\"avc1.640028, mp4a.40.2\\"",
         "webm_url":"/media/x/playback/abc.mp4","original_url":"/media/x?v=k","retry_after":0}}
        """)
        #expect(response.playback.progress == 42)
        #expect(response.playback.isMP4Copy)
        #expect(!response.playback.isReady)
        #expect(response.playback.webmUrl == "/media/x/playback/abc.mp4")
    }

    @Test func aChineseVideoHasOneVersion() throws {
        func video(_ cues: String) throws -> VideoDetail {
            try decode(VideoDetailResponse.self, """
            {"video":{"id":"v","title":"賽局理論","chinese_only":true,
             "segments":[{"id":1,"start_ms":0,"end_ms":900,"source_text":"今天談賽局理論","translated_text":"今天談賽局理論"}],
             "translation_cues":[\(cues)]}}
            """).video
        }
        func shown(_ video: VideoDetail) -> [String] {
            let mode = SubtitleLines.mode(.bilingual, chineseOnly: video.chineseOnly, hasCues: !video.translationCues.isEmpty)
            return SubtitleLines.build(segments: video.segments, cues: video.translationCues, mode: mode).flatMap { [$0.primary, $0.secondary].compactMap(\.self) }
        }
        #expect(shown(try video("")) == ["今天談賽局理論"])
        #expect(shown(try video(#"{"id":3,"start_ms":0,"end_ms":900,"text":"這堂課介紹賽局","source_segment_ids":[1]}"#)) == ["這堂課介紹賽局"])
        #expect(SubtitleLines.mode(.bilingual, chineseOnly: false, hasCues: true) == .bilingual)
        #expect(try decode(VideoDetailResponse.self, #"{"video":{"id":"v","title":"Talk"}}"#).video.chineseOnly == false)
    }

    @Test func toleratesAVideoWithoutMediaOrSubtitles() throws {
        let response = try decode(VideoDetailResponse.self, #"{"video":{"id":"abc","title":"","has_media":false,"playback":null}}"#)
        #expect(response.video.segments.isEmpty)
        #expect(response.video.playback == nil)
        #expect(response.video.lastPlayedMs == 0)
        #expect(response.video.displayTitle == "未命名影片")
    }

    @Test func encodesThePositionWithItsFileKey() throws {
        let payload = PlaybackPositionRequest(lastPlayedMs: 0, playbackMediaKey: "owner/a.mp4")
        let data = try APIClient.encoder.encode(payload)
        let body = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(body["last_played_ms"] as? Int == 0)
        #expect(body["playback_media_key"] as? String == "owner/a.mp4")
    }

    @Test func readsTheTranslationPreviewIdFromTheJobCheckpoint() throws {
        let response = try decode(JobResponse.self, """
        {"job":{"id":"j1","kind":"translate_preview","status":"completed","video_id":"v1","progress":100,
         "error":"","checkpoint":{"translation_preview_id":"p-9","other":[1,2]}}}
        """)
        let job = try #require(response.job)
        #expect(job.translationPreviewId == "p-9")
        #expect(job.error == nil)
        #expect(!job.isActive)
        #expect(job.kindLabel == "候選翻譯")
    }

    @Test func translationPreviewUsesGroupedComparisonWhenAvailable() throws {
        let preview = """
        "preview":{"id":"p-9","items":[{"id":12,"source_text":"One","candidate_text":"一二"},{"id":13,"source_text":"two"}]}
        """
        let older = try decode(TranslationPreviewResponse.self, "{\(preview)}")
        #expect(older.preview.items.map(\.sourceText) == ["One", "two"])
        #expect(older.preview.items.map(\.id) == ["12", "13"])

        let grouped = try decode(TranslationPreviewResponse.self, """
        {\(preview),"comparison_items":[{"id":12,"start_ms":0,"end_ms":2000,"source_text":"One two","candidate_text":"一二"}]}
        """)
        #expect(grouped.preview.items.map(\.sourceText) == ["One two"])
        #expect(grouped.preview.items.first?.endMs == 2000)
        #expect(grouped.preview.items.first?.candidateText == "一二")
    }

    @Test func jobListTitlesPreferTranslationsAndSupportOlderServers() throws {
        let result = try decode(JobList.self, """
        {"jobs":[
          {"id":"j1","video_title":"Final Presentation","video_translated_title":"期末簡報"},
          {"id":"j2","video_title":"Older Video"},
          {"id":"j3","video_translated_title":" "}
        ]}
        """)

        #expect(result.jobs.map(\.displayVideoTitle) == ["期末簡報", "Older Video", "影片"])
    }

    @Test func distinguishesASingleImportFromAPlaylistPreview() throws {
        let single = try decode(URLImportResult.self, #"{"video":{"id":"v1","title":"影片"},"job":{"id":"j1","status":"queued"}}"#)
        #expect(!single.isPlaylistPreview)
        #expect(single.video?.id == "v1")
        let playlist = try decode(URLImportResult.self, """
        {"preview_id":"p1","playlist_title":"課程","entries":[{"id":"a","title":"第一集","duration_ms":1000}],"skipped_count":2}
        """)
        #expect(playlist.isPlaylistPreview)
        #expect(playlist.entries?.count == 1)
    }

    @Test func decodesTheMobileTokenExchange() throws {
        let token = try decode(MobileTokenResponse.self, #"{"session_token":"a.b","expires_at":1795000000,"email":"me@example.com"}"#)
        #expect(token.sessionToken == "a.b")
        #expect(token.expiresAt == 1_795_000_000)
    }

    @Test func decodesAskAnswersWithSources() throws {
        let response = try decode(AskResponse.self, """
        {"answer":"# 重點","sources":[{"id":4,"start_ms":12000.0,"end_ms":15000,"source_text":"x","translated_text":"甲"}],
         "web_sources":[{"link":"https://example.com/a","title":"範例"},{"url":"javascript:alert(1)"}],
         "messages":[{"id":7,"role":"assistant","content":"# 重點","sources":[],"web_sources":[]}]}
        """)
        #expect(response.sources?.first?.startMs == 12000)
        #expect(response.webSources?.first?.url?.host() == "example.com")
        #expect(response.webSources?.last?.url == nil)
        #expect(response.messages?.first?.id == "7")
    }

    @Test func decodesChaptersAndConfig() throws {
        let chapters = try decode(ChapterInfo.self, """
        {"revision":3,"video_id":"v","enabled":true,"chapters":[{"id":"c1","title":"開場","points":["介紹"],"start_ms":0,"end_ms":5000}]}
        """)
        #expect(chapters.revision == 3)
        #expect(chapters.chapters.first?.points == ["介紹"])
        let config = try decode(AppConfig.self, #"{"version":"1.87.0","ai_available":true,"transcription_available":true,"push_available":true}"#)
        #expect(config.urlImportResolutionAvailable == nil)
        #expect(config.urlImportResolutionPreviewAvailable == nil)
        let resolutionConfig = try decode(AppConfig.self, #"{"url_import_resolution_available":true,"url_import_resolution_preview_available":true}"#)
        #expect(resolutionConfig.urlImportResolutionAvailable == true)
        #expect(resolutionConfig.urlImportResolutionPreviewAvailable == true)
        #expect(config.canPush && config.canUseAI && config.canTranscribe)
        #expect(!config.canAttachFrame)
        let vision = try decode(AppConfig.self, #"{"ai_available":true,"vision_available":true}"#)
        #expect(vision.visionAvailable == true)
        #expect(vision.canAttachFrame)
        let visionWithoutAI = try decode(AppConfig.self, #"{"ai_available":false,"vision_available":true}"#)
        #expect(!visionWithoutAI.canAttachFrame)
    }

    @Test func readsTheFrameAQuestionCarried() throws {
        let history = try decode(ChatHistory.self, """
        {"messages":[
         {"id":1,"role":"user","content":"jpeg","context":{"frame_thumbnail":"data:image/jpeg;base64,/9j/4AAQSkZJRg==","frame_attachment":true}},
         {"id":2,"role":"user","content":"png","context":{"frame_thumbnail":"data:image/png;base64,iVBORw0KGgo="}},
         {"id":3,"role":"user","content":"gif","context":{"frame_thumbnail":"data:image/gif;base64,R0lGODlh"}},
         {"id":4,"role":"user","content":"remote","context":{"frame_thumbnail":"https://example.com/frame.jpg"}},
         {"id":5,"role":"user","content":"broken","context":{"frame_thumbnail":"data:image/jpeg;base64,***"}},
         {"id":6,"role":"user","content":"number","context":{"frame_thumbnail":7}},
         {"id":7,"role":"user","content":"empty","context":{}},
         {"id":8,"role":"assistant","content":"none"}
        ]}
        """)
        let frames = history.messages.map(\.frameImage)
        #expect(frames[0] == Data(base64Encoded: "/9j/4AAQSkZJRg=="))
        #expect(frames[1] == Data(base64Encoded: "iVBORw0KGgo="))
        #expect(frames[2...].allSatisfy { $0 == nil })
        #expect(history.messages.map(\.content) == ["jpeg", "png", "gif", "remote", "broken", "number", "empty", "none"])
    }

    @Test func acceptsOnlyJPEGFramesFromThePlayer() {
        #expect(FrameImage.data(fromDataURL: "data:image/jpeg;base64,/9j/4AAQSkZJRg==", allowPNG: false) != nil)
        #expect(FrameImage.data(fromDataURL: "data:image/png;base64,iVBORw0KGgo=", allowPNG: false) == nil)
        #expect(FrameImage.data(fromDataURL: "data:image/jpeg;base64,", allowPNG: false) == nil)
    }

    @Test func turnsErrorEnvelopesIntoMessages() {
        let error = APIError.from(status: 403, body: Data(#"{"error":"登入訪客目前只能使用個人分享觀看紀錄與帳號安全功能。"}"#.utf8))
        #expect(error.kind == .forbidden)
        #expect(error.message == "登入訪客目前只能使用個人分享觀看紀錄與帳號安全功能。")
        #expect(APIError.from(status: 401, body: Data()).message == "登入已過期，請重新登入。")
        #expect(APIError.from(status: 500, body: Data("oops".utf8)).kind == .server)
    }

    @Test func encodesRequestBodiesInSnakeCase() throws {
        let data = try APIClient.encoder.encode(LanguageSelection.fixed("en"))
        let object = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(object["mode"] as? String == "fixed")
        #expect(object["ids"] as? [String] == ["en"])
    }
}
