package ai

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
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

// unifyInventoryEntry collects one source term's renderings across the whole
// video, so drift that never shows inside a single chunk is still visible.
type unifyInventoryEntry struct {
	source     string
	renderings []string
}

// unifyMineChunk and unifyFixChunk bound each request. Extraction stays larger
// because it only lists terms; fixing returns whole rewritten cue texts, so it
// carries fewer items per request.
const (
	unifyMineChunk = 60
	unifyFixChunk  = 30
)

// unifyInventoryPrefix asks each chunk for its term renderings; the entry cap
// matches unifyMineChunk so the guidance never drifts from the chunking.
var unifyInventoryPrefix = "列出本批片段中值得注意的術語（專有名詞、領域用詞、反覆出現的關鍵詞）與它在譯文 text 中實際使用的譯法。" +
	"同一個 source 在本批使用多種譯法時，每一種各列一次。" +
	JSONReplyRules +
	"只回 JSON：{\"renderings\":[{\"source\":\"原文詞\",\"rendering\":\"譯法\"}]}。最多 " +
	strconv.Itoa(unifyMineChunk) + " 筆；沒有就回 {\"renderings\":[]}。\n"

const unifyMinePrefix = "下面是整部影片各個術語實際使用的譯法清單（同一個 source 有多種譯法時，先辨別是否同義）。" +
	"依術語表判斷：術語表已規定的譯名視為標準譯法；原文與譯名相同的術語保留原文拼法。" +
	"回報需要統一的詞：unified 是統一後應採用的譯法——優先採用術語表規定的譯名，否則依語境選用台灣慣用譯名。同形異義詞不可統一，語意不明時略過，不以出現次數決定。" +
	JSONReplyRules +
	"只回 JSON：{\"terms\":[{\"source\":\"原文詞\",\"variants\":[\"譯法甲\",\"譯法乙\"],\"unified\":\"譯法甲\"}]}。沒有不一致就回 {\"terms\":[]}。\n"

const unifyFixPrefix = "依「統一譯法表」與「術語表」修正譯文，同一詞義全片採用一致譯法。若詞義或領域不同，保留各自譯法。影片自訂詞庫優先。逐句對照原文，不改動否定、條件、數字、時間、單位或識別字，不得搬移其他片段的資訊。" +
	"只替換譯法不一致或違反術語表的詞：其他文字、語氣、句型、標點與空格一律原樣保留；不需要修正的項目不要回傳。" +
	"換上的詞語本身不要附帶標點，也不使用引號「」『』或刪節號……。" +
	"術語表中原文與譯名相同的術語保留原文拼法。" +
	JSONReplyRules +
	"只回 JSON：{\"fixes\":[{\"id\":1,\"text\":\"修正後譯文\"}]}。每個 id 最多回傳一次，且必須是輸入的 id。\n"

// unifyProgress narrows the pass callback to one stage, tolerating a nil
// callback at the single place both chunk loops share.
func unifyProgress(onChunk func(stage string, done, total int) error, stage string) func(done, total int) error {
	return func(done, total int) error {
		if onChunk == nil {
			return nil
		}
		return onChunk(stage, done, total)
	}
}

// UnifyCueTexts runs the two consistency phases: mine the terms whose
// renderings drifted across the whole video, then rewrite only the cues that
// deviate. onChunk is called after every request with the stage name ("mine"
// or "fix"); returning an error from it aborts the pass (used for job
// cancellation).
func UnifyCueTexts(complete CompleteFunc, items []UnifyItem, glossary []GlossaryTerm,
	onChunk func(stage string, done, total int) error) (map[int64]string, error) {
	terms, err := MineUnifyTerms(complete, items, glossary, unifyProgress(onChunk, "mine"))
	if err != nil {
		return nil, err
	}
	return UnifyTranslations(complete, items, terms, glossary, unifyProgress(onChunk, "fix"))
}

// MineUnifyTerms extracts each chunk's term renderings into one whole-video
// inventory, then asks once which terms must be unified. One global analysis
// (instead of per-chunk verdicts) sees drift that never repeats inside a
// single chunk and leaves no chunk-order merge conflicts.
func MineUnifyTerms(complete CompleteFunc, items []UnifyItem, glossary []GlossaryTerm,
	onChunk func(done, total int) error) ([]UnifyTerm, error) {
	total := max(1, (len(items)+unifyMineChunk-1)/unifyMineChunk)
	inventory := []unifyInventoryEntry{}
	slotOf := map[string]int{}
	seenRendering := map[string]bool{}
	for start := 0; start < len(items); start += unifyMineChunk {
		end := min(len(items), start+unifyMineChunk)
		renderings, err := collectUnifyRenderings(complete, items[start:end], glossary)
		if err != nil {
			return nil, err
		}
		for _, rendering := range renderings {
			key := strings.ToLower(rendering.Source) + "\x00" + rendering.Rendering
			if seenRendering[key] {
				continue
			}
			seenRendering[key] = true
			slot, exists := slotOf[strings.ToLower(rendering.Source)]
			if !exists {
				slot = len(inventory)
				slotOf[strings.ToLower(rendering.Source)] = slot
				inventory = append(inventory, unifyInventoryEntry{source: rendering.Source})
			}
			inventory[slot].renderings = append(inventory[slot].renderings, rendering.Rendering)
		}
		if onChunk != nil {
			if err := onChunk(min((start+unifyMineChunk)/unifyMineChunk, total), total); err != nil {
				return nil, err
			}
		}
	}
	if len(inventory) == 0 {
		return []UnifyTerm{}, nil
	}
	return analyseUnifyTerms(complete, inventory, glossary)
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

// unifyReplyObject parses one JSON reply object, or explains why it could not
// be read at all. Unreadable replies fail the pass; missing fields inside a
// readable object are tolerated by each caller.
func unifyReplyObject(ids []int, raw string) (map[string]any, error) {
	parsed, parseErr := ParseJSONReply(raw)
	if parseErr != nil {
		return nil, unifyReplyError(ids, raw, "JSONDecodeError", pythonJSONDecodeError(raw))
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return nil, unifyReplyError(ids, raw, "AttributeError",
			fmt.Sprintf("'%s' object has no attribute 'get'", pythonTypeName(parsed)))
	}
	return fields, nil
}

func unifyErrorIDs(items []UnifyItem) []int {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, int(item.ID))
	}
	return ids
}

// unifyRendering is one (source, rendering) pair extracted from a chunk.
type unifyRendering struct {
	Source    string
	Rendering string
}

// collectUnifyRenderings extracts one chunk's term renderings.
func collectUnifyRenderings(complete CompleteFunc, items []UnifyItem, glossary []GlossaryTerm) ([]unifyRendering, error) {
	rows := unifyItemRows(items)
	prompt := unifyInventoryPrefix +
		taiwanHints(promptTexts(rows), "", glossary) +
		"術語表：\n" + glossaryDictionary(termsFor(glossary, promptTexts(rows))) + "\n" +
		"待檢查片段：\n" + pyJSONValue(rows)
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return nil, err
	}
	fields, err := unifyReplyObject(unifyErrorIDs(items), raw)
	if err != nil {
		return nil, err
	}
	renderings := []unifyRendering{}
	for _, entry := range listOf(fields["renderings"]) {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		source := textOf(item["source"])
		rendering := textOf(item["rendering"])
		if source == "" || rendering == "" {
			continue
		}
		renderings = append(renderings, unifyRendering{Source: source, Rendering: rendering})
	}
	return renderings, nil
}

// wordListHints looks up every word on its own. In a list of words nothing is
// near anything else, so only a word with one established sense may be offered.
func wordListHints(words []string, glossary []GlossaryTerm) string {
	header, lines := "", []string{}
	for _, word := range words {
		if parts := strings.SplitAfterN(taiwanHints([]string{word}, "", glossary), "\n", 3); len(parts) == 3 && len(lines) < maxTaiwanHints {
			header, lines = parts[0]+parts[1], append(lines, parts[2])
		}
	}
	return header + strings.Join(lines, "")
}

// analyseUnifyTerms is the single whole-video verdict over the merged
// inventory.
func analyseUnifyTerms(complete CompleteFunc, inventory []unifyInventoryEntry, glossary []GlossaryTerm) ([]UnifyTerm, error) {
	rows := make([]orderedObject, 0, len(inventory))
	for _, entry := range inventory {
		rows = append(rows, orderedObject{{"source", entry.source}, {"renderings", entry.renderings}})
	}
	prompt := unifyMinePrefix +
		wordListHints(promptTexts(rows), glossary) +
		"術語表：\n" + glossaryDictionary(glossary) + "\n" +
		"譯法清單：\n" + pyJSONValue(rows)
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return nil, err
	}
	fields, err := unifyReplyObject(nil, raw)
	if err != nil {
		return nil, err
	}
	// The glossary is authoritative: a verdict contradicting it could never be
	// expressed in 統一譯法表 without two conflicting mappings in one prompt,
	// so the glossary wins deterministically and the mined term is dropped.
	protected := map[string]bool{}
	for _, pair := range glossary {
		if pair.Source != "" && pair.Target != "" {
			protected[strings.ToLower(pair.Source)] = true
		}
	}
	terms := []UnifyTerm{}
	seen := map[string]bool{}
	for _, entry := range listOf(fields["terms"]) {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		source := textOf(item["source"])
		unified := Taiwanese(source, textOf(item["unified"]), glossary)
		if source == "" || unified == "" {
			continue
		}
		key := strings.ToLower(source)
		// A single global replacement cannot express multiple valid senses.
		if seen[key] || protected[key] || taiwanUsage.ambiguous(source) ||
			slices.ContainsFunc(glossary, func(term GlossaryTerm) bool { return term.Kind != "" && mentions(source, term.Source) }) {
			continue
		}
		// Another Latin word is not a translation: that is how 精靈 became GenAI.
		if hanCount(unified) == 0 && !strings.EqualFold(source, unified) {
			continue
		}
		seen[key] = true
		terms = append(terms, UnifyTerm{Source: source, Unified: unified})
	}
	return terms, nil
}

// spokenTerms keeps the terms a chunk contains. A term offered beside rows that
// never say it invites a replacement of something else.
func spokenTerms(terms []GlossaryTerm, texts []string) []GlossaryTerm {
	return slices.DeleteFunc(terms, func(term GlossaryTerm) bool {
		return !slices.ContainsFunc(texts, func(text string) bool { return containsFold(text, term.Source) })
	})
}

var replacementMark = regexp.MustCompile(`[\[\]【】「」『』]|\p{Han} +\p{Han}`)

// UnifyFixIssue says why a corrected text must not replace the present one.
func UnifyFixIssue(item UnifyItem, next string, terms []GlossaryTerm) string {
	if losesWording(item.Source, item.Text, next, terms) {
		return issueWording
	}
	// Small models put marks or spaces around the words they replaced. A space
	// between two Chinese characters would later be shown as a pause.
	if len(replacementMark.FindAllString(next, -1)) > len(replacementMark.FindAllString(item.Text, -1)) {
		return "多餘標記"
	}
	return TranslationIssue(item.Source, item.Text, next, terms)
}

// fixUnifyChunk returns corrected texts for one chunk of items.
func fixUnifyChunk(complete CompleteFunc, items []UnifyItem, terms []UnifyTerm, glossary []GlossaryTerm) (map[int64]string, error) {
	termGlossary := make([]GlossaryTerm, 0, len(terms))
	for _, term := range terms {
		termGlossary = append(termGlossary, GlossaryTerm{Source: term.Source, Target: term.Unified})
	}
	rows := unifyItemRows(items)
	glossary, termGlossary = termsFor(glossary, promptTexts(rows)), spokenTerms(termGlossary, promptTexts(rows))
	prompt := unifyFixPrefix +
		taiwanHints(promptTexts(rows), "", glossary, termGlossary) +
		"術語表：\n" + glossaryDictionary(glossary) + "\n" +
		"統一譯法表：\n" + glossaryDictionary(termGlossary) + "\n" +
		"待修正片段：\n" + pyJSONValue(rows)
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return nil, err
	}
	fields, err := unifyReplyObject(unifyErrorIDs(items), raw)
	if err != nil {
		return nil, err
	}
	current := map[int64]UnifyItem{}
	for _, item := range items {
		current[item.ID] = item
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
		key := int64(id)
		wanted, present := current[key]
		if !present {
			continue
		}
		if _, seen := fixes[key]; seen {
			continue
		}
		text := Taiwanese(wanted.Source, textOf(item["text"]), glossary)
		if text == "" || text == wanted.Text {
			continue
		}
		fixes[key] = text
	}
	return fixes, nil
}
