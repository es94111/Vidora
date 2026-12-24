// Package subtitles applies batch cue edits (SUB-04／SUB-05).
//
// Operations run on an in-memory cue list, so a preview and the saved result
// always agree: the preview runs the very same function and only skips the
// write.
package subtitles

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/segmentation"
	"github.com/es94111/vidora/internal/textlayout"
)

// Fields are the cue texts an operation may target.
var Fields = []string{"source_text", "translated_text"}

const (
	// MaxOperations caps one batch so a single request cannot lock the store.
	MaxOperations = 200
	// MaxMatches caps replacements across the whole replace operation.
	MaxMatches = 5000
	// maxTextRunes mirrors the 10000-character clean-up limit.
	maxTextRunes = 10000
)

var fieldAliases = map[string]string{
	"source":          "source_text",
	"original":        "source_text",
	"source_text":     "source_text",
	"translated":      "translated_text",
	"translation":     "translated_text",
	"translated_text": "translated_text",
	"both":            "both",
	"all":             "both",
}

var operations = map[string]bool{
	"set_text":   true,
	"replace":    true,
	"delete":     true,
	"merge":      true,
	"retime":     true,
	"split_long": true,
}

// OperationError reports a batch that cannot be applied.
type OperationError struct{ Message string }

func (e *OperationError) Error() string { return e.Message }

func operationErrorf(format string, args ...any) *OperationError {
	return &OperationError{Message: fmt.Sprintf(format, args...)}
}

// GroupedTranslationMember marks a source row covered by a shared translation.
// It is supplied by the store and removed from the operation result.
const GroupedTranslationMember = "grouped_translation_member"

// KeepTranslation marks a set_text operation that only corrects misheard words, so
// the line still says what it was translated as.
const KeepTranslation = "keep_translation"

// OperationKind normalizes the operation consistently during preparation and execution.
func OperationKind(operation map[string]any) string {
	return strings.ToLower(strings.TrimSpace(textOf(operation["type"])))
}

// ApplyOperations returns the rewritten cues and one change record per applied
// operation. Operations that change nothing are recorded as no change.
func ApplyOperations(segments []map[string]any, operationsList []any) ([]map[string]any, []map[string]any, error) {
	if len(operationsList) > MaxOperations {
		return nil, nil, operationErrorf("一次最多套用 %d 個操作。", MaxOperations)
	}
	cues := make([]map[string]any, len(segments))
	for index, segment := range segments {
		cues[index] = copyMap(segment)
	}
	changes := make([]map[string]any, 0, len(operationsList))
	for _, raw := range operationsList {
		operation, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, operationErrorf("操作必須是物件。")
		}
		kind := OperationKind(operation)
		var err error
		switch kind {
		case "set_text":
			cues, changes, err = applySetText(cues, changes, operation)
		case "replace":
			cues, changes, err = applyReplace(cues, changes, operation)
		case "delete":
			cues, changes, err = applyDelete(cues, changes, operation)
		case "merge":
			cues, changes, err = applyMerge(cues, changes, operation)
		case "split_long":
			cues, changes, err = applySplitLong(cues, changes, operation)
		case "retime":
			cues, changes, err = applyRetime(cues, changes, operation)
		default:
			return nil, nil, operationErrorf("不支援的操作類型：%s", textOf(operation["type"]))
		}
		if err != nil {
			return nil, nil, err
		}
	}
	for ordinal, cue := range cues {
		cue["ordinal"] = ordinal
		delete(cue, GroupedTranslationMember)
	}
	return cues, changes, nil
}

func cueIndex(segments []map[string]any, cueID any) (int, error) {
	for index, segment := range segments {
		if sameValue(segment["id"], cueID) {
			return index, nil
		}
	}
	return -1, operationErrorf("找不到字幕片段 %s。", textOf(cueID))
}

func cleanText(value any) string {
	text := strings.ReplaceAll(textOf(value), "\r\n", "\n")
	return clipRunes(strings.TrimSpace(strings.ReplaceAll(text, "\r", "\n")), maxTextRunes)
}

func targetFields(operation map[string]any) ([]string, error) {
	field := strings.ToLower(strings.TrimSpace(textOf(defaultValue(operation["field"], "both"))))
	resolved, ok := fieldAliases[field]
	if !ok {
		return nil, operationErrorf("字幕欄位只支援 source_text、translated_text 或 both。")
	}
	if resolved == "both" {
		return Fields, nil
	}
	return []string{resolved}, nil
}

// replaceOne replaces inside a single field within the remaining match budget.
//
// Python writes group references as \1; Go's regexp package writes them as $1.
// The replacement text is passed through unchanged, so a pattern that uses
// backreferences keeps Go's spelling.
func replaceOne(text string, operation map[string]any, pattern *regexp.Regexp, find string, remaining int) (string, int) {
	replacement := textOf(defaultValue(operation["replace"], ""))
	if find == "" || text == "" || remaining == 0 {
		return text, 0
	}
	if truthy(operation["regex"]) {
		return regexpReplace(pattern, text, replacement, remaining)
	}
	if truthy(operation["case_sensitive"]) {
		matches := strings.Count(text, find)
		if matches == 0 {
			return text, 0
		}
		if matches > remaining {
			return strings.Replace(text, find, replacement, remaining), remaining
		}
		return strings.ReplaceAll(text, find, replacement), matches
	}
	// 大小寫不敏感的比對以「rune」為單位在原文位置上掃描：字元轉小寫可能改變
	// UTF-8 byte 長度（例如 Ⱥ → ⱥ），若以小寫副本的 byte 位移切割原文會切碎
	// 多位元組字元（產生無效 UTF-8 甚至 panic）。
	textRunes := []rune(text)
	needle := []rune(strings.ToLower(find))
	folded := make([]rune, len(textRunes))
	for index, character := range textRunes {
		folded[index] = unicode.ToLower(character)
	}
	var pieces strings.Builder
	count := 0
	cursor := 0
	written := 0
	for cursor+len(needle) <= len(textRunes) {
		matched := true
		for index := range needle {
			if folded[cursor+index] != needle[index] {
				matched = false
				break
			}
		}
		if !matched {
			cursor++
			continue
		}
		pieces.WriteString(string(textRunes[written:cursor]))
		pieces.WriteString(replacement)
		written = cursor + len(needle)
		cursor = written
		count++
		if count >= remaining {
			break
		}
	}
	pieces.WriteString(string(textRunes[written:]))
	return pieces.String(), count
}

// regexpReplace caps the match count, which Go's ReplaceAll cannot do while
// still expanding group references.
func regexpReplace(pattern *regexp.Regexp, text, replacement string, remaining int) (string, int) {
	if pattern == nil {
		return text, 0
	}
	matches := pattern.FindAllStringSubmatchIndex(text, remaining)
	if len(matches) == 0 {
		return text, 0
	}
	var pieces strings.Builder
	cursor := 0
	for _, match := range matches {
		pieces.WriteString(text[cursor:match[0]])
		pieces.Write(pattern.ExpandString(nil, replacement, text, match))
		cursor = match[1]
	}
	pieces.WriteString(text[cursor:])
	return pieces.String(), len(matches)
}

// ShownAsItself reports a translation nobody wrote. A Chinese line is displayed as its
// own translation, and an editor sends back what it displayed.
func ShownAsItself(source, stored, sent string) bool {
	return stored == "" && sent == source && textlayout.LooksChinese(source)
}

func applySetText(cues, changes []map[string]any, operation map[string]any) ([]map[string]any, []map[string]any, error) {
	index, err := cueIndex(cues, operation["id"])
	if err != nil {
		return nil, nil, err
	}
	before := cues[index]
	updated := copyMap(before)
	changed := make([]string, 0, 4)
	for _, field := range Fields {
		value, present := operation[field]
		if !present {
			continue
		}
		text := cleanText(value)
		if field == "translated_text" && ShownAsItself(textOf(defaultValue(before["source_text"], "")), textOf(defaultValue(before[field], "")), text) {
			continue
		}
		if text != textOf(defaultValue(before[field], "")) {
			updated[field] = text
			changed = append(changed, field)
		}
	}
	_, hasStart := operation["start_ms"]
	_, hasEnd := operation["end_ms"]
	if len(changed) == 0 && !hasStart && !hasEnd {
		return cues, changes, nil
	}
	for _, field := range []string{"start_ms", "end_ms"} {
		value, present := operation[field]
		if !present {
			continue
		}
		number, err := atLeastZero(value)
		if err != nil {
			return nil, nil, err
		}
		if number != intOf(before[field]) {
			updated[field] = number
			changed = append(changed, field)
		}
	}
	// 時間欄位給了但與原值相同時仍不算變更：沒有任何變更的操作不得產生修訂紀錄。
	if len(changed) == 0 {
		return cues, changes, nil
	}
	// A translation only describes the source it was produced from, so editing
	// the source without a new translation is a request to retranslate.
	if contains(changed, "source_text") && !contains(changed, "translated_text") && operation[KeepTranslation] != true && textOf(defaultValue(updated["translated_text"], "")) != "" {
		updated["translated_text"] = ""
		changed = append(changed, "translated_text")
	}
	if intOf(updated["end_ms"]) <= intOf(updated["start_ms"]) {
		return nil, nil, operationErrorf("字幕片段的結束時間必須大於開始時間。")
	}
	cues[index] = updated
	return cues, append(changes, map[string]any{
		"type": "set_text", "id": before["id"], "fields": changed,
	}), nil
}

func applyReplace(cues, changes []map[string]any, operation map[string]any) ([]map[string]any, []map[string]any, error) {
	find := textOf(operation["find"])
	var pattern *regexp.Regexp
	if truthy(operation["regex"]) {
		flags := ""
		if !truthy(operation["case_sensitive"]) {
			flags = "(?i)"
		}
		compiled, err := regexp.Compile(flags + find)
		if err != nil {
			return nil, nil, operationErrorf("正規表示式不正確：%s", err.Error())
		}
		pattern = compiled
	} else if find == "" {
		return nil, nil, operationErrorf("請輸入要取代的文字。")
	}
	fields, err := targetFields(operation)
	if err != nil {
		return nil, nil, err
	}
	requested, err := limitValue(operation["limit"])
	if err != nil {
		return nil, nil, err
	}
	if requested < 0 {
		return nil, nil, operationErrorf("取代次數上限不能是負數。")
	}
	remaining := MaxMatches
	if requested > 0 {
		remaining = min(requested, MaxMatches)
	}
	replacementCount := 0
	cleared := 0
	touched := make([]any, 0, len(cues))
	for index, cue := range cues {
		if remaining <= 0 {
			break
		}
		updated := copyMap(cue)
		cueTouched := false
		sourceChanged := false
		translationChanged := false
		for _, field := range fields {
			if remaining <= 0 {
				break
			}
			text, count := replaceOne(textOf(defaultValue(cue[field], "")), operation, pattern, find, remaining)
			if count == 0 {
				continue
			}
			updated[field] = clipRunes(text, maxTextRunes)
			replacementCount += count
			remaining -= count
			cueTouched = true
			if field == "source_text" {
				sourceChanged = true
			} else {
				translationChanged = true
			}
		}
		if sourceChanged && !translationChanged && textOf(defaultValue(updated["translated_text"], "")) != "" {
			updated["translated_text"] = ""
			cleared++
		}
		if cueTouched {
			cues[index] = updated
			touched = append(touched, cue["id"])
		}
	}
	if replacementCount == 0 {
		// An empty edit must not create a revision.
		return cues, changes, nil
	}
	changedFields := append([]string{}, fields...)
	if cleared > 0 && !contains(changedFields, "translated_text") {
		changedFields = append(changedFields, "translated_text")
	}
	return cues, append(changes, map[string]any{
		"type": "replace", "fields": changedFields, "replacements": replacementCount,
		"cues": len(touched), "translations_cleared": cleared,
	}), nil
}

func applyDelete(cues, changes []map[string]any, operation map[string]any) ([]map[string]any, []map[string]any, error) {
	index, err := cueIndex(cues, operation["id"])
	if err != nil {
		return nil, nil, err
	}
	removed := cues[index]
	cues = append(cues[:index], cues[index+1:]...)
	return cues, append(changes, map[string]any{"type": "delete", "id": removed["id"]}), nil
}

func applyMerge(cues, changes []map[string]any, operation map[string]any) ([]map[string]any, []map[string]any, error) {
	rawIDs, ok := operation["ids"].([]any)
	if !ok || len(rawIDs) < 2 {
		return nil, nil, operationErrorf("合併需要至少兩個字幕片段。")
	}
	positions := make([]int, 0, len(rawIDs))
	for _, cueID := range rawIDs {
		index, err := cueIndex(cues, cueID)
		if err != nil {
			return nil, nil, err
		}
		positions = append(positions, index)
	}
	if len(uniqueInts(positions)) != len(positions) {
		return nil, nil, operationErrorf("合併的字幕片段必須不同。")
	}
	sortInts(positions)
	for offset := range positions {
		if positions[offset] != positions[0]+offset {
			return nil, nil, operationErrorf("合併的字幕片段必須相鄰。")
		}
	}
	group := make([]map[string]any, 0, len(positions))
	for _, index := range positions {
		group = append(group, cues[index])
	}
	merged := copyMap(group[0])
	start, end := intOf(group[0]["start_ms"]), intOf(group[0]["end_ms"])
	sourceTexts := make([]string, 0, len(group))
	translatedTexts := make([]string, 0, len(group))
	for _, cue := range group {
		start = min(start, intOf(cue["start_ms"]))
		end = max(end, intOf(cue["end_ms"]))
		sourceTexts = append(sourceTexts, strings.TrimSpace(textOf(defaultValue(cue["source_text"], ""))))
		translatedTexts = append(translatedTexts, strings.TrimSpace(textOf(defaultValue(cue["translated_text"], ""))))
	}
	merged["start_ms"], merged["end_ms"] = start, end
	present := make([]string, 0, len(sourceTexts))
	for _, text := range sourceTexts {
		if text != "" {
			present = append(present, text)
		}
	}
	merged["source_text"] = clipRunes(strings.Join(present, "\n"), maxTextRunes)
	// Keep the translations only when every merged cue has both languages; a
	// partial pair would no longer match the merged source.
	if allNonEmpty(sourceTexts) && allNonEmpty(translatedTexts) {
		merged["translated_text"] = clipRunes(strings.Join(translatedTexts, "\n"), maxTextRunes)
	} else {
		merged["translated_text"] = ""
	}
	speakers := make([]string, 0, len(group))
	for _, cue := range group {
		speaker := strings.TrimSpace(textOf(defaultValue(cue["speaker"], "")))
		if !contains(speakers, speaker) {
			speakers = append(speakers, speaker)
		}
	}
	if len(speakers) == 1 && speakers[0] != "" {
		merged["speaker"] = speakers[0]
	} else {
		delete(merged, "speaker")
	}
	cues[positions[0]] = merged
	for offset := len(positions) - 1; offset >= 1; offset-- {
		index := positions[offset]
		cues = append(cues[:index], cues[index+1:]...)
	}
	mergedIDs := make([]any, 0, len(group))
	for _, cue := range group {
		mergedIDs = append(mergedIDs, cue["id"])
	}
	return cues, append(changes, map[string]any{
		"type": "merge", "id": merged["id"], "merged": mergedIDs,
	}), nil
}

func applySplitLong(cues, changes []map[string]any, operation map[string]any) ([]map[string]any, []map[string]any, error) {
	maxSeconds, err := floatOr(operation["max_seconds"], segmentation.DefaultMaxSeconds)
	if err != nil {
		return nil, nil, operationErrorf("切分秒數與寬度必須是數字。")
	}
	maxWidth, err := intOr(operation["max_width"], segmentation.DefaultMaxWidth)
	if err != nil {
		return nil, nil, operationErrorf("切分秒數與寬度必須是數字。")
	}
	if maxSeconds < 1 || maxSeconds > 30 {
		return nil, nil, operationErrorf("每則字幕秒數必須介於 1 到 30 秒。")
	}
	if maxWidth < 20 || maxWidth > 200 {
		return nil, nil, operationErrorf("每則字幕寬度必須介於 20 到 200。")
	}
	// An optional translation_width pairs the two languages: each cue's
	// source is cut narrower when its translation is relatively wider, so the
	// translation divided along with it fits its own width too.
	translationWidth := 0
	if raw, present := operation["translation_width"]; present && raw != nil {
		translationWidth, err = intOr(raw, 0)
		if err != nil {
			return nil, nil, operationErrorf("切分秒數與寬度必須是數字。")
		}
		if translationWidth < 20 || translationWidth > 200 {
			return nil, nil, operationErrorf("每則譯文寬度必須介於 20 到 200。")
		}
	}
	before := len(cues)
	splitCues, added := 0, 0
	pieces := make([]map[string]any, 0, before)
	for _, cue := range cues {
		// A split inside this group would invalidate the stored source IDs.
		// Page it for playback instead and preserve its editable translation.
		if grouped, _ := cue[GroupedTranslationMember].(bool); grouped {
			pieces = append(pieces, cue)
			continue
		}
		width := maxWidth
		if translationWidth > 0 {
			source, _ := cue["source_text"].(string)
			translated, _ := cue["translated_text"].(string)
			width = segmentation.PairedWidth(maxWidth, translationWidth, source, translated)
		}
		split, err := segmentation.SplitCue(cue, maxSeconds, width)
		if err != nil {
			return nil, nil, operationErrorf("%s", err.Error())
		}
		if len(split) > 1 {
			splitCues++
			added += len(split) - 1
		} else {
			pieces = append(pieces, cue)
			continue
		}
		pieces = append(pieces, split...)
	}
	if added == 0 {
		return cues, changes, nil
	}
	if len(pieces) > 20000 {
		return nil, nil, operationErrorf("切分後字幕超過 20000 則，請先縮小範圍。")
	}
	return pieces, append(changes, map[string]any{
		"type": "split_long", "cues": splitCues, "pieces": added,
		"before": before, "after": len(pieces),
	}), nil
}

func applyRetime(cues, changes []map[string]any, operation map[string]any) ([]map[string]any, []map[string]any, error) {
	index, err := cueIndex(cues, operation["id"])
	if err != nil {
		return nil, nil, err
	}
	before := cues[index]
	start, err := atLeastZero(defaultValue(operation["start_ms"], before["start_ms"]))
	if err != nil {
		return nil, nil, err
	}
	end, err := atLeastZero(defaultValue(operation["end_ms"], before["end_ms"]))
	if err != nil {
		return nil, nil, err
	}
	if end <= start {
		return nil, nil, operationErrorf("字幕片段的結束時間必須大於開始時間。")
	}
	updated := copyMap(before)
	updated["start_ms"], updated["end_ms"] = start, end
	cues[index] = updated
	return cues, append(changes, map[string]any{"type": "retime", "id": before["id"]}), nil
}

// Summarise describes the applied operations in one short line.
func Summarise(changes []map[string]any) string {
	counts := map[string]int{}
	for _, change := range changes {
		counts[textOf(change["type"])]++
	}
	labels := map[string]string{
		"set_text": "修改片段", "replace": "取代文字", "delete": "刪除片段",
		"merge": "合併片段", "retime": "調整時間",
	}
	parts := make([]string, 0, 7)
	for _, key := range []string{"set_text", "replace", "delete", "merge", "retime"} {
		if counts[key] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d 次", labels[key], counts[key]))
		}
	}
	if counts["split_long"] > 0 {
		before, after := 0, 0
		for _, change := range changes {
			if textOf(change["type"]) != "split_long" {
				continue
			}
			before += intOf(defaultValue(change["before"], 0))
			after += intOf(defaultValue(change["after"], 0))
		}
		parts = append(parts, fmt.Sprintf("切成短句：%d 段→%d 段", before, after))
	}
	replacements := 0
	for _, change := range changes {
		replacements += intOf(defaultValue(change["replacements"], 0))
	}
	if replacements > 0 {
		parts = append(parts, fmt.Sprintf("共取代 %d 處", replacements))
	}
	return strings.Join(parts, "、")
}

// limitValue parses the replacement budget, which Python coerces with int().
func limitValue(value any) (int, error) {
	if value == nil {
		return 0, nil
	}
	if raw, ok := value.(string); ok {
		if strings.TrimSpace(raw) == "" {
			return 0, nil
		}
	}
	number, ok := asInt(value)
	if !ok {
		return 0, operationErrorf("取代次數上限必須是數字。")
	}
	return number, nil
}

func atLeastZero(value any) (int, error) {
	number, ok := asInt(value)
	if !ok {
		return 0, operationErrorf("時間必須是數字。")
	}
	return max(0, number), nil
}

// asInt mirrors Python's int() for the numeric forms a JSON body can hold.
func asInt(value any) (int, bool) {
	switch raw := value.(type) {
	case int:
		return raw, true
	case int64:
		return int(raw), true
	case float64:
		return int(raw), true
	case json.Number:
		number, err := raw.Int64()
		if err != nil {
			parsed, err := strconv.ParseFloat(raw.String(), 64)
			if err != nil {
				return 0, false
			}
			return int(parsed), true
		}
		return int(number), true
	case bool:
		if raw {
			return 1, true
		}
		return 0, true
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			parsed, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if err != nil {
				return 0, false
			}
			return int(parsed), true
		}
		return number, true
	}
	return 0, false
}

func intOf(value any) int {
	number, _ := asInt(value)
	return number
}

func floatOr(value any, fallback float64) (float64, error) {
	if value == nil {
		return fallback, nil
	}
	switch raw := value.(type) {
	case float64:
		return raw, nil
	case int:
		return float64(raw), nil
	case int64:
		return float64(raw), nil
	case json.Number:
		return strconv.ParseFloat(raw.String(), 64)
	case string:
		return strconv.ParseFloat(strings.TrimSpace(raw), 64)
	}
	return strconv.ParseFloat(strings.TrimSpace(textOf(value)), 64)
}

func intOr(value any, fallback int) (int, error) {
	if value == nil {
		return fallback, nil
	}
	number, err := floatOr(value, float64(fallback))
	if err != nil {
		return 0, err
	}
	return int(number), nil
}

func textOf(value any) string {
	switch raw := value.(type) {
	case nil:
		return "None"
	case string:
		return raw
	case bool:
		if raw {
			return "True"
		}
		return "False"
	case float64:
		return trimFloat(raw)
	case int:
		return strconv.Itoa(raw)
	case int64:
		return strconv.FormatInt(raw, 10)
	case json.Number:
		return raw.String()
	}
	return fmt.Sprint(value)
}

func trimFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func defaultValue(value, fallback any) any {
	if value == nil {
		return fallback
	}
	return value
}

func truthy(value any) bool {
	switch raw := value.(type) {
	case nil:
		return false
	case bool:
		return raw
	case string:
		return raw != ""
	case int:
		return raw != 0
	case int64:
		return raw != 0
	case float64:
		return raw != 0
	case json.Number:
		number, err := raw.Float64()
		return err != nil || number != 0
	case []any:
		return len(raw) > 0
	case map[string]any:
		return len(raw) > 0
	}
	return true
}

func sameValue(left, right any) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	if leftNumber, ok := asInt(left); ok {
		if rightNumber, ok := asInt(right); ok {
			return leftNumber == rightNumber
		}
	}
	leftText, leftOk := left.(string)
	rightText, rightOk := right.(string)
	return leftOk && rightOk && leftText == rightText
}

func copyMap(source map[string]any) map[string]any {
	copied := make(map[string]any, len(source)+2)
	for key, value := range source {
		copied[key] = value
	}
	return copied
}

func clipRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func allNonEmpty(values []string) bool {
	for _, value := range values {
		if value == "" {
			return false
		}
	}
	return true
}

func uniqueInts(values []int) []int {
	seen := make(map[int]bool, len(values))
	unique := make([]int, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}
	return unique
}

func sortInts(values []int) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
