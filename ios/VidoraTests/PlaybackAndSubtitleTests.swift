import Foundation
import Testing
@testable import Vidora

struct PlaybackPlanTests {
    private let client = APIClient(baseURL: URL(string: "https://tt.shao.one")!, sessionToken: nil)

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
            "https://tt.shao.one/media/v/playback/abc.webm",
            "https://tt.shao.one/media/v?v=key",
        ])
    }

    @Test func usesAReadyMP4CopyWithoutWebMSupport() throws {
        let video = try video(state: "ready", webm: "/media/v/playback/abc.mp4", mime: mp4Mime)
        #expect(video.playback?.isMP4Copy == true)
        for canPlayWebM in [true, false] {
            #expect(PlaybackPlan.sources(client: client, video: video, canPlayWebM: canPlayWebM).map(\.absoluteString) == [
                "https://tt.shao.one/media/v/playback/abc.mp4",
                "https://tt.shao.one/media/v?v=key",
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
                .map(\.absoluteString) == ["https://tt.shao.one/media/v?v=key"])
        }
    }

    @Test func treatsAMissingDirectFlagAsAWebMCopy() throws {
        let playback = try #require(try video(state: "ready").playback)
        #expect(!playback.isDirect)
    }

    @Test func fallsBackToTheOriginal() throws {
        #expect(PlaybackPlan.sources(client: client, video: try video(state: "ready"), canPlayWebM: false)
            .map(\.absoluteString) == ["https://tt.shao.one/media/v?v=key"])
        #expect(PlaybackPlan.sources(client: client, video: try video(state: "pending"), canPlayWebM: true)
            .map(\.absoluteString) == ["https://tt.shao.one/media/v?v=key"])
        #expect(PlaybackPlan.sources(client: client, video: try video(state: "preparing", mime: mp4Mime), canPlayWebM: false)
            .map(\.absoluteString) == ["https://tt.shao.one/media/v?v=key"])
        #expect(PlaybackPlan.sources(client: client, video: try video(state: nil), canPlayWebM: true)
            .map(\.absoluteString) == ["https://tt.shao.one/media/v?v=key"])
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

    @Test func parsesAnswerMarkdownIntoBlocks() {
        let blocks = MarkdownBlocks.parse("# 標題\n\n## 📌 核心問題\n> 引言\n- 一\n2. 二\n---\n段落 **粗體**\n```\ncode\n```")
        #expect(blocks == [
            .heading(1, "標題"), .heading(2, "📌 核心問題"), .quote("引言"),
            .bullet("•", "一"), .bullet("2.", "二"), .rule, .paragraph("段落 **粗體**"), .code("code"),
        ])
    }
}
