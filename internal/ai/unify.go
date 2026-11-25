package ai

import (
	"fmt"
	"strings"
)

// UnifyItem is one translated unit the consistency pass reviews: its source
// text and the current Traditional Chinese rendering.
type UnifyItem struct {
	ID     int64
	Source string
	Text   string
}

// UnifyTerm is one source term whose renderings drifted across the video;
// Unified is the single rendering the whole video should adopt.
type UnifyTerm struct {
	Source  string
	Unified string
}

// unifyMineChunk and unifyFixChunk bound each request. Mining stays larger
// because it only reports the drifted terms; fixing returns whole rewritten
// cue texts, so it carries fewer items per request.
const (
	unifyMineChunk = 60
	unifyFixChunk  = 30
)

const unifyMinePrefix = "檢查下列各段的 source（原文）與 text（繁體中文譯文），找出譯法不一致的原文詞彙：" +
	"同一個詞在不同段落被譯成不同的中文。依術語表判斷：術語表已規定的譯名視為標準譯法。" +
	"只回 JSON：{\"terms\":[{\"source\":\"原文詞\",\"variants\":[\"譯法甲\",\"譯法乙\"],\"unified\":\"譯法甲\"}]}。" +
	"unified 必須是 variants 的其中一個，選較自然的台灣用語，多數段落使用的譯法優先。" +
	"沒有不一致就回 {\"terms\":[]}。\n"

const unifyFixPrefix = "依「統一譯法表」與「術語表」修正譯文，讓同一個原文詞彙全片使用同一個譯法。" +
	"只修正譯法不一致或違反術語表的詞，其他文字、語氣與句型維持原樣；不需要修正的項目不要回傳。" +
	"字幕結尾不加句號、逗號、頓號、分號或冒號，可保留問號與驚嘆號；不要使用引號「」『』或刪節號……。" +
	"中文與英文、數字或希臘字母之間保留半形空格；術語表中原文與譯名相同的術語保留原文拼法。" +
	JSONReplyRules +
	"只回 JSON：{\"fixes\":[{\"id\":1,\"text\":\"修正後譯文\"}]}。每個 id 最多回傳一次，且必須是輸入的 id。\n"

// UnifyCueTexts runs the two consistency phases: mine the terms whose
// renderings drifted, then rewrite only the cues that deviate. onChunk is
// called after every request with the stage name ("mine" or "fix"); returning
// an error from it aborts the pass (used for job cancellation).
func UnifyCueTexts(complete CompleteFunc, items []UnifyItem, glossary []GlossaryTerm,
	onChunk func(stage string, done, total int) error) (map[int64]string, error) {
	terms, err := MineUnifyTerms(complete, items, glossary, func(done, total int) error {
		if onChunk == nil {
			return nil
		}
		return onChunk("mine", done, total)
	})
	if err != nil {
		return nil, err
	}
	return UnifyTranslations(complete, items, terms, glossary, func(done, total int) error {
		if onChunk == nil {
			return nil
		}
		return onChunk("fix", done, total)
	})
}

// MineUnifyTerms asks the model which source terms are rendered inconsistently
// across the items. Later chunks repeating a source term are ignored (first
// spelling wins, like the lexicon).
func MineUnifyTerms(complete CompleteFunc, items []UnifyItem, glossary []GlossaryTerm,
	onChunk func(done, total int) error) ([]UnifyTerm, error) {
	total := max(1, (len(items)+unifyMineChunk-1)/unifyMineChunk)
	terms := []UnifyTerm{}
	seen := map[string]bool{}
	for start := 0; start < len(items); start += unifyMineChunk {
		end := min(len(items), start+unifyMineChunk)
		mined, err := mineUnifyChunk(complete, items[start:end], glossary)
		if err != nil {
			return nil, err
		}
		for _, term := range mined {
			key := strings.ToLower(term.Source)
			if seen[key] {
				continue
			}
			seen[key] = true
			terms = append(terms, term)
		}
		if onChunk != nil {
			if err := onChunk(min((start+unifyMineChunk)/unifyMineChunk, total), total); err != nil {
				return nil, err
			}
		}
	}
	return terms, nil
}

// UnifyTranslations returns corrected text for the items whose wording must
// change to match the unified term map or the glossary. An item the model does
// not report keeps its current text, so an incomplete reply degrades to "no
// change" instead of losing a cue.
func UnifyTranslations(complete CompleteFunc, items []UnifyItem, terms []UnifyTerm, glossary []GlossaryTerm,
	onChunk func(done, total int) error) (map[int64]string, error) {
	total := max(1, (len(items)+unifyFixChunk-1)/unifyFixChunk)
	fixes := map[int64]string{}
	for start := 0; start < len(items); start += unifyFixChunk {
		end := min(len(items), start+unifyFixChunk)
		chunk, err := fixUnifyChunk(complete, items[start:end], terms, glossary)
		if err != nil {
			return nil, err
		}
		for id, text := range chunk {
			fixes[id] = text
		}
		if onChunk != nil {
			if err := onChunk(min((start+unifyFixChunk)/unifyFixChunk, total), total); err != nil {
				return nil, err
			}
		}
	}
	return fixes, nil
}

// unifyItemRows renders the 待檢查片段／待修正片段 payload entries.
func unifyItemRows(items []UnifyItem) []orderedObject {
	rows := make([]orderedObject, 0, len(items))
	for _, item := range items {
		rows = append(rows, orderedObject{{"id", int(item.ID)}, {"source", item.Source}, {"text", item.Text}})
	}
	return rows
}

// unifyReplyError explains a reply the parser could not read at all.
func unifyReplyError(ids []int, raw, name, message string) error {
	return &TranslationFormatError{
		Message: fmt.Sprintf("翻譯服務回傳的內容無法解析（%s：%s），請稍後重試。", name, message),
		Detail:  TranslationDetail(ids, []int{}, raw, []int{}, nil),
	}
}

func unifyIDs(items []UnifyItem) []int {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, int(item.ID))
	}
	return ids
}

// mineUnifyChunk asks the model which source terms are rendered inconsistently
// within one chunk of items.
func mineUnifyChunk(complete CompleteFunc, items []UnifyItem, glossary []GlossaryTerm) ([]UnifyTerm, error) {
	prompt := unifyMinePrefix +
		"術語表：\n" + glossaryDictionary(glossary) + "\n" +
		"待檢查片段：\n" + pyJSONValue(unifyItemRows(items))
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return nil, err
	}
	ids := unifyIDs(items)
	parsed, parseErr := ParseJSONReply(raw)
	if parseErr != nil {
		return nil, unifyReplyError(ids, raw, "JSONDecodeError", pythonJSONDecodeError(raw))
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return nil, unifyReplyError(ids, raw, "AttributeError",
			fmt.Sprintf("'%s' object has no attribute 'get'", pythonTypeName(parsed)))
	}
	terms := []UnifyTerm{}
	seen := map[string]bool{}
	for _, entry := range listOf(fields["terms"]) {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		source := textOf(item["source"])
		unified := textOf(item["unified"])
		if source == "" || unified == "" {
			continue
		}
		key := strings.ToLower(source)
		if seen[key] {
			continue
		}
		seen[key] = true
		terms = append(terms, UnifyTerm{Source: source, Unified: unified})
	}
	return terms, nil
}

// fixUnifyChunk returns corrected texts for one chunk of items.
func fixUnifyChunk(complete CompleteFunc, items []UnifyItem, terms []UnifyTerm, glossary []GlossaryTerm) (map[int64]string, error) {
	termGlossary := make([]GlossaryTerm, 0, len(terms))
	for _, term := range terms {
		termGlossary = append(termGlossary, GlossaryTerm{Source: term.Source, Target: term.Unified})
	}
	prompt := unifyFixPrefix +
		"術語表：\n" + glossaryDictionary(glossary) + "\n" +
		"統一譯法表：\n" + glossaryDictionary(termGlossary) + "\n" +
		"待修正片段：\n" + pyJSONValue(unifyItemRows(items))
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return nil, err
	}
	ids := unifyIDs(items)
	parsed, parseErr := ParseJSONReply(raw)
	if parseErr != nil {
		return nil, unifyReplyError(ids, raw, "JSONDecodeError", pythonJSONDecodeError(raw))
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return nil, unifyReplyError(ids, raw, "AttributeError",
			fmt.Sprintf("'%s' object has no attribute 'get'", pythonTypeName(parsed)))
	}
	current := map[int64]string{}
	for _, item := range items {
		current[item.ID] = item.Text
	}
	fixes := map[int64]string{}
	for _, entry := range listOf(fields["fixes"]) {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		id, ok := optionalInt(item["id"])
		if !ok {
			continue
		}
		text := textOf(item["text"])
		if text == "" {
			continue
		}
		key := int64(id)
		wanted, present := current[key]
		if !present {
			continue
		}
		if _, seen := fixes[key]; seen {
			continue
		}
		if text == wanted {
			continue
		}
		fixes[key] = text
	}
	return fixes, nil
}
