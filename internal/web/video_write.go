package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/store"
)

// Writes below /api/videos/{id}/: the edited language, transcript and cues.

const messageActiveJob = "影片正在背景處理，請等待完成或取消後再修改字幕。"

const (
	messagePreviewNotFound = "找不到這份候選翻譯；它可能已過期。"
	messagePreviewStale    = "字幕修訂已變更，候選譯文沒有套用。"
)

// videoPut serves PUT below /api/videos/{id}/.
func (s *Server) videoPut(w http.ResponseWriter, r *http.Request, videoID string, segments []string) {
	switch segments[0] {
	case "notes":
		if len(segments) == 2 {
			if noteID, ok := numericPath(segments[1]); ok {
				s.apiUpdateVideoNote(w, r, videoID, noteID)
				return
			}
		}
	case "language":
		if len(segments) == 1 {
			s.apiUpdateLanguage(w, r, videoID)
			return
		}
	case "subtitles":
		if len(segments) == 1 {
			s.apiSubtitleBatch(w, r, videoID, false)
			return
		}
	case "transcript":
		if len(segments) == 2 {
			if segmentID, ok := numericPath(segments[1]); ok {
				s.apiUpdateTranscriptSegment(w, r, videoID, segmentID)
				return
			}
		}
	case "translation-cues":
		if len(segments) == 2 {
			if cueID, ok := numericPath(segments[1]); ok {
				s.apiUpdateTranslationCue(w, r, videoID, cueID)
				return
			}
		}
	case "chapters":
		if len(segments) == 1 {
			s.apiSaveChapters(w, r, videoID)
			return
		}
	case "media":
		if len(segments) == 1 {
			s.apiUploadMedia(w, r, videoID)
			return
		}

	case "uploads":
		if len(segments) == 2 {
			s.apiAppendUpload(w, r, videoID, segments[1])
			return
		}
	}
	s.notFound(w, r)
}

// videoPost serves POST below /api/videos/{id}/.
func (s *Server) videoPost(w http.ResponseWriter, r *http.Request, videoID string, segments []string) {
	switch segments[0] {
	case "notes":
		if len(segments) == 1 {
			s.apiCreateVideoNote(w, r, videoID)
			return
		}
	case "subtitles":
		if len(segments) == 2 && segments[1] == "preview" {
			s.apiSubtitleBatch(w, r, videoID, true)
			return
		}
	case "transcript":
		if len(segments) == 1 {
			s.apiSaveTranscript(w, r, videoID)
			return
		}
	case "translation-cues":
		if len(segments) == 2 && segments[1] == "merge" {
			s.apiMergeTranslationCues(w, r, videoID)
			return
		}
		if len(segments) == 3 && segments[2] == "split" {
			if cueID, ok := numericPath(segments[1]); ok {
				s.apiSplitTranslationCue(w, r, videoID, cueID)
				return
			}
		}
	case "translation-previews":
		if len(segments) == 3 && segments[2] == "apply" {
			s.apiApplyTranslationPreview(w, r, videoID, segments[1])
			return
		}
	case "ask":
		if len(segments) == 1 {
			s.apiVideoAsk(w, r, videoID)
			return
		}
	case "chapters":
		if len(segments) == 2 && segments[1] == "generate" {
			s.apiGenerateChapters(w, r, videoID)
			return
		}
	case "jobs":
		if len(segments) == 1 {
			s.apiCreateVideoJob(w, r, videoID)
			return
		}
	case "process":
		if len(segments) == 1 {
			s.apiProcessVideo(w, r, videoID)
			return
		}
	case "translate":
		if len(segments) == 1 {
			s.apiTranslateVideo(w, r, videoID)
			return
		}
	case "transcribe":
		if len(segments) == 1 {
			s.apiTranscribeVideo(w, r, videoID)
			return
		}
	case "refetch":
		if len(segments) == 1 {
			s.apiRefetchVideo(w, r, videoID)
			return
		}
	case "embed-captions":
		if len(segments) == 1 {
			s.apiEmbedCaptions(w, r, videoID)
			return
		}
	case "reading":
		if len(segments) == 1 {
			s.apiGenerateReading(w, r, videoID)
			return
		}
		if len(segments) == 2 && segments[1] == "speech" {
			s.apiReadingSpeech(w, r, videoID)
			return
		}
		if len(segments) == 2 && segments[1] == "client-events" {
			s.apiReadingClientEvent(w, r, videoID)
			return
		}
	case "uploads":
		if len(segments) == 1 {
			s.apiCreateUpload(w, r, videoID)
			return
		}
		if len(segments) == 3 && segments[2] == "complete" {
			s.apiCompleteUpload(w, r, videoID, segments[1])
			return
		}
	case "subtitle-layouts", "subtitle-layout":
		if len(segments) == 2 &&
			(segments[1] == "preview" || segments[1] == "apply" || segments[1] == "restore") {
			s.layoutRouteAction(w, r, videoID, segments[1])
			return
		}
	}
	s.notFound(w, r)
}

// numericPath reports the row id in a path segment, mirroring ([0-9]+).
func numericPath(value string) (int64, bool) {
	if value == "" {
		return 0, false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return 0, false
		}
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, false
	}
	return number, true
}

// apiUpdateLanguage is PUT /api/videos/{id}/language.
func (s *Server) apiUpdateLanguage(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	video, err := s.store.UpdateLanguage(r.Context(), videoID, body, &owner)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, messageVideoNotFound)
			return
		}
		s.storeFailure(w, err)
		return
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"video": video})
}

// apiSubtitleBatch is PUT /api/videos/{id}/subtitles and its preview form.
func (s *Server) apiSubtitleBatch(w http.ResponseWriter, r *http.Request, videoID string, preview bool) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	job, err := s.store.LatestJob(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if job != nil {
		status := textValue(job["status"])
		if status == "queued" || status == "running" {
			s.writeError(w, http.StatusConflict, messageActiveJob)
			return
		}
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	operations, operationsOK := body["operations"].([]any)
	if raw, present := body["operations"]; !present || raw == nil {
		if single, present := body["operation"]; present && single != nil {
			operations, operationsOK = []any{single}, true
		}
	}
	if !operationsOK && body["operations"] != nil {
		s.writeError(w, http.StatusBadRequest, "操作必須是清單。")
		return
	}
	baseRevision, err := revisionValue(body["base_revision"])
	if err != nil {
		s.writeError(w, http.StatusBadRequest, messageRevisionNotAnInteger)
		return
	}
	operations, err = s.fillSplitBudget(r.Context(), videoID, owner, operations)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	result, err := s.store.UpdateSubtitles(r.Context(), videoID, operations, baseRevision, &owner, preview)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if result == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	segmentsOf := func() []map[string]any {
		if result.Segments != nil {
			return result.Segments
		}
		return []map[string]any{}
	}
	changesOf := func() []map[string]any {
		if result.Changes != nil {
			return result.Changes
		}
		return []map[string]any{}
	}
	if preview {
		writeJSON(w, http.StatusOK, map[string]any{
			"preview": true, "segments": segmentsOf(), "changes": changesOf(),
			"summary": result.Summary, "previous_revision": result.PreviousRevision,
			"revision": result.Revision, "conflict": result.Conflict,
		})
		return
	}
	if result.Conflict {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":            "字幕已在其他分頁修改，請重新載入後再套用。",
			"current_revision": result.Revision,
		})
		return
	}
	if len(result.Changes) == 0 {
		segments, cues, ok := s.subtitleState(w, r, videoID, &owner)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"applied": false, "revision": result.Revision,
			"summary":  "沒有需要變更的內容。",
			"segments": segments, "translation_cues": cues,
		})
		return
	}
	segments, cues, ok := s.subtitleState(w, r, videoID, &owner)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied": true, "revision": result.Revision,
		"previous_revision": result.PreviousRevision, "summary": result.Summary,
		"changes": changesOf(), "segments": segments, "translation_cues": cues,
	})
}

// subtitleState reloads the segments and cues a batch response reports.
func (s *Server) subtitleState(w http.ResponseWriter, r *http.Request, videoID string, owner *string) ([]map[string]any, []map[string]any, bool) {
	segments, err := s.store.ListSegments(r.Context(), videoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return nil, nil, false
	}
	cues, err := s.store.ListTranslationCues(r.Context(), videoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return nil, nil, false
	}
	return segments, captions.WithGroupedSourceText(segments, cues), true
}

// apiSaveTranscript is POST /api/videos/{id}/transcript: a whole new subtitle
// body, either as cue objects or as a pasted transcript that is parsed.
// apiApplyTranslationPreview is POST
// /api/videos/{id}/translation-previews/{preview}/apply: the reviewer accepted a
// candidate, so it becomes the live translation as one revision.
func (s *Server) apiApplyTranslationPreview(w http.ResponseWriter, r *http.Request, videoID, previewID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	preview, err := s.store.GetTranslationPreview(r.Context(), videoID, previewID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if preview == nil {
		s.writeError(w, http.StatusNotFound, messagePreviewNotFound)
		return
	}
	if preview.Stale {
		s.writeError(w, http.StatusConflict, messagePreviewStale)
		return
	}
	translations := make([]store.TranslationText, 0, len(preview.Items))
	expectedSources := make(map[int64]string, len(preview.Items))
	for _, raw := range preview.Items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := int64(numberOf(item["id"]))
		translations = append(translations, store.TranslationText{
			ID:   id,
			Text: textValue(item["candidate_text"]),
		})
		expectedSources[id] = textValue(item["source_text"])
	}
	saved, err := s.store.UpdateTranslations(r.Context(), videoID, translations, &owner,
		expectedSources, preview.TranslationCues, &preview.BaseRevision)
	if err != nil {
		// The Python route folds every rejected precondition into one 409.
		var validation *store.ValidationError
		if errors.As(err, &validation) {
			s.writeError(w, http.StatusConflict, validation.Reason)
			return
		}
		s.storeFailure(w, err)
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	cues, err := s.store.ListTranslationCues(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	revision, err := s.store.SubtitleRevision(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"segments":           saved,
		"translation_cues":   captions.WithGroupedSourceText(saved, cues),
		"revision":           revision,
		"count":              len(saved),
		"applied_preview_id": previewID,
	})
}

func (s *Server) apiSaveTranscript(w http.ResponseWriter, r *http.Request, videoID string) {
	video, ok := s.requireOwnedVideo(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	cues := body["translation_cues"]
	segmentsValue, hasSegments := body["segments"]
	var segments []map[string]any
	if hasSegments {
		list, ok := segmentsValue.([]any)
		if !ok {
			s.writeError(w, http.StatusBadRequest, "字幕格式無效。")
			return
		}
		segments = cueObjects(list)
	} else {
		text := textValue(body["text"])
		format := textValue(body["format"])
		parsed, err := captions.ParseTranscript(text, format, numberOf(video["duration_ms"]))
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		segments = parsed
		// A pasted JSON export may carry its own cues beside the segments.
		var imported map[string]any
		if err := json.Unmarshal([]byte(stripBOM(text)), &imported); err == nil && cues == nil {
			cues = imported["translation_cues"]
		}
	}
	cueList, ok := parseTranslationCues(w, cues)
	if !ok {
		return
	}
	// Imported subtitles are stored one sentence per cue (一句一段). A legacy
	// paragraph import is cut here, and its translation travels with the
	// source sentence it belongs to.
	segments, cueList = captions.SentenceSplit(segments, cueList, captions.BudgetFromSettings(settingsOf(video)))
	saved, err := s.store.ReplaceSegments(r.Context(), videoID, segments, &owner, translationCueInputs(cueList))
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	cueList, err = s.store.ListTranslationCues(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"segments": saved, "translation_cues": captions.WithGroupedSourceText(saved, cueList), "count": len(saved),
	})
}

// fillSplitBudget gives every split_long operation that names no width the
// video's own caption budget, so stored cues are cut to how much text one
// caption page of its style shows. An operation that names a width keeps its
// own widths untouched.
func (s *Server) fillSplitBudget(ctx context.Context, videoID, owner string, operations []any) ([]any, error) {
	var budget *captions.SplitBudget
	var filled []any
	for index, raw := range operations {
		operation, ok := raw.(map[string]any)
		if !ok || strings.ToLower(strings.TrimSpace(textOf(operation["type"]))) != "split_long" {
			continue
		}
		if operation["max_width"] != nil || operation["translation_width"] != nil {
			continue
		}
		if budget == nil {
			video, err := s.store.GetVideo(ctx, videoID, &owner)
			if errors.Is(err, store.ErrNotFound) {
				// The batch itself reports the missing video.
				return operations, nil
			}
			if err != nil {
				return nil, err
			}
			value := captions.BudgetFromSettings(settingsOf(video))
			budget = &value
		}
		if filled == nil {
			filled = append([]any(nil), operations...)
		}
		withBudget := make(map[string]any, len(operation)+2)
		for key, value := range operation {
			withBudget[key] = value
		}
		withBudget["max_width"] = budget.SourceWidth
		withBudget["translation_width"] = budget.TranslationWidth
		filled[index] = withBudget
	}
	if filled == nil {
		return operations, nil
	}
	return filled, nil
}

// apiUpdateTranscriptSegment is PUT /api/videos/{id}/transcript/{id}.
func (s *Server) apiUpdateTranscriptSegment(w http.ResponseWriter, r *http.Request, videoID string, segmentID int64) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	segment, err := s.store.UpdateSegment(r.Context(), videoID, segmentID, body, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if segment == nil {
		s.writeError(w, http.StatusNotFound, "找不到字幕片段。")
		return
	}
	segments, cues, ok := s.subtitleState(w, r, videoID, &owner)
	if !ok {
		return
	}
	revision, err := s.store.SubtitleRevision(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"segment": segment, "segments": segments, "translation_cues": cues, "revision": revision,
	})
}

// apiUpdateTranslationCue is PUT /api/videos/{id}/translation-cues/{id}.
func (s *Server) apiUpdateTranslationCue(w http.ResponseWriter, r *http.Request, videoID string, cueID int64) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	cue, err := s.store.UpdateTranslationCue(r.Context(), videoID, cueID, body, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if cue == nil {
		s.writeError(w, http.StatusNotFound, "找不到譯文片段。")
		return
	}
	s.writeCueList(w, r, videoID, &owner, map[string]any{"translation_cue": cue})
}

// apiMergeTranslationCues is POST /api/videos/{id}/translation-cues/merge.
func (s *Server) apiMergeTranslationCues(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	list, _ := body["cue_ids"].([]any)
	ids := make([]int64, 0, len(list))
	for _, raw := range list {
		ids = append(ids, int64(numberOf(raw)))
	}
	saved, err := s.store.MergeTranslationCues(r.Context(), videoID, ids, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, "找不到譯文片段。")
		return
	}
	s.writeCueList(w, r, videoID, &owner, map[string]any{"translation_cue": saved})
}

// apiSplitTranslationCue is POST /api/videos/{id}/translation-cues/{id}/split.
func (s *Server) apiSplitTranslationCue(w http.ResponseWriter, r *http.Request, videoID string, cueID int64) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	saved, err := s.store.SplitTranslationCue(r.Context(), videoID, cueID, body, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if saved == nil {
		s.writeError(w, http.StatusNotFound, "找不到譯文片段。")
		return
	}
	s.writeCueList(w, r, videoID, &owner, nil)
}

// writeCueList finishes a cue edit by reloading the cues and the revision.
func (s *Server) writeCueList(w http.ResponseWriter, r *http.Request, videoID string, owner *string, extra map[string]any) {
	segments, cues, ok := s.subtitleState(w, r, videoID, owner)
	if !ok {
		return
	}
	revision, err := s.store.SubtitleRevision(r.Context(), videoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	payload := map[string]any{"segments": segments, "translation_cues": cues, "revision": revision}
	for key, value := range extra {
		payload[key] = value
	}
	writeJSON(w, http.StatusOK, payload)
}

// parseTranslationCues validates the cues a client posted and keeps their
// mapping form for the sentence splitter.
func parseTranslationCues(w http.ResponseWriter, cues any) ([]map[string]any, bool) {
	if cues == nil {
		return nil, true
	}
	list, ok := cues.([]any)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "譯文片段必須是清單。"})
		return nil, false
	}
	parsed := make([]map[string]any, 0, len(list))
	for _, raw := range list {
		item, ok := raw.(map[string]any)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "譯文片段格式無效。"})
			return nil, false
		}
		parsed = append(parsed, item)
	}
	return parsed, true
}

// translationCueInputs converts validated cue mappings into the store form.
// A nil list stays nil so the store knows to derive one cue per translated
// segment instead of writing an explicitly empty cue set.
func translationCueInputs(cueList []map[string]any) []store.TranslationCueInput {
	if cueList == nil {
		return nil
	}
	inputs := make([]store.TranslationCueInput, 0, len(cueList))
	for _, item := range cueList {
		input := store.TranslationCueInput{Text: textValue(item["text"])}
		if value, present := item["start_ms"]; present && value != nil {
			start := int64(numberOf(value))
			input.StartMs = &start
		}
		if value, present := item["end_ms"]; present && value != nil {
			end := int64(numberOf(value))
			input.EndMs = &end
		}
		sources, _ := item["source_segment_ids"].([]any)
		for _, source := range sources {
			input.SourceSegmentIDs = append(input.SourceSegmentIDs, textValue(source))
		}
		if ranges, ok := item["source_word_ranges"].([]any); ok {
			input.SourceWordRanges = ranges
		}
		inputs = append(inputs, input)
	}
	return inputs
}

// cueObjects keeps only the mapping entries of a posted segment list.
func cueObjects(list []any) []map[string]any {
	segments := make([]map[string]any, 0, len(list))
	for _, raw := range list {
		if item, ok := raw.(map[string]any); ok {
			segments = append(segments, item)
		}
	}
	return segments
}

// textValue renders a JSON scalar the way Python's str() reads it.
func textValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// stripBOM removes the byte-order mark a pasted export often starts with.
func stripBOM(text string) string {
	return strings.TrimLeft(text, "\ufeff \t\r\n")
}

// videoDelete serves DELETE below /api/videos/{id}/.
func (s *Server) videoDelete(w http.ResponseWriter, r *http.Request, videoID string, segments []string) {
	if len(segments) == 2 && segments[0] == "notes" {
		if noteID, ok := numericPath(segments[1]); ok {
			s.apiDeleteVideoNote(w, r, videoID, noteID)
			return
		}
	}
	if segments[0] == "uploads" && len(segments) == 2 {
		s.apiCancelUpload(w, r, videoID, segments[1])
		return
	}
	s.notFound(w, r)
}
