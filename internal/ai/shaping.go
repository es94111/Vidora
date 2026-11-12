package ai

import (
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/textlayout"
)

// Word annotations are joined back into subtitle text: CJK words take no space
// in between, and punctuation stays attached to the word it follows or precedes.
var (
	cjkCharRe         = regexp.MustCompile(`[\x{3000}-\x{30ff}\x{3400}-\x{9fff}\x{f900}-\x{faff}\x{ff00}-\x{ffef}]`)
	punctuationBefore = regexp.MustCompile(`^[,.;:!?%…—–、。，；：！？）】」』)\]}]`)
	punctuationAfter  = regexp.MustCompile(`[(\[{（「『【]$`)
	offsetSecondsRe   = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)\s*s?\s*$`)
	liveTokenRe       = regexp.MustCompile(`[\x{3000}-\x{30ff}\x{3400}-\x{9fff}\x{f900}-\x{faff}\x{ff00}-\x{ffef}]|[^\s\x{3000}-\x{30ff}\x{3400}-\x{9fff}\x{f900}-\x{faff}\x{ff00}-\x{ffef}]+`)
	missingAudioReply = regexp.MustCompile(`(?i)(?:請|请)?\s*(?:提供|上傳|上传|附上|貼上|贴上).{0,12}(?:音訊|音讯|音檔|音档|音频|聲音|声音|錄音|录音|語音|语音)|(?:provide|upload|attach|include|send).{0,24}(?:audio|sound|recording|voice)`)
)

// DisplayWidth estimates subtitle width so full-width scripts get a shorter text
// budget. It is Python's unicodedata.east_asian_width measured per character.
func DisplayWidth(text string) int {
	total := 0
	for _, character := range text {
		if textlayout.EastAsianWide(character) {
			total += 2
		} else {
			total++
		}
	}
	return total
}

// JoinWords joins word annotations into one string, without spaces inside CJK
// text or before punctuation.
func JoinWords(parts []string) string {
	text := ""
	for _, part := range parts {
		if text != "" && !takesNoSpace(text, part) {
			text += " "
		}
		text += part
	}
	return text
}

func takesNoSpace(text, part string) bool {
	if punctuationAfter.MatchString(text) || punctuationBefore.MatchString(part) {
		return true
	}
	if part == "" {
		return true
	}
	last := []rune(text)
	first := []rune(part)
	return cjkCharRe.MatchString(string(last[len(last)-1])) &&
		cjkCharRe.MatchString(string(first[0]))
}

// OffsetSeconds reads an interaction offset such as "0.450s" as seconds.
func OffsetSeconds(value any) *float64 {
	match := offsetSecondsRe.FindStringSubmatch(pyTextOrEmpty(value))
	if match == nil {
		return nil
	}
	seconds, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return nil
	}
	return &seconds
}

// DurationSeconds reads a protobuf Duration such as "1.5s" or
// {"seconds": 1, "nanos": 5e8} as seconds.
func DurationSeconds(value any) *float64 {
	if fields, ok := value.(map[string]any); ok {
		seconds, okSeconds := floatOrZero(fields["seconds"])
		nanos, okNanos := floatOrZero(fields["nanos"])
		if !okSeconds || !okNanos {
			return nil
		}
		total := seconds + nanos/1e9
		return &total
	}
	switch typed := value.(type) {
	case bool:
		// A bool is an int in Python, but not one a duration may be.
	case int:
		number := float64(typed)
		return &number
	case int64:
		number := float64(typed)
		return &number
	case float64:
		return &typed
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return nil
		}
		return &number
	}
	return OffsetSeconds(value)
}

// floatOrZero reads Python's “float(value or 0)“, reporting whether it parsed.
func floatOrZero(value any) (float64, bool) {
	switch typed := value.(type) {
	case nil:
		return 0, true
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case float64:
		return typed, true
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return number, true
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, true
		}
		number, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return 0, false
		}
		return number, true
	}
	return 0, false
}

// pyTextOrEmpty renders Python's “str(value or "")“ for the scalars an offset
// can arrive as.
func pyTextOrEmpty(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return ""
	case int:
		if typed == 0 {
			return ""
		}
		return strconv.Itoa(typed)
	case int64:
		if typed == 0 {
			return ""
		}
		return strconv.FormatInt(typed, 10)
	case float64:
		if typed == 0 {
			return ""
		}
		return pythonFloat(typed)
	case json.Number:
		return typed.String()
	}
	return textOf(value)
}

// pythonFloat renders a float the way Python's repr does: no trailing ".0" is
// dropped, but a whole number keeps its ".0".
func pythonFloat(value float64) string {
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return text
}

type cueWord struct {
	text  string
	start float64
	end   float64
}

type geminiCue struct {
	parts []string
	words []cueWord
	start *float64
	end   *float64
}

// GeminiSegments groups word annotations into readable cues with natural break
// points.
func GeminiSegments(words []map[string]any) []map[string]any {
	segments := []map[string]any{}
	cue := geminiCue{}
	for _, word := range words {
		text := strings.TrimSpace(textOf(word["text"]))
		if text == "" {
			continue
		}
		start := OffsetSeconds(word["start_offset"])
		end := OffsetSeconds(word["end_offset"])
		if len(cue.parts) > 0 && cueIsFull(&cue, start, end, text) {
			segments = append(segments, renderCue(&cue))
			cue = geminiCue{}
		}
		cue.parts = append(cue.parts, text)
		if start != nil && end != nil && *end >= *start {
			cue.words = append(cue.words, cueWord{text: text, start: *start, end: *end})
		}
		if cue.start == nil && start != nil {
			cue.start = start
		}
		if end != nil {
			cue.end = end
		}
	}
	if len(cue.parts) > 0 {
		segments = append(segments, renderCue(&cue))
	}
	return segments
}

func cueIsFull(cue *geminiCue, start, end *float64, nextText string) bool {
	if cue.end != nil && start != nil && *start-*cue.end > GeminiSegmentGapSeconds {
		return true
	}
	if cue.start != nil && end != nil && *end-*cue.start >= GeminiSegmentMaxSeconds {
		return true
	}
	text := JoinWords(cue.parts)
	width := DisplayWidth(text)
	nextIsPunctuation := punctuationBefore.MatchString(nextText)
	if width >= GeminiSegmentMaxWidth && !nextIsPunctuation {
		return true
	}
	if nextText != "" && !nextIsPunctuation {
		extended := append(append([]string{}, cue.parts...), nextText)
		if DisplayWidth(JoinWords(extended)) > GeminiSegmentMaxWidth {
			return true
		}
	}
	if width < GeminiSegmentTargetWidth {
		return false
	}
	trimmed := []rune(strings.TrimRight(text, " \t\r\n\v\f"))
	if len(trimmed) == 0 {
		return false
	}
	return strings.ContainsRune(GeminiSegmentBreakChars, trimmed[len(trimmed)-1])
}

func renderCue(cue *geminiCue) map[string]any {
	start := 0.0
	if cue.start != nil {
		start = *cue.start
	}
	end := start
	if cue.end != nil {
		end = *cue.end
	}
	result := map[string]any{
		"start": roundTo(start, 3),
		"end":   roundTo(math.Max(end, start), 3),
		"text":  JoinWords(cue.parts),
	}
	if len(cue.words) > 0 {
		words := make([]map[string]any, 0, len(cue.words))
		for _, word := range cue.words {
			words = append(words, map[string]any{
				"text":  word.text,
				"start": roundTo(word.start, 3),
				"end":   roundTo(word.end, 3),
			})
		}
		result["words"] = words
	}
	return result
}

// roundTo rounds half to even, which is what Python's round() does.
func roundTo(value float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.RoundToEven(value*scale) / scale
}

// GeminiTranscript shapes an interaction like the verbose JSON an OpenAI
// endpoint returns.
func GeminiTranscript(response map[string]any) (map[string]any, error) {
	blocks := []map[string]any{}
	for _, block := range mapList(response["outputs"]) {
		blocks = append(blocks, block)
	}
	for _, step := range mapList(response["steps"]) {
		blocks = append(blocks, mapList(step["content"])...)
	}
	text := strings.TrimSpace(textOf(response["output_text"]))
	if text == "" {
		parts := []string{}
		for _, block := range blocks {
			if textOf(block["type"]) == "text" {
				parts = append(parts, strings.TrimSpace(textOf(block["text"])))
			}
		}
		text = strings.TrimSpace(strings.Join(parts, " "))
	}
	words := []map[string]any{}
	for _, block := range blocks {
		for _, annotation := range listOf(block["annotations"]) {
			fields, ok := annotation.(map[string]any)
			if ok && textOf(fields["type"]) == "word_info" {
				words = append(words, fields)
			}
		}
	}
	segments := GeminiSegments(words)
	if text == "" && len(segments) == 0 {
		return nil, runtimeErrorf("Gemini 轉錄服務沒有回傳文字，請稍後重試。")
	}
	if len(segments) == 0 && utf8.RuneCountInString(text) <= 80 && missingAudioReply.MatchString(text) {
		return nil, runtimeErrorf("%s", MissingAudioHint)
	}
	// The interaction does not report the detected language, so detection is left
	// to the caller instead of being invented here.
	return map[string]any{"text": text, "language": "", "segments": segments}, nil
}

// MetaTranscript shapes a Muse response like the verbose JSON an OpenAI
// endpoint returns.
func MetaTranscript(response map[string]any) (map[string]any, error) {
	turns, _ := response["turns"].([]any)
	segments := []map[string]any{}
	for _, turn := range turns {
		fields, ok := turn.(map[string]any)
		if !ok {
			continue
		}
		text := strings.TrimSpace(firstText(fields["transcript"], fields["text"]))
		if text == "" {
			continue
		}
		start := metaTurnSeconds(fields, "startMs", "start_ms", "startMillis")
		if start == nil {
			continue
		}
		end := metaTurnSeconds(fields, "endMs", "end_ms", "endMillis")
		if end == nil || *end <= *start {
			adjusted := *start + 0.05
			end = &adjusted
		}
		segment := map[string]any{"start": *start, "end": *end, "text": text}
		if speaker := metaSpeaker(fields); speaker != "" {
			segment["speaker"] = speaker
		}
		segments = append(segments, segment)
	}

	text := strings.TrimSpace(firstText(response["transcript"], response["text"]))
	if text == "" && len(segments) > 0 {
		lines := make([]string, 0, len(segments))
		for _, segment := range segments {
			lines = append(lines, textOf(segment["text"]))
		}
		text = strings.Join(lines, "\n")
	}
	if text == "" && len(segments) == 0 {
		return nil, runtimeErrorf("Meta 轉錄服務沒有回傳文字，請稍後重試。")
	}

	language := strings.TrimSpace(firstText(response["language"], response["languageCode"], response["detectedLanguage"]))
	if language != "" {
		named := metLanguageCode(language)
		if named != "" {
			language = named
		} else {
			language = strings.ToLower(strings.SplitN(strings.ReplaceAll(language, "_", "-"), "-", 2)[0])
		}
	}
	return map[string]any{"text": text, "language": language, "segments": segments}, nil
}

// metLanguageCode is the catalogue code behind a Muse language name.
func metLanguageCode(name string) string {
	for _, code := range sortedMetaLanguages() {
		if strings.EqualFold(MetaLanguageNames[code], name) {
			return code
		}
	}
	return ""
}

// metaTurnSeconds reads a millisecond field from a Muse turn as seconds.
func metaTurnSeconds(turn map[string]any, names ...string) *float64 {
	for _, name := range names {
		value, present := turn[name]
		if !present || value == nil {
			continue
		}
		milliseconds, ok := floatOrZero(value)
		if !ok {
			continue
		}
		seconds := math.Max(0, milliseconds/1000)
		return &seconds
	}
	return nil
}

// metaSpeaker is a turn's speaker label, which is scoped to one request.
func metaSpeaker(turn map[string]any) string {
	speaker, present := turn["speaker"]
	if !present || speaker == nil {
		return ""
	}
	if fields, ok := speaker.(map[string]any); ok {
		speaker = nil
		for _, key := range []string{"label", "id", "name"} {
			if value := textOf(fields[key]); value != "" {
				speaker = value
				break
			}
		}
	}
	return strings.TrimSpace(textOf(speaker))
}

// MAITranscript shapes a Fast Transcription reply like the verbose JSON an
// OpenAI endpoint returns. The phrases carry the real word-level timestamps
// and diarization labels, which are kept as the service reports them.
func MAITranscript(response map[string]any) (map[string]any, error) {
	segments := []map[string]any{}
	language := ""
	for _, phrase := range mapList(response["phrases"]) {
		text := strings.TrimSpace(textOf(phrase["text"]))
		if text == "" {
			continue
		}
		if language == "" {
			language = LanguageFromTag(textOf(phrase["locale"]))
		}
		start := 0.0
		if value := metaTurnSeconds(phrase, "offsetMilliseconds", "offset_ms"); value != nil {
			start = *value
		}
		end := start
		if value := metaTurnSeconds(phrase, "durationMilliseconds", "duration_ms"); value != nil {
			end = start + *value
		}
		if end <= start {
			adjusted := start + 0.05
			end = adjusted
		}
		segment := map[string]any{"start": roundTo(start, 3), "end": roundTo(end, 3), "text": text}
		words := []map[string]any{}
		for _, word := range mapList(phrase["words"]) {
			wordText := strings.TrimSpace(textOf(word["text"]))
			if wordText == "" {
				continue
			}
			wordStart := 0.0
			if value := metaTurnSeconds(word, "offsetMilliseconds", "offset_ms"); value != nil {
				wordStart = *value
			}
			wordEnd := wordStart
			if value := metaTurnSeconds(word, "durationMilliseconds", "duration_ms"); value != nil {
				wordEnd = wordStart + *value
			}
			if wordEnd <= wordStart {
				adjusted := wordStart + 0.01
				wordEnd = adjusted
			}
			words = append(words, map[string]any{
				"text":  wordText,
				"start": roundTo(wordStart, 3),
				"end":   roundTo(wordEnd, 3),
			})
		}
		if len(words) > 0 {
			segment["words"] = words
		}
		if speaker := maiSpeaker(phrase["speaker"]); speaker != "" {
			segment["speaker"] = speaker
		}
		segments = append(segments, segment)
	}

	text := ""
	for _, combined := range mapList(response["combinedPhrases"]) {
		if value := strings.TrimSpace(textOf(combined["text"])); value != "" {
			text = value
			break
		}
	}
	if text == "" && len(segments) > 0 {
		lines := make([]string, 0, len(segments))
		for _, segment := range segments {
			lines = append(lines, textOf(segment["text"]))
		}
		text = strings.Join(lines, "\n")
	}
	if text == "" && len(segments) == 0 && !maiNoSpeech(response) {
		return nil, runtimeErrorf("MAI 轉錄服務沒有回傳文字，請稍後重試。")
	}
	// The reply reports the locale per phrase, so detection is read from it
	// instead of being invented. Phrase lists with no non-empty text mean the
	// clip contained no recognized speech, not that transcription failed.
	return map[string]any{"text": text, "language": language, "segments": segments}, nil
}

func maiNoSpeech(response map[string]any) bool {
	foundPhraseList := false
	for _, key := range []string{"combinedPhrases", "phrases"} {
		value, exists := response[key]
		if !exists {
			continue
		}
		phrases, ok := value.([]any)
		if !ok {
			return false
		}
		foundPhraseList = true
		for _, phrase := range phrases {
			fields, ok := phrase.(map[string]any)
			if !ok {
				return false
			}
			text, exists := fields["text"].(string)
			if !exists || strings.TrimSpace(text) != "" {
				return false
			}
		}
	}
	return foundPhraseList
}

// maiSpeaker renders the integer label diarization assigns within one request.
func maiSpeaker(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	}
	return strings.TrimSpace(textOf(value))
}

// LiveTokens splits a finalized utterance into word-like pieces for cue
// building: CJK has no spaces, so each such character is a piece.
func LiveTokens(text string) []string {
	tokens := []string{}
	for _, token := range liveTokenRe.FindAllString(text, -1) {
		runes := []rune(token)
		for DisplayWidth(token) > GeminiSegmentMaxWidth {
			cut := 1
			for index := 1; index <= len(runes); index++ {
				if DisplayWidth(string(runes[:index])) > GeminiSegmentMaxWidth {
					break
				}
				cut = index
			}
			tokens = append(tokens, string(runes[:cut]))
			runes = runes[cut:]
			token = string(runes)
		}
		if token != "" {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

// LiveWords interpolates word-like times inside one utterance, for cue cutting
// only.
func LiveWords(utterance map[string]any) []map[string]any {
	tokens := LiveTokens(textOf(utterance["text"]))
	weights := make([]int, 0, len(tokens))
	for _, token := range tokens {
		weight := DisplayWidth(token)
		if weight < 1 {
			weight = 1
		}
		weights = append(weights, weight)
	}
	total := float64(0)
	for _, weight := range weights {
		total += float64(weight)
	}
	if total == 0 {
		total = 1
	}
	start := floatValue(utterance["start"])
	end := floatValue(utterance["end"])
	span := math.Max(0, end-start)
	cursor := start
	words := []map[string]any{}
	for index, token := range tokens {
		step := span * float64(weights[index])
		step /= total
		wordEnd := math.Min(end, cursor+step)
		words = append(words, map[string]any{
			"text":         token,
			"start_offset": strconv.FormatFloat(cursor, 'f', 3, 64) + "s",
			"end_offset":   strconv.FormatFloat(math.Max(cursor, wordEnd), 'f', 3, 64) + "s",
		})
		cursor = wordEnd
	}
	return words
}

// LiveTranscript shapes collected utterances like the verbose JSON an OpenAI
// endpoint returns. Utterance offsets are used when every one of them has a
// usable span; otherwise each turn gets a share of the clip by its text length.
func LiveTranscript(utterances []map[string]any, duration float64) map[string]any {
	duration = math.Max(0, duration)
	timed := make([]map[string]any, 0, len(utterances))
	exact := true
	for _, utterance := range utterances {
		start, startSet := optionalFloat(utterance["start"])
		end, endSet := optionalFloat(utterance["end"])
		copy := map[string]any{}
		for key, value := range utterance {
			copy[key] = value
		}
		if !startSet || !endSet || end <= start {
			exact = false
		}
		copy["start"] = start
		copy["end"] = end
		timed = append(timed, copy)
	}
	if exact {
		for _, utterance := range timed {
			start := math.Min(math.Max(0, floatValue(utterance["start"])), math.Max(0, duration-0.01))
			utterance["start"] = start
			utterance["end"] = math.Min(duration, math.Max(start+0.01, floatValue(utterance["end"])))
		}
	} else {
		weights := make([]int, 0, len(timed))
		for _, utterance := range timed {
			weight := DisplayWidth(textOf(utterance["text"]))
			if weight < 1 {
				weight = 1
			}
			weights = append(weights, weight)
		}
		total := float64(0)
		for _, weight := range weights {
			total += float64(weight)
		}
		cursor := 0.0
		for index, utterance := range timed {
			length := duration * float64(weights[index]) / total
			utterance["start"] = cursor
			utterance["end"] = math.Min(duration, cursor+length)
			cursor = floatValue(utterance["end"])
		}
	}
	segments := []map[string]any{}
	for _, utterance := range timed {
		segments = append(segments, GeminiSegments(LiveWords(utterance))...)
	}
	for _, segment := range segments {
		delete(segment, "words")
	}
	reported := ""
	for _, utterance := range timed {
		if language := textOf(utterance["language"]); language != "" {
			reported = language
			break
		}
	}
	lines := make([]string, 0, len(timed))
	for _, utterance := range timed {
		lines = append(lines, textOf(utterance["text"]))
	}
	return map[string]any{
		"text":     strings.Join(lines, "\n"),
		"language": LanguageFromTag(reported),
		"segments": segments,
	}
}

// LiveField is a protobuf JSON field, accepting both camelCase and snake_case.
func LiveField(value any, name string) any {
	fields, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	if found, present := fields[name]; present {
		return found
	}
	return fields[camelToSnake(name)]
}

// LiveMessage decodes one server frame; an unknown frame is ignored, not fatal.
func LiveMessage(raw any) map[string]any {
	var text string
	switch typed := raw.(type) {
	case string:
		text = typed
	case []byte:
		text = string(typed)
	default:
		return map[string]any{}
	}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return map[string]any{}
	}
	if fields, ok := value.(map[string]any); ok {
		return fields
	}
	return map[string]any{}
}

// LiveDetail is a provider message safe to show: never the key, never the full
// URL.
func LiveDetail(value any, apiKey string) string {
	text := pyTextOrEmpty(value)
	if apiKey != "" {
		text = strings.ReplaceAll(text, apiKey, "***")
		text = strings.ReplaceAll(text, url.QueryEscape(apiKey), "***")
	}
	collapsed := strings.Join(strings.Fields(text), " ")
	return headRunes(collapsed, 300)
}

// LiveErrorMessage is the message inside one error frame.
func LiveErrorMessage(value any) string {
	fields, ok := value.(map[string]any)
	if !ok {
		if text := pyTextOrEmpty(value); text != "" {
			return text
		}
		return "未知錯誤"
	}
	for _, key := range []string{"message", "status", "code"} {
		if found := fields[key]; truthy(found) {
			return pyTextOrEmpty(found)
		}
	}
	return "未知錯誤"
}

// LiveHTTPMessage explains a rejected Live API handshake without repeating the
// provider body.
func LiveHTTPMessage(status int) string {
	message := "Gemini Live 轉錄連線失敗（HTTP " + strconv.Itoa(status) + "）；供應商回應內容未保存。"
	switch status {
	case 401, 403:
		message += AuthFailureHint
	case 404:
		message += "請確認服務支援 Live API，或改用非串流的 gemini-3.5-transcribe。"
	}
	return message
}

// MAIHTTPMessage explains a rejected MAI Realtime handshake without repeating
// the provider body.
func MAIHTTPMessage(status int) string {
	message := "MAI 串流轉錄連線失敗（HTTP " + strconv.Itoa(status) + "）；供應商回應內容未保存。"
	switch status {
	case 401, 403:
		message += AuthFailureHint
	case 404:
		message += "請確認資源已部署 MAI-Transcribe-2-Streaming，且支援 /mai/v1/realtime 即時轉錄 API。"
	}
	return message
}

func camelToSnake(name string) string {
	var builder strings.Builder
	for index, character := range name {
		if character >= 'A' && character <= 'Z' && index > 0 {
			builder.WriteByte('_')
		}
		builder.WriteRune(character)
	}
	return strings.ToLower(builder.String())
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case json.Number:
		number, err := typed.Float64()
		return err == nil && number != 0
	}
	return true
}

func mapList(value any) []map[string]any {
	result := []map[string]any{}
	for _, item := range listOf(value) {
		if fields, ok := item.(map[string]any); ok {
			result = append(result, fields)
		}
	}
	return result
}

func listOf(value any) []any {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	return items
}

func firstText(values ...any) string {
	for _, value := range values {
		text := textOf(value)
		if text != "" {
			return text
		}
	}
	return ""
}

func floatValue(value any) float64 {
	number, _ := optionalFloat(value)
	return number
}

func optionalFloat(value any) (float64, bool) {
	number, ok := floatOrZero(value)
	return number, ok && value != nil
}

// sortedMetaLanguages lists the catalogue codes in a stable order so a reverse
// lookup is deterministic.
func sortedMetaLanguages() []string {
	keys := make([]string, 0, len(MetaLanguageNames))
	for code := range MetaLanguageNames {
		keys = append(keys, code)
	}
	for index := 1; index < len(keys); index++ {
		for back := index; back > 0 && keys[back] < keys[back-1]; back-- {
			keys[back], keys[back-1] = keys[back-1], keys[back]
		}
	}
	return keys
}
