package ai

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GlossaryTerm is one source → target pair of the per-video glossary. Kind is
// set when the brief of the video decided the pair (see DecideWording); such a
// pair is only offered where its word is spoken.
type GlossaryTerm struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind,omitempty"`
}

// GlossaryTerms reads the glossary shape the API and the fixtures use.
func GlossaryTerms(value any) []GlossaryTerm {
	terms := []GlossaryTerm{}
	for _, item := range mapList(value) {
		terms = append(terms, GlossaryTerm{
			Source: textOf(item["source"]),
			Target: textOf(item["target"]),
		})
	}
	return terms
}

// glossaryDictionary renders the glossary block. A term whose target repeats
// its source (GPT → GPT, the keep-original form a CSV row with an empty target
// imports as) is not a pair: it renders once as an explicit do-not-translate
// list so every prompt carries the same instruction. A glossary with no usable
// entry still gets a placeholder so the prompt keeps its shape.
func glossaryDictionary(glossary []GlossaryTerm) string {
	lines := []string{}
	keeps := []string{}
	seenKeep := map[string]bool{}
	seenPair := map[string]bool{}
	for _, term := range glossary {
		if term.Source == "" || term.Target == "" {
			continue
		}
		// Only the exact self-map an empty-target CSV row imports as means
		// 保留原文; a pair like gpu → GPU prescribes the target spelling.
		if term.Source == term.Target {
			if seenKeep[term.Source] {
				continue
			}
			seenKeep[term.Source] = true
			keeps = append(keeps, term.Source)
			continue
		}
		key := strings.ToLower(term.Source)
		if seenPair[key] {
			continue
		}
		seenPair[key] = true
		line := "- " + term.Source + " → " + term.Target
		if note := briefKinds[term.Kind]; note != "" {
			line += "（" + note + "）"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 && len(keeps) == 0 {
		return "（未提供）"
	}
	if len(keeps) > 0 {
		lines = append(lines, "以下術語保留原文拼法，不要翻譯："+strings.Join(keeps, "、"))
	}
	return strings.Join(lines, "\n")
}

// IDList renders a list of ids for an error message.
func IDList(ids []int) string {
	shown := ids
	if len(shown) > TranslationIDLimit {
		shown = shown[:TranslationIDLimit]
	}
	parts := make([]string, 0, len(shown))
	for _, id := range shown {
		parts = append(parts, strconv.Itoa(id))
	}
	text := strings.Join(parts, ", ")
	if len(ids) > TranslationIDLimit {
		text += fmt.Sprintf(" …等共 %d 筆", len(ids))
	}
	return text
}

// TranslationDetail explains a translation reply that did not line up: which
// ids were asked for, which came back, and what the reply actually said.
// A nil missingIDs omits the line, matching the stages that never track them.
func TranslationDetail(expectedIDs, returnedIDs []int, raw string, blankIDs, missingIDs []int) string {
	clipped := headRunes(raw, TranslationRawLimit)
	lines := []string{}
	if len(expectedIDs) > 0 {
		lines = append(lines, fmt.Sprintf("預期字幕數：%d（id %s）", len(expectedIDs), IDList(expectedIDs)))
	} else {
		lines = append(lines, "預期字幕數：0")
	}
	lines = append(lines, "收到的 id（依回傳順序）："+orNoIDs(IDList(returnedIDs)))
	lines = append(lines, "重複的 id："+orNoIDs(IDList(duplicatedIDs(returnedIDs))))
	if missingIDs != nil {
		lines = append(lines, "缺少的 id："+orNoIDs(IDList(sortedInts(missingIDs))))
	}
	lines = append(lines, "空白譯文的 id："+orNoIDs(IDList(blankIDs)))
	total := utf8.RuneCountInString(raw)
	suffix := ""
	if total > utf8.RuneCountInString(clipped) {
		suffix = fmt.Sprintf("，已截斷，共 %d 字元", total)
	}
	lines = append(lines, fmt.Sprintf("翻譯服務原始回應（%d 字元%s）：", utf8.RuneCountInString(clipped), suffix))
	if clipped == "" {
		lines = append(lines, "（空白）")
	} else {
		lines = append(lines, clipped)
	}
	return strings.Join(lines, "\n")
}

func orNoIDs(text string) string {
	if text == "" {
		return "（無）"
	}
	return text
}

func duplicatedIDs(ids []int) []int {
	counts := map[int]int{}
	for _, id := range ids {
		counts[id]++
	}
	result := []int{}
	for id, count := range counts {
		if count > 1 {
			result = append(result, id)
		}
	}
	return sortedInts(result)
}

func sortedInts(values []int) []int {
	result := append([]int{}, values...)
	for index := 1; index < len(result); index++ {
		for back := index; back > 0 && result[back] < result[back-1]; back-- {
			result[back], result[back-1] = result[back-1], result[back]
		}
	}
	return result
}

func intRange(count int) []int {
	result := make([]int, 0, count)
	for index := 0; index < count; index++ {
		result = append(result, index)
	}
	return result
}

// pyStrip is Python's str.strip(): the whitespace set there is wider than Go's.
func pyStrip(text string) string {
	return strings.TrimFunc(text, isPythonSpace)
}

func tailRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit < 0 {
		limit = 0
	}
	return string(runes[len(runes)-limit:])
}

func splitLines(text string) []string {
	lines := []string{}
	start := 0
	for index := 0; index < len(text); {
		r, size := utf8.DecodeRuneInString(text[index:])
		if !isLineBoundary(r) {
			index += size
			continue
		}
		lines = append(lines, text[start:index])
		index += size
		if r == '\r' && index < len(text) && text[index] == '\n' {
			index++
		}
		start = index
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func isLineBoundary(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

var titlePrefixRe = regexp.MustCompile(`^(?:繁體中文|中文|標題|翻譯)\s*[：:]\s*`)

// CleanTitleTranslation keeps a title reply to one plain line; models sometimes
// wrap it in fences or prefix it with a label.
func CleanTitleTranslation(raw string) string {
	text := pyStrip(raw)
	if strings.HasPrefix(text, "```") {
		lines := splitLines(text)[1:]
		if len(lines) > 0 && pyStrip(lines[len(lines)-1]) == "```" {
			lines = lines[:len(lines)-1]
		}
		text = strings.Join(lines, "\n")
	}
	lines := []string{}
	for _, line := range splitLines(text) {
		if stripped := pyStrip(line); stripped != "" {
			lines = append(lines, stripped)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	text = titlePrefixRe.ReplaceAllString(lines[0], "")
	text = strings.Trim(text, "*# \t\"'“”‘’「」『』《》")
	return pyStrip(headRunes(collapseWhitespace(text), 160))
}

const translateSystemPrompt = "你是熟悉台灣用語的專業影片字幕譯者。"

// translateStyleRules is the subtitle style both translation prompts share.
const translateStyleRules = "參考前文理解語境，譯成通順自然、符合台灣用語的繁體中文；專業術語採用台灣學界常用譯名，同一術語全片一致。" +
	"刪除原文中只作填充、停頓或無實義的語助詞與重複（例如呃、嗯、就是、那個、然後等純填充用法）；保留有語意、態度或句子連接功能的詞。" +
	"不要在字幕文字中手動加入換行；字幕輸出時會依版寬與中文避頭尾規則精確斷行。" +
	"保留縮寫與程式識別字的大小寫，原文是全名就只譯全名，不要用括號附註縮寫、原文或補充說明。" +
	"字幕結尾不加句號、逗號、頓號、分號或冒號，但可保留問號與驚嘆號；句中可用逗號；" +
	"句首的連接詞後加逗號（例如 因此，那麼，請注意，總而言之，）。" +
	"不要使用引號「」『』或刪節號……。" +
	"中文與英文、數字或希臘字母之間加半形空格；" +
	"數字依原文寫法：原文的阿拉伯數字與帶單位的數值保留阿拉伯數字；" +
	"保留公式、小數點、百分比、約數和單位。" +
	"百萬以上的數目用阿拉伯數字加萬（例如 three million → 300 萬）；原文拼寫的少量數目可用中文數字（例如三種）。" +
	"問句自然收尾：探問原因或方式的問句可用呢？（例如 那麼，為什麼…呢？），詢問大小或數量的問句只用問號。" +
	"保留姓名、品牌、完整機構名稱及原始時間範圍。上個月的一次成果不代表每月都能達成。逐句朗讀，調整英文語序，保留原因、結果、限制和說話者的態度。" +
	"同位語或補充說明可用破折號 —— 連接。"

const translationJSONRules = JSONReplyRules +
	"所有 id 必須是整數，text 必須是字串。"

const backgroundCueRule = "每個非空白原文都必須回傳非空白的 text。若整段只有語助詞或停頓，保留最短的自然譯法（例如 uh → 呃）。\n"

const subtitlePhrasing = "先理解整句、講者意圖與語境，用自然的台灣口語表達，逐句朗讀，調整直譯的語序。保留因果、限制、約數與時間範圍，上個月不能改成每個月。原文數字保持阿拉伯數字，百分比、程式識別字及版本需完整。自訂術語優先，跨領域同形詞依語境辨義。轉折、因果或兩個完整意群之間用全形逗號。保留否定、數量與單位，勿拆開專有名詞，勿提前翻譯下一段或重複上一段的資訊。改口時以講者最後的說法為準，不逐字翻譯放棄的半句。保留幽默、比喻和保留語氣；軟體介面採台灣用語（如中繼資料、工作階段），完整產品名稱不局部翻譯。遇到簡短回應如 Okay? 只譯該回應，不能借用下一句補足字數。送出前依序核對每組 id、原文、譯文。"

const compactCuePrompt = subtitlePhrasing + "把每個 id 的 text 翻成自然的台灣繁體中文字幕。每個 id 回傳一次，保留原 id。" +
	"前文與後文僅供參考。中文原文轉為台灣繁體，保留完整原意與專有名詞，不逐字拆開或自行換行。只回傳 JSON：{\"translations\":[{\"id\":1,\"text\":\"譯文\"}]}。" +
	backgroundCueRule

type cueRequestMode uint8

const (
	strictCues cueRequestMode = iota
	backgroundCues
	compactCues
)

const translatePromptPrefix = "將影片逐字稿翻譯成台灣繁體中文。保留當代人名、產品名、程式碼和語氣；依術語表統一用詞。" +
	"只回傳 JSON：{\"translations\":[{\"id\":0,\"text\":\"完整譯文\"}]}。" +
	translationJSONRules +
	"每一個輸入 id 必須剛好回傳一次，不要合併字幕。" +
	"每個 id 都有自己的字幕時間，只翻譯該 id 的原文；不得補完原文沒有的後續句子，或把前後 id 的意思挪到這一段。" +
	"前文僅供判斷人名、指涉和用詞，不是待翻譯內容。若原文是不完整語句，只翻譯該片段，不自行補完。" +
	"使用簡潔自然的字幕語句，避免解釋或冗詞，通常以約 20 個中文字為目標；仍須保留該段的重要資訊。" +
	translateStyleRules + "\n"

const cuePromptPrefix = "將影片字幕翻譯成台灣繁體中文。保留當代人名、產品名、程式碼和語氣；依術語表統一用詞。" +
	"只回傳 JSON：{\"translations\":[{\"id\":1,\"text\":\"完整譯文\"," +
	"\"fragments\":[{\"text\":\"譯文片段\",\"word_start\":0,\"word_end\":3}]}]}。" +
	translationJSONRules +
	"每個輸入 id 必須剛好回傳一次。只翻譯該 id，不要合併不同 id。" +
	"每個 id 都有自己的字幕時間；前文僅用於判斷語境，不是待翻譯內容。" +
	"使用簡潔自然的字幕語句，避免解釋或冗詞，通常以約 20 個中文字為目標；仍須保留重要資訊。" +
	translateStyleRules +
	"fragments 為選填；只有能精確且精簡對齊時才輸出，無法確定時省略，仍須完整回傳 text。" +
	"fragment.text 必須是對應 words 範圍的繁體中文譯文，不是複製原文。" +
	"若輸出 fragments，須按原文詞序完整、連續、不重疊地覆蓋 words；word_start/word_end 是 words 陣列的零起始索引，兩端皆包含。" +
	"不得使用 start_ms、end_ms、字元位置或其他時間值作為 word_start/word_end。" +
	"輸入沒有 words 時，省略 fragments，不得自行估計詞級時間或拆段。\n"

// TranslationContextKey marks an input that needs one complete translation.
// Its before and after values are the adjacent source sentences.
const TranslationContextKey = "translation_context"

const wholeCueContextRules = subtitlePhrasing + "前文和後文只用來理解語境、語氣和指涉，不要翻譯。每個 id 只翻譯自己的 text，相鄰 id 的內容各自留在原位，" +
	"較長的句子完整譯出，不受字數目標限制。" +
	"保留品牌和型號的原文拼法。習慣用語按整體意思翻譯，例如 a game for the ages 是「一場經典比賽」。" +
	"省略英語冗長的開場句型。用簡潔的主動句，保留原文的比喻及對比。術語依領域判斷，若詞庫未指定，終端機或開發工具內的軟體用「AI 代理程式」，自主規劃並執行任務的 AI agent 可譯為「AI 代理人」，與經紀人區分。" +
	"用台灣人說話時會用的短句和詞彙，如筆電、螢幕、軟體。原文沒指定的數量、單位或品項不得補寫。" +
	"保留比較、程度、頻率和主觀語氣，即使整句因此較長也交給字幕排版處理。避免把前後的意思提前帶入或翻兩次。" +
	"原文為中文時，將簡體字轉為台灣繁體，保留人名、數字、否定、條件和語氣。只調整有必要的用字與語序，不把完整句子縮成關鍵字。中文詞組不插入空白，不逐字拆開或自行換行。" +
	"沒有 words 的項目只回傳完整 text。\n"

// speechAround is what was said just before and after a request. It is given
// once: repeated beside every row, a neighbour looks like part of the row.
type speechAround struct{ before, after string }

// translatePromptContext is the glossary、context and payload tail both
// translation prompts share.
func translatePromptContext(glossary []GlossaryTerm, around speechAround, items []orderedObject) string {
	before, after := tailRunes(around.before, 1200), headRunes(around.after, 300)
	glossary = termsFor(glossary, promptTexts(items))
	var domain string
	topic := termKey(strings.Join(promptTexts(items), " "))
	for _, cue := range []string{"microscopy", "fluorophore", "numerical aperture", "diffraction", "顯微鏡", "光學", "繞射"} {
		if containsDomainCue(topic, cue) {
			domain = "光學語境才適用，若影片詞庫另有指定則以詞庫為準。NA 指數值孔徑，imaging 指成像，fluorophore 指螢光團，PSF 保留縮寫。\n"
			break
		}
	}
	if after != "" {
		after = "後文（用於語境）：\n" + after + "\n"
	}
	return domain + "術語表：\n" + glossaryDictionary(glossary) + "\n" +
		taiwanHints(promptTexts(items), before+" "+around.after, glossary) +
		"前文（用於語境）：\n" + before + "\n" + after +
		"待翻譯片段：\n" + pyJSONValue(items)
}

type translationPair struct {
	id   int
	text string
}

// translationItem renders one "待翻譯片段" entry: id plus the source text.
func translationItem(id int, text string) orderedObject {
	return orderedObject{{"id", id}, {"text", text}}
}

// translationReplyError explains a reply the parser could not read at all.
func translationReplyError(items []orderedObject, raw, name, message string) error {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, intOf(item[0].value))
	}
	return &TranslationFormatError{
		Message: fmt.Sprintf("翻譯服務回傳的內容無法解析（%s：%s），請稍後重試。", name, message),
		Detail:  TranslationDetail(ids, []int{}, raw, []int{}, nil),
	}
}

// translateReply decodes the “translations“ array into “(id, text)“ pairs.
func translateReply(raw string, items []orderedObject) ([]translationPair, error) {
	parsed, err := ParseJSONReply(raw)
	if err != nil {
		return nil, translationReplyError(items, raw, "JSONDecodeError", pythonJSONDecodeError(raw))
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return nil, translationReplyError(items, raw, "AttributeError",
			fmt.Sprintf("'%s' object has no attribute 'get'", pythonTypeName(parsed)))
	}
	returned := []translationPair{}
	for _, entry := range listOf(fields["translations"]) {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		rawID, hasID := item["id"]
		rawText, hasText := item["text"]
		if !hasID || !hasText {
			continue
		}
		id, ok := optionalInt(rawID)
		if !ok {
			return nil, translationReplyError(items, raw, "ValueError",
				pythonIntErrorMessage(pyTextOrEmpty(rawID)))
		}
		returned = append(returned, translationPair{id: id, text: pyStrip(textOf(rawText))})
	}
	return returned, nil
}

func requestTranslations(complete CompleteFunc, items []orderedObject, glossary []GlossaryTerm, around speechAround, rules string) (string, []translationPair, error) {
	prompt := translatePromptPrefix + rules + translatePromptContext(glossary, around, items)
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return "", nil, err
	}
	returned, err := translateReply(raw, items)
	if err != nil {
		return "", nil, err
	}
	sources := map[int]string{}
	for _, item := range items {
		sources[intOf(item[0].value)] = textOf(item[1].value)
	}
	for i, pair := range returned {
		returned[i].text = Taiwanese(sources[pair.id], pair.text, glossary)
	}
	return raw, returned, nil
}

// TranslateBatch translates whole cues and returns the new text per segment.
func TranslateBatch(complete CompleteFunc, segments []map[string]any, glossary []GlossaryTerm, precedingContext string) ([]string, error) {
	items := make([]orderedObject, 0, len(segments))
	for index, segment := range segments {
		items = append(items, translationItem(index, textOf(segment["source_text"])))
	}
	around := speechAround{before: precedingContext}
	raw, returned, err := requestTranslations(complete, items, glossary, around, "")
	if err != nil {
		return nil, err
	}
	byID := map[int]string{}
	returnedIDs := make([]int, 0, len(returned))
	for _, pair := range returned {
		returnedIDs = append(returnedIDs, pair.id)
		byID[pair.id] = pair.text
	}
	expected := intRange(len(segments))
	blank := []int{}
	// A blank translation is as unusable as a missing one; the cue must never
	// be written as if its original were the Chinese result.
	missing := []int{}
	for _, index := range expected {
		if text, ok := byID[index]; ok && text == "" {
			blank = append(blank, index)
		}
		if byID[index] == "" {
			missing = append(missing, index)
		}
	}
	known := map[int]bool{}
	for _, index := range expected {
		known[index] = true
	}
	extra := []int{}
	for id := range byID {
		if !known[id] {
			extra = append(extra, id)
		}
	}
	unexpected := sortedInts(extra)
	if len(missing) > 0 || len(unexpected) > 0 {
		summary := fmt.Sprintf("預期 %d 筆，收到 %d 筆", len(segments), len(returned))
		if len(missing) > 0 {
			summary += "；缺少 id：" + IDList(missing)
		}
		if len(blank) > 0 {
			summary += "；空白譯文 id：" + IDList(blank)
		}
		if len(unexpected) > 0 {
			summary += "；多餘 id：" + IDList(unexpected)
		}
		recovered := map[int]string{}
		if len(missing) > 0 && len(unexpected) == 0 && len(byID) == len(returned) {
			recovered, err = recoverShortReply(complete, items, returned, missing, glossary, around)
			if err != nil {
				return nil, err
			}
		}
		for _, index := range expected {
			if byID[index] != "" {
				continue
			}
			if _, ok := recovered[index]; !ok {
				return nil, &TranslationFormatError{
					Message: fmt.Sprintf("翻譯服務未依序回傳所有字幕（%s），請稍後重試。", summary),
					Detail:  TranslationDetail(expected, returnedIDs, raw, blank, missing),
				}
			}
		}
		for id, text := range recovered {
			byID[id] = text
		}
	}
	results := make([]string, 0, len(expected))
	for _, index := range expected {
		results = append(results, byID[index])
	}
	return results, nil
}

// recoverShortReply re-requests the subtitles a short reply left out; it
// returns whatever was recovered.
func recoverShortReply(complete CompleteFunc, items []orderedObject, returned []translationPair, missing []int, glossary []GlossaryTerm, around speechAround) (map[int]string, error) {
	needed := map[int]bool{}
	wanted := map[int]bool{}
	for _, id := range missing {
		needed[id] = true
		wanted[id] = true
	}
	// The reply stopped early, so its last item may be cut off as well and is
	// asked for again, but only in the first round.
	if len(returned) > 0 {
		wanted[returned[len(returned)-1].id] = true
	}
	recovered := map[int]string{}
	for attempt := 0; attempt < TranslationRetryLimit; attempt++ {
		pending := itemsWhere(items, wanted)
		_, extra, err := requestTranslations(complete, pending, glossary, around, "")
		if err != nil {
			if _, ok := err.(*TranslationFormatError); ok {
				break
			}
			return nil, err
		}
		for _, pair := range extra {
			if wanted[pair.id] && pair.text != "" {
				recovered[pair.id] = pair.text
				delete(needed, pair.id)
			}
		}
		if len(needed) == 0 {
			break
		}
		wanted = map[int]bool{}
		for id := range needed {
			wanted[id] = true
		}
	}
	return recovered, nil
}

func itemsWhere(items []orderedObject, wanted map[int]bool) []orderedObject {
	pending := []orderedObject{}
	for _, item := range items {
		if wanted[intOf(item[0].value)] {
			pending = append(pending, item)
		}
	}
	return pending
}

// TranslateTitle renders one source title as a short Traditional Chinese
// title, or "" when the model left it unchanged. The glossary block is added
// only when the glossary has usable terms, so a title without terms keeps the
// prompt byte-identical to the captured baseline. A term whose target repeats
// its source (GPT → GPT) is a keep-original entry: the model keeps the spelling.
func TranslateTitle(complete CompleteFunc, title any, glossary []GlossaryTerm) (string, error) {
	source := headRunes(collapseWhitespace(textOf(title)), 160)
	if source == "" {
		return "", nil
	}
	prompt := "把下面的影片標題翻譯成自然、精簡的台灣繁體中文。" +
		"保留人名、品牌、產品名、程式碼、專有名詞與數字；不要加引號、說明或原始標題。" +
		"只回傳翻譯後的一行標題。\n"
	if dictionary := glossaryDictionary(glossary); dictionary != "（未提供）" {
		prompt += "術語表：\n" + dictionary + "\n"
	}
	prompt += "標題：" + source
	raw, err := complete([]Message{
		{Role: "system", Content: "你是熟悉台灣用語的專業影片標題譯者。"},
		{Role: "user", Content: prompt},
	}, false)
	if err != nil {
		return "", err
	}
	translated := Taiwanese(source, CleanTitleTranslation(raw), glossary)
	if translated == source {
		return "", nil
	}
	return translated, nil
}

// cueReply keeps the decoded cue translations in reply order, because the last
// inserted id decides which already-answered cue is asked for again.
type cueReply struct {
	byID  map[int]map[string]any
	order []int
}

// requestCueTranslations asks the model for cue translations and returns its
// raw reply with the entries keyed by id.
func requestCueTranslations(complete CompleteFunc, items []orderedObject, glossary []GlossaryTerm, around speechAround, mode cueRequestMode) (string, cueReply, error) {
	reply := cueReply{byID: map[int]map[string]any{}}
	prefix := cuePromptPrefix
	timed := 0
	for _, item := range items {
		if len(item) > 2 && item[2].key == "words" {
			timed++
		}
	}
	if timed < len(items) {
		if timed == 0 {
			prefix = translatePromptPrefix
		}
		prefix += wholeCueContextRules
	}
	switch mode {
	case backgroundCues:
		prefix += backgroundCueRule
	case compactCues:
		prefix = compactCuePrompt
		around.before = tailRunes(around.before, 300)
	}
	prompt := prefix + translatePromptContext(glossary, around, items)
	raw, err := complete([]Message{
		{Role: "system", Content: translateSystemPrompt},
		{Role: "user", Content: prompt},
	}, true)
	if err != nil {
		return "", reply, err
	}
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, intOf(item[0].value))
	}
	parsed, parseErr := ParseJSONReply(raw)
	if parseErr != nil {
		return "", reply, &TranslationFormatError{
			Message: fmt.Sprintf("翻譯服務回傳的內容無法解析（JSONDecodeError：%s），請稍後重試。",
				pythonJSONDecodeError(raw)),
			Detail: TranslationDetail(ids, []int{}, raw, []int{}, nil),
		}
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return "", reply, &TranslationFormatError{
			Message: fmt.Sprintf("翻譯服務回傳的內容無法解析（AttributeError：'%s' object has no attribute 'get'），請稍後重試。",
				pythonTypeName(parsed)),
			Detail: TranslationDetail(ids, []int{}, raw, []int{}, nil),
		}
	}
	entries, hasEntries := fields["translations"].([]any)
	if mode != strictCues && !hasEntries {
		return "", reply, &TranslationFormatError{
			Message: "翻譯服務回傳的內容缺少 translations 陣列。",
			Detail:  TranslationDetail(ids, nil, raw, nil, ids),
		}
	}
	wanted := make(map[int]bool, len(ids))
	duplicated := map[int]bool{}
	if mode != strictCues {
		for _, id := range ids {
			wanted[id] = true
		}
	}
	for _, entry := range entries {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		rawID, hasID := item["id"]
		if !hasID {
			continue
		}
		if mode != strictCues {
			// Reject ambiguous IDs without losing the other rows in this reply.
			id, ok := backgroundCueID(rawID)
			if !ok || !wanted[id] || duplicated[id] {
				continue
			}
			if _, seen := reply.byID[id]; seen {
				delete(reply.byID, id)
				duplicated[id] = true
				continue
			}
			if _, ok := item["text"].(string); !ok {
				delete(item, "text")
			}
			if mode == compactCues {
				delete(item, "fragments")
			}
			for _, fragment := range listOf(item["fragments"]) {
				if fields, ok := fragment.(map[string]any); ok {
					if _, ok := fields["text"].(string); !ok {
						delete(fields, "text")
					}
				}
			}
			reply.byID[id] = item
			reply.order = append(reply.order, id)
			continue
		}
		id, ok := optionalInt(rawID)
		if !ok {
			return "", reply, &TranslationFormatError{
				Message: fmt.Sprintf("翻譯服務回傳的內容無法解析（ValueError：%s），請稍後重試。",
					pythonIntErrorMessage(pyTextOrEmpty(rawID))),
				Detail: TranslationDetail(ids, []int{}, raw, []int{}, nil),
			}
		}
		if _, seen := reply.byID[id]; seen {
			return "", reply, &TranslationFormatError{
				Message: fmt.Sprintf("翻譯服務回傳的內容無法解析（ValueError：duplicate id %d），請稍後重試。", id),
				Detail:  TranslationDetail(ids, []int{}, raw, []int{}, nil),
			}
		}
		reply.byID[id] = item
		reply.order = append(reply.order, id)
	}
	for _, item := range items {
		entry := reply.byID[intOf(item[0].value)]
		for _, part := range append(mapList(entry["fragments"]), entry) {
			if text, ok := part["text"].(string); ok {
				part["text"] = Taiwanese(textOf(item[1].value), text, glossary)
			}
		}
	}
	return raw, reply, nil
}

func backgroundCueID(raw any) (int, bool) {
	var value string
	switch typed := raw.(type) {
	case json.Number:
		value = string(typed)
	case string:
		value = strings.TrimSpace(typed)
	default:
		return 0, false
	}
	id, err := strconv.Atoi(value)
	return id, err == nil
}

// cueTranslation returns the translated text and its word-aligned cues for one
// reply entry. A fragment mapping that does not cover the source words exactly
// is dropped so the caller falls back to one whole-cue mapping.
//
// The fragments tile the whole segment: the first starts with the segment, each
// one lasts until the next fragment's first word begins, and the last ends with
// the segment, so a pause between words never leaves the source on screen
// without its translation. Times that do not strictly increase fall back to
// the whole-cue mapping as well.
func cueTranslation(segment, entry map[string]any) (string, []map[string]any) {
	if isWholeCue(segment) {
		return wholeCueText(entry["text"]), nil
	}
	segmentID := intOf(segment["id"])
	text := pyStrip(textOf(entry["text"]))
	words := mapList(segment["word_timings"])
	fragments := listOf(entry["fragments"])
	normalized := []map[string]any{}
	type validRange struct {
		start int
		end   int
		text  string
	}
	valid := []validRange{}
	if len(words) > 0 && len(fragments) > 0 {
		for _, raw := range fragments {
			fragment, ok := raw.(map[string]any)
			if !ok {
				valid = nil
				break
			}
			fragmentText := pyStrip(textOf(fragment["text"]))
			wordStart, startOK := optionalInt(fragment["word_start"])
			wordEnd, endOK := optionalInt(fragment["word_end"])
			if !startOK || !endOK {
				valid = nil
				break
			}
			if fragmentText == "" || wordStart < 0 || wordEnd < wordStart || wordEnd >= len(words) {
				valid = nil
				break
			}
			valid = append(valid, validRange{start: wordStart, end: wordEnd, text: fragmentText})
		}
		if len(valid) > 0 && valid[0].start == 0 && valid[len(valid)-1].end == len(words)-1 {
			contiguous := true
			for index := 0; index < len(valid)-1; index++ {
				if valid[index].end+1 != valid[index+1].start {
					contiguous = false
					break
				}
			}
			if contiguous {
				segmentStart, segmentEnd := intOf(segment["start_ms"]), intOf(segment["end_ms"])
				start := segmentStart
				for index, item := range valid {
					end := segmentEnd
					if index+1 < len(valid) {
						next := intOf(words[valid[index+1].start]["start_ms"])
						end = maxInt(segmentStart, minInt(segmentEnd, next))
					}
					if end <= start {
						normalized = []map[string]any{}
						break
					}
					normalized = append(normalized, map[string]any{
						"text":               item.text,
						"start_ms":           start,
						"end_ms":             end,
						"source_segment_ids": []any{segmentID},
						"source_word_ranges": []any{map[string]any{
							"segment_id": segmentID,
							"word_start": item.start,
							"word_end":   item.end,
						}},
					})
					start = end
				}
			}
		}
	}
	if len(normalized) > 0 {
		parts := make([]string, 0, len(normalized))
		for _, fragment := range normalized {
			parts = append(parts, textOf(fragment["text"]))
		}
		text = JoinWords(parts)
	}
	return text, normalized
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

// recoverCueReply asks again for the cues the model left out or answered with
// an empty translation. A reply that skipped an id may also have cut off its
// last cue, which is asked for again in the first round. Cues still unusable
// after those retries get one simpler text-only request.
func recoverCueReply(complete CompleteFunc, sourceByID map[int]map[string]any, reply cueReply, items []orderedObject, glossary []GlossaryTerm, around speechAround, raw string) (cueReply, string, error) {
	needed := map[int]bool{}
	detached := false
	for _, item := range items {
		id := intOf(item[0].value)
		source := sourceByID[id]
		entry, ok := reply.byID[id]
		if ok {
			text, _ := cueTranslation(source, entry)
			if text != "" && !translationSpill(source, text) {
				continue
			}
		}
		needed[id] = true
		// A short answer can pick up a neighbouring sentence from the context.
		detached = detached || isWholeCue(source) && shortSpokenLine(textOf(source["source_text"]))
	}
	wanted := map[int]bool{}
	for id := range needed {
		wanted[id] = true
	}
	if detached {
		around = speechAround{}
	} else if len(reply.order) > 0 && len(reply.order) < len(items) {
		wanted[reply.order[len(reply.order)-1]] = true
	}
	for attempt := 0; attempt < TranslationRetryLimit; attempt++ {
		if len(needed) == 0 {
			break
		}
		retriedRaw, extra, err := requestCueTranslations(complete, itemsWhere(items, wanted), glossary, around, strictCues)
		if err != nil {
			if _, ok := err.(*TranslationFormatError); ok {
				break
			}
			return reply, raw, err
		}
		raw = retriedRaw
		for segmentID := range wanted {
			entry, ok := extra.byID[segmentID]
			if !ok {
				continue
			}
			if text, _ := cueTranslation(sourceByID[segmentID], entry); text == "" || translationSpill(sourceByID[segmentID], text) {
				continue
			}
			if _, seen := reply.byID[segmentID]; !seen {
				reply.order = append(reply.order, segmentID)
			}
			reply.byID[segmentID] = entry
			delete(needed, segmentID)
		}
		wanted = map[int]bool{}
		for id := range needed {
			wanted[id] = true
		}
	}
	if len(needed) == 0 {
		return reply, raw, nil
	}
	// The simpler fallback prompt takes plain text only, so the word timings go.
	fallbackItems, rules := []orderedObject{}, ""
	for _, item := range items {
		id := intOf(item[0].value)
		if needed[id] {
			fallbackItems = append(fallbackItems, translationItem(id, textOf(item[1].value)))
			if isWholeCue(sourceByID[id]) {
				rules = wholeCueContextRules
			}
		}
	}
	fallbackRaw, fallback, err := requestTranslations(complete, fallbackItems, glossary, around, rules)
	if err != nil {
		if _, ok := err.(*TranslationFormatError); ok {
			return reply, raw, nil
		}
		return reply, raw, err
	}
	raw = fallbackRaw
	for _, pair := range fallback {
		if !needed[pair.id] || pair.text == "" {
			continue
		}
		if _, seen := reply.byID[pair.id]; !seen {
			reply.order = append(reply.order, pair.id)
		}
		reply.byID[pair.id] = map[string]any{"id": pair.id, "text": pair.text}
		delete(needed, pair.id)
	}
	return reply, raw, nil
}

// TranslateCueBatch translates source cues into target-language cues with
// validated source-time mappings.
func TranslateCueBatch(complete CompleteFunc, segments []map[string]any, glossary []GlossaryTerm, precedingContext string) ([]map[string]any, error) {
	batch := buildCueBatch(segments, strictCues, precedingContext)
	raw := ""
	reply := cueReply{}
	var err error
	if len(batch.items) > 0 {
		raw, reply, err = requestCueTranslations(complete, batch.items, glossary, batch.around, strictCues)
		if err != nil {
			return nil, err
		}
		reply, raw, err = recoverCueReply(complete, batch.sources, reply, batch.items, glossary, batch.around, raw)
		if err != nil {
			return nil, err
		}
	}
	results, err := batch.results(reply, raw)
	if err != nil {
		return nil, err
	}
	return results, nil
}

// TranslateCueBatchOnce makes one logical request for background translation.
// A readable but incomplete reply returns its validated results (possibly an
// empty slice) alongside the format error. An unreadable reply returns nil.
func TranslateCueBatchOnce(complete CompleteFunc, segments []map[string]any, glossary []GlossaryTerm, precedingContext string, textOnly bool) ([]map[string]any, error) {
	mode := backgroundCues
	if textOnly {
		mode = compactCues
	}
	batch := buildCueBatch(segments, mode, precedingContext)
	if textOnly && slices.ContainsFunc(segments, func(segment map[string]any) bool {
		return isWholeCue(segment) && shortSpokenLine(textOf(segment["source_text"]))
	}) {
		batch.around = speechAround{}
	}
	if len(batch.items) == 0 {
		return batch.results(cueReply{}, "")
	}
	raw, reply, err := requestCueTranslations(complete, batch.items, glossary, batch.around, mode)
	if err != nil {
		return nil, err
	}
	return batch.results(reply, raw)
}

type cueBatchInput struct {
	items        []orderedObject
	sources      map[int]map[string]any
	order        []int
	untranslated map[int]bool
	around       speechAround
}

// buildCueBatch uses the neighbours of the first and last row as context when
// the caller has no longer one.
func buildCueBatch(segments []map[string]any, mode cueRequestMode, precedingContext string) cueBatchInput {
	batch := cueBatchInput{sources: map[int]map[string]any{}, untranslated: map[int]bool{}, around: speechAround{before: precedingContext}}
	if len(segments) > 0 {
		first, _ := segments[0][TranslationContextKey].(map[string]string)
		last, _ := segments[len(segments)-1][TranslationContextKey].(map[string]string)
		batch.around.after = last["after"]
		if precedingContext == "" {
			batch.around.before = first["before"]
		}
	}
	for _, segment := range segments {
		segmentID := intOf(segment["id"])
		source := textOf(segment["source_text"])
		batch.sources[segmentID] = segment
		batch.order = append(batch.order, segmentID)
		if pyStrip(source) == "" {
			// Nothing to translate. Asking anyway invites exactly the blank
			// reply that used to fail the whole batch.
			batch.untranslated[segmentID] = true
			continue
		}
		if mode == compactCues || isWholeCue(segment) {
			// Compact repair requests have no word timings to align against.
			batch.items = append(batch.items, translationItem(segmentID, source))
			continue
		}
		words := []orderedObject{}
		for index, word := range mapList(segment["word_timings"]) {
			words = append(words, orderedObject{
				{"index", index},
				{"text", textOf(word["text"])},
				{"start_ms", numberOrNull(word["start_ms"])},
				{"end_ms", numberOrNull(word["end_ms"])},
			})
		}
		batch.items = append(batch.items, orderedObject{
			{"id", segmentID},
			{"text", source},
			{"words", words},
		})
	}
	return batch
}

func (batch cueBatchInput) results(reply cueReply, raw string) ([]map[string]any, error) {
	results := []map[string]any{}
	blank := []int{}
	missing := []int{}
	for _, segmentID := range batch.order {
		segment := batch.sources[segmentID]
		if batch.untranslated[segmentID] {
			results = append(results, map[string]any{"id": segmentID, "text": "", "cues": []any{}})
			continue
		}
		entry, ok := reply.byID[segmentID]
		if !ok {
			missing = append(missing, segmentID)
			continue
		}
		text, normalized := cueTranslation(segment, entry)
		if text == "" || translationSpill(segment, text) {
			blank = append(blank, segmentID)
			continue
		}
		if len(normalized) == 0 {
			normalized = []map[string]any{{
				"text":               text,
				"start_ms":           intOf(segment["start_ms"]),
				"end_ms":             intOf(segment["end_ms"]),
				"source_segment_ids": []any{segmentID},
				"source_word_ranges": []any{},
			}}
		}
		cues := make([]any, 0, len(normalized))
		for _, cue := range normalized {
			cues = append(cues, cue)
		}
		results = append(results, map[string]any{"id": segmentID, "text": text, "cues": cues})
	}
	if len(missing) > 0 || len(blank) > 0 {
		parts := []string{}
		if len(missing) > 0 {
			parts = append(parts, "缺少字幕 id："+IDList(sortedInts(missing)))
		}
		if len(blank) > 0 {
			parts = append(parts, "空白字幕 id："+IDList(blank))
		}
		answered := []int{}
		for _, segmentID := range reply.order {
			if pyStrip(textOf(reply.byID[segmentID]["text"])) != "" {
				answered = append(answered, segmentID)
			}
		}
		return results, &TranslationFormatError{
			Message: fmt.Sprintf("翻譯服務回傳不完整的譯文（%s），請稍後重試。", strings.Join(parts, "；")),
			Detail:  TranslationDetail(sortedInts(batch.order), answered, raw, blank, missing),
		}
	}
	return results, nil
}

func isWholeCue(segment map[string]any) bool {
	_, whole := segment[TranslationContextKey].(map[string]string)
	return whole
}

func wholeCueText(raw any) string {
	text, _ := raw.(string)
	return pyStrip(strings.TrimRight(pyStrip(text), "。．，、；："))
}

// numberOrNull keeps a decoded JSON number as it arrived so a re-serialised
// prompt spells it the way the original reply file did.
func numberOrNull(value any) any {
	switch typed := value.(type) {
	case nil:
		return nil
	case json.Number:
		return typed
	case int, int64, float64:
		return typed
	}
	return value
}
