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
    /// A video in Chinese has one version, whatever was chosen before. Earlier releases
    /// of the server stored it as a translation; now it is the transcript.
    static func mode(_ chosen: CaptionMode, chineseOnly: Bool, hasCues: Bool) -> CaptionMode {
        guard chineseOnly else { return chosen }
        return hasCues ? .translation : .source
    }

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
            // A cue that brings its own source text is a line of its own and
            // replaces the rows it covers. Any other cue belongs to its first row.
            var lines: [SubtitleLine] = []
            var covered: Set<String> = []
            var cuesOfRow: [String: [TranslationCue]] = [:]
            for cue in cues {
                if let source = cue.sourceText {
                    lines.append(SubtitleLine(target: .cue(cue.id), startMs: cue.startMs, endMs: cue.endMs,
                                              primary: source, secondary: repeatsSource(source, cue.text) ? nil : cue.text))
                    covered.formUnion(cue.sourceSegmentIds)
                } else if let row = cue.sourceSegmentIds.first {
                    cuesOfRow[row, default: []].append(cue)
                }
            }
            let texts = Dictionary(segments.map { ($0.id, $0.sourceText) }, uniquingKeysWith: { first, _ in first })
            for segment in segments where !covered.contains(segment.id) {
                let own = cuesOfRow[segment.id] ?? []
                let translation = (cues.isEmpty ? segment.translatedText : own.map(\.text).joined())
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                let source = own.first.map { $0.sourceSegmentIds.compactMap { texts[$0] }.joined(separator: " ") } ?? segment.sourceText
                lines.append(SubtitleLine(target: .segment(segment.id), startMs: segment.startMs, endMs: segment.endMs,
                                          primary: segment.sourceText,
                                          secondary: translation.isEmpty || repeatsSource(source, translation) ? nil : translation))
            }
            return lines.sorted { ($0.startMs, $0.endMs) < ($1.startMs, $1.endMs) }
        }
    }

    /// Whether the "translation" of a Chinese video is only the same sentence
    /// tidied up. The website's core/captionText.ts follows the same rule.
    static func repeatsSource(_ source: String, _ translation: String) -> Bool {
        let sides = [units(source), units(translation)].sorted { $0.count < $1.count }
        let (shorter, longer) = (sides[0], sides[1])
        if shorter.isEmpty { return false }
        if shorter == longer { return true }
        guard shorter.contains(where: { $0.unicodeScalars.allSatisfy(\.properties.isIdeographic) }) else { return false }
        var left = longer.reduce(into: [String: Int]()) { $0[$1, default: 0] += 1 }
        let shared = shorter.count { unit in
            guard let count = left[unit], count > 0 else { return false }
            left[unit] = count - 1
            return true
        }
        return Double(shared) > Double(shorter.count) * 0.75
    }

    /// Han characters and kana one by one, everything else word by word.
    private static func units(_ text: String) -> [String] {
        var units: [String] = []
        var word = ""
        for character in text.precomposedStringWithCompatibilityMapping.lowercased() {
            let scalar = character.unicodeScalars.first!
            let single = scalar.properties.isIdeographic || (0x3041...0x30FF).contains(scalar.value)
            if !single, character.isLetter || character.isNumber {
                word.append(character)
                continue
            }
            if !word.isEmpty { units.append(word) }
            word = ""
            if single { units.append(String(character)) }
        }
        return word.isEmpty ? units : units + [word]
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
