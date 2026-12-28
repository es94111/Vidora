package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"

	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/tidy"
)

// jobStepTidy makes subtitles of a new transcript: without sounds of thinking and
// stutters, and with the numbers and characters its readers expect. No model takes part.
// It follows the proofreading, which compares the transcript with the sound word by word,
// and the transcript before it stays as a subtitle version.
func (s *Server) jobStepTidy(ctx context.Context, job *jobs.Context) error {
	if checkpointBool(job, "tidy") {
		return nil
	}
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return err
	}
	lines := make([]tidy.Line, len(segments))
	for i, segment := range segments {
		lines[i] = tidy.Line{Text: textValue(segment["source_text"]), Speaker: textValue(segment["speaker"])}
	}
	talk := tidy.Of(lines)
	changed, sources, removed := map[int64]string{}, map[string]string{}, 0
	for i, text := range talk.Lines(lines) {
		if text == lines[i].Text {
			continue
		}
		id := numberOf(segments[i]["id"])
		changed[id], sources[strconv.FormatInt(id, 10)] = text, lines[i].Text
		if text == "" {
			removed++
		}
	}
	if removed == len(segments) {
		clear(changed) // a recording of nothing but sounds keeps them
	}
	if len(changed) > 0 {
		// The report goes first: should the job stop in between, the next run finds the
		// transcript as it was and writes the same again.
		if err := s.tidyProofreading(ctx, job.VideoID, sourceTexts(segments), changed, talk.Text); err != nil {
			return err
		}
		result, err := s.store.TidyTranscript(ctx, job.VideoID, changed, jobOwner(job), sources, jobSubtitleLease(job))
		if err != nil {
			return err
		}
		if result == nil {
			return errors.New("影片已不存在。")
		}
		note(ctx, job, fmt.Sprintf("字幕整理：改寫 %d 句，拿掉 %d 句只有語助詞的字幕。整理前的逐字稿已保留為字幕版本 r%d。",
			len(changed)-removed, removed, numberOf(result["revision"])-1))
	}
	video, err := s.jobVideo(ctx, job, false)
	if err != nil {
		return err
	}
	_, err = job.SaveCheckpoint(ctx, map[string]any{"tidy": true, "subtitle_revision": numberOf(video["current_subtitle_revision"])})
	return err
}

// tidyProofreading tidies the report of the proofreading like the transcript it is about.
func (s *Server) tidyProofreading(ctx context.Context, videoID string, texts, changed map[int64]string, tidied func(string) string) error {
	err := s.store.ChangeProofreading(ctx, videoID, func(data []byte) (any, int, error) {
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
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil // not proofread
	}
	return err
}
