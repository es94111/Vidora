package ai

// Message is one entry of the chat transcript an AI call sends. Content is a
// plain string for text turns and a list of parts for a vision turn.
type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// CompleteFunc performs one model call and returns its raw text reply. Every
// AI stage takes one so the HTTP layer, retries and the tests stay separate.
type CompleteFunc func(messages []Message, jsonMode bool) (string, error)
