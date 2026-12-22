// Package speech ports vidora/speech.py: it turns a recording into provider
// requests by cutting the silence out, then places the clip timings back on the
// video clock.
package speech

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Provider request sizing and silence-detection defaults.
const (
	DefaultClipWorkers = 4
	DefaultClipSeconds = 240
	MinClipSeconds     = 10
	MaxClipSeconds     = 240
	// BridgeSeconds is a pause shorter than this: sending it is cheaper than
	// spending another provider request on it.
	BridgeSeconds = 1.5
	// MinSpeechSeconds is the shortest run worth one provider request.
	MinSpeechSeconds = 0.28
	// SpeakerLimit is how many runes of a speaker label are kept.
	SpeakerLimit = 40
)

// ClipSecondsEnv and ClipWorkersEnv name the settings that size one recording.
const (
	ClipSecondsEnv = "VIDORA_TRANSCRIPTION_CLIP_SECONDS"
	ClipWorkersEnv = "VIDORA_TRANSCRIPTION_CONCURRENCY"
)

var (
	silenceStart = regexp.MustCompile(`silence_start:\s*([0-9.]+)`)
	silenceEnd   = regexp.MustCompile(`silence_end:\s*([0-9.]+)`)

	// ErrMissingFFmpeg reports that automatic transcription has no audio tool.
	ErrMissingFFmpeg = errors.New("自動轉錄需要安裝 FFmpeg，並將 ffmpeg 與 ffprobe 加入 PATH。")
)

// Range is a span of audio in seconds on the video clock.
type Range struct {
	Start float64
	End   float64
}

// pyFloat mirrors Python float(): numbers and numeric strings convert, and
// anything else reports the same message the baseline raises.
func pyFloat(value any) (float64, error) {
	switch typed := value.(type) {
	case nil:
		return 0, fmt.Errorf("float() argument must be a string or a real number, not 'NoneType'")
	case bool:
		if typed {
			return 1, nil
		}
		return 0, nil
	case float64:
		return typed, nil
	case float32:
		return float64(typed), nil
	case int:
		return float64(typed), nil
	case int64:
		return float64(typed), nil
	case int32:
		return float64(typed), nil
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, fmt.Errorf("could not convert string to float: '%s'", typed.String())
		}
		return parsed, nil
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, fmt.Errorf("could not convert string to float: '%s'", typed)
		}
		return parsed, nil
	}
	return 0, fmt.Errorf("float() argument must be a string or a real number, not '%T'", value)
}

// pyText mirrors str(value).strip() for the shapes a provider can return.
func pyText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case bool:
		if typed {
			return "True"
		}
		return "False"
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

// pyTruthy mirrors Python truthiness for values read out of a payload.
func pyTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case []any:
		return len(typed) > 0
	case []map[string]any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}
	return true
}

// SilenceRanges reads the spans ffmpeg's silencedetect filter reported.
func SilenceRanges(log string, duration float64) ([]Range, error) {
	ranges := []Range{}
	var open *float64
	for _, line := range strings.Split(log, "\n") {
		if match := silenceStart.FindStringSubmatch(line); match != nil {
			value, err := strconv.ParseFloat(match[1], 64)
			if err != nil {
				return nil, fmt.Errorf("could not convert string to float: '%s'", match[1])
			}
			opened := value
			open = &opened
		}
		if match := silenceEnd.FindStringSubmatch(line); match != nil && open != nil {
			end, err := strconv.ParseFloat(match[1], 64)
			if err != nil {
				return nil, fmt.Errorf("could not convert string to float: '%s'", match[1])
			}
			if end > *open {
				ranges = append(ranges, Range{Start: *open, End: end})
			}
			open = nil
		}
	}
	if open != nil {
		ranges = append(ranges, Range{Start: *open, End: duration})
	}
	return ranges, nil
}

// SpeechSpans cuts the silent spans out of the recording.
func SpeechSpans(ranges []Range, duration float64) []Range {
	speech := []Range{}
	cursor := 0.0
	for _, silent := range ranges {
		start := math.Min(duration, math.Max(cursor, silent.Start))
		end := math.Min(duration, math.Max(start, silent.End))
		if start-cursor >= MinSpeechSeconds {
			speech = append(speech, Range{Start: cursor, End: start})
		}
		cursor = end
	}
	if duration-cursor >= MinSpeechSeconds {
		speech = append(speech, Range{Start: cursor, End: duration})
	}
	return speech
}

// ClipRanges groups speech runs into provider requests of at most limit seconds.
func ClipRanges(speech []Range, limit float64) []Range {
	grouped := [][2]float64{}
	for _, run := range speech {
		if len(grouped) > 0 && run.Start-grouped[len(grouped)-1][1] <= BridgeSeconds {
			last := &grouped[len(grouped)-1]
			last[1] = math.Max(last[1], run.End)
			continue
		}
		grouped = append(grouped, [2]float64{run.Start, run.End})
	}
	clips := []Range{}
	for _, group := range grouped {
		start, end := group[0], group[1]
		for end-start > limit {
			clips = append(clips, Range{Start: start, End: start + limit})
			start += limit
		}
		if end-start >= MinSpeechSeconds {
			clips = append(clips, Range{Start: start, End: end})
		}
	}
	return clips
}

// pyAtoi mirrors Python int() on the strings an operator can put in the env.
func pyAtoi(raw string) (int, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, false
	}
	negative := false
	switch text[0] {
	case '+':
		text = text[1:]
	case '-':
		negative = true
		text = text[1:]
	}
	if text == "" {
		return 0, false
	}
	digits := make([]byte, 0, len(text))
	for index := 0; index < len(text); index++ {
		character := text[index]
		switch {
		case character >= '0' && character <= '9':
			digits = append(digits, character)
		case character == '_' && index > 0 && index < len(text)-1:
			if text[index-1] == '_' || text[index+1] == '_' {
				return 0, false
			}
		default:
			return 0, false
		}
	}
	if len(digits) == 0 {
		return 0, false
	}
	value, err := strconv.Atoi(string(digits))
	if err != nil {
		return 0, false
	}
	if negative {
		value = -value
	}
	return value, true
}

// ClipSeconds reports how much speech one provider request may carry.
func ClipSeconds(getenv func(string) string) int {
	requested := DefaultClipSeconds
	if value, ok := pyAtoi(getenv(ClipSecondsEnv)); ok {
		requested = value
	}
	return max(MinClipSeconds, min(requested, MaxClipSeconds))
}

// ClipWorkers reports how many clips of one recording may run at once.
func ClipWorkers(getenv func(string) string, clipCount int) int {
	requested := DefaultClipWorkers
	if value, ok := pyAtoi(getenv(ClipWorkersEnv)); ok {
		requested = value
	}
	return max(1, min(requested, max(1, clipCount)))
}

// NormalizeClip places one clip transcription on the video clock.
func NormalizeClip(start, end float64, transcription any) ([]any, string, error) {
	payload, ok := transcription.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("轉錄結果格式不正確：%T", transcription)
	}
	detected := strings.ToLower(pyText(payload["language"]))
	clipSegments := listOfMaps(payload["segments"])
	if len(clipSegments) == 0 {
		if text := pyText(payload["text"]); text != "" {
			clipSegments = []any{map[string]any{"start": 0.0, "end": end - start, "text": text}}
		}
	}
	clipDuration := end - start
	segments := []any{}
	for _, item := range clipSegments {
		fields, ok := item.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("轉錄片段格式不正確：%T", item)
		}
		text := pyText(fields["text"])
		if text == "" {
			continue
		}
		rawStart, present := fields["start"]
		if !present {
			rawStart = 0.0
		}
		value, err := pyFloat(rawStart)
		if err != nil {
			return nil, "", err
		}
		relativeStart := math.Min(clipDuration, math.Max(0, value))
		rawEnd, present := fields["end"]
		if !present {
			rawEnd = relativeStart + 1
		}
		value, err = pyFloat(rawEnd)
		if err != nil {
			return nil, "", err
		}
		relativeEnd := math.Min(clipDuration, math.Max(relativeStart+0.05, value))
		if relativeEnd <= relativeStart {
			continue
		}
		segment := map[string]any{
			"start_ms":        int(math.Trunc((start + relativeStart) * 1000)),
			"end_ms":          int(math.Trunc((start + relativeEnd) * 1000)),
			"source_text":     text,
			"translated_text": "",
		}
		if speaker := speakerOf(fields["speaker"]); speaker != "" {
			segment["speaker"] = speaker
		}
		if words := clipWords(fields["words"], payload["words"], relativeStart, relativeEnd,
			clipDuration, start); len(words) > 0 {
			segment["word_timings"] = words
		}
		segments = append(segments, segment)
	}
	return segments, detected, nil
}

// listOfMaps reads a provider list in either shape the AI layer builds: the
// []any of a JSON-decoded reply or the hand-built []map[string]any of the
// shaped Gemini, Meta, MAI and streaming transcripts.
func listOfMaps(value any) []any {
	switch typed := value.(type) {
	case []any:
		return typed
	case []map[string]any:
		items := make([]any, 0, len(typed))
		for _, fields := range typed {
			items = append(items, fields)
		}
		return items
	}
	return nil
}

// speakerOf reads the label a provider attached to one segment.
func speakerOf(value any) string {
	label := ""
	if fields, ok := value.(map[string]any); ok {
		for _, key := range []string{"label", "id", "name"} {
			if candidate := fields[key]; pyTruthy(candidate) {
				label = pyText(candidate)
				break
			}
		}
	} else {
		label = pyText(value)
	}
	return truncateRunes(label, SpeakerLimit)
}

// truncateRunes keeps the leading limit runes, like a Python slice.
func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit])
}

// clipWords normalises the word timings that belong inside one segment.
func clipWords(own any, whole any, relativeStart, relativeEnd, clipDuration, offset float64) []any {
	words := own
	if !pyTruthy(words) {
		filtered := []any{}
		for _, word := range listOfMaps(whole) {
			fields, ok := word.(map[string]any)
			if !ok {
				continue
			}
			begin, err := pyFloat(fields["start"])
			if err != nil {
				continue
			}
			finish, err := pyFloat(fields["end"])
			if err != nil {
				continue
			}
			if begin < relativeEnd && finish > relativeStart {
				filtered = append(filtered, word)
			}
		}
		words = filtered
	}
	candidates := listOfMaps(words)
	normalized := []any{}
	for _, word := range candidates {
		fields, ok := word.(map[string]any)
		if !ok {
			continue
		}
		text := pyText(fields["text"])
		if text == "" {
			text = pyText(fields["word"])
		}
		begin, err := pyFloat(fields["start"])
		if err != nil {
			continue
		}
		begin = math.Min(clipDuration, math.Max(0, begin))
		finish, err := pyFloat(fields["end"])
		if err != nil {
			continue
		}
		finish = math.Min(clipDuration, math.Max(begin, finish))
		if text == "" || finish <= begin {
			continue
		}
		normalized = append(normalized, map[string]any{
			"text":     text,
			"start_ms": int(math.Trunc((offset + begin) * 1000)),
			"end_ms":   int(math.Trunc((offset + finish) * 1000)),
		})
	}
	return normalized
}

// ClipResult is one transcribed clip.
type ClipResult struct {
	Segments []any
	Detected string
}

// TranscriptionClipError reports a clip that failed after every retry.
type TranscriptionClipError struct {
	Index    int
	Start    float64
	End      float64
	Attempts int
	// Cause is the last failure; Python puts its class name in the message.
	Cause   error
	CauseID string
}

func (failure *TranscriptionClipError) Error() string {
	return fmt.Sprintf("第 %d 段音訊（%.1f–%.1f 秒）在 %d 次嘗試後仍失敗：%s: %v",
		failure.Index+1, failure.Start, failure.End, failure.Attempts, failure.CauseID, failure.Cause)
}

func (failure *TranscriptionClipError) Unwrap() error { return failure.Cause }

// TranscribeDeps injects the side effects transcription needs.
type TranscribeDeps struct {
	// Duration reports the recording length in seconds.
	Duration func() (float64, error)
	// Clips plans the requests for a recording length.
	Clips func(duration float64) ([]Clip, error)
	// Extract writes one clip's audio and returns its path.
	Extract func(index int, start, end float64) (string, error)
	// Transcribe sends one audio file to the provider.
	Transcribe func(path, language string) (any, error)
	// Getenv reads the sizing settings.
	Getenv func(string) string
	// Sleep waits between retries; defaults to time.Sleep.
	Sleep func(time.Duration)
	// Now reports the monotonic clock; defaults to time.Now.
	Now func() time.Time
	// Fold maps letters that count as the same when two requests are joined.
	Fold func(rune) rune
}

// TranscribeOptions is the per-recording request.
type TranscribeOptions struct {
	Language       string
	Candidates     bool
	MaxRetries     int
	RetryDelay     time.Duration
	CompletedClips map[int]ClipResult
	OnProgress     func(done, total int)
	OnClipComplete func(index int, start, end float64, result ClipResult)
	OnClipRetry    func(index int, start, end float64, attempt int, failure error, delay time.Duration)
	OnJoin         func(at float64, result JoinResult)
	CheckCancelled func() error
}

// TranscribeVideo transcribes every clip concurrently, retrying failures and
// resuming the clips the caller already persisted.
func TranscribeVideo(deps TranscribeDeps, options TranscribeOptions) ([]any, string, error) {
	if deps.Sleep == nil {
		deps.Sleep = time.Sleep
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	duration, err := deps.Duration()
	if err != nil {
		return nil, "", err
	}
	clips, err := deps.Clips(duration)
	if err != nil {
		return nil, "", err
	}
	if len(clips) == 0 {
		return []any{}, "", nil
	}
	ranges := make([]Range, len(clips))
	for index, clip := range clips {
		ranges[index] = clip.Audio
	}
	maxRetries := max(0, options.MaxRetries)
	retryDelay := max(0, options.RetryDelay)
	clipLanguage := options.Language
	if options.Candidates {
		clipLanguage = ""
	}
	workers := ClipWorkers(deps.Getenv, len(ranges))
	results := make([]*ClipResult, len(ranges))
	for index, value := range options.CompletedClips {
		if index < 0 || index >= len(ranges) || value.Segments == nil {
			continue
		}
		copied := value
		results[index] = &copied
	}
	completed := 0
	for _, value := range results {
		if value != nil {
			completed++
		}
	}
	if options.OnProgress != nil {
		options.OnProgress(completed, len(ranges))
	}
	var mutex sync.Mutex
	var failure error
	tasks := make(chan int, len(ranges))
	var group sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			// A panic in one clip would end the whole process; record it as
			// this run's failure instead (review 高風險 #2).
			defer func() {
				if recovered := recover(); recovered != nil {
					mutex.Lock()
					if failure == nil {
						failure = fmt.Errorf("轉錄工作發生未預期錯誤：%v", recovered)
					}
					mutex.Unlock()
				}
			}()
			for index := range tasks {
				mutex.Lock()
				stopped := failure != nil
				mutex.Unlock()
				if stopped {
					return
				}
				result, err := transcribeClipWithRetries(deps, options, ranges, index, clipLanguage,
					maxRetries, retryDelay)
				mutex.Lock()
				if err != nil {
					if failure == nil {
						failure = err
					}
					mutex.Unlock()
					return
				}
				results[index] = &result
				completed++
				if options.OnProgress != nil {
					options.OnProgress(completed, len(ranges))
				}
				mutex.Unlock()
			}
		}()
	}
	for index := range results {
		if results[index] != nil {
			continue
		}
		mutex.Lock()
		stopped := failure != nil
		mutex.Unlock()
		if stopped {
			break
		}
		tasks <- index
	}
	close(tasks)
	group.Wait()
	if failure != nil {
		return nil, "", failure
	}
	transcripts := make([][]any, len(results))
	detections := []string{}
	for index, value := range results {
		transcripts[index] = slices.Clone(value.Segments)
		sort.SliceStable(transcripts[index], func(left, right int) bool {
			return segmentStart(transcripts[index][left]) < segmentStart(transcripts[index][right])
		})
		if value.Detected != "" && !containsText(detections, value.Detected) {
			detections = append(detections, value.Detected)
		}
	}
	segments := JoinClips(clips, transcripts, deps.Fold, options.OnJoin)
	if len(detections) > 0 {
		return segments, detections[0], nil
	}
	return segments, "", nil
}

// transcribeClipWithRetries runs one clip until it succeeds or runs out of tries.
func transcribeClipWithRetries(deps TranscribeDeps, options TranscribeOptions, ranges []Range,
	index int, language string, maxRetries int, retryDelay time.Duration) (ClipResult, error) {
	clip := ranges[index]
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if options.CheckCancelled != nil {
			if err := options.CheckCancelled(); err != nil {
				return ClipResult{}, err
			}
		}
		result, err := transcribeClip(deps, index, clip, language)
		if err != nil {
			if options.CheckCancelled != nil {
				if cancelled := options.CheckCancelled(); cancelled != nil {
					return ClipResult{}, cancelled
				}
			}
			if attempt >= maxRetries {
				return ClipResult{}, &TranscriptionClipError{
					Index: index, Start: clip.Start, End: clip.End, Attempts: attempt + 1,
					Cause: err, CauseID: errorName(err),
				}
			}
			if options.OnClipRetry != nil {
				options.OnClipRetry(index, clip.Start, clip.End, attempt+1, err, retryDelay)
			}
			deadline := deps.Now().Add(retryDelay)
			for {
				if options.CheckCancelled != nil {
					if cancelled := options.CheckCancelled(); cancelled != nil {
						return ClipResult{}, cancelled
					}
				}
				remaining := deadline.Sub(deps.Now())
				if remaining <= 0 {
					break
				}
				deps.Sleep(min(500*time.Millisecond, remaining))
			}
			continue
		}
		if options.OnClipComplete != nil {
			options.OnClipComplete(index, clip.Start, clip.End, result)
		}
		return result, nil
	}
	return ClipResult{}, fmt.Errorf("第 %d 段音訊無法轉錄。", index+1)
}

// transcribeClip cuts one clip and places its timings on the video clock.
func transcribeClip(deps TranscribeDeps, index int, clip Range, language string) (ClipResult, error) {
	path, err := deps.Extract(index, clip.Start, clip.End)
	if err != nil {
		return ClipResult{}, err
	}
	transcription, err := deps.Transcribe(path, language)
	if err != nil {
		return ClipResult{}, err
	}
	segments, detected, err := NormalizeClip(clip.Start, clip.End, transcription)
	if err != nil {
		return ClipResult{}, err
	}
	return ClipResult{Segments: segments, Detected: detected}, nil
}

// errorName reports the error's type name, mirroring Python's type(error).__name__.
func errorName(err error) string {
	name := fmt.Sprintf("%T", err)
	if index := strings.LastIndex(name, "."); index >= 0 {
		name = name[index+1:]
	}
	return name
}

// containsText reports whether values already holds text.
func containsText(values []string, text string) bool {
	for _, value := range values {
		if value == text {
			return true
		}
	}
	return false
}

// segmentStart reads the sort key of one placed segment.
func segmentStart(segment any) float64 {
	fields, ok := segment.(map[string]any)
	if !ok {
		return 0
	}
	value, err := pyFloat(fields["start_ms"])
	if err != nil {
		return 0
	}
	return value
}
