import Foundation
import Testing
@testable import Vidora

struct ProofreadingTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try APIClient.decoder.decode(type, from: Data(json.utf8))
    }

    private func object(_ value: some Encodable) throws -> NSDictionary {
        try #require(try JSONSerialization.jsonObject(with: APIClient.encoder.encode(value)) as? NSDictionary)
    }

    private let state = """
    {"open":2,"revision":7,"report":{"limit":7,"stopped":"clean","start_sound":60.9,"rounds":[
      {"round":1,"fixed":20,"doubts":3,"sound":95},{"round":2,"fixed":0,"doubts":2,"sound":99.9}]},
     "items":[
      {"id":"n","kind":"name","status":"open","segment_ids":[2,3],"quote":"李炭","text":"請李炭老師說明"},
      {"id":"d","kind":"doubt","status":"open","segment_ids":[1],"quote":"正則化","suggestion":"今天談正規化",
       "parts":[{"text":"今天談","was":"","changed":false},{"text":"正規化","was":"正則化","changed":true}],"elsewhere":1},
      {"id":"k","kind":"doubt","status":"kept","segment_ids":[4],"quote":"好"},
      {"id":"m","kind":"doubt","status":"minor","segment_ids":[4],"quote":"嗯"},
      {"id":"c","kind":"change","status":"applied","segment_ids":[5]},
      {"id":"r","kind":"change","status":"reverted","segment_ids":[6]}]}
    """

    @Test func separatesQuestionsFromRepairs() throws {
        let state = try decode(ProofreadingState.self, state)
        #expect(state.waiting.map(\.id) == ["n", "d"])
        #expect(state.waiting.first?.segmentIds == ["2", "3"])
        #expect(state.waiting.map(\.question) == ["「李炭」這個名字寫對了嗎？", "這裡要改成建議的寫法嗎？"])
        #expect(state.changes.map(\.id) == ["c", "r"])
        #expect(try decode(ProofreadingItem.self, #"{"id":"w","kind":"doubt","status":"minor","segment_ids":[1],"quote":""}"#).question == "這句話聽起來對嗎？")
        #expect(state.headline == "修正 1 句，還有 2 處等你確認")
        // A minor doubt can be looked at, but waits for nobody.
        #expect(state.minor.map(\.id) == ["m"])
        #expect(state.minorNote == "另有 1 處小疑問沒有其他證據，先保留目前的寫法。")
    }

    @Test func explainsTheEarlyStopAndNeverRoundsUp() throws {
        let report = try #require(try decode(ProofreadingState.self, state).report)
        #expect(report.ending == "第 2 輪之後沒有新的線索，提早停止（上限 7 輪）。")
        #expect(ProofreadingReport.percent(99.9) == "99%")
    }

    @Test func aTranscriptWithoutAReportStillDecodes() throws {
        let state = try decode(ProofreadingState.self, #"{"report":null,"open":0,"revision":3,"items":[]}"#)
        #expect(state.report == nil)
        #expect(state.waiting.isEmpty)
        #expect(state.minorNote == nil)
    }

    @Test func decisionsSendOnlyWhatWasChosen() throws {
        #expect(try object(ProofreadingDecision(action: .keep)) == ["action": "keep"])
        #expect(try object(ProofreadingDecision(action: .edit, text: "李坦", remember: true, baseRevision: 7))
            == ["action": "edit", "text": "李坦", "remember": true, "base_revision": 7])
    }

    @Test func correctionIsOfferedOnlyByServersThatHaveIt() throws {
        #expect(try decode(AppConfig.self, #"{"ai_available":true}"#).canChooseCorrection == false)
        let config = try decode(AppConfig.self, #"{"ai_available":true,"correction_passes":3}"#)
        #expect(config.canChooseCorrection)
        #expect(config.defaultCorrection == .standard)
        let untouched = try object(TranscribeRequest(languageSelection: String?.none.languageSelection, correctionPasses: nil))
        #expect(untouched["correction_passes"] == nil)
        #expect(try object(CorrectionRequest(passes: 7)) == ["passes": 7])
    }

    @Test func marksWholeWordsFirst() {
        func words(_ marked: AttributedString) -> [String] {
            marked.runs.filter { $0.underlineStyle != nil }.map { String(marked[$0.range].characters) }
        }
        #expect(ReviewText.places(of: ["form"], in: "The information came form there").count == 1)
        #expect(words(ReviewText.marked("The information came form there", words: ["form"])) == ["form"])
        #expect(words(ReviewText.marked("The information came", words: ["form"])) == ["form"])
    }

    @Test func marksEveryPlaceTheWordOccurs() {
        let marked = ReviewText.marked("李炭說李炭", words: ["李炭"])
        #expect(marked.runs.filter { $0.underlineStyle != nil }.count == 2)
        #expect(String(marked.characters) == "李炭說李炭")
        #expect(ReviewText.marked("字", words: [""]).runs.allSatisfy { $0.underlineStyle == nil })
    }

    /// One name, heard as three. The choice is a single tap, and the lines to
    /// listen to show each spelling, not every word that contains it.
    @Test func aNameWithSeveralSpellingsIsAChoice() throws {
        let item = try decode(ProofreadingItem.self, #"{"id":"n","kind":"name","status":"open","segment_ids":[1,2],"quote":"REM","spellings":["Realm","RE-M"]}"#)
        #expect(item.choices == ["REM", "Realm", "RE-M"])
        #expect(item.question == "這個名字哪一種寫法才對？")
        #expect(try decode(ProofreadingState.self, state).waiting.first?.choices == [])
        let line = "We remove RE-M, then REM and Realm's team open a new realm"
        let marked = ReviewText.marked(line, words: item.choices)
        #expect(marked.runs.filter { $0.underlineStyle != nil }.map { String(marked[$0.range].characters) } == ["RE-M", "REM", "Realm"])
        #expect(ReviewText.places(of: ["REM"], in: "We remove it").isEmpty)
        #expect(ReviewText.places(of: ["Realm"], in: "Realmé remains").isEmpty)
        #expect(ReviewText.places(of: ["李炭"], in: "請李炭老師").count == 1)
    }

    /// The recogniser wrote genie every time, and only the AI takes it for GenAI.
    @Test func aWordTheAIDoubtsIsOneChoice() throws {
        let item = try decode(ProofreadingItem.self, #"{"id":"g","kind":"name","status":"open","segment_ids":[1,2],"quote":"genie","spellings":["GenAI"],"guess":true,"reason":"辨識時有 2 處都寫成「genie」。"}"#)
        #expect(item.choices == ["genie", "GenAI"])
        #expect(item.question == "講者說的是哪一個詞？")
        let marked = ReviewText.marked("Genie's here, ask the genie", words: item.marked)
        #expect(marked.runs.filter { $0.underlineStyle != nil }.map { String(marked[$0.range].characters) } == ["Genie", "genie"])
        #expect(try decode(ProofreadingState.self, #"{"open":1,"items":[{"id":"g","kind":"name","status":"open","quote":"genie","spellings":["GenAI"],"guess":true}]}"#).namesNote == nil)
    }

    @Test func offersOnlyVideosWorthResuming() throws {
        let page = try decode(VideoPage.self, """
        {"videos":[
          {"id":"older","has_media":true,"duration_ms":600000,"last_played_ms":60000,"last_played_at":"2026-12-01T00:00:00Z"},
          {"id":"newer","has_media":true,"duration_ms":600000,"last_played_ms":90000,"last_played_at":"2026-12-03T00:00:00Z","proofreading_open":2},
          {"id":"glanced","has_media":true,"duration_ms":600000,"last_played_ms":2000,"last_played_at":"2026-12-04T00:00:00Z"},
          {"id":"credits","has_media":true,"duration_ms":600000,"last_played_ms":590000,"last_played_at":"2026-12-04T00:00:00Z"},
          {"id":"done","has_media":true,"duration_ms":600000,"last_played_ms":600000}]}
        """)
        #expect(LibraryOverview.resumable(page.videos).map(\.id) == ["newer", "older"])
        #expect(page.videos[1].proofreadingOpen == 2)
        #expect(LibraryOverview.isFinished(page.videos[4]))
        #expect(LibraryOverview.length(65 * 60_000) == "1 小時 5 分")
    }

    @Test func aChineseVideoIsNotShownTwice() {
        #expect(SubtitleLines.repeatsSource("今天談正則化", "今天談正則化。"))
        #expect(SubtitleLines.repeatsSource("關於新功能,我們打算11月15號上線訂閱制", "關於新功能，我們打算在 11 月 15 日上線訂閱制"))
        // Different enough to be worth reading: a word was misheard.
        #expect(!SubtitleLines.repeatsSource("Alpha 射程0.1跟射程時結果會差非常多", "Alpha 設定 0.1 跟設定時結果會差非常多"))
        #expect(!SubtitleLines.repeatsSource("Open a Notebook", "打開 Notebook"))
        #expect(!SubtitleLines.repeatsSource("", "譯文"))
        let segments = [Segment(id: "1", startMs: 0, endMs: 9, sourceText: "今天談", translatedText: ""),
                        Segment(id: "2", startMs: 9, endMs: 20, sourceText: "正則化", translatedText: "")]
        let cue = TranslationCue(id: "c", startMs: 0, endMs: 20, text: "今天談正則化。", sourceSegmentIds: ["1", "2"])
        #expect(SubtitleLines.build(segments: segments, cues: [cue], mode: .bilingual).allSatisfy { $0.secondary == nil })
    }
}
