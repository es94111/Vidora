// Package speech turns a recording into requests a recogniser can carry, puts
// their transcripts back together on the video clock, and holds the words
// against the sound to find what was skipped or made up.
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
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Provider request sizing.
const (
	DefaultClipWorkers = 4
	DefaultClipSeconds = 240
	MinClipSeconds     = 10
	MaxClipSeconds     = 240
	// SpeakerLimit is how many runes of a speaker label are kept.
	SpeakerLimit = 40
)

// ClipSecondsEnv and ClipWorkersEnv name the settings that size one recording.
const (
	ClipSecondsEnv = "VIDORA_TRANSCRIPTION_CLIP_SECONDS"
	ClipWorkersEnv = "VIDORA_TRANSCRIPTION_CONCURRENCY"
)

var (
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
		if vote, ok := fields["vote"].(map[string]any); ok {
			segment[VoteKey] = vote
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
		parts := timedWord.FindAllString(text, -1)
		letters := float64(utf8.RuneCountInString(text))
		length := finish - begin
		for i, part := range parts {
			end := begin + length*float64(utf8.RuneCountInString(part))/letters
			if i == len(parts)-1 {
				end = finish
			}
			normalized = append(normalized, map[string]any{
				"text":     part,
				"start_ms": int(math.Trunc((offset + begin) * 1000)),
				"end_ms":   int(math.Trunc((offset + end) * 1000)),
			})
			begin = end
		}
	}
	return normalized
}

// timedWord is a word with the full-width marks around it. Some services time
// "alignment。AI" as one word, because no space separates it.
var timedWord = regexp.MustCompile(`[，。！？、；：…]*[^，。！？、；：…]+[，。！？、；：…]*|[，。！？、；：…]+`)

// VoteKey holds what several recognisers settled on for a segment, whose own text stays
// what the first of them heard: "text" where the vote differs, and "complete" unless one
// of them gave no answer.
const VoteKey = "vote"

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
	// Plan reads the recording and decides on its requests.
	Plan func(duration float64) (Plan, error)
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
	// Verbatim sends each instant once, preserves the returned text and never
	// asks the repair pass to invent, delete, or replace a phrase.
	Verbatim       bool
	Language       string
	Candidates     bool
	MaxRetries     int
	RetryDelay     time.Duration
	CompletedClips map[int]ClipResult
	OnProgress     func(done, total int)
	OnClipComplete func(index int, start, end float64, result ClipResult)
	OnClipRetry    func(index int, start, end float64, attempt int, failure error, delay time.Duration)
	OnJoin         func(at float64, result JoinResult)
	OnRepair       func(RepairReport)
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
	plan, err := deps.Plan(duration)
	if err != nil {
		return nil, "", err
	}
	clips := plan.Clips
	if len(clips) == 0 {
		return []any{}, "", nil
	}
	ranges := make([]Range, len(clips))
	for index, clip := range clips {
		ranges[index] = clip.Audio
		if options.Verbatim && clip.Own.End > clip.Own.Start {
			ranges[index] = clip.Own
		}
	}
	maxRetries := max(0, options.MaxRetries)
	retryDelay := max(0, options.RetryDelay)
	clipLanguage := options.Language
	if options.Candidates {
		clipLanguage = ""
	}
	recogniser := &recogniser{deps: deps, sound: plan.Loudness, language: clipLanguage}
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
				result, err := transcribeClipWithRetries(recogniser, options, ranges, index, maxRetries, retryDelay)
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
	if options.Verbatim {
		if options.CheckCancelled != nil {
			if err := options.CheckCancelled(); err != nil {
				return nil, "", err
			}
		}
		detected := ""
		if len(detections) > 0 {
			detected = detections[0]
		}
		return slices.Concat(transcripts...), detected, nil
	}
	segments := JoinClips(clips, transcripts, deps.Fold, options.OnJoin)
	listen := func(spans []Range) [][]any { return listenAgain(recogniser, options, spans, len(clips)) }
	if !plan.Timed || recogniser.untimed.Load() {
		listen = nil // without times nobody can tell which words are the missing ones
	}
	segments, repaired := Repair(plan.Loudness, float64(ClipSeconds(deps.Getenv)), segments, deps.Fold, listen)
	if options.CheckCancelled != nil {
		if err := options.CheckCancelled(); err != nil {
			return nil, "", err
		}
	}
	if options.OnRepair != nil && !repaired.empty() {
		options.OnRepair(repaired)
	}
	if len(detections) > 0 {
		return segments, detections[0], nil
	}
	return segments, "", nil
}

// recogniser sends spans of one recording to the service.
type recogniser struct {
	deps     TranscribeDeps
	sound    *Loudness
	language string
	// untimed says that the last answer to a long request came without times.
	untimed atomic.Bool
}

// ask sends one span. timed is false when the answer is a single phrase over the
// whole of it, which says nothing about when its words were spoken.
func (r *recogniser) ask(index int, span Range) (result ClipResult, timed bool, err error) {
	path, err := r.deps.Extract(index, span.Start, span.End)
	if err != nil {
		return result, false, err
	}
	transcription, err := r.deps.Transcribe(path, r.language)
	if err != nil {
		return result, false, err
	}
	result.Segments, result.Detected, err = NormalizeClip(span.Start, span.End, transcription)
	if err != nil {
		return ClipResult{}, false, err
	}
	return result, !tighten(r.sound, span, result.Segments), nil
}

// clip transcribes one planned request. An answer without times for several
// utterances is asked for again utterance by utterance, so that the edges of
// those requests place its words. The service may be a backup that answers once
// or one that nobody knew to be without times.
func (r *recogniser) clip(index int, span Range) (ClipResult, error) {
	utterances := []Range{}
	if r.sound != nil {
		utterances = r.sound.utterances(span)
	}
	if len(utterances) < 2 {
		result, _, err := r.ask(index, span)
		return result, err
	}
	whole := ClipResult{}
	if !r.untimed.Load() {
		result, timed, err := r.ask(index, span)
		if err != nil || timed || len(result.Segments) == 0 {
			return result, err
		}
		whole = result
		r.untimed.Store(true)
	}
	parts := ClipResult{Segments: []any{}}
	for _, utterance := range utterances {
		result, timed, err := r.ask(index, utterance)
		if err != nil {
			if whole.Segments != nil {
				return whole, nil // the right words at a rough time
			}
			return ClipResult{}, err
		}
		if timed && len(result.Segments) > 0 {
			r.untimed.Store(false)
		}
		parts.Segments = append(parts.Segments, result.Segments...)
		if parts.Detected == "" {
			parts.Detected = result.Detected
		}
	}
	return parts, nil
}

// listenAgain transcribes extra spans. One that fails has no answer, which
// leaves the transcript as it was. After a second failure the service is left
// alone: the transcript is complete without it, and every request to a service
// that refuses would wait through all its retries. first keeps the files apart
// from those of the clips.
func listenAgain(recogniser *recogniser, options TranscribeOptions, spans []Range, first int) [][]any {
	answers := make([][]any, len(spans))
	slots := make(chan struct{}, ClipWorkers(recogniser.deps.Getenv, len(spans)))
	var failures atomic.Int32
	var group sync.WaitGroup
	for i, span := range spans {
		slots <- struct{}{}
		if failures.Load() > 1 || options.CheckCancelled != nil && options.CheckCancelled() != nil {
			<-slots
			break
		}
		group.Add(1)
		go func() {
			defer group.Done()
			defer func() { <-slots }()
			// The transcript is complete without this answer.
			defer func() { _ = recover() }()
			result, timed, err := recogniser.ask(first+i, span)
			if err != nil {
				failures.Add(1)
			} else if timed {
				answers[i] = result.Segments
			}
		}()
	}
	group.Wait()
	return answers
}

// errNoWords is an answer without text to a clip in which somebody speaks.
var errNoWords = errors.New("有人說話，但服務沒有回傳文字")

// transcribeClipWithRetries runs one clip until it succeeds or runs out of
// tries. An answer without text is a success, because nobody may have spoken;
// where somebody clearly did, it is asked for once more.
func transcribeClipWithRetries(recogniser *recogniser, options TranscribeOptions, ranges []Range,
	index int, maxRetries int, retryDelay time.Duration) (ClipResult, error) {
	clip, deps := ranges[index], recogniser.deps
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if options.CheckCancelled != nil {
			if err := options.CheckCancelled(); err != nil {
				return ClipResult{}, err
			}
		}
		var result ClipResult
		var err error
		if options.Verbatim {
			result, _, err = recogniser.ask(index, clip)
		} else {
			result, err = recogniser.clip(index, clip)
		}
		if err == nil && len(result.Segments) == 0 && attempt == 0 && maxRetries > 0 && recogniser.sound.speaks(clip) {
			err = errNoWords
		}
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
