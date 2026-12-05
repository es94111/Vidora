import Foundation

struct ReadingDocument: Decodable, Identifiable, Sendable, Equatable {
    let kind: String
    let title: String
    let body: String
    let available: Bool
    let speechRevision: String?

    var id: String { kind }
    var isTranscript: Bool { kind.hasPrefix("transcript_") }
}

struct VideoReading: Decodable, Sendable {
    let documents: [ReadingDocument]
    let staleKinds: [String]?
    let invalidFormatKinds: [String]?
    let speechProviders: [String]?

    var availableDocuments: [ReadingDocument] { documents.filter(\.available) }

    var voices: [ReadingVoice] {
        [.system] + ReadingVoice.allCases.filter { speechProviders?.contains($0.rawValue) == true && $0 != .system }
    }
}

enum ReadingVoice: String, CaseIterable, Identifiable, Sendable {
    case system, openai, elevenlabs

    var id: Self { self }
    var title: String {
        switch self {
        case .system: "iPhone 語音"
        case .openai: "OpenAI"
        case .elevenlabs: "ElevenLabs"
        }
    }
}

struct ReadingSpeechRequest: Encodable, Sendable {
    let kind: String
    let provider: String
    let revision: String
    let part: Int
}

struct ReadingSpeechPart: Sendable {
    let data: Data
    let total: Int
}
