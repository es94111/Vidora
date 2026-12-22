package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/textlayout"
)

// Subtitle layouts are previewed against the browser's own live cues and then
// stored as a presentation-only revision. The server never trusts the lines,
// text or timing a client sends back: preview, apply and restore all rebuild the
// layout from the live transcript rows and only accept controls and cue
// identities from the request.
//
// Ported from the `_layout_*` helpers in vidora/server.py.

const (
	messageLayoutConflict     = "字幕排版已過期，請重新預覽並套用。"
	messageLayoutRestoreStale = "字幕排版已過期，無法回復。"
	messageLayoutNotFound     = "找不到指定的字幕排版。"
	messageLayoutIDRequired   = "layout_id 或 layout_revision 至少需要一個。"
	messageLayoutPreserved    = "排版結果未保留原字幕內容或時間。"
	messageLayoutLanguage     = "字幕語言只支援雙語、原文或中文。"
	messageLayoutPolicyNotMap = "policy 必須是 JSON 物件。"
	messageLayoutRevisionInt  = "base_subtitle_revision 必須是整數。"
	messageLayoutSelection    = "找不到一個或多個指定的字幕片段。"
)

// embedLanguages is EMBED_LANGUAGES from vidora/server.py.
var embedLanguages = map[string]bool{"bilingual": true, "original": true, "translated": true}

// layoutAliasKeys are the keys a preview collection may use for its cue list.
var layoutAliasKeys = []string{"layouts", "layout_results", "results", "cues", "segments", "items"}

// layoutPick is one requested cue, matched by id and/or ordinal.
type layoutPick struct {
	CueID   any
	Ordinal any
}

// layoutTruthy is Python's truthiness for the JSON values these payloads hold.
func layoutTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case json.Number:
		return typed.String() != "" && typed.String() != "0"
	default:
		return true
	}
}

// layoutMapping narrows a decoded JSON value to a mapping.
func layoutMapping(value any) (map[string]any, bool) {
	mapping, ok := value.(map[string]any)
	return mapping, ok
}

// layoutCopy shallow-copies a mapping.
func layoutCopy(value map[string]any) map[string]any {
	copied := make(map[string]any, len(value))
	for key, item := range value {
		copied[key] = item
	}
	return copied
}

// layoutAliasPresent reports whether any of the keys is present.
func layoutAliasPresent(mapping map[string]any, keys ...string) bool {
	for _, key := range keys {
		if _, present := mapping[key]; present {
			return true
		}
	}
	return false
}

// layoutIntValue parses an integer the way Python's int() would for the values
// a request body can carry. It never accepts a fraction.
func layoutIntValue(value any) (int64, bool) {
	switch typed := value.(type) {
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case float64:
		parsed := int64(typed)
		if float64(parsed) != typed {
			return 0, false
		}
		return parsed, true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// layoutMatchKey renders a cue id or ordinal the way str() would, so a JSON
// string and a JSON number for the same cue compare equal.
func layoutMatchKey(value any) string {
	if parsed, ok := layoutIntValue(value); ok {
		return strconv.FormatInt(parsed, 10)
	}
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

// layoutIntSlice flattens a decoded JSON list into the integers the layout
// engine expects, reporting false when any entry is not a whole number.
func layoutIntSlice(value any) ([]int, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, true
	case []int:
		return typed, true
	case []any:
		numbers := make([]int, 0, len(typed))
		for _, item := range typed {
			parsed, ok := layoutIntValue(item)
			if !ok {
				return nil, false
			}
			numbers = append(numbers, int(parsed))
		}
		return numbers, true
	default:
		return nil, false
	}
}

// layoutAPIResponse is _layout_api_row: the stored row plus the collection
// aliases the browser reads.
func layoutAPIResponse(row map[string]any) map[string]any {
	if row == nil {
		return nil
	}
	result := layoutCopy(row)
	if payload, ok := layoutMapping(result["layout_json"]); ok {
		if _, present := result["layout"]; !present {
			result["layout"] = payload
		}
		candidates := firstTruthyLayoutValue(payload["layouts"], payload["layout_results"], payload["results"])
		if listed, ok := candidates.([]any); ok {
			if _, present := result["layouts"]; !present {
				result["layouts"] = listed
			}
		}
	}
	return result
}

// firstTruthyLayoutValue is Python's `a or b or c` over JSON values.
func firstTruthyLayoutValue(values ...any) any {
	for _, value := range values {
		if layoutTruthy(value) {
			return value
		}
	}
	return nil
}

// layoutPolicyMapping is _layout_policy_mapping.
func layoutPolicyMapping(value any) (map[string]any, error) {
	if value == nil {
		return map[string]any{}, nil
	}
	mapping, ok := layoutMapping(value)
	if !ok {
		return nil, validationError(messageLayoutPolicyNotMap)
	}
	return layoutCopy(mapping), nil
}

// validationError is a 400 the layout routes report verbatim.
type validationError string

func (e validationError) Error() string { return string(e) }

// layoutControlForSegment selects a per-cue control while never treating cue
// text as a control.
func layoutControlForSegment(value any, segment map[string]any, index int) any {
	if value == nil {
		return nil
	}
	mapping, ok := layoutMapping(value)
	if !ok {
		return value
	}
	if layoutAliasPresent(mapping, "start", "end") {
		return []any{layoutCopy(mapping)}
	}
	if layoutAliasPresent(mapping, "source", "translated", "all", "default", "*") {
		return mapping
	}
	for _, candidate := range []any{segment["id"], segment["ordinal"], int64(index)} {
		if candidate == nil {
			continue
		}
		if nested, present := mapping[layoutMatchKey(candidate)]; present {
			return nested
		}
	}
	return firstPresentLayoutValue(mapping, "default", "all", "*")
}

// firstPresentLayoutValue returns the first present key's value.
func firstPresentLayoutValue(mapping map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, present := mapping[key]; present {
			return value
		}
	}
	return nil
}

// layoutOptionsForSegment is _layout_options_for_segment: the controls one cue
// is rendered with, never its stored lines.
func layoutOptionsForSegment(body map[string]any, segment map[string]any, index int) (textlayout.SubtitleOptions, error) {
	options := textlayout.SubtitleOptions{}
	manual := layoutControlForSegment(body["manual_breaks"], segment, index)
	if mapping, ok := layoutMapping(manual); ok {
		numbers, ok := layoutIntSlice(firstPresentLayoutValue(mapping, "source", "all", "default"))
		if !ok {
			return options, validationError("手動斷點必須是整數清單。")
		}
		options.SourceManualBreaks = numbers
		numbers, ok = layoutIntSlice(firstPresentLayoutValue(mapping, "translated", "all", "default"))
		if !ok {
			return options, validationError("手動斷點必須是整數清單。")
		}
		options.TranslatedManualBreaks = numbers
	} else if manual != nil {
		numbers, ok := layoutIntSlice(manual)
		if !ok {
			return options, validationError("手動斷點必須是整數清單。")
		}
		options.ManualBreaks = numbers
	}
	locked := layoutControlForSegment(body["locked_ranges"], segment, index)
	if mapping, ok := layoutMapping(locked); ok {
		options.SourceLockedRanges = firstPresentLayoutValue(mapping, "source", "all", "default")
		options.TranslatedLockedRanges = firstPresentLayoutValue(mapping, "translated", "all", "default")
	} else if locked != nil {
		options.LockedRanges = locked
	}
	mode := body["language_mode"]
	if mode == nil {
		mode = "bilingual"
	}
	options.LanguageMode = textlayout.NormalizeLanguageMode(mode).Mode
	if raw, ok := layoutMapping(mode); ok {
		if value := raw["source"]; value != nil {
			text := textValue(value)
			options.SourceLanguage = &text
		}
		if value := raw["translated"]; value != nil {
			text := textValue(value)
			options.TranslatedLanguage = &text
		}
	}
	return options, nil
}

// layoutCandidateItems is the server's _layout_candidate_items: it only trusts a
// bare mapping when it carries a cue identity.
func layoutCandidateItems(value any) []any {
	mapping, ok := layoutMapping(value)
	if !ok {
		return nil
	}
	for _, key := range layoutAliasKeys {
		if listed, ok := mapping[key].([]any); ok {
			return listed
		}
	}
	if layoutAliasPresent(mapping, "cue_id", "id", "ordinal") {
		return []any{mapping}
	}
	return nil
}

// layoutSelection returns the explicitly selected cues, or nil for the whole
// transcript.
func layoutSelection(body map[string]any, layout any) ([]layoutPick, error) {
	if raw, present := body["segment_ids"]; present {
		listed, ok := raw.([]any)
		if !ok || len(listed) == 0 {
			return nil, validationError("segment_ids 必須是非空清單。")
		}
		selection := make([]layoutPick, 0, len(listed))
		for _, item := range listed {
			selection = append(selection, layoutPick{CueID: item})
		}
		return selection, nil
	}
	if raw, present := body["segment_id"]; present {
		return []layoutPick{{CueID: raw}}, nil
	}
	if raw, present := body["segments"]; present {
		listed, ok := raw.([]any)
		if !ok || len(listed) == 0 {
			return nil, validationError("segments 必須是非空清單。")
		}
		selection := make([]layoutPick, 0, len(listed))
		for _, item := range listed {
			if mapping, ok := layoutMapping(item); ok {
				var cueID any
				if value, present := mapping["id"]; present {
					cueID = value
				} else if value, present := mapping["cue_id"]; present {
					cueID = value
				}
				ordinal := mapping["ordinal"]
				if cueID == nil && ordinal == nil {
					return nil, validationError("segments 選取項目必須提供 id 或 ordinal。")
				}
				selection = append(selection, layoutPick{CueID: cueID, Ordinal: ordinal})
				continue
			}
			selection = append(selection, layoutPick{CueID: item})
		}
		return selection, nil
	}
	items := layoutCandidateItems(layout)
	if len(items) == 0 {
		return nil, nil
	}
	selection := make([]layoutPick, 0, len(items))
	for _, item := range items {
		mapping, ok := layoutMapping(item)
		if !ok {
			continue
		}
		var cueID any
		if value, present := mapping["cue_id"]; present {
			cueID = value
		} else if value, present := mapping["id"]; present {
			cueID = value
		}
		ordinal := mapping["ordinal"]
		if cueID == nil && ordinal == nil {
			continue
		}
		selection = append(selection, layoutPick{CueID: cueID, Ordinal: ordinal})
	}
	if len(selection) == 0 {
		return nil, nil
	}
	return selection, nil
}

// selectedLiveLayoutSegments keeps the live rows the request selected, in live
// order, and rejects a selection that does not resolve.
func selectedLiveLayoutSegments(liveSegments []map[string]any, body map[string]any, layout any) ([]map[string]any, []layoutPick, error) {
	selection, err := layoutSelection(body, layout)
	if err != nil {
		return nil, nil, err
	}
	if selection == nil {
		return liveSegments, nil, nil
	}
	selected := make([]map[string]any, 0, len(selection))
	for _, live := range liveSegments {
		for _, pick := range selection {
			idMatch := pick.CueID != nil && layoutMatchKey(live["id"]) == layoutMatchKey(pick.CueID)
			ordinalMatch := pick.Ordinal != nil && layoutMatchKey(live["ordinal"]) == layoutMatchKey(pick.Ordinal)
			if idMatch || ordinalMatch {
				selected = append(selected, live)
				break
			}
		}
	}
	if len(selected) != len(selection) {
		return nil, nil, validationError(messageLayoutSelection)
	}
	return selected, selection, nil
}

// layoutCollection rebuilds one preview collection from the live cue rows.
func (s *Server) layoutCollection(videoID string, selected []map[string]any, body map[string]any,
	revision int64, contentHash string) (map[string]any, error) {
	policyMapping, err := layoutPolicyMapping(body["policy"])
	if err != nil {
		return nil, err
	}
	policy, err := textlayout.PolicyFromMapping(policyMapping)
	if err != nil {
		return nil, validationError(err.Error())
	}
	mode := body["language_mode"]
	if mode == nil {
		mode = "bilingual"
	}
	languageMode := textlayout.NormalizeLanguageMode(mode).Mode
	layouts := make([]any, 0, len(selected))
	warnings := make([]any, 0, 4)
	reasons := make([]any, 0, 4)
	for index, segment := range selected {
		options, err := layoutOptionsForSegment(body, segment, index)
		if err != nil {
			return nil, err
		}
		result, err := textlayout.LayoutSegment(segment, &policy, &options)
		if err != nil {
			return nil, validationError(err.Error())
		}
		data := result.AsDict()
		data["id"] = segment["id"]
		data["ordinal"] = segment["ordinal"]
		// The server's live cue is authoritative for identity and timing.
		data["start_ms"] = segment["start_ms"]
		data["end_ms"] = segment["end_ms"]
		if !layoutTruthy(data["content_preserved"]) || !layoutTruthy(data["timing_preserved"]) {
			return nil, validationError(messageLayoutPreserved)
		}
		layouts = append(layouts, data)
		for _, raw := range layoutListOf(data["warnings"]) {
			warning, ok := layoutMapping(raw)
			if !ok {
				continue
			}
			copied := layoutCopy(warning)
			if _, present := copied["cue_id"]; !present {
				copied["cue_id"] = segment["id"]
			}
			warnings = append(warnings, copied)
			reasons = append(reasons, map[string]any{
				"cue_id":  segment["id"],
				"code":    copied["code"],
				"message": copied["message"],
			})
		}
	}
	ids := make([]any, 0, len(selected))
	ordinals := make([]any, 0, len(selected))
	for _, segment := range selected {
		ids = append(ids, segment["id"])
		ordinals = append(ordinals, segment["ordinal"])
	}
	return map[string]any{
		"policy_version":         textlayout.PolicyVersion,
		"base_subtitle_revision": revision,
		"content_hash":           contentHash,
		"layout_policy":          policyMapping,
		"manual_breaks":          layoutStoreControl(body["manual_breaks"]),
		"locked_ranges":          layoutStoreControl(body["locked_ranges"]),
		"language_mode":          languageMode,
		"layouts":                layouts,
		"warnings":               warnings,
		"reasons":                reasons,
		"content_preserved":      true,
		"timing_preserved":       true,
		"selected_segment_ids":   ids,
		"selected_ordinals":      ordinals,
	}, nil
}

// layoutListOf reads a decoded JSON list.
func layoutListOf(value any) []any {
	if listed, ok := value.([]any); ok {
		return listed
	}
	return nil
}

// layoutStoreControls returns the two persisted per-cue control columns.
func layoutStoreControls(body map[string]any) (any, any) {
	return layoutStoreControl(body["manual_breaks"]), layoutStoreControl(body["locked_ranges"])
}

// layoutStoreControl preserves per-language and per-cue controls through
// persistence, storing anything unrecognised as an empty list.
func layoutStoreControl(value any) any {
	if mapping, ok := layoutMapping(value); ok {
		return layoutCopy(mapping)
	}
	if value == nil {
		return []any{}
	}
	if listed, ok := value.([]any); ok {
		return appendedCopy(listed)
	}
	return []any{}
}

// appendedCopy copies a JSON list.
func appendedCopy(listed []any) []any {
	copied := make([]any, 0, len(listed))
	return append(copied, listed...)
}

// layoutExpectedValues is _layout_expected_values: the caller's stated revision
// and hash, defaulting to whatever a submitted layout carries.
func layoutExpectedValues(body map[string]any, layout any) (*int64, *string, error) {
	expectedRevision := body["base_subtitle_revision"]
	expectedHash := body["content_hash"]
	if mapping, ok := layoutMapping(layout); ok {
		if expectedRevision == nil {
			expectedRevision = mapping["base_subtitle_revision"]
		}
		if expectedHash == nil {
			expectedHash = mapping["content_hash"]
		}
	}
	var revision *int64
	if expectedRevision != nil {
		parsed, ok := layoutIntValue(expectedRevision)
		if !ok {
			return nil, nil, validationError(messageLayoutRevisionInt)
		}
		revision = &parsed
	}
	var hash *string
	if expectedHash != nil {
		text := textValue(expectedHash)
		hash = &text
	}
	return revision, hash, nil
}

// layoutResponse is _layout_response: one layout plus its stored metadata.
func layoutResponse(row map[string]any, source string, applied, restored *bool) map[string]any {
	payload := map[string]any{"layout": layoutAPIResponse(row), "source": source}
	if applied != nil {
		payload["applied"] = *applied
	}
	if restored != nil {
		payload["restored"] = *restored
	}
	if row != nil {
		var languageMode any = "bilingual"
		if context, ok := layoutMapping(row["layout_context"]); ok {
			if value, present := context["language_mode"]; present {
				languageMode = value
			}
		}
		payload["layout_revision"] = row["layout_revision"]
		payload["base_subtitle_revision"] = row["base_subtitle_revision"]
		payload["content_hash"] = row["content_hash"]
		payload["policy_version"] = row["policy_version"]
		payload["language_mode"] = languageMode
		payload["warnings"] = firstNonNilLayoutValue(row["warnings"], []any{})
		payload["reasons"] = firstNonNilLayoutValue(row["reasons"], []any{})
		payload["content_preserved"] = true
		payload["timing_preserved"] = true
	}
	return payload
}

// firstNonNilLayoutValue is Python's `value if value is not None else fallback`.
func firstNonNilLayoutValue(value, fallback any) any {
	if value == nil {
		return fallback
	}
	return value
}

// layoutCandidateFromBody reads a preview/result payload without trusting it.
func layoutCandidateFromBody(body map[string]any) any {
	var candidate any
	for _, key := range []string{"layout", "result", "preview"} {
		if value, present := body[key]; present && value != nil {
			candidate = value
			break
		}
	}
	mapping, ok := layoutMapping(candidate)
	if !ok {
		return candidate
	}
	// Responses from this API wrap stored rows as {layout: row, ...}.
	if _, wrapped := mapping["layout"].(map[string]any); wrapped &&
		layoutAliasPresent(mapping, "source", "applied", "restored", "layout_revision") {
		return mapping["layout"]
	}
	if nested, ok := mapping["preview"].(map[string]any); ok {
		return nested
	}
	return candidate
}

// layoutEffectiveBody merges the controls a preview carried into an apply call.
func layoutEffectiveBody(body map[string]any, candidate any) map[string]any {
	effective := layoutCopy(body)
	mapping, ok := layoutMapping(candidate)
	if !ok {
		return effective
	}
	for _, alias := range [][2]string{
		{"layout_policy", "policy"},
		{"manual_breaks", "manual_breaks"},
		{"locked_ranges", "locked_ranges"},
		{"language_mode", "language_mode"},
		{"layout_context", "layout_context"},
	} {
		if effective[alias[1]] == nil && mapping[alias[0]] != nil {
			effective[alias[1]] = mapping[alias[0]]
		}
	}
	return effective
}

// layoutConflictResponse writes the 409 a stale preview or layout produces.
func (s *Server) layoutConflictResponse(w http.ResponseWriter, result map[string]any, message string) {
	payload := map[string]any{"error": message}
	for key, value := range result {
		payload[key] = value
	}
	writeJSON(w, http.StatusConflict, payload)
}

// layoutLanguageMode is _layout_language_mode: the first stored mode wins.
func layoutLanguageMode(layout any) string {
	mapping, ok := layoutMapping(layout)
	if !ok {
		return "bilingual"
	}
	candidates := []any{mapping["language_mode"]}
	if context, ok := layoutMapping(mapping["layout_context"]); ok {
		candidates = append(candidates, context["language_mode"])
	}
	if payload, ok := layoutMapping(mapping["layout_json"]); ok {
		candidates = append(candidates, payload["language_mode"])
	}
	if nested, ok := layoutMapping(mapping["layout"]); ok {
		candidates = append(candidates, nested["language_mode"])
	}
	for _, value := range candidates {
		if value != nil {
			return textlayout.NormalizeLanguageMode(value).Mode
		}
	}
	return "bilingual"
}

// explicitCaptionLanguage validates a scalar output-language override.
func explicitCaptionLanguage(value any) (*string, error) {
	if value == nil {
		return nil, nil
	}
	if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
		return nil, nil
	}
	mode := textlayout.NormalizeLanguageMode(value).Mode
	var raw any = value
	if mapping, ok := layoutMapping(value); ok {
		raw = firstPresentLayoutValue(mapping, "mode", "language_mode")
	}
	normalised := strings.ToLower(strings.TrimSpace(textValue(raw)))
	if !embedLanguages[normalised] {
		return nil, validationError(messageLayoutLanguage)
	}
	return &mode, nil
}

// resolveEffectiveLanguageMode is _resolve_effective_language_mode: explicit ->
// selected layout -> active layout -> bilingual.
func (s *Server) resolveEffectiveLanguageMode(ctx context.Context, videoID, owner string,
	explicit any, layout any) (string, error) {
	requested, err := explicitCaptionLanguage(explicit)
	if err != nil {
		return "", err
	}
	if requested != nil {
		return *requested, nil
	}
	if layout != nil {
		return layoutLanguageMode(layout), nil
	}
	active, err := s.store.GetActiveSubtitleLayout(ctx, videoID, &owner)
	if err != nil {
		return "", err
	}
	if active == nil {
		return "bilingual", nil
	}
	// A stale active layout is not an output default; an explicit selection
	// reports the conflict through the apply route instead.
	current, err := s.store.SubtitleLayoutCurrent(ctx, videoID, &owner, active)
	if err != nil || current == nil {
		return "bilingual", nil
	}
	return layoutLanguageMode(current), nil
}

// apiSubtitleLayouts serves GET /api/videos/{id}/subtitle-layouts[/active].
func (s *Server) apiSubtitleLayouts(w http.ResponseWriter, r *http.Request, videoID string, activeOnly bool) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	ctx := r.Context()
	revision, err := s.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	contentHash, err := s.store.SubtitleContentHash(ctx, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	active, err := s.store.GetActiveSubtitleLayout(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	payload := map[string]any{
		"current_revision": revision,
		"content_hash":     contentHash,
		"active":           layoutAPIResponse(active),
	}
	if !activeOnly {
		rows, err := s.store.ListSubtitleLayouts(ctx, videoID, &owner, false, nil)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		layouts := make([]any, 0, len(rows))
		for _, row := range rows {
			layouts = append(layouts, layoutAPIResponse(row))
		}
		payload["layouts"] = layouts
	}
	writeJSON(w, http.StatusOK, payload)
}

// apiSubtitleLayoutHistory serves the raw GET /api/videos/{id}/subtitle-layout
// rows the older client reads.
func (s *Server) apiSubtitleLayoutHistory(w http.ResponseWriter, r *http.Request, videoID, action string) {
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	ctx := r.Context()
	if action == "active" {
		layout, err := s.store.GetActiveSubtitleLayout(ctx, videoID, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"layout": layout})
		return
	}
	rows, err := s.store.ListSubtitleLayouts(ctx, videoID, &owner, false, nil)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	layouts := make([]any, 0, len(rows))
	for _, row := range rows {
		layouts = append(layouts, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"layouts": layouts})
}

// layoutFailure reports a layout store or validation failure.
func (s *Server) layoutFailure(w http.ResponseWriter, err error) {
	var validation validationError
	if errors.As(err, &validation) {
		s.writeError(w, http.StatusBadRequest, validation.Error())
		return
	}
	s.storeFailure(w, err)
}

// apiSubtitleLayoutPreview serves POST /api/videos/{id}/subtitle-layouts/preview.
func (s *Server) apiSubtitleLayoutPreview(w http.ResponseWriter, r *http.Request, videoID string) {
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	ctx := r.Context()
	revision, err := s.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	contentHash, err := s.store.SubtitleContentHash(ctx, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	expectedRevision, expectedHash, err := layoutExpectedValues(body, nil)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	conflict := func(reason string) {
		s.layoutConflictResponse(w, map[string]any{
			"conflict":              true,
			"reason":                reason,
			"current_revision":      revision,
			"current_content_hash":  contentHash,
			"expected_revision":     expectedRevision,
			"expected_content_hash": expectedHash,
		}, messageLayoutConflict)
	}
	if expectedRevision != nil && *expectedRevision != revision {
		conflict("subtitle_revision")
		return
	}
	if expectedHash != nil && *expectedHash != contentHash {
		conflict("content_hash")
		return
	}
	effective := layoutCopy(body)
	if effective["language_mode"] == nil {
		mode, err := s.resolveEffectiveLanguageMode(ctx, videoID, owner, nil, nil)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		effective["language_mode"] = mode
	}
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	selected, _, err := selectedLiveLayoutSegments(segments, effective, nil)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	collection, err := s.layoutCollection(videoID, selected, effective, revision, contentHash)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	layouts, _ := collection["layouts"].([]any)
	source := make([]any, 0, len(layouts))
	translated := make([]any, 0, len(layouts))
	sourceLines := make([]any, 0, len(layouts))
	translatedLines := make([]any, 0, len(layouts))
	sourceBreaks := make([]any, 0, len(layouts))
	translatedBreaks := make([]any, 0, len(layouts))
	for _, item := range layouts {
		mapping, ok := layoutMapping(item)
		if !ok {
			mapping = map[string]any{}
		}
		source = append(source, mapping["source"])
		translated = append(translated, mapping["translated"])
		sourceLines = append(sourceLines, firstNonNilLayoutValue(mapping["source_lines"], []any{}))
		translatedLines = append(translatedLines, firstNonNilLayoutValue(mapping["translated_lines"], []any{}))
		sourceBreaks = append(sourceBreaks, firstNonNilLayoutValue(mapping["source_breaks"], []any{}))
		translatedBreaks = append(translatedBreaks, firstNonNilLayoutValue(mapping["translated_breaks"], []any{}))
	}
	payload := map[string]any{
		"preview":                collection,
		"layout":                 collection,
		"layouts":                collection["layouts"],
		"current_revision":       revision,
		"base_subtitle_revision": revision,
		"content_hash":           contentHash,
		"policy_version":         collection["policy_version"],
		"source":                 source,
		"translated":             translated,
		"source_lines":           sourceLines,
		"translated_lines":       translatedLines,
		"source_breaks":          sourceBreaks,
		"translated_breaks":      translatedBreaks,
		"language_mode":          collection["language_mode"],
		"warnings":               collection["warnings"],
		"reasons":                collection["reasons"],
		"content_preserved":      true,
		"timing_preserved":       true,
	}
	writeJSON(w, http.StatusOK, payload)
}

// layoutReference reads the saved-layout reference out of an apply/restore body.
func layoutReference(body map[string]any) (*string, *int64, error) {
	var layoutID *string
	if value, present := body["layout_id"]; present && value != nil {
		text := textValue(value)
		layoutID = &text
	}
	var layoutRevision *int64
	if value, present := body["layout_revision"]; present && value != nil {
		parsed, ok := layoutIntValue(value)
		if !ok {
			return nil, nil, validationError("layout_revision 必須是整數。")
		}
		layoutRevision = &parsed
	}
	return layoutID, layoutRevision, nil
}

// apiSubtitleLayoutApply serves POST /api/videos/{id}/subtitle-layouts/apply.
func (s *Server) apiSubtitleLayoutApply(w http.ResponseWriter, r *http.Request, videoID string) {
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	ctx := r.Context()
	layoutID, layoutRevision, err := layoutReference(body)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	candidate := layoutCandidateFromBody(body)
	if layoutID == nil && layoutRevision == nil {
		// A stored row can be sent back directly, but an arbitrary result still
		// gets recomputed from the live rows below.
		if mapping, ok := layoutMapping(candidate); ok && layoutTruthy(mapping["id"]) && layoutTruthy(mapping["layout_json"]) {
			text := textValue(mapping["id"])
			layoutID = &text
		}
	}
	if layoutID != nil || layoutRevision != nil {
		expectedRevision, expectedHash, err := layoutExpectedValues(body, candidate)
		if err != nil {
			s.layoutFailure(w, err)
			return
		}
		result, err := s.store.ApplySubtitleLayout(ctx, videoID, store.LayoutApplyOptions{
			Owner:                &owner,
			LayoutID:             layoutID,
			LayoutRevision:       layoutRevision,
			BaseSubtitleRevision: expectedRevision,
			ContentHash:          expectedHash,
			Deduplicate:          true,
		})
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		if result == nil {
			s.writeError(w, http.StatusNotFound, messageLayoutNotFound)
			return
		}
		if layoutTruthy(result["conflict"]) {
			s.layoutConflictResponse(w, result, messageLayoutConflict)
			return
		}
		applied := true
		writeJSON(w, http.StatusOK, layoutResponse(result, "saved", &applied, nil))
		return
	}
	effective := layoutEffectiveBody(body, candidate)
	if effective["language_mode"] == nil {
		mode, err := s.resolveEffectiveLanguageMode(ctx, videoID, owner, nil, nil)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		effective["language_mode"] = mode
	}
	expectedRevision, expectedHash, err := layoutExpectedValues(body, candidate)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	revision, err := s.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	contentHash, err := s.store.SubtitleContentHash(ctx, videoID)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	// Generate again at apply time. Preview lines, source text and timing are
	// never trusted as persisted data; only controls and cue identities are
	// accepted from the request.
	segments, err := s.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	selected, _, err := selectedLiveLayoutSegments(segments, effective, candidate)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	collection, err := s.layoutCollection(videoID, selected, effective, revision, contentHash)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	manualBreaks, lockedRanges := layoutStoreControls(effective)
	baseRevision := revision
	if expectedRevision != nil {
		baseRevision = *expectedRevision
	}
	hash := contentHash
	if expectedHash != nil {
		hash = *expectedHash
	}
	policyVersion := textlayout.PolicyVersion
	result, err := s.store.ApplySubtitleLayout(ctx, videoID, store.LayoutApplyOptions{
		Owner:                &owner,
		Layout:               collection,
		BaseSubtitleRevision: &baseRevision,
		ContentHash:          &hash,
		Policy:               collection["layout_policy"],
		PolicyVersion:        &policyVersion,
		ManualBreaks:         manualBreaks,
		LockedRanges:         lockedRanges,
		Warnings:             layoutListOf(collection["warnings"]),
		Reasons:              layoutListOf(collection["reasons"]),
		LayoutContext: map[string]any{
			"language_mode":        effective["language_mode"],
			"selected_segment_ids": collection["selected_segment_ids"],
			"selected_ordinals":    collection["selected_ordinals"],
		},
		Deduplicate: true,
	})
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if result == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	if layoutTruthy(result["conflict"]) {
		s.layoutConflictResponse(w, result, messageLayoutConflict)
		return
	}
	applied := true
	writeJSON(w, http.StatusOK, layoutResponse(result, "live", &applied, nil))
}

// apiSubtitleLayoutRestore serves POST /api/videos/{id}/subtitle-layouts/restore.
func (s *Server) apiSubtitleLayoutRestore(w http.ResponseWriter, r *http.Request, videoID string) {
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	owner, ok := s.videoOwner(w, r, videoID)
	if !ok {
		return
	}
	layoutID, layoutRevision, err := layoutReference(body)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	if layoutID == nil && layoutRevision == nil {
		s.writeError(w, http.StatusBadRequest, messageLayoutIDRequired)
		return
	}
	expectedRevision, expectedHash, err := layoutExpectedValues(body, nil)
	if err != nil {
		s.layoutFailure(w, err)
		return
	}
	result, err := s.store.RestoreSubtitleLayout(r.Context(), videoID, store.LayoutRestoreOptions{
		Owner:                &owner,
		LayoutID:             layoutID,
		LayoutRevision:       layoutRevision,
		BaseSubtitleRevision: expectedRevision,
		ContentHash:          expectedHash,
	})
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if result == nil {
		s.writeError(w, http.StatusNotFound, messageLayoutNotFound)
		return
	}
	if layoutTruthy(result["conflict"]) {
		s.layoutConflictResponse(w, result, messageLayoutRestoreStale)
		return
	}
	s.recountProofreading(r.Context(), videoID, owner)
	restored := true
	writeJSON(w, http.StatusOK, layoutResponse(result, "restore", nil, &restored))
}

// layoutRouteAction dispatches the shared preview/apply/restore entry points.
func (s *Server) layoutRouteAction(w http.ResponseWriter, r *http.Request, videoID, action string) {
	switch action {
	case "preview":
		s.apiSubtitleLayoutPreview(w, r, videoID)
	case "apply":
		s.apiSubtitleLayoutApply(w, r, videoID)
	default:
		s.apiSubtitleLayoutRestore(w, r, videoID)
	}
}
