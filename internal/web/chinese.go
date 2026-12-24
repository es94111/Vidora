package web

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/textlayout"
)

// A video in Chinese has one version, in Traditional Chinese: the transcript is its
// subtitle track (captions.OwnWords), and nothing of it is translated or offered as
// an original.

const messageChineseNeedsNoTranslation = "這部影片說的是中文，字幕直接使用逐字稿，不需要翻譯。"

// writeTraditional gives the transcript of a Chinese recording the characters and
// marks its viewers read, before it is stored.
func writeTraditional(segments []map[string]any) {
	if !captions.ChineseTalk(segments) {
		return
	}
	for _, segment := range segments {
		segment["source_text"] = textlayout.Punctuate(textlayout.Traditional(textOf(segment["source_text"])))
		// 头 and 发 are 頭 and 髮 only side by side, so the words are converted in a row.
		timings, _ := segment["word_timings"].([]any)
		words := mapsOf(timings)
		said := make([]string, len(words))
		for i, word := range words {
			said[i] = textOf(word["text"])
		}
		written := []rune(textlayout.Traditional(strings.Join(said, "")))
		for i, word := range words {
			size := utf8.RuneCountInString(said[i])
			word["text"] = string(written[:size])
			written = written[size:]
		}
	}
}

// needsNoTranslation reports a job without anything to translate: the video is in
// Chinese, or the transcript that was corrected has no translation. Asked to translate
// all of a Chinese video, it removes the translation an earlier release made.
func (s *Server) needsNoTranslation(ctx context.Context, job *jobs.Context) (bool, error) {
	segments, err := s.store.ListSegments(ctx, job.VideoID, jobOwner(job))
	if err != nil {
		return false, err
	}
	message, reason := "影片說的是中文，中文字幕直接使用逐字稿，不另外翻譯。", "chinese"
	if !captions.ChineseTalk(segments) {
		translated := func(row map[string]any) bool { return textOf(row["translated_text"]) != "" }
		if job.Kind != "ai_correct" || slices.ContainsFunc(segments, translated) {
			return false, nil
		}
		message, reason = "", "no_translation"
	} else if job.Kind == "translate" && translateScope(job) == translateScopeAll {
		empty := make([]store.TranslationText, len(segments))
		for i, segment := range segments {
			empty[i].ID = numberOf(segment["id"])
		}
		if _, err := s.store.UpdateJobTranslations(ctx, job.JobID, job.LeaseOwner, job.VideoID, empty, jobOwner(job), nil, nil, nil); err != nil {
			return true, err
		}
	}
	switch job.Kind {
	case "translate", "ai_correct": // This was the last stage.
		if err := report(ctx, job, "處理完成", progressOf(100), message); err != nil {
			return true, err
		}
	default:
		note(ctx, job, message)
	}
	_, err = job.SaveCheckpoint(ctx, map[string]any{"translate": true, "translate_skipped": reason})
	return true, err
}

// readingTypesOf lists the documents a video has.
func readingTypesOf(segments []map[string]any) []readingType {
	if !captions.ChineseTalk(segments) {
		return readingTypes
	}
	return []readingType{
		{"intro_zh", "簡介"}, {"summary_full_zh", "完整總結"}, {"summary_zh", "總結"}, {"transcript_zh", "逐字稿"},
	}
}

// staleReading narrows what the store calls outdated to the documents that are shown.
func staleReading(status map[string]any, types []readingType) []string {
	kinds, _ := status["stale_kinds"].([]string)
	return slices.DeleteFunc(slices.Clone(kinds), func(kind string) bool {
		return !slices.ContainsFunc(types, func(shown readingType) bool { return shown.Kind == kind })
	})
}
