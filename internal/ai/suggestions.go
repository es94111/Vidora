package ai

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
)

// ResponseInstructions is appended to the Ask AI prompt so the model returns
// the answer together with the follow-up questions in one round trip.
const ResponseInstructions = `只回傳 JSON 物件，格式為 {"answer":"Markdown 回答",` +
	`"suggestions":{"similar":["問題一","問題二","問題三"],` +
	`"related":["問題四","問題五","問題六"]}}。` +
	"answer 只放回答正文，不要放建議問題。依據這次提問、回答與影片內容，" +
	"similar 提供 3 個針對同一主題進一步理解的類似問題，" +
	"related 提供 3 個不同角度、相關或延伸主題的問題。" +
	"六題皆以觀看者口吻寫成可直接提問的完整問句，使用台灣繁體中文，每題不超過 160 字，" +
	"彼此不得重複，也不要重複原問題或先前已問過的問題；不要預設字幕未提及的事實。" +
	JSONReplyRules

// MaxSuggestionLength is the longest question the interface can show.
const MaxSuggestionLength = 160

// invisiblePrefixes are stripped from a model reply: chat models prefix JSON
// with a byte order mark or a zero-width space often enough to matter.
const invisiblePrefixes = "\ufeff\u200b\u200c\u200d\u2060"

// ErrNoJSON reports that a reply held no JSON object at all.
var ErrNoJSON = errors.New("ai: reply is not JSON")

// ParseJSONReply decodes a model reply, tolerating code fences, invisible
// prefixes and surrounding prose.
func ParseJSONReply(raw string) (any, error) {
	text := strings.Trim(raw, invisiblePrefixes+" \t\r\n")
	if strings.HasPrefix(text, "```") {
		newline := strings.Index(text, "\n")
		if newline != -1 {
			text = text[newline+1:]
		} else {
			text = text[3:]
		}
		text = strings.TrimRight(text, " \t\r\n")
		if strings.HasSuffix(text, "```") {
			text = text[:len(text)-3]
		}
		text = strings.Trim(text, invisiblePrefixes+" \t\r\n")
	}
	var value any
	if err := decodeWholeReply(text, &value); err == nil {
		return value, nil
	}
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start >= 0 && start < end {
		if err := decodeWholeReply(text[start:end+1], &value); err == nil {
			return value, nil
		}
	}
	return nil, ErrNoJSON
}

// decodeWholeReply decodes exactly one JSON value: a reply with an extra value
// after it is rejected, the way json.loads rejects it.
func decodeWholeReply(text string, value *any) error {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrNoJSON
	}
	return nil
}

// QuestionKey is the comparison form of a question: case and punctuation are
// dropped so “什麼是 RAG？” and “什麼是 RAG” count as the same question.
func QuestionKey(text string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// SuggestionGroups is the follow-up questions of one answer.
type SuggestionGroups struct {
	Similar []string
	Related []string
}

// NormalizeSuggestions replaces missing or unusable questions with the
// fallbacks, so the interface always has something to show.
func NormalizeSuggestions(value any, question string) SuggestionGroups {
	payload, _ := value.(map[string]any)
	focus := "「" + headRunes(collapseWhitespace(question), 48) + "」"
	defaults := [2][]string{
		{
			"可以換個方式解釋" + focus + "嗎？",
			"能用具體例子說明" + focus + "嗎？",
			"關於" + focus + "，有哪些常見誤解？",
			"關於" + focus + "，還有哪些重要細節？",
			"如何檢查自己是否理解" + focus + "？",
			"初學者可以如何理解" + focus + "？",
			"關於" + focus + "，有哪些需要留意的限制？",
		},
		{
			"這個主題和影片的其他重點有什麼關聯？",
			"如何將影片中的觀念應用到實際情境？",
			"影片還有哪些值得深入了解的觀點？",
			"學習這個主題前，需要哪些基礎知識？",
			"影片中的不同觀念可以如何比較？",
			"看完這部影片後，可以練習哪些內容？",
			"有哪些問題可以幫助我回顧整部影片？",
		},
	}
	groups := [2]string{"similar", "related"}
	seen := map[string]bool{QuestionKey(question): true}
	selected := [2][]string{}
	for index, group := range groups {
		candidates := []string{}
		if list, ok := payload[group].([]any); ok {
			if len(list) > 20 {
				list = list[:20]
			}
			for _, item := range list {
				if text, ok := item.(string); ok {
					candidates = append(candidates, text)
				}
			}
		}
		candidates = append(candidates, defaults[index]...)
		chosen := []string{}
		for _, candidate := range candidates {
			text := collapseWhitespace(candidate)
			key := QuestionKey(text)
			if key == "" || seen[key] || len([]rune(text)) > MaxSuggestionLength {
				continue
			}
			seen[key] = true
			chosen = append(chosen, text)
			if len(chosen) == 3 {
				break
			}
		}
		selected[index] = chosen
	}
	return SuggestionGroups{Similar: selected[0], Related: selected[1]}
}

// ParseReply splits a model reply into the answer and its follow-up questions.
//
// Older providers ignore JSON mode; their readable answer is kept rather than
// replaced by the fallback text.
func ParseReply(raw any, question, fallbackAnswer string) (string, SuggestionGroups) {
	text := ""
	if value, ok := raw.(string); ok {
		text = strings.Trim(strings.Trim(strings.TrimSpace(value), "\ufeff\u200b\u200c\u200d\u2060"), " \t\r\n")
	}
	payload, err := ParseJSONReply(text)
	if err != nil {
		answer := fallbackAnswer
		if text != "" && !strings.HasPrefix(text, "{") && !strings.HasPrefix(text, "```json") {
			answer = text
		}
		return answer, NormalizeSuggestions(nil, question)
	}
	fields, ok := payload.(map[string]any)
	if !ok {
		return fallbackAnswer, NormalizeSuggestions(nil, question)
	}
	answer, ok := fields["answer"].(string)
	if !ok || strings.TrimSpace(answer) == "" {
		return fallbackAnswer, NormalizeSuggestions(nil, question)
	}
	return strings.TrimSpace(answer), NormalizeSuggestions(fields["suggestions"], question)
}

// collapseWhitespace joins the words of text with single spaces.
func collapseWhitespace(text string) string {
	return strings.Join(strings.FieldsFunc(text, isPythonSpace), " ")
}

func isPythonSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0x1c, 0x1d, 0x1e, 0x1f, 0x85, 0xa0:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}
