import Foundation

enum CaptionMode: String, CaseIterable, Identifiable, Sendable {
    case source
    case translation
    case bilingual

    var id: String { rawValue }

    var label: String {
        switch self {
        case .source: "原文"
        case .translation: "譯文"
        case .bilingual: "雙語"
        }
    }
}

/// One row of the subtitle list, backed by a source segment or translation cue.
struct SubtitleLine: Identifiable, Hashable, Sendable {
    enum Target: Hashable, Sendable {
        case segment(String)
        case cue(String)
    }

    let target: Target
    let startMs: Int
    let endMs: Int
    let primary: String
    let secondary: String?

    var id: String {
        switch target {
        case .segment(let id): "s-\(id)"
        case .cue(let id): "c-\(id)"
        }
    }
}

enum SubtitleLines {
    static func build(segments: [Segment], cues: [TranslationCue], mode: CaptionMode) -> [SubtitleLine] {
        switch mode {
        case .source:
            return segments.map {
                SubtitleLine(target: .segment($0.id), startMs: $0.startMs, endMs: $0.endMs, primary: $0.sourceText, secondary: nil)
            }
        case .translation:
            if !cues.isEmpty {
                return cues.map {
                    SubtitleLine(target: .cue($0.id), startMs: $0.startMs, endMs: $0.endMs, primary: $0.text, secondary: nil)
                }
            }
            return segments.compactMap { segment in
                let text = segment.translatedText.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !text.isEmpty else { return nil }
                return SubtitleLine(target: .segment(segment.id), startMs: segment.startMs, endMs: segment.endMs, primary: text, secondary: nil)
            }
        case .bilingual:
            var cueByFirstSegment: [String: TranslationCue] = [:]
            var continuations: Set<String> = []
            for cue in cues {
                guard let first = cue.sourceSegmentIds.first, cueByFirstSegment[first] == nil else { continue }
                cueByFirstSegment[first] = cue
                if cue.sourceText != nil {
                    continuations.formUnion(cue.sourceSegmentIds.dropFirst())
                }
            }
            return segments.compactMap { segment in
                guard !continuations.contains(segment.id) else { return nil }
                let cue = cueByFirstSegment[segment.id]
                if let cue, let source = cue.sourceText {
                    return SubtitleLine(target: .cue(cue.id), startMs: cue.startMs, endMs: cue.endMs,
                                        primary: source, secondary: cue.text)
                }
                let translation = cues.isEmpty ? segment.translatedText : cue?.text
                let trimmed = translation?.trimmingCharacters(in: .whitespacesAndNewlines)
                return SubtitleLine(target: .segment(segment.id), startMs: segment.startMs, endMs: segment.endMs,
                                    primary: segment.sourceText, secondary: (trimmed?.isEmpty ?? true) ? nil : trimmed)
            }
        }
    }

    /// The line playing at `milliseconds`: the last one that has started and
    /// not yet ended.
    static func activeIndex(in lines: [SubtitleLine], at milliseconds: Int) -> Int? {
        var low = 0
        var high = lines.count - 1
        var candidate: Int?
        while low <= high {
            let middle = (low + high) / 2
            if lines[middle].startMs <= milliseconds {
                candidate = middle
                low = middle + 1
            } else {
                high = middle - 1
            }
        }
        guard let candidate, milliseconds < lines[candidate].endMs else { return nil }
        return candidate
    }
}

/// One cue of the player's native text track, already escaped for WebVTT.
struct CaptionCue: Equatable, Sendable {
    let startMs: Int
    let endMs: Int
    let text: String
}

/// Turns the subtitle lines on screen into the text track native fullscreen
/// and Picture in Picture show.
enum CaptionTrack {
    static func cues(lines: [SubtitleLine]) -> [CaptionCue] {
        lines.compactMap { line in
            guard line.endMs > line.startMs else { return nil }
            let parts = [line.primary, line.secondary ?? ""]
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
            guard !parts.isEmpty else { return nil }
            return CaptionCue(startMs: line.startMs, endMs: line.endMs, text: escape(parts.joined(separator: "\n")))
        }
    }

    /// WebVTT cue text reads `&`, `<` and `>` as markup.
    static func escape(_ text: String) -> String {
        text.replacingOccurrences(of: "&", with: "&amp;")
            .replacingOccurrences(of: "<", with: "&lt;")
            .replacingOccurrences(of: ">", with: "&gt;")
    }
}
