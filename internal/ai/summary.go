package ai

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SummaryQuote is one verbatim line offered as evidence for a summary.
type SummaryQuote struct {
	Time string
	Text string
}

// ChunkSummary is the reduced form of one part of a long transcript.
type ChunkSummary struct {
	Index  int
	Points []string
	Quotes []SummaryQuote
}

// readingAssetKeys are the six bodies a reading asset reply must carry.
var readingAssetKeys = []string{
	"intro_original", "intro_zh", "summary_original", "summary_zh",
	"summary_full_original", "summary_full_zh",
}

// SearchKeywords writes one short web-search query for the viewer's question,
// returning "" when no provider is configured or the reply is unusable.
// Callers fall back to the raw question.
func SearchKeywords(complete CompleteFunc, provider Provider, question, cues, currentTime, frame string) string {
	if !HasAPIKey(provider) {
		return ""
	}
	steps := []string{
		"根據影片逐字稿片段與使用者的問題，擬定一組網路搜尋的查詢關鍵字，用來找出回答所需的權威佐證資料。",
		"1. 抽掉口語與指涉（例如「這段」「它」），寫出問題真正的名詞與技術詞。",
		"2. 以逐字稿實際使用的專有名詞拼寫為準，中英並存時保留原文術語。",
		"3. 查詢字串要精簡但足以定位主題；不要加引號或說明。",
		`只回傳 JSON：{"keywords":"..."}。`,
	}
	content := strings.Join(steps, "\n")
	if currentTime != "" {
		content += "\n\n目前影片時間：" + currentTime
	}
	if cues != "" {
		content += "\n影片逐字稿片段：\n" + headRunes(cues, 1600)
	}
	content += "\n\n使用者的問題：" + question
	var message any = content
	if frame != "" {
		message = []any{
			map[string]any{"type": "text", "text": content},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": frame, "detail": "low"}},
		}
	}
	raw, err := complete([]Message{
		{Role: "system", Content: "你是協助影片學習的搜尋規劃助理。"},
		{Role: "user", Content: message},
	}, true)
	if err != nil {
		return ""
	}
	parsed, err := ParseJSONReply(raw)
	if err != nil {
		return ""
	}
	// A reply whose root is not an object has no ``keywords`` to read, which is
	// the same any-failure path as a decode error in the Python service.
	fields, ok := parsed.(map[string]any)
	if !ok {
		return ""
	}
	query := collapseWhitespace(pyStrip(textOf(fields["keywords"])))
	if query == "" {
		return ""
	}
	return headRunes(query, SearchQueryLimit)
}

// TranscriptLines turns segments into “[hh:mm:ss] original / translation“
// lines, skipping cues that carry neither text.
func TranscriptLines(segments []map[string]any) ([]string, error) {
	lines := []string{}
	for _, item := range segments {
		start, err := transcriptStart(item)
		if err != nil {
			return nil, err
		}
		seconds := start / 1000
		minutes, seconds := seconds/60, seconds%60
		hours, minutes := minutes/60, minutes%60
		timestamp := fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
		original := pyStrip(textOf(item["source_text"]))
		translated := pyStrip(textOf(item["translated_text"]))
		if original == "" && translated == "" {
			continue
		}
		line := "[" + timestamp + "] " + original
		if translated != "" {
			line += " / " + translated
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// transcriptStart reads a cue's start time, clamped at zero, the way the
// transcript renderer does.
func transcriptStart(item map[string]any) (int, error) {
	raw, present := item["start_ms"]
	if !present {
		return 0, nil
	}
	value, ok := optionalInt(raw)
	if !ok {
		if raw == nil {
			return 0, errors.New(
				"int() argument must be a string, a bytes-like object or a real number, not 'NoneType'")
		}
		return 0, errors.New(pythonIntErrorMessage(pyTextOrEmpty(raw)))
	}
	if value < 0 {
		return 0, nil
	}
	return value, nil
}

// SplitTranscript splits transcript lines on boundaries so no chunk exceeds the
// budget. A final sliver is folded into the previous chunk so the last part is
// not a two-line summary of a long recording.
func SplitTranscript(lines []string, budget int) [][]string {
	chunks := [][]string{}
	current := []string{}
	size := 0
	for _, line := range lines {
		lineSize := utf8.RuneCountInString(line) + 1
		if len(current) > 0 && size+lineSize > budget {
			chunks = append(chunks, current)
			current = []string{}
			size = 0
		}
		current = append(current, line)
		size += lineSize
	}
	if len(current) > 0 {
		chunks = append(chunks, current)
	}
	if len(chunks) > 1 {
		tail, previous := chunkSize(chunks[len(chunks)-1]), chunkSize(chunks[len(chunks)-2])
		if float64(tail) < float64(budget)*ChunkMinShare && previous+tail <= budget {
			merging := chunks[len(chunks)-1]
			chunks = chunks[:len(chunks)-1]
			chunks[len(chunks)-1] = append(chunks[len(chunks)-1], merging...)
		}
	}
	return chunks
}

func chunkSize(lines []string) int {
	size := 0
	for _, line := range lines {
		size += utf8.RuneCountInString(line) + 1
	}
	return size
}

// SummariseChunks reduces each part to its key points and quotes so the final
// pass sees the whole recording instead of the first 60,000 characters.
func SummariseChunks(complete CompleteFunc, chunks [][]string, onProgress func(done, total int)) ([]ChunkSummary, error) {
	summaries := []ChunkSummary{}
	total := len(chunks)
	for index, chunk := range chunks {
		position := index + 1
		if onProgress != nil {
			onProgress(position, total)
		}
		raw, err := complete([]Message{
			{Role: "system", Content: "你是影片學習編輯。以下是一段逐字稿分段，請只根據內容整理重點。" +
				"不可補造沒有出現的事實，並保留可回查的時間標記。只回傳 JSON 物件。"},
			{Role: "user", Content: "回傳兩個欄位：points（3 到 8 條重點字串，每條含時間標記）與 " +
				"quotes（最多 5 條，物件陣列，欄位 time 與 text，text 須為逐字稿原文）。" +
				fmt.Sprintf("\n\n分段 %d／%d：\n", position, total) + strings.Join(chunk, "\n")},
		}, true)
		if err != nil {
			return nil, fmt.Errorf("第 %d／%d 段摘要失敗：%v", position, total, err)
		}
		parsed, parseErr := ParseJSONReply(raw)
		var payload map[string]any
		if parseErr == nil {
			payload, _ = parsed.(map[string]any)
		}
		if payload == nil {
			message := pythonJSONDecodeError(raw)
			if parseErr == nil {
				message = fmt.Sprintf("'%s' object has no attribute 'get'", pythonTypeName(parsed))
			}
			return nil, fmt.Errorf("第 %d／%d 段摘要失敗：%s", position, total, message)
		}
		points := []string{}
		for _, item := range pyIterable(payload["points"]) {
			if text := pyStrip(stringValue(item)); text != "" {
				points = append(points, text)
			}
		}
		quotes := []SummaryQuote{}
		for _, item := range pyIterable(payload["quotes"]) {
			fields, ok := item.(map[string]any)
			if !ok {
				continue
			}
			text := pyStrip(textOf(fields["text"]))
			if text == "" {
				continue
			}
			quotes = append(quotes, SummaryQuote{Time: pyStrip(textOf(fields["time"])), Text: text})
		}
		if len(points) == 0 && len(quotes) == 0 {
			return nil, fmt.Errorf("第 %d／%d 段摘要沒有回傳可用的重點。", position, total)
		}
		summaries = append(summaries, ChunkSummary{Index: position, Points: points, Quotes: quotes})
	}
	return summaries, nil
}

// RenderChunkSummaries renders the reduced parts as one block for the final pass.
func RenderChunkSummaries(summaries []ChunkSummary) string {
	blocks := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		lines := []string{fmt.Sprintf("[分段 %d／%d]", summary.Index, len(summaries))}
		for _, point := range summary.Points {
			lines = append(lines, "- "+point)
		}
		for _, quote := range summary.Quotes {
			lines = append(lines, "- 引述 "+quote.Time+"："+quote.Text)
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	return strings.Join(blocks, "\n\n")
}

// summarySectionAliases lists the payload keys each full-summary section may be
// named after, in the spelling a model tends to invent.
var summarySectionAliases = map[string][]string{
	"conclusion": {"core_conclusion", "core conclusion", "conclusion", "核心結論"},
	"chapters":   {"chapter_highlights", "chapter highlights", "chapter points", "章節重點"},
	"quotes":     {"key_quotes", "key quotes", "quotes", "關鍵引述"},
	"actions":    {"action_items", "action items", "actions", "行動項目"},
}

// summaryHeadingAliases lists the Markdown headings each section may use. The
// keys are already normalised by summaryKey.
var summaryHeadingAliases = map[string][]string{
	"conclusion": {"coreconclusion", "conclusion", "核心結論"},
	"chapters":   {"chapterhighlights", "chapterpoints", "章節重點"},
	"quotes":     {"keyquotes", "quotes", "關鍵引述"},
	"actions":    {"actionitems", "actions", "行動項目"},
}

// summarySections is the order sections are reported in, which also fixes the
// order the rendered Markdown uses.
var summarySections = []string{"conclusion", "chapters", "quotes", "actions"}

var summaryHeadingRe = regexp.MustCompile(`(?m)^\s*(?:#{1,6}\s+(.+?)\s*#*|\*\*(.+?)\*\*)\s*$`)

// summaryKey normalises a payload key or heading for comparison.
func summaryKey(value string) string {
	var builder strings.Builder
	for _, char := range strings.ToLower(value) {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9', char >= 0x3400 && char <= 0x9fff:
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

// summaryValue finds the payload entry a section is named after. The Python
// original returns the first match in the reply's own key order; a decoded Go
// map has no order, so the keys are visited in sorted order instead.
func summaryValue(payload map[string]any, section string) (any, bool) {
	wanted := map[string]bool{}
	for _, alias := range summarySectionAliases[section] {
		wanted[summaryKey(alias)] = true
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if wanted[summaryKey(key)] {
			return payload[key], true
		}
	}
	return nil, false
}

// summaryItems reads one section's items, accepting a single string as a
// one-item list and objects for the quotes section only.
func summaryItems(value any, section string) ([]string, error) {
	if value == nil {
		return []string{}, nil
	}
	if text, ok := value.(string); ok {
		if pyStrip(text) == "" {
			return []string{}, nil
		}
		return []string{pyStrip(text)}, nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil, errors.New("完整總結的章節內容格式不正確。")
	}
	result := []string{}
	for _, item := range items {
		if text, ok := item.(string); ok {
			if pyStrip(text) != "" {
				result = append(result, pyStrip(text))
			}
			continue
		}
		if section == "quotes" {
			if fields, ok := item.(map[string]any); ok {
				text := pyStrip(textOf(fields["text"]))
				timecode := pyStrip(textOf(fields["time"]))
				if text != "" {
					if timecode != "" {
						result = append(result, timecode+"："+text)
					} else {
						result = append(result, text)
					}
					continue
				}
			}
		}
		return nil, errors.New("完整總結的章節項目格式不正確。")
	}
	return result, nil
}

// RenderStructuredSummary renders the documented section object as Markdown.
func RenderStructuredSummary(payload map[string]any, kind string) (string, error) {
	values := map[string]any{}
	for _, section := range summarySections {
		values[section], _ = summaryValue(payload, section)
	}
	conclusion, ok := values["conclusion"].(string)
	if !ok || pyStrip(conclusion) == "" {
		return "", errors.New("完整總結缺少核心結論。")
	}
	chapters, err := summaryItems(values["chapters"], "chapters")
	if err != nil {
		return "", err
	}
	quotes, err := summaryItems(values["quotes"], "quotes")
	if err != nil {
		return "", err
	}
	actions, err := summaryItems(values["actions"], "actions")
	if err != nil {
		return "", err
	}
	if len(chapters) == 0 || len(actions) == 0 {
		return "", errors.New("完整總結缺少章節重點或行動項目。")
	}
	headings := [4]string{"Core conclusion", "Chapter highlights", "Key quotes", "Action items"}
	missingQuote := "No verifiable direct quote was provided."
	missingAction := "No action items were provided."
	if strings.HasSuffix(kind, "_zh") {
		headings = [4]string{"核心結論", "章節重點", "關鍵引述", "行動項目"}
		missingQuote = "未提供可核對的直接引述。"
		missingAction = "未提供行動項目。"
	}
	quoteBlock := missingQuote
	if len(quotes) > 0 {
		quoteBlock = bulletList(quotes)
	}
	actionBlock := missingAction
	if len(actions) > 0 {
		actionBlock = bulletList(actions)
	}
	sections := []string{
		"## " + headings[0] + "\n\n" + pyStrip(conclusion),
		"## " + headings[1] + "\n\n" + bulletList(chapters),
		"## " + headings[2] + "\n\n" + quoteBlock,
		"## " + headings[3] + "\n\n" + actionBlock,
	}
	return strings.Join(sections, "\n\n"), nil
}

func bulletList(items []string) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, "- "+item)
	}
	return strings.Join(lines, "\n")
}

// CompleteSummaryMarkdown validates one complete-summary body, normalising the
// documented section object to Markdown and checking that the text really has
// all four sections with content.
func CompleteSummaryMarkdown(value any, kind string, allowLegacy bool) (string, error) {
	switch typed := value.(type) {
	case map[string]any:
		return RenderStructuredSummary(typed, kind)
	case string:
		text := pyStrip(typed)
		if allowLegacy && strings.HasPrefix(text, "{") && utf8.RuneCountInString(text) <= 200_000 {
			// Legacy rows stored a Python dict repr; the parser reads literals
			// only and never evaluates anything.
			if legacy, err := literalEval(text); err == nil {
				if fields, ok := legacy.(map[string]any); ok {
					rendered, err := RenderStructuredSummary(fields, kind)
					if err != nil {
						return "", err
					}
					text = rendered
				}
			}
		}
		matches := summaryHeadingRe.FindAllStringSubmatchIndex(text, -1)
		seen := map[string]bool{}
		empty := map[string]bool{}
		for index, match := range matches {
			heading := ""
			if match[2] >= 0 {
				heading = text[match[2]:match[3]]
			} else if match[4] >= 0 {
				heading = text[match[4]:match[5]]
			}
			section := ""
			normalised := summaryKey(heading)
			for _, name := range summarySections {
				for _, alias := range summaryHeadingAliases[name] {
					if normalised == summaryKey(alias) {
						section = name
					}
				}
			}
			if section == "" {
				continue
			}
			seen[section] = true
			end := len(text)
			if index+1 < len(matches) {
				end = matches[index+1][0]
			}
			if pyStrip(text[match[1]:end]) == "" {
				empty[section] = true
			}
		}
		if text == "" || len(seen) != len(summarySections) || len(empty) > 0 {
			return "", errors.New("完整總結必須包含核心結論、章節重點、關鍵引述及行動項目。")
		}
		return text, nil
	}
	return "", errors.New("完整總結必須是 Markdown 文字或可辨識的摘要物件。")
}

// NormalizeReadingAsset returns one validated reading asset body and whether it
// is usable. Complete summaries accept the documented section object.
func NormalizeReadingAsset(kind string, value any, allowLegacy bool) (string, bool) {
	if kind == "summary_full_original" || kind == "summary_full_zh" {
		text, err := CompleteSummaryMarkdown(value, kind, allowLegacy)
		if err != nil {
			return "", false
		}
		return text, true
	}
	if text, ok := value.(string); ok && pyStrip(text) != "" {
		return pyStrip(text), true
	}
	return "", false
}

// GenerateReadingAssets produces the six reading bodies a viewer reads beside
// the video. onProgress reports chunk summarising for long recordings.
func GenerateReadingAssets(complete CompleteFunc, segments []map[string]any, onProgress func(done, total int)) (map[string]string, error) {
	if len(segments) == 0 {
		return nil, errors.New("請先匯入或轉錄字幕，再產生閱讀內容。")
	}
	lines, err := TranscriptLines(segments)
	if err != nil {
		return nil, err
	}
	transcript := strings.Join(lines, "\n")
	if utf8.RuneCountInString(transcript) > TranscriptBudget {
		// Long recordings are summarised part by part and then merged, so every
		// minute of the transcript contributes instead of being cut off.
		summaries, err := SummariseChunks(complete, SplitTranscript(lines, ChunkBudget), onProgress)
		if err != nil {
			return nil, err
		}
		transcript = RenderChunkSummaries(summaries)
	}
	raw, err := complete([]Message{
		{Role: "system", Content: "你是影片學習編輯。根據提供的逐字稿產生可讀、忠於原文的閱讀材料。" +
			"不可補造逐字稿沒有支持的事實。完整總結須有核心結論、章節重點、" +
			"關鍵引述與行動項目。原文版本使用逐字稿主要語言，中文版本使用台灣繁體中文。" +
			"只回傳 JSON 物件。"},
		{Role: "user", Content: "產生以下六個欄位：intro_original（一段原文簡介）、intro_zh（一段繁中簡介）、" +
			"summary_original（原文精簡總結）、summary_zh（繁中精簡總結），以上四欄必須是非空字串。" +
			"summary_full_original 與 summary_full_zh 也必須是 Markdown 字串，並各自以四個二級標題分節：" +
			"Core conclusion／核心結論、Chapter highlights／章節重點、Key quotes／關鍵引述、" +
			"Action items／行動項目；章節重點與行動項目使用清單。不可回傳巢狀 JSON 物件作為完整總結，" +
			"不可補造逐字稿沒有支持的事實。若沒有可核對的引述，明確寫出沒有提供引述。" +
			"六欄都必須有內容，只回傳 JSON 物件。\n\n逐字稿或分段摘要：\n" + transcript},
	}, true)
	if err != nil {
		return nil, err
	}
	parsed, err := ParseJSONReply(raw)
	if err != nil {
		return nil, runtimeErrorf("%v", err)
	}
	payload, ok := parsed.(map[string]any)
	if !ok {
		return nil, runtimeErrorf("'%s' object has no attribute 'get'", pythonTypeName(parsed))
	}
	result := map[string]string{}
	for _, key := range readingAssetKeys {
		text, ok := NormalizeReadingAsset(key, payload[key], false)
		if !ok {
			return nil, runtimeErrorf(
				"摘要服務回傳的「%s」格式不正確或內容不完整，請稍後重試。", key)
		}
		result[key] = text
	}
	return result, nil
}

// pyIterable reads a JSON array the way a Python “for“ loop over the value
// would: a missing or null value iterates nothing, a string iterates its
// characters and anything else is a protocol error the caller already caught.
func pyIterable(value any) []any {
	switch typed := value.(type) {
	case nil:
		return nil
	case []any:
		return typed
	case string:
		items := make([]any, 0, len(typed))
		for _, char := range typed {
			items = append(items, string(char))
		}
		return items
	}
	return nil
}

// stringValue renders a decoded value the way Python's str() does.
func stringValue(value any) string {
	return pyTextOrEmpty(value)
}

// literalParser reads the subset of Python literals a legacy summary row can
// hold. It never evaluates code.
type literalParser struct {
	source []rune
	pos    int
}

// literalEval parses one Python literal, rejecting anything else.
func literalEval(text string) (any, error) {
	parser := &literalParser{source: []rune(text)}
	parser.skipSpace()
	value, err := parser.value()
	if err != nil {
		return nil, err
	}
	parser.skipSpace()
	if parser.pos != len(parser.source) {
		return nil, errors.New("invalid syntax")
	}
	return value, nil
}

func (p *literalParser) skipSpace() {
	for p.pos < len(p.source) && isPythonSpace(p.source[p.pos]) {
		p.pos++
	}
}

func (p *literalParser) peek() (rune, bool) {
	if p.pos >= len(p.source) {
		return 0, false
	}
	return p.source[p.pos], true
}

func (p *literalParser) value() (any, error) {
	p.skipSpace()
	char, ok := p.peek()
	if !ok {
		return nil, errors.New("invalid syntax")
	}
	switch {
	case char == '{':
		return p.object()
	case char == '[':
		return p.array()
	case char == '\'' || char == '"':
		return p.text()
	case char == '-' || char == '+' || (char >= '0' && char <= '9') || char == '.':
		return p.number()
	}
	word := p.word()
	switch word {
	case "True":
		return true, nil
	case "False":
		return false, nil
	case "None":
		return nil, nil
	}
	return nil, errors.New("invalid syntax")
}

func (p *literalParser) word() string {
	start := p.pos
	for p.pos < len(p.source) {
		char := p.source[p.pos]
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char == '_') {
			break
		}
		p.pos++
	}
	return string(p.source[start:p.pos])
}

func (p *literalParser) object() (any, error) {
	p.pos++ // {
	result := map[string]any{}
	p.skipSpace()
	if char, ok := p.peek(); ok && char == '}' {
		p.pos++
		return result, nil
	}
	for {
		p.skipSpace()
		key, err := p.value()
		if err != nil {
			return nil, err
		}
		text, ok := key.(string)
		if !ok {
			return nil, errors.New("invalid syntax")
		}
		p.skipSpace()
		if char, ok := p.peek(); !ok || char != ':' {
			return nil, errors.New("invalid syntax")
		}
		p.pos++
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		result[text] = value
		p.skipSpace()
		char, ok := p.peek()
		if !ok {
			return nil, errors.New("invalid syntax")
		}
		p.pos++
		if char == '}' {
			return result, nil
		}
		if char != ',' {
			return nil, errors.New("invalid syntax")
		}
	}
}

func (p *literalParser) array() (any, error) {
	p.pos++ // [
	result := []any{}
	p.skipSpace()
	if char, ok := p.peek(); ok && char == ']' {
		p.pos++
		return result, nil
	}
	for {
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		result = append(result, value)
		p.skipSpace()
		char, ok := p.peek()
		if !ok {
			return nil, errors.New("invalid syntax")
		}
		p.pos++
		if char == ']' {
			return result, nil
		}
		if char != ',' {
			return nil, errors.New("invalid syntax")
		}
	}
}

func (p *literalParser) text() (any, error) {
	quote := p.source[p.pos]
	p.pos++
	var builder strings.Builder
	for p.pos < len(p.source) {
		char := p.source[p.pos]
		p.pos++
		if char == quote {
			return builder.String(), nil
		}
		if char != '\\' {
			builder.WriteRune(char)
			continue
		}
		escape, ok := p.peek()
		if !ok {
			return nil, errors.New("invalid syntax")
		}
		p.pos++
		switch escape {
		case 'n':
			builder.WriteRune('\n')
		case 't':
			builder.WriteRune('\t')
		case 'r':
			builder.WriteRune('\r')
		case '\\', '\'', '"':
			builder.WriteRune(escape)
		case 'u':
			if p.pos+4 > len(p.source) {
				return nil, errors.New("invalid syntax")
			}
			code, err := strconv.ParseInt(string(p.source[p.pos:p.pos+4]), 16, 32)
			if err != nil {
				return nil, errors.New("invalid syntax")
			}
			p.pos += 4
			builder.WriteRune(rune(code))
		default:
			return nil, errors.New("invalid syntax")
		}
	}
	return nil, errors.New("invalid syntax")
}

func (p *literalParser) number() (any, error) {
	start := p.pos
	if char, ok := p.peek(); ok && (char == '-' || char == '+') {
		p.pos++
	}
	dot := false
	for p.pos < len(p.source) {
		char := p.source[p.pos]
		if char >= '0' && char <= '9' {
			p.pos++
			continue
		}
		if char == '.' && !dot {
			dot = true
			p.pos++
			continue
		}
		if char == 'e' || char == 'E' {
			dot = true
			p.pos++
			if next, ok := p.peek(); ok && (next == '-' || next == '+') {
				p.pos++
			}
			continue
		}
		break
	}
	text := string(p.source[start:p.pos])
	if text == "" || text == "-" || text == "+" {
		return nil, errors.New("invalid syntax")
	}
	if !dot {
		if value, err := strconv.ParseInt(text, 10, 64); err == nil {
			return int(value), nil
		}
	}
	value, err := strconv.ParseFloat(strings.TrimPrefix(text, "+"), 64)
	if err != nil {
		return nil, errors.New("invalid syntax")
	}
	return value, nil
}
