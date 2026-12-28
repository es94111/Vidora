package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/tidy"
)

const (
	// tidyKey is false in the checkpoint of a job whose own transcript is still to be tidied.
	// A job of an earlier release has none, and its translation may be finished.
	tidyKey = "tidy"
	// tidyRevisionKey is the subtitle revision this job left. Any other was edited by hand.
	tidyRevisionKey = "tidy_revision"
)

// jobStepTidy makes subtitles of a new transcript: without sounds of thinking and
// stutters, and with the numbers and characters its readers expect. No model takes part.
// It follows the proofreading, which compares the transcript with the sound word by word,
// and the transcript before it stays as a subtitle version.
func (s *Server) jobStepTidy(ctx context.Context, job *jobs.Context) error {
	if done, known := job.Checkpoint[tidyKey].(bool); !known || done {
		return nil
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	if video == nil {
		return errors.New("影片已不存在。")
	}
	revision := numberOf(video["current_subtitle_revision"])
	if revision != int64(checkpointInt(job, tidyRevisionKey, -1)) {
		note(ctx, job, "轉錄後有人改過字幕，這次不自動整理。")
		_, err := job.SaveCheckpoint(ctx, map[string]any{tidyKey: true})
		return err
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	report := &proofread.Report{}
	if _, err := s.store.Proofreading(ctx, job.VideoID, report); err != nil {
		return err
	}
	lines := make([]tidy.Line, len(segments))
	for i, segment := range segments {
		lines[i] = tidy.Line{Text: textValue(segment["source_text"]), Speaker: textValue(segment["speaker"])}
	}
	talk := tidy.Of(lines)
	names, words := report.Asked()
	changed, sources, removed := map[int64]string{}, map[string]string{}, 0
	for i, text := range talk.Lines(lines) {
		if text == lines[i].Text || text != "" && losesWords(lines[i].Text, text, names, words, talk) {
			continue
		}
		id := numberOf(segments[i]["id"])
		changed[id], sources[strconv.FormatInt(id, 10)] = text, lines[i].Text
		if text == "" {
			removed++
		}
	}
	if removed < len(segments) && len(changed) > 0 { // a recording of nothing but sounds keeps them
		result, err := s.store.TidyTranscript(ctx, job.VideoID, changed, jobOwner(job), sources,
			tidiedReport(sourceTexts(segments), changed, talk.Text), jobSubtitleLease(job))
		if err != nil {
			return err
		}
		if result == nil {
			return errors.New("影片已不存在。")
		}
		revision = numberOf(result["revision"])
		note(ctx, job, fmt.Sprintf("字幕整理：改寫 %d 句，拿掉 %d 句只有語助詞的字幕。整理前的逐字稿已保留為字幕版本 r%d。",
			len(changed)-removed, removed, revision-1))
	}
	_, err = job.SaveCheckpoint(ctx, map[string]any{tidyKey: true, "subtitle_revision": revision})
	return err
}

// losesWords reports a line without a name or a word that somebody is still asked about. A
// name stays to the letter.
func losesWords(before, after string, names, words []string, talk tidy.Speech) bool {
	squash := func(text string) string { return strings.ReplaceAll(text, " ", "") }
	return slices.ContainsFunc(names, func(name string) bool {
		return strings.Contains(before, name) && !strings.Contains(squash(after), squash(name))
	}) || slices.ContainsFunc(words, func(word string) bool {
		return strings.Contains(before, word) && !strings.Contains(after, word) && !strings.Contains(after, talk.Text(word))
	})
}

// tidiedReport tidies the report of the proofreading like the transcript it is about.
func tidiedReport(texts, changed map[int64]string, tidied func(string) string) func([]byte) (any, int, error) {
	return func(data []byte) (any, int, error) {
		report := &proofread.Report{}
		if err := json.Unmarshal(data, report); err != nil {
			return nil, 0, err
		}
		if !report.Live(texts) {
			return nil, 0, nil
		}
		report.Tidy(texts, changed, tidied)
		after := maps.Clone(texts)
		for id, text := range changed {
			if after[id] = text; text == "" {
				delete(after, id)
			}
		}
		return report, report.Open(after), nil
	}
}
