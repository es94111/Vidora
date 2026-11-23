import Foundation

struct AskPromptInvitation: Decodable, Identifiable, Sendable {
    let id: String
    let createdAt: String
    let votes: Int
}

struct AskPromptReview: Decodable, Identifiable, Sendable {
    let id: String
    let cases: [AskPromptReviewCase]
}

enum AskPromptChoice: String, CaseIterable, Codable, Identifiable, Sendable {
    case a, b, tie

    var id: String { rawValue }

    var label: String {
        switch self {
        case .a: "回答 A"
        case .b: "回答 B"
        case .tie: "平手"
        }
    }
}

struct AskPromptReviewCase: Decodable, Identifiable, Sendable {
    struct Turn: Decodable, Sendable {
        let role: String
        let content: String
    }

    let id: String
    let question: String
    let transcript: String
    let history: [Turn]?
    let a: String
    let b: String
    let choice: AskPromptChoice?
    let reason: String?
}

struct AskPromptReviewVote: Decodable, Sendable {
    let caseId: String
    let choice: AskPromptChoice
    let reason: String
}

private struct AskPromptReviewInvitations: Decodable, Sendable {
    let rounds: [AskPromptInvitation]
}

private struct AskPromptReviewVoteBody: Encodable, Sendable {
    let choice: AskPromptChoice
    let reason: String
}

extension APIClient {
    func askPromptInvitations() async throws -> [AskPromptInvitation] {
        let data: AskPromptReviewInvitations = try await get("/api/ask-prompt-reviews", timeout: 15)
        return data.rounds
    }

    func askPromptReview(_ id: String) async throws -> AskPromptReview {
        try await get("/api/ask-prompt-reviews/\(id)", timeout: 15)
    }

    func saveAskPromptVote(roundID: String, caseID: String, choice: AskPromptChoice, reason: String) async throws -> AskPromptReviewVote {
        try await send("PUT", "/api/ask-prompt-reviews/\(roundID)/votes/\(caseID)",
                       body: AskPromptReviewVoteBody(choice: choice, reason: reason))
    }
}
