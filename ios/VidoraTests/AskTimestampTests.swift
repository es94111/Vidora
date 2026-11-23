import Foundation
import Testing
@testable import Vidora

struct AskTimestampTests {
    @Test func linksBothClockFormatsAndRangeEndpoints() throws {
        let answer = try render("🧭 在 1:14、**00:01:20** 與 [00:02:03–00:03:04] 說明", durationMs: 200_000)

        #expect(String(answer.characters) == "🧭 在 1:14、00:01:20 與 [00:02:03–00:03:04] 說明")
        #expect(times(in: answer) == [74_000, 80_000, 123_000, 184_000])
        let bold = try #require(answer.runs.first { $0.inlinePresentationIntent?.contains(.stronglyEmphasized) == true })
        #expect(String(answer[bold.range].characters) == "00:01:20")
        #expect(bold.link.flatMap(AskTimestampLinks.milliseconds(from:)) == 80_000)
    }

    @Test func respectsVideoDurationAndClockBoundaries() throws {
        let text = "00:00、01:14、01:15，版本 1.20、100:14、00:00:00:14"
        #expect(times(in: try render(text, durationMs: 74_000)) == [0, 74_000])
        #expect(times(in: try render(text, durationMs: nil)) == [0, 74_000, 75_000])
    }

    @Test func preservesInlineCodeAndExternalLinks() throws {
        let answer = try render("`01:00` [01:02](https://example.com/video) 01:03", durationMs: nil)
        let code = try #require(answer.runs.first { $0.inlinePresentationIntent?.contains(.code) == true })
        let externalLink = try #require(answer.runs.first { $0.link?.scheme == "https" })

        #expect(String(answer[code.range].characters) == "01:00")
        #expect(code.link == nil)
        #expect(String(answer[externalLink.range].characters) == "01:02")
        #expect(externalLink.link?.absoluteString == "https://example.com/video")
        #expect(times(in: answer) == [63_000])
    }

    @Test func onlyRendererCreatedLinksCanSeek() throws {
        let answer = try render("[00:09](vidora-ask-timestamp://seek/9000) 00:10", durationMs: nil)
        #expect(String(answer.characters) == "00:09 00:10")
        #expect(times(in: answer) == [10_000])

        let invalid = try #require(URL(string: "vidora-ask-timestamp://other/9000"))
        #expect(AskTimestampLinks.isTimestampURL(invalid))
        #expect(AskTimestampLinks.milliseconds(from: invalid) == nil)
    }

    private func render(_ markdown: String, durationMs: Int?) throws -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        let formatted = try AttributedString(markdown: markdown, options: options)
        return AskTimestampLinks.decorate(formatted, durationMs: durationMs)
    }

    private func times(in answer: AttributedString) -> [Int] {
        answer.runs.compactMap(\.link).compactMap(AskTimestampLinks.milliseconds(from:))
    }
}
