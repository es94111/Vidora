import AVFoundation
import Foundation
import Testing
import UIKit
@testable import Vidora

@MainActor
struct PlaybackProgressTests {
    @Test func savesChangedPositionsAndSupportsSeekingBackToZero() async {
        var saved: [Int] = []
        let progress = PlaybackProgressSession { position in
            saved.append(position)
            return Task { .saved }
        }

        progress.update(position: nil, checkpoint: true)
        #expect(saved.isEmpty)
        progress.update(position: 12000, checkpoint: false)
        #expect(saved.isEmpty)
        await progress.flush()?.value
        progress.update(position: 0, checkpoint: true)
        await progress.flush()?.value
        progress.update(position: nil, checkpoint: true)
        #expect(saved == [12000, 0])
    }

    @Test func webKitResumesPausedAndReportsAUserSeekButNotARestore() async throws {
        let source = try await sampleVideo()
        let client = APIClient(baseURL: URL(string: "http://127.0.0.1")!, sessionToken: nil)
        let player = PlayerController()
        let scene = try #require(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        let host = UIViewController()
        let window = UIWindow(windowScene: scene)
        window.rootViewController = host
        player.webView.frame = host.view.bounds
        player.webView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        host.view.addSubview(player.webView)
        window.isHidden = false
        defer { window.isHidden = true }
        var positions: [Int] = []
        player.onProgress = { position, _ in
            if let position { positions.append(position) }
        }

        // Open before the page is ready, as VideoModel does after loading HTML.
        player.play(sources: [source], startMs: 1200)
        await player.load(client: client, token: nil)
        do {
            try await waitFor("Resume state \(player.state), position \(player.currentMs), duration \(player.durationMs)") {
                player.state == .ready && abs(player.currentMs - 1200) < 100
            }
        } catch {
            let mediaState = try? await player.webView.callAsyncJavaScript("""
                const video = document.querySelector('video');
                return JSON.stringify({ srcLength: video?.src.length, ready: video?.readyState,
                network: video?.networkState, error: video?.error?.message, page: !!window.vidoraPlayer });
                """, arguments: [:], in: nil, contentWorld: .page)
            Issue.record("WebKit media: \(mediaState ?? "unavailable")")
            throw error
        }
        #expect(!player.isPlaying)
        #expect(positions.isEmpty)

        player.seek(to: 0, play: false)
        try await waitFor("User seek reported \(positions)") { positions.last == 0 }
        player.play(sources: [source], startMs: player.durationMs)
        try await waitFor("Replay state \(player.state), position \(player.currentMs)") {
            player.state == .ready && player.currentMs == 0
        }
        #expect(!player.isPlaying)
        #expect(positions == [0])
    }

    private func waitFor(_ reason: @autoclosure () -> String, _ ready: () -> Bool) async throws {
        for _ in 0..<100 {
            if ready() { return }
            try await Task.sleep(for: .milliseconds(50))
        }
        try #require(ready(), Comment(rawValue: reason()))
    }

    private func sampleVideo() async throws -> URL {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".mp4")
        defer { try? FileManager.default.removeItem(at: file) }
        let writer = try AVAssetWriter(outputURL: file, fileType: .mp4)
        let input = AVAssetWriterInput(mediaType: .video, outputSettings: [
            AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: 64, AVVideoHeightKey: 64,
        ])
        let adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: [
            kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA,
            kCVPixelBufferWidthKey as String: 64, kCVPixelBufferHeightKey as String: 64,
        ])
        writer.add(input)
        try #require(writer.startWriting())
        writer.startSession(atSourceTime: .zero)
        let pool = try #require(adaptor.pixelBufferPool)
        var buffer: CVPixelBuffer?
        CVPixelBufferPoolCreatePixelBuffer(nil, pool, &buffer)
        let frame = try #require(buffer)
        CVPixelBufferLockBaseAddress(frame, [])
        if let address = CVPixelBufferGetBaseAddress(frame) { memset(address, 0, CVPixelBufferGetDataSize(frame)) }
        CVPixelBufferUnlockBaseAddress(frame, [])
        for index in 0..<24 {
            try await waitFor("Sample video writer ready for frame \(index)") { input.isReadyForMoreMediaData }
            try #require(adaptor.append(frame, withPresentationTime: CMTime(value: Int64(index), timescale: 6)))
        }
        input.markAsFinished()
        await writer.finishWriting()
        try #require(writer.status == .completed)
        let video = try Data(contentsOf: file).base64EncodedString()
        return try #require(URL(string: "data:video/mp4;base64," + video))
    }
}

struct PlaybackPlanTests {
    private let client = APIClient(baseURL: URL(string: "https://t.shao.one")!, sessionToken: nil)

    private func video(state: String?, webm: String? = "/media/v/playback/abc.webm", mime: String? = nil) throws -> VideoDetail {
        let mimeField = mime.map { #","mime_type":"\#($0)""# } ?? ""
        let playback = state.map {
            #","playback":{"state":"\#($0)","webm_url":"\#(webm ?? "")","original_url":"/media/v?v=key""# + mimeField + "}"
        } ?? ""
        let json = #"{"id":"v","title":"t","has_media":true,"media_key":"key""# + playback + "}"
        return try APIClient.decoder.decode(VideoDetail.self, from: Data(json.utf8))
    }

    private let mp4Mime = #"video/mp4; codecs=\"avc1.640028, mp4a.40.2\""#

    @Test func prefersAReadyWebMCopyWhenTheDevicePlaysIt() throws {
        let sources = PlaybackPlan.sources(client: client, video: try video(state: "ready"), canPlayWebM: true)
        #expect(sources.map(\.absoluteString) == [
            "https://t.shao.one/media/v/playback/abc.webm",
            "https://t.shao.one/media/v?v=key",
        ])
    }

    @Test func usesAReadyMP4CopyWithoutWebMSupport() throws {
        let video = try video(state: "ready", webm: "/media/v/playback/abc.mp4", mime: mp4Mime)
        #expect(video.playback?.isMP4Copy == true)
        for canPlayWebM in [true, false] {
            #expect(PlaybackPlan.sources(client: client, video: video, canPlayWebM: canPlayWebM).map(\.absoluteString) == [
                "https://t.shao.one/media/v/playback/abc.mp4",
                "https://t.shao.one/media/v?v=key",
            ])
        }
    }

    @Test func onlyAnMP4CopyPlaysWithoutWebMSupport() throws {
        let mp4 = try #require(try video(state: "preparing", mime: mp4Mime).playback)
        let webm = try #require(try video(state: "preparing", mime: #"video/webm; codecs=\"vp9, opus\""#).playback)
        let unknown = try #require(try video(state: "preparing").playback)
        #expect(mp4.copyPlayable(canPlayWebM: false))
        #expect(!webm.copyPlayable(canPlayWebM: false))
        #expect(webm.copyPlayable(canPlayWebM: true))
        #expect(!unknown.copyPlayable(canPlayWebM: false))
    }

    @Test func playsADirectOriginalAsItsOnlySource() throws {
        let json = #"{"id":"v","title":"t","has_media":true,"media_key":"key","playback":{"state":"ready","direct":true,"#
            + #""webm_url":"/media/v?v=key","original_url":"/media/v?v=key"}}"#
        let video = try APIClient.decoder.decode(VideoDetail.self, from: Data(json.utf8))
        #expect(video.playback?.isDirect == true)
        for canPlayWebM in [true, false] {
            #expect(PlaybackPlan.sources(client: client, video: video, canPlayWebM: canPlayWebM)
                .map(\.absoluteString) == ["https://t.shao.one/media/v?v=key"])
        }
    }

    @Test func treatsAMissingDirectFlagAsAWebMCopy() throws {
        let playback = try #require(try video(state: "ready").playback)
        #expect(!playback.isDirect)
    }

    @Test func fallsBackToTheOriginal() throws {
        #expect(PlaybackPlan.sources(client: client, video: try video(state: "ready"), canPlayWebM: false)
            .map(\.absoluteString) == ["https://t.shao.one/media/v?v=key"])
        #expect(PlaybackPlan.sources(client: client, video: try video(state: "pending"), canPlayWebM: true)
            .map(\.absoluteString) == ["https://t.shao.one/media/v?v=key"])
        #expect(PlaybackPlan.sources(client: client, video: try video(state: "preparing", mime: mp4Mime), canPlayWebM: false)
            .map(\.absoluteString) == ["https://t.shao.one/media/v?v=key"])
        #expect(PlaybackPlan.sources(client: client, video: try video(state: nil), canPlayWebM: true)
            .map(\.absoluteString) == ["https://t.shao.one/media/v?v=key"])
    }
}

struct SubtitleLineTests {
    private let segments = [
        Segment(id: "1", startMs: 0, endMs: 1000, sourceText: "One", translatedText: "一二"),
        Segment(id: "2", startMs: 1000, endMs: 2000, sourceText: "two", translatedText: "一二"),
        Segment(id: "3", startMs: 2500, endMs: 3000, sourceText: "Three", translatedText: ""),
    ]
    private let cues = [
        TranslationCue(id: "a", startMs: 0, endMs: 2000, text: "一二", sourceSegmentIds: ["1", "2"]),
        TranslationCue(id: "b", startMs: 2500, endMs: 3000, text: "三", sourceSegmentIds: ["3"]),
    ]

    @Test func bilingualShowsEachCueOnceUnderItsFirstSegment() {
        let lines = SubtitleLines.build(segments: segments, cues: cues, mode: .bilingual)
        #expect(lines.map(\.secondary) == ["一二", nil, "三"])
        #expect(lines.allSatisfy { if case .segment = $0.target { true } else { false } })
    }

    @Test func groupedBilingualCueSpansTheWholeSentence() throws {
        let grouped = try APIClient.decoder.decode(TranslationCue.self, from: Data("""
        {"id":"a","start_ms":150,"end_ms":1900,"text":"一二","source_text":"One two","source_segment_ids":[1,2]}
        """.utf8))
        let combined = [grouped, cues[1]]
        let lines = SubtitleLines.build(segments: segments, cues: combined, mode: .bilingual)
        #expect(lines.map(\.target) == [.cue("a"), .segment("3")])
        #expect(CaptionTrack.cues(lines: lines) == [
            CaptionCue(startMs: 150, endMs: 1900, text: "One two\n一二"),
            CaptionCue(startMs: 2500, endMs: 3000, text: "Three\n三"),
        ])
        let original = SubtitleLines.build(segments: segments, cues: combined, mode: .source)
        #expect(original.map(\.id) == ["s-1", "s-2", "s-3"])
        #expect(original.map(\.startMs) == [0, 1000, 2500])
    }

    /// A sentence of up to twenty seconds is translated as a whole. On screen the
    /// server's timeline shows it in parts, next to the words being spoken.
    @Test func playingCaptionsFollowTheTimelineOfTheServer() throws {
        let video = try APIClient.decoder.decode(VideoDetail.self, from: Data("""
        {"id":"v","title":"t","segments":[
          {"id":1,"start_ms":0,"end_ms":4000,"source_text":"One two","translated_text":""},
          {"id":2,"start_ms":4000,"end_ms":9000,"source_text":"three four.","translated_text":""},
          {"id":3,"start_ms":9500,"end_ms":10500,"source_text":"Five.","translated_text":""}],
         "translation_cues":[
          {"id":7,"start_ms":0,"end_ms":9000,"text":"一二，三四","source_text":"One two three four.","source_segment_ids":[1,2]},
          {"id":8,"start_ms":9500,"end_ms":10500,"text":"五","source_segment_ids":[3]}],
         "caption_timeline":{"segments":[
          {"id":1,"start_ms":0,"end_ms":4000,"source_text":"One two","translated_text":""},
          {"id":2,"start_ms":4000,"end_ms":9000,"source_text":"three four.","translated_text":""},
          {"id":3,"start_ms":9500,"end_ms":10500,"source_text":"Five.","translated_text":""}],
          "translation_cues":[
          {"id":7,"start_ms":0,"end_ms":3000,"text":"一二","source_text":"One two","source_segment_ids":[1]},
          {"id":-1,"start_ms":3000,"end_ms":6000,"text":"三","source_text":"three","source_segment_ids":[2]},
          {"id":-2,"start_ms":6000,"end_ms":9000,"text":"四","source_text":"four.","source_segment_ids":[2]},
          {"id":8,"start_ms":9500,"end_ms":10500,"text":"五","source_segment_ids":[3]}]}}
        """.utf8))
        let shown = SubtitleLines.build(segments: video.shownSegments, cues: video.shownCues, mode: .bilingual)
        #expect(CaptionTrack.cues(lines: shown) == [
            CaptionCue(startMs: 0, endMs: 3000, text: "One two\n一二"),
            CaptionCue(startMs: 3000, endMs: 6000, text: "three\n三"),
            CaptionCue(startMs: 6000, endMs: 9000, text: "four.\n四"),
            CaptionCue(startMs: 9500, endMs: 10500, text: "Five.\n五"),
        ])
        // The list stays on the stored sentences, which are what can be edited.
        let list = SubtitleLines.build(segments: video.segments, cues: video.translationCues, mode: .bilingual)
        #expect(list.map(\.target) == [.cue("7"), .segment("3")])
    }

    @Test func aServerWithoutATimelineShowsTheStoredRows() throws {
        for timeline in ["", #","caption_timeline":null"#] {
            let video = try APIClient.decoder.decode(VideoDetail.self, from: Data("""
            {"id":"v","title":"t","segments":[{"id":1,"start_ms":0,"end_ms":900,"source_text":"One","translated_text":"一"}]\(timeline)}
            """.utf8))
            #expect(video.shownSegments == video.segments)
            #expect(video.shownCues.isEmpty)
        }
    }

    @Test func aRowKeepsTheTextOfAllItsCues() {
        let parts = [
            TranslationCue(id: "a", startMs: 0, endMs: 500, text: "一", sourceSegmentIds: ["1"]),
            TranslationCue(id: "b", startMs: 500, endMs: 1000, text: "二", sourceSegmentIds: ["1"]),
        ]
        let lines = SubtitleLines.build(segments: [segments[0]], cues: parts, mode: .bilingual)
        #expect(lines.map(\.secondary) == ["一二"])
    }

    @Test func translationListsCuesWhenTheVideoHasThem() {
        let lines = SubtitleLines.build(segments: segments, cues: cues, mode: .translation)
        #expect(lines.map(\.primary) == ["一二", "三"])
        #expect(lines.first?.target == .cue("a"))
        let withoutCues = SubtitleLines.build(segments: segments, cues: [], mode: .translation)
        #expect(withoutCues.map(\.id) == ["s-1", "s-2"])
    }

    @Test func findsTheLinePlayingNow() {
        let lines = SubtitleLines.build(segments: segments, cues: [], mode: .source)
        #expect(SubtitleLines.activeIndex(in: lines, at: 0) == 0)
        #expect(SubtitleLines.activeIndex(in: lines, at: 1500) == 1)
        #expect(SubtitleLines.activeIndex(in: lines, at: 2200) == nil)
        #expect(SubtitleLines.activeIndex(in: lines, at: 2999) == 2)
        #expect(SubtitleLines.activeIndex(in: [], at: 10) == nil)
    }

    @Test func buildsTheFullscreenCaptionTrack() {
        let lines = SubtitleLines.build(segments: segments, cues: cues, mode: .bilingual)
        #expect(CaptionTrack.cues(lines: lines) == [
            CaptionCue(startMs: 0, endMs: 1000, text: "One\n一二"),
            CaptionCue(startMs: 1000, endMs: 2000, text: "two"),
            CaptionCue(startMs: 2500, endMs: 3000, text: "Three\n三"),
        ])
        let translation = SubtitleLines.build(segments: segments, cues: cues, mode: .translation)
        #expect(CaptionTrack.cues(lines: translation).map(\.text) == ["一二", "三"])
    }

    @Test func escapesAndDropsUnusableCaptionCues() {
        let lines = [
            SubtitleLine(target: .segment("1"), startMs: 0, endMs: 1000, primary: "Tom & <b>Jerry</b>", secondary: " "),
            SubtitleLine(target: .segment("2"), startMs: 1000, endMs: 2000, primary: "  ", secondary: nil),
            SubtitleLine(target: .segment("3"), startMs: 3000, endMs: 3000, primary: "zero length", secondary: nil),
            SubtitleLine(target: .segment("4"), startMs: 5000, endMs: 4000, primary: "backwards", secondary: nil),
        ]
        #expect(CaptionTrack.cues(lines: lines) == [
            CaptionCue(startMs: 0, endMs: 1000, text: "Tom &amp; &lt;b&gt;Jerry&lt;/b&gt;"),
        ])
    }
}

struct TextHelperTests {
    @Test func formatsClockTimes() {
        #expect(TimeFormat.clock(0) == "00:00")
        #expect(TimeFormat.clock(61_000) == "01:01")
        #expect(TimeFormat.clock(3_723_000) == "1:02:03")
        #expect(TimeFormat.precise(123_456) == "02:03.4")
        #expect(TimeFormat.clock(-5) == "00:00")
    }

    @Test func findsTheSharedLink() {
        #expect(SharedLink.firstWebURL(in: "看這個 https://youtu.be/abc123?si=x 很棒")?.absoluteString == "https://youtu.be/abc123?si=x")
        #expect(SharedLink.firstWebURL(in: "https://www.youtube.com/watch?v=a")?.host() == "www.youtube.com")
        #expect(SharedLink.firstWebURL(in: "沒有連結") == nil)
        #expect(SharedLink.firstWebURL(in: "mailto:a@example.com") == nil)
    }

    @Test func recognisesAVideoInsideAPlaylist() {
        #expect(SharedLink.isVideoInPlaylist(URL(string: "https://www.youtube.com/watch?v=aaaaaaaaaaa&list=PL1")!))
        #expect(!SharedLink.isVideoInPlaylist(URL(string: "https://www.youtube.com/playlist?list=PL1")!))
        #expect(!SharedLink.isVideoInPlaylist(URL(string: "https://www.youtube.com/watch?v=a")!))
        #expect(SharedLink.isYouTubePlaylist(URL(string: "https://www.youtube.com/playlist?list=PL1")!))
        #expect(!SharedLink.isYouTubePlaylist(URL(string: "https://fake-youtube.com/playlist?list=PL1")!))
    }

    @Test func importResolutionCountdownUsesTheOriginalDeadline() {
        let start = ContinuousClock.now
        let countdown = ImportResolutionCountdown(start: start)
        #expect(countdown.remaining(at: start) == 300)
        #expect(countdown.remaining(at: start.advanced(by: .seconds(299))) == 1)
        #expect(countdown.remaining(at: start.advanced(by: .milliseconds(299_999))) == 1)
        #expect(countdown.remaining(at: start.advanced(by: .seconds(300))) == 0)
        #expect(countdown.remaining(at: start.advanced(by: .seconds(340))) == 0)
    }

    @Test func importResolutionPickerUsesOnlyConfirmedSourceOptions() throws {
        let data = Data(#"{"resolutions":[640,720,1080,720]}"#.utf8)
        let response = try APIClient.decoder.decode(ImportSourceResolutionsResponse.self, from: data)
        let choices = try ImportResolutionChoice.options(shortEdges: response.confirmedResolutions())
        #expect(choices == [.shortEdge(1080), .shortEdge(720), .shortEdge(640)])
        #expect(choices.first?.label(usesSourceResolutions: true) == "1080p")
        #expect(ImportResolutionChoice.options(shortEdges: []) == [.preset(.highest)])
        #expect(ImportResolutionChoice.options(shortEdges: nil).contains(.preset(.p2160)))
    }

    @Test func parsesAnswerMarkdownIntoBlocks() {
        let blocks = MarkdownBlocks.parse("# 標題\n\n## 📌 核心問題\n> 引言\n- 一\n2. 二\n---\n段落 **粗體**\n```\ncode\n```")
        #expect(blocks == [
            .heading(1, "標題"), .heading(2, "📌 核心問題"), .quote("引言"),
            .bullet("•", "一"), .bullet("2.", "二"), .rule, .paragraph("段落 **粗體**"), .code("code"),
        ])
    }
}
