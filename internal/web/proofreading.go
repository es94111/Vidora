package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/es94111/vidora/internal/captions"
	"github.com/es94111/vidora/internal/proofread"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/subtitles"
)

// The proofreading report as the owner reads it, and what they decide about the
// places the AI could not settle. Decisions edit the subtitles like any manual
// change does; the report only remembers what the subtitles cannot show.

const (
	messageProofreadingItem   = "找不到這個校正項目，請重新整理後再試。"
	messageProofreadingAction = "這個項目不能這樣處理，請直接改寫文字。"
	messageProofreadingText   = "請輸入正確的文字。"
	messageProofreadingStale  = "字幕已在其他分頁修改，請重新載入後再試。"
)

// proofreadingItem is a report item together with the cue it is about.
type proofreadingItem struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	Status     string  `json:"status"`
	SegmentIDs []int64 `json:"segment_ids"`
	StartMS    int64   `json:"start_ms"`
	EndMS      int64   `json:"end_ms"`
	Text       string  `json:"text"` // the cue as it is now
	Quote      string  `json:"quote"`
	Reason     string  `json:"reason"`
	Heard      string  `json:"heard"`
	// Before is the cue as transcribed, Suggestion the cue as proposed.
	Before     string `json:"before"`
	Suggestion string `json:"suggestion"`
	// Parts is the proposal, or the repair, with its wording marked.
	Parts []proofread.Part `json:"parts"`
	Edits []proofread.Edit `json:"edits"`
	// Spellings are other ways the same name is written; one answer replaces them.
	Spellings []string `json:"spellings,omitempty"`
	// Guess says that only a model takes the word for the one in Spellings.
	Guess bool `json:"guess,omitempty"`
	// Elsewhere counts the other cues the same correction would change.
	Elsewhere int `json:"elsewhere"`
}

// proofreadingState is what a request works on.
type proofreadingState struct {
	report    *proofread.Report // nil when the transcript has none
	updatedAt string
	revision  int64
	segments  []map[string]any
	texts     map[int64]string
}

func (s *Server) proofreadingState(ctx context.Context, videoID, owner string) (*proofreadingState, error) {
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		return nil, err
	}
	state := &proofreadingState{segments: segments, texts: sourceTexts(segments)}
	if state.revision, err = s.store.SubtitleRevision(ctx, videoID, &owner); err != nil {
		return nil, err
	}
	report := &proofread.Report{}
	if state.updatedAt, err = s.store.Proofreading(ctx, videoID, report); err != nil {
		return nil, err
	}
	if state.updatedAt != "" && report.Live(state.texts) {
		state.report = report
	}
	return state, nil
}

func sourceTexts(segments []map[string]any) map[int64]string {
	texts := make(map[int64]string, len(segments))
	for _, segment := range segments {
		texts[numberOf(segment["id"])] = textValue(segment["source_text"])
	}
	return texts
}

// payload is the API form of the state.
func (state *proofreadingState) payload() map[string]any {
	items := []proofreadingItem{}
	payload := map[string]any{"report": nil, "revision": state.revision, "open": 0, "items": items}
	if state.report == nil {
		return payload
	}
	report := state.report
	segments := make(map[int64]map[string]any, len(state.segments))
	for _, segment := range state.segments {
		segments[numberOf(segment["id"])] = segment
	}
	for _, item := range report.Items {
		status := report.Status(item, state.texts)
		if status == "" {
			continue
		}
		view := proofreadingItem{ID: item.ID, Kind: item.Kind, Status: status, SegmentIDs: item.Places(state.texts),
			Quote: item.Quote, Reason: item.Reason, Heard: item.Heard, Before: item.Before, Edits: item.Edits, Spellings: item.Rivals(state.texts), Guess: item.Guess, Parts: []proofread.Part{}}
		if view.Edits == nil {
			view.Edits = []proofread.Edit{}
		}
		at := item.Cue
		if item.Kind == proofread.KindName && len(view.SegmentIDs) > 0 {
			at = view.SegmentIDs[0]
		}
		if segment, ok := segments[at]; ok {
			view.StartMS, view.EndMS, view.Text = numberOf(segment["start_ms"]), numberOf(segment["end_ms"]), state.texts[at]
		}
		switch {
		case item.Kind == proofread.KindChange:
			view.Parts = proofread.Parts(item.Before, item.After)
		case (status == proofread.StatusOpen || status == proofread.StatusMinor) && item.Kind == proofread.KindDoubt:
			if view.Suggestion = item.Suggested(view.Text); view.Suggestion != "" {
				view.Parts = proofread.Parts(view.Text, view.Suggestion)
				view.Elsewhere = len(report.Elsewhere(item, proofread.Repairs(view.Text, view.Suggestion), state.texts, false))
			}
		}
		items = append(items, view)
	}
	rank := map[string]int{proofread.KindName: 0, proofread.KindDoubt: 1, proofread.KindChange: 2}
	slices.SortStableFunc(items, func(a, b proofreadingItem) int {
		order := cmp.Compare(rank[a.Kind], rank[b.Kind])
		switch a.Kind {
		case proofread.KindDoubt:
			return order // the report lists the most useful question first
		case proofread.KindName:
			order = cmp.Or(order, cmp.Compare(len(b.SegmentIDs), len(a.SegmentIDs)))
		}
		return cmp.Or(order, cmp.Compare(a.StartMS, b.StartMS))
	})
	payload["items"], payload["open"] = items, report.Open(state.texts)
	payload["report"] = map[string]any{
		"limit": report.Limit, "stopped": report.Stopped, "start_sound": report.StartSound, "rounds": report.Rounds,
		"heard_ms": report.HeardMS, "clips": report.Clips, "independent": report.Independent, "updated_at": state.updatedAt,
	}
	return payload
}

// apiVideoProofreading is GET /api/videos/{id}/proofreading.
func (s *Server) apiVideoProofreading(w http.ResponseWriter, r *http.Request, videoID string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	state, err := s.proofreadingState(r.Context(), videoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state.payload())
}

// apiDecideProofreading is POST /api/videos/{id}/proofreading/{item}.
func (s *Server) apiDecideProofreading(w http.ResponseWriter, r *http.Request, videoID, itemID string) {
	video, ok := s.requireOwnedVideo(w, r, videoID)
	if !ok {
		return
	}
	ctx, owner := r.Context(), textOf(video["owner"])
	active, err := s.activeVideoJob(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if active {
		s.writeError(w, http.StatusConflict, messageActiveJob)
		return
	}
	body, ok := readJSONBody(w, r, 65536)
	if !ok {
		return
	}
	base, err := revisionValue(body["base_revision"])
	if err != nil {
		s.writeError(w, http.StatusBadRequest, messageRevisionNotAnInteger)
		return
	}
	state, err := s.proofreadingState(ctx, videoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if base != nil && *base != state.revision { // the question may be another one by now
		writeJSON(w, http.StatusConflict, map[string]any{"error": messageProofreadingStale, "current_revision": state.revision})
		return
	}
	var item *proofread.Item
	if state.report != nil {
		item = state.report.Find(itemID)
	}
	if item == nil || state.report.Status(*item, state.texts) == "" {
		s.writeError(w, http.StatusNotFound, messageProofreadingItem)
		return
	}
	decision := proofread.Decision{Action: textOf(body["action"]), Text: textOf(body["text"]), Everywhere: truthy(body["everywhere"])}
	changed, learned, err := state.report.Rewrite(*item, decision, state.texts)
	switch {
	case errors.Is(err, proofread.ErrNoText):
		s.writeError(w, http.StatusBadRequest, messageProofreadingText)
		return
	case err != nil:
		s.writeError(w, http.StatusBadRequest, messageProofreadingAction)
		return
	}
	current, err := s.rewriteCues(ctx, videoID, owner, state.operations(item, changed, learned), state.revision)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if current != 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": messageProofreadingStale, "current_revision": current})
		return
	}
	for id, text := range changed {
		state.texts[id] = text
	}
	if err := s.store.ChangeProofreading(ctx, videoID, func(data []byte) (any, int, error) {
		report := &proofread.Report{}
		if err := json.Unmarshal(data, report); err != nil {
			return nil, 0, err
		}
		report.Record(itemID, decision)
		return report, report.Open(state.texts), nil
	}); err != nil {
		s.storeFailure(w, err)
		return
	}
	remembered := 0
	if truthy(body["remember"]) && !item.Guess { // the next speaker may well say the other word
		if remembered, err = s.rememberCorrections(ctx, owner, learned); err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	if state, err = s.proofreadingState(ctx, videoID, owner); err != nil {
		s.storeFailure(w, err)
		return
	}
	payload := state.payload()
	payload["changed"], payload["remembered"] = len(changed), remembered
	if len(changed) > 0 {
		cues, err := s.store.ListTranslationCues(ctx, videoID, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		payload["segments"], payload["translation_cues"] = state.segments, cues
		attachCaptionTimeline(payload, state.segments, cues, captions.BudgetFromSettings(settingsOf(video)))
	}
	writeJSON(w, http.StatusOK, payload)
}

// operations writes a decision as subtitle edits. The translation stays where the line
// still says the same, and a name is spelled there like in the transcript.
func (state *proofreadingState) operations(item *proofread.Item, changed map[int64]string, learned []proofread.Pair) []any {
	operations := []any{}
	// The subtitles of a Chinese video are its transcript, so they change with it.
	apart := !captions.ChineseTalk(state.segments)
	for id, text := range changed {
		operations = append(operations, map[string]any{"type": "set_text", "id": id, "source_text": text,
			subtitles.KeepTranslation: apart && !item.Guess && proofread.StillSays(state.texts[id], text)})
	}
	if item.Kind != proofread.KindName || item.Guess || !apart {
		return operations
	}
	for _, segment := range state.segments {
		translated := textValue(segment["translated_text"])
		if next := proofread.Respell(translated, learned); next != translated {
			operations = append(operations, map[string]any{"type": "set_text", "id": segment["id"], "translated_text": next, subtitles.KeepTranslation: true})
		}
	}
	return operations
}

// rewriteCues saves new wordings as manual edits. It returns the current
// revision instead when the subtitles moved on since base.
func (s *Server) rewriteCues(ctx context.Context, videoID, owner string, operations []any, base int64) (int64, error) {
	for part := range slices.Chunk(operations, subtitles.MaxOperations) {
		result, err := s.store.UpdateSubtitles(ctx, videoID, part, &base, &owner, false)
		if err != nil {
			return 0, err
		}
		if result == nil {
			return 0, store.ErrNotFound
		}
		if result.Conflict {
			return result.Revision, nil
		}
		base = result.Revision
	}
	return 0, nil
}

// rememberCorrections adds word corrections to the owner's dictionary, which
// every later transcription applies. A full dictionary stays as it is.
func (s *Server) rememberCorrections(ctx context.Context, owner string, pairs []proofread.Pair) (int, error) {
	if len(pairs) == 0 {
		return 0, nil
	}
	lexicon, err := s.store.GetCorrectionLexicon(ctx, owner)
	if err != nil {
		return 0, err
	}
	entries, _ := lexicon["entries"].([]any)
	added := 0
	for _, pair := range pairs {
		entry := map[string]any{"source": pair.From, "target": pair.To, "note": ""}
		at := slices.IndexFunc(entries, func(raw any) bool { return textOf(raw.(map[string]any)["source"]) == pair.From })
		switch {
		case at >= 0:
			entries[at] = entry
		case int64(len(entries)) < numberOf(lexicon["limit"]):
			entries = append(entries, entry)
		default:
			continue
		}
		added++
	}
	revision := numberOf(lexicon["revision"])
	_, err = s.store.SaveCorrectionLexicon(ctx, owner, entries, &revision)
	return added, err
}

// recountProofreading keeps the number of open places right after the subtitles
// were changed somewhere else. The edit itself is already saved, so a failure is
// only logged.
func (s *Server) recountProofreading(ctx context.Context, videoID, owner string) {
	state, err := s.proofreadingState(ctx, videoID, owner)
	if err == nil && state.updatedAt != "" {
		open := 0
		if state.report != nil {
			open = state.report.Open(state.texts)
		}
		err = s.store.SetOpenProofreading(ctx, videoID, open)
	}
	if err != nil {
		s.logger.Warn("無法更新待確認的校正數量", "video", videoID, "error", store.Redact(err.Error()))
	}
}
