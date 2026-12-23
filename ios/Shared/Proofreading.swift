import Foundation

/// How many rounds of AI proofreading a new transcript gets. The number is a
/// limit: the server stops as soon as there is nothing new to go by.
enum CorrectionQuality: Int, CaseIterable, Identifiable, Sendable {
    case best = 7
    case standard = 3
    case quick = 1
    case off = 0

    var id: Int { rawValue }

    var label: String {
        switch self {
        case .best: "最高品質"
        case .standard: "標準"
        case .quick: "快速"
        case .off: "不校正"
        }
    }

    var hint: String {
        switch self {
        case .best: "最多校正 7 輪，沒有新的線索就提早停止。"
        case .standard: "最多校正 3 輪，完成得比較快。"
        case .quick: "只校正 1 輪。"
        case .off: "保留語音辨識的原始文字，之後仍可再校正。"
        }
    }
}

/// One place in the proofreading report: a repair (`change`), a word that is
/// still unclear (`doubt`), or a name only a person can spell (`name`).
struct ProofreadingItem: Decodable, Sendable, Identifiable, Hashable {
    struct Part: Decodable, Sendable, Hashable {
        let text: String
        let was: String
        let changed: Bool

        private enum CodingKeys: String, CodingKey { case text, was, changed }

        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            text = container.flexibleString(.text) ?? ""
            was = container.flexibleString(.was) ?? ""
            changed = (try? container.decodeIfPresent(Bool.self, forKey: .changed)) ?? false
        }
    }

    let id: String
    let kind: String
    let status: String
    let segmentIds: [String]
    let startMs: Int
    let endMs: Int
    let text: String
    let quote: String
    /// Other ways the same name is written. The sound does not tell which one is
    /// right; the one that is chosen replaces them all.
    let spellings: [String]
    /// Only the AI takes the word for the one in `spellings`. Neither the transcript nor
    /// the recording has it.
    let guess: Bool
    let reason: String
    let heard: String
    let suggestion: String
    let parts: [Part]
    /// How many other sentences use the same wording.
    let elsewhere: Int

    private enum CodingKeys: String, CodingKey {
        case id, kind, status, segmentIds, startMs, endMs, text, quote, spellings, guess, reason, heard, suggestion, parts, elsewhere
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = container.flexibleString(.id) ?? ""
        kind = container.flexibleString(.kind) ?? ""
        status = container.flexibleString(.status) ?? ""
        segmentIds = container.flexibleStrings(.segmentIds)
        startMs = container.flexibleInt(.startMs) ?? 0
        endMs = container.flexibleInt(.endMs) ?? 0
        text = container.flexibleString(.text) ?? ""
        quote = container.flexibleString(.quote) ?? ""
        spellings = container.flexibleStrings(.spellings)
        guess = (try? container.decodeIfPresent(Bool.self, forKey: .guess)) ?? false
        reason = container.flexibleString(.reason) ?? ""
        heard = container.flexibleString(.heard) ?? ""
        suggestion = container.flexibleString(.suggestion) ?? ""
        parts = ((try? container.decodeIfPresent([Part].self, forKey: .parts)) ?? nil) ?? []
        elsewhere = container.flexibleInt(.elsewhere) ?? 0
    }

    var isName: Bool { kind == "name" }
    var isChange: Bool { kind == "change" }
    var needsAnswer: Bool { !isChange && status == "open" }
    /// What a name may be, when there is more than one way it was written.
    var choices: [String] { spellings.isEmpty ? [] : [quote] + spellings }
    /// What to mark in a sentence. An ordinary word begins one with a capital.
    var marked: [String] {
        let words = [quote] + spellings
        return guess ? words + words.map { $0.prefix(1).uppercased() + $0.dropFirst() } : words
    }

    var question: String {
        if guess { return "講者說的是哪一個詞？" }
        if !choices.isEmpty { return "這個名字哪一種寫法才對？" }
        if isName { return "「\(quote)」這個名字寫對了嗎？" }
        if !suggestion.isEmpty { return "這裡要改成建議的寫法嗎？" }
        return quote.isEmpty ? "這句話聽起來對嗎？" : "「\(quote)」聽起來對嗎？"
    }
}

struct ProofreadingReport: Decodable, Sendable {
    struct Round: Decodable, Sendable, Identifiable {
        let round: Int
        let fixed: Int
        let doubts: Int
        /// Sentences without a problem after this round, 0–100.
        let sound: Double

        var id: Int { round }

        private enum CodingKeys: String, CodingKey { case round, fixed, doubts, sound }

        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            round = container.flexibleInt(.round) ?? 0
            fixed = container.flexibleInt(.fixed) ?? 0
            doubts = container.flexibleInt(.doubts) ?? 0
            sound = (try? container.decodeIfPresent(Double.self, forKey: .sound)) ?? 0
        }
    }

    let limit: Int
    let stopped: String
    let startSound: Double
    let rounds: [Round]

    private enum CodingKeys: String, CodingKey { case limit, stopped, startSound, rounds }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        limit = container.flexibleInt(.limit) ?? 0
        stopped = container.flexibleString(.stopped) ?? ""
        startSound = (try? container.decodeIfPresent(Double.self, forKey: .startSound)) ?? 0
        rounds = ((try? container.decodeIfPresent([Round].self, forKey: .rounds)) ?? nil) ?? []
    }

    /// Why proofreading ended when it did.
    var ending: String {
        let count = rounds.count
        if count == 0 { return "" }
        if stopped == "limit" { return "做滿 \(count) 輪，最後一輪仍有修正，可以再校正一次。" }
        return count < limit
            ? "第 \(count) 輪之後沒有新的線索，提早停止（上限 \(limit) 輪）。"
            : "第 \(count) 輪之後沒有新的線索。"
    }

    /// Rounded down: one unclear sentence must never read as 100%.
    static func percent(_ value: Double) -> String { "\(Int(value.rounded(.down)))%" }
}

/// GET /api/videos/{id}/proofreading. `report` is null when the transcript
/// has not been proofread.
struct ProofreadingState: Decodable, Sendable {
    let report: ProofreadingReport?
    let open: Int
    let revision: Int
    let items: [ProofreadingItem]

    private enum CodingKeys: String, CodingKey { case report, open, revision, items }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        report = (try? container.decodeIfPresent(ProofreadingReport.self, forKey: .report)) ?? nil
        open = container.flexibleInt(.open) ?? 0
        revision = container.flexibleInt(.revision) ?? 0
        items = ((try? container.decodeIfPresent([ProofreadingItem].self, forKey: .items)) ?? nil) ?? []
    }

    var waiting: [ProofreadingItem] { items.filter(\.needsAnswer) }
    var changes: [ProofreadingItem] { items.filter(\.isChange) }
    /// Doubts that nothing else supports. Nobody is asked, but they can be looked at.
    var minor: [ProofreadingItem] { items.filter { $0.status == "minor" } }

    var minorNote: String? {
        minor.isEmpty ? nil : "另有 \(minor.count) 處小疑問沒有其他證據，先保留目前的寫法。"
    }

    /// Names are asked about on top of the unclear words each round counts.
    var namesNote: String? {
        let names = waiting.filter { $0.isName && !$0.guess }.count
        return names > 0 ? "等你確認的包含 \(names) 個人名：聽得到讀音，但無法確定是哪幾個字。" : nil
    }

    var headline: String {
        let repaired = changes.filter { $0.status == "applied" || $0.status == "edited" }.count
        let done = repaired > 0 ? "修正 \(repaired) 句" : "沒有需要修正的字"
        return open > 0 ? "\(done)，還有 \(open) 處等你確認" : done
    }
}

/// POST /api/videos/{id}/proofreading/{item}. Options left out keep the
/// server's defaults.
struct ProofreadingDecision: Encodable, Sendable, Equatable {
    enum Action: String, Encodable, Sendable { case accept, revert, keep, edit, reopen }

    let action: Action
    var text: String?
    /// Change the same wording in the rest of the video too.
    var everywhere: Bool?
    /// Use this spelling for later videos as well.
    var remember: Bool?
    var baseRevision: Int?
}

struct ProofreadingDecisionResult: Decodable, Sendable {
    let changed: Int
    let state: ProofreadingState

    private enum CodingKeys: String, CodingKey { case changed }

    init(from decoder: Decoder) throws {
        changed = try decoder.container(keyedBy: CodingKeys.self).flexibleInt(.changed) ?? 0
        state = try ProofreadingState(from: decoder)
    }
}
