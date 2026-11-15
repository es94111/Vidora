package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/textlayout"
)

// Subtitle layouts are a presentation-only revision of the live subtitles.
//
// A layout records how the current cues should be line-broken and never rewrites
// transcript_segments, so every row is keyed by the subtitle revision it was
// built from plus a hash of the exact words. That pair is what lets a stale
// layout be rejected before it is applied to different subtitles.
//
// Ported from vidora/store.py: the `_layout_*` helpers plus
// save/get/list/apply/restore_subtitle_layout.

// layoutColumnFallbacks are the JSON columns a layout row carries, with the
// value each one falls back to when the stored text cannot be parsed.
var layoutColumnFallbacks = []struct {
	column   string
	fallback any
}{
	{"layout_policy", map[string]any{}},
	{"manual_breaks", []any{}},
	{"locked_ranges", []any{}},
	{"warnings", []any{}},
	{"reasons", []any{}},
	{"layout_context", map[string]any{}},
	{"source_lines", []any{}},
	{"translated_lines", []any{}},
	{"source_breaks", []any{}},
	{"translated_breaks", []any{}},
	{"layout_json", map[string]any{}},
}

// layoutCollectionKeys are the aliases a persisted payload may wrap its cues
// in; a candidate list is never mistaken for nested language data.
var layoutCollectionKeys = []string{"layouts", "layout_results", "results", "cues", "segments", "items"}

// layoutPayload is the normalised shape every layout entry point validates and
// persists: the rendered layout plus the policy and overrides behind it.
type layoutPayload struct {
	Layout        map[string]any
	Policy        any
	ManualBreaks  any
	LockedRanges  any
	Warnings      []any
	Reasons       []any
	LayoutContext map[string]any
}

// layoutRef is one cue selector: a cue id and/or an ordinal.
type layoutRef struct {
	ID         any
	HasID      bool
	Ordinal    any
	HasOrdinal bool
}

// LayoutSaveOptions carries the caller's controls and optimistic-concurrency
// guards. Activate and Deduplicate both default to the Python keyword default
// of true, so callers that want the default behaviour must set them.
type LayoutSaveOptions struct {
	Owner                *string
	BaseSubtitleRevision *int64
	ContentHash          *string
	Policy               any
	PolicyVersion        *string
	ManualBreaks         any
	LockedRanges         any
	Warnings             []any
	Reasons              []any
	LayoutContext        map[string]any
	Activate             bool
	Deduplicate          bool
	RestoredFrom         *string
}

// LayoutApplyOptions applies a preview layout or activates a saved one.
type LayoutApplyOptions struct {
	Owner                *string
	Layout               map[string]any
	LayoutID             *string
	LayoutRevision       *int64
	BaseSubtitleRevision *int64
	ContentHash          *string
	Policy               any
	PolicyVersion        *string
	ManualBreaks         any
	LockedRanges         any
	Warnings             []any
	Reasons              []any
	LayoutContext        map[string]any
	Deduplicate          bool
}

// LayoutRestoreOptions restores a saved layout as a new revision.
type LayoutRestoreOptions struct {
	Owner                *string
	LayoutID             *string
	LayoutRevision       *int64
	BaseSubtitleRevision *int64
	ContentHash          *string
}

// layoutCompareValues is the ordered set of JSON columns a persisted row must
// match to be reused by the dedupe pass.
type layoutCompareValues struct {
	fields []layoutCompareField
}

type layoutCompareField struct {
	column string
	value  string
}

// column returns the value the dedupe query filters on.
func (values layoutCompareValues) column(name string) string {
	for _, field := range values.fields {
		if field.column == name {
			return field.value
		}
	}
	return ""
}

// pyTruthy reproduces Python's truthiness for the values that reach layout
// payloads: empty lists and empty mappings are false, non-empty ones are true.
func pyTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case []string:
		return len(typed) > 0
	case []int:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	default:
		return true
	}
}

// jsonSafe mirrors store._json_safe for the values a layout payload can hold.
func jsonSafe(value any) any {
	switch typed := value.(type) {
	case nil, bool, string, int, int64, float64, json.Number:
		return typed
	case []any:
		safe := make([]any, 0, len(typed))
		for _, item := range typed {
			safe = append(safe, jsonSafe(item))
		}
		return safe
	case []string:
		safe := make([]any, 0, len(typed))
		for _, item := range typed {
			safe = append(safe, item)
		}
		return safe
	case []int:
		safe := make([]any, 0, len(typed))
		for _, item := range typed {
			safe = append(safe, item)
		}
		return safe
	case []int64:
		safe := make([]any, 0, len(typed))
		for _, item := range typed {
			safe = append(safe, item)
		}
		return safe
	case map[string]any:
		safe := make(map[string]any, len(typed))
		for key, item := range typed {
			safe[key] = jsonSafe(item)
		}
		return safe
	default:
		if provider, ok := value.(interface{ AsDict() map[string]any }); ok {
			return jsonSafe(provider.AsDict())
		}
		return textOf(value)
	}
}

// canonicalJSON renders a payload like json.dumps(_json_safe(value),
// ensure_ascii=False, sort_keys=True, separators=(",", ":")). Go already sorts
// map keys, so only HTML escaping and the trailing newline need undoing.
func canonicalJSON(value any) string {
	var builder strings.Builder
	encoder := json.NewEncoder(&builder)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(jsonSafe(value)); err != nil {
		return "null"
	}
	return strings.TrimSuffix(builder.String(), "\n")
}

// layoutKey renders a cue id or ordinal the way str() would, so a JSON string
// and a SQLite integer for the same cue compare equal.
func layoutKey(value any) string {
	if parsed, err := layoutInt(value, ""); err == nil {
		return strconv.FormatInt(parsed, 10)
	}
	return textOf(value)
}

// layoutInt mirrors store._layout_int: booleans and fractions are rejected.
func layoutInt(value any, field string) (int64, error) {
	reject := func() (int64, error) {
		if field == "" {
			return 0, validationf("值必須是整數。")
		}
		return 0, validationf("%s 必須是整數。", field)
	}
	switch typed := value.(type) {
	case nil:
		return reject()
	case bool:
		return reject()
	case int64:
		return typed, nil
	case int:
		return int64(typed), nil
	case float64:
		parsed := int64(typed)
		if float64(parsed) != typed {
			return reject()
		}
		return parsed, nil
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return reject()
		}
		return parsed, nil
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return reject()
		}
		return parsed, nil
	default:
		return reject()
	}
}

// asMappingView returns value as a mapping when it is one.
func asMappingView(value any) (map[string]any, bool) {
	mapping, ok := value.(map[string]any)
	return mapping, ok
}

// asListValue returns value as a list when it is one.
func asListValue(value any) ([]any, bool) {
	listed, ok := value.([]any)
	return listed, ok
}

// anyList coerces a decoded value into a list of JSON values.
func anyList(value any) []any {
	if listed, ok := value.([]any); ok {
		return listed
	}
	return []any{}
}

// anyMapping coerces a decoded value into a mapping.
func anyMapping(value any) map[string]any {
	if mapping, ok := value.(map[string]any); ok {
		return mapping
	}
	return map[string]any{}
}

// copyMapping copies a mapping so filling in defaults never mutates a caller.
func copyMapping(value map[string]any) map[string]any {
	copied := make(map[string]any, len(value))
	for key, item := range value {
		copied[key] = item
	}
	return copied
}

// stringValues flattens a JSON list into text values.
func stringValues(value any) []string {
	listed, ok := value.([]any)
	if !ok {
		if texts, ok := value.([]string); ok {
			return texts
		}
		return nil
	}
	texts := make([]string, 0, len(listed))
	for _, item := range listed {
		texts = append(texts, textOf(item))
	}
	return texts
}

// intValues flattens a JSON list into integers, dropping anything unparsable.
func intValues(value any) []int {
	listed, ok := value.([]any)
	if !ok {
		if numbers, ok := value.([]int); ok {
			return numbers
		}
		return nil
	}
	numbers := make([]int, 0, len(listed))
	for _, item := range listed {
		parsed, err := layoutInt(item, "")
		if err != nil {
			return nil
		}
		numbers = append(numbers, int(parsed))
	}
	return numbers
}

// int64Values converts parsed breaks for comparison.
func int64Values(numbers []int) []int64 {
	converted := make([]int64, 0, len(numbers))
	for _, item := range numbers {
		converted = append(converted, int64(item))
	}
	return converted
}

// ---------------------------------------------------------------------------
// Content hashes
// ---------------------------------------------------------------------------

// subtitleSnapshotQuery is the ordered cue snapshot both hashes are built from.
const subtitleSnapshotQuery = "SELECT id, ordinal, start_ms, end_ms, source_text, translated_text " +
	"FROM transcript_segments WHERE video_id = ? ORDER BY ordinal, id"

// rowQuerier is the piece of *sql.DB / *sql.Tx the snapshot reads need.
type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// readSubtitleSnapshot returns the canonical cue snapshot used for hashing.
func readSubtitleSnapshot(ctx context.Context, db rowQuerier, videoID string, includeIdentity bool) ([]any, error) {
	rows, err := db.QueryContext(ctx, subtitleSnapshotQuery, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	snapshot := make([]any, 0, 8)
	for rows.Next() {
		var id, ordinal, startMS, endMS int64
		var sourceText, translatedText sql.NullString
		if err := rows.Scan(&id, &ordinal, &startMS, &endMS, &sourceText, &translatedText); err != nil {
			return nil, err
		}
		cue := map[string]any{
			"ordinal":         ordinal,
			"start_ms":        startMS,
			"end_ms":          endMS,
			"source_text":     sourceText.String,
			"translated_text": translatedText.String,
		}
		if includeIdentity {
			cue["cue_id"] = id
		}
		snapshot = append(snapshot, cue)
	}
	return snapshot, rows.Err()
}

// subtitleContentHash is store._subtitle_content_hash.
func subtitleContentHash(ctx context.Context, db rowQuerier, videoID string, includeIdentity bool) (string, error) {
	snapshot, err := readSubtitleSnapshot(ctx, db, videoID, includeIdentity)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(canonicalJSON(snapshot)))
	return hex.EncodeToString(sum[:]), nil
}

// SubtitleContentHash returns the hash of the video's current subtitles.
func (s *Store) SubtitleContentHash(ctx context.Context, videoID string) (string, error) {
	return subtitleContentHash(ctx, s.db, videoID, true)
}

// SubtitleLayoutHashMatches reports whether a saved layout still describes the
// live subtitles. A hash that only matches the pre-1.8.2 text-only form is
// accepted just when the layout can be rebuilt, including its saved identities.
func (s *Store) SubtitleLayoutHashMatches(ctx context.Context, videoID string, layout map[string]any) (bool, error) {
	expected := textOf(layout["content_hash"])
	current, err := subtitleContentHash(ctx, s.db, videoID, true)
	if err != nil {
		return false, err
	}
	if expected == current {
		return true, nil
	}
	legacy, err := subtitleContentHash(ctx, s.db, videoID, false)
	if err != nil {
		return false, err
	}
	if expected != legacy {
		return false, nil
	}
	matches := false
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		if err := validateSubtitleLayoutPayload(ctx, tx, videoID, layoutRowPayload(layout), true); err != nil {
			// Any replay failure means "not matching", never a failed request.
			return nil
		}
		matches = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return matches, nil
}

// readTx runs fn in a transaction that is always rolled back.
func (s *Store) readTx(ctx context.Context, fn func(*sql.Tx) error) error {
	transaction, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = transaction.Rollback() }()
	return fn(transaction)
}

// SubtitleLayoutCurrent rejects a saved layout whose revision or hash is stale,
// returning nil when the layout still matches the live subtitles.
func (s *Store) SubtitleLayoutCurrent(ctx context.Context, videoID string, owner *string, layout map[string]any) (map[string]any, error) {
	if layout == nil {
		return nil, nil
	}
	expectedRevision, err := layoutInt(layout["base_subtitle_revision"], "")
	if err != nil {
		return nil, nil
	}
	if textOf(layout["content_hash"]) == "" {
		return nil, nil
	}
	current, err := s.SubtitleRevision(ctx, videoID, owner)
	if err != nil {
		if err == ErrNotFound {
			return nil, nil
		}
		return nil, err
	}
	if current != expectedRevision {
		return nil, nil
	}
	matches, err := s.SubtitleLayoutHashMatches(ctx, videoID, layout)
	if err != nil {
		return nil, err
	}
	if !matches {
		return nil, nil
	}
	return layout, nil
}

// ---------------------------------------------------------------------------
// Row decoding
// ---------------------------------------------------------------------------

// decodeLayoutRow turns a subtitle_layouts row into the shape the API returns.
func decodeLayoutRow(row map[string]any) map[string]any {
	if row == nil {
		return nil
	}
	layout := make(map[string]any, len(row))
	for key, value := range row {
		layout[key] = value
	}
	for _, column := range layoutColumnFallbacks {
		layout[column.column] = jsonLoads(layout[column.column], column.fallback)
	}
	layout["active"] = pyTruthy(layout["active"]) || layout["active"] == int64(1)
	layout["layout_revision"] = toInt(layout["layout_revision"])
	layout["base_subtitle_revision"] = toInt(layout["base_subtitle_revision"])
	return layout
}

// layoutRowPayload rebuilds the payload a stored row represents.
func layoutRowPayload(row map[string]any) *layoutPayload {
	decoded := func(key string, fallback any) any {
		value := row[key]
		switch value.(type) {
		case map[string]any, []any:
			return value
		}
		return jsonLoads(value, fallback)
	}
	return layoutPayloadFor(
		anyMapping(decoded("layout_json", map[string]any{})),
		decoded("layout_policy", map[string]any{}),
		decoded("manual_breaks", []any{}),
		decoded("locked_ranges", []any{}),
		anyList(decoded("warnings", []any{})),
		anyList(decoded("reasons", []any{})),
		anyMapping(decoded("layout_context", map[string]any{})),
	)
}

// queryLayoutRow reads one row by id.
func queryLayoutRow(ctx context.Context, tx *sql.Tx, id string) (map[string]any, error) {
	var found map[string]any
	var err error
	rows, queryErr := tx.QueryContext(ctx,
		"SELECT * FROM subtitle_layouts WHERE id = ?", id)
	if queryErr != nil {
		return nil, queryErr
	}
	defer rows.Close()
	for rows.Next() {
		found, err = rowMap(rows)
		if err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, ErrNotFound
	}
	return decodeLayoutRow(found), nil
}

// queryLayoutRows reads every row matching a statement.
func queryLayoutRows(ctx context.Context, tx *sql.Tx, statement string, args ...any) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make([]map[string]any, 0, 4)
	for rows.Next() {
		row, err := rowMap(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, decodeLayoutRow(row))
	}
	return found, rows.Err()
}

// selectSubtitleLayout picks one saved layout by id, revision or active flag.
func selectSubtitleLayout(ctx context.Context, tx *sql.Tx, videoID, owner string, layoutID *string, layoutRevision *int64, active bool) (map[string]any, error) {
	clauses := []string{"video_id = ?", "owner = ?"}
	params := []any{videoID, owner}
	ordered := false
	switch {
	case layoutID != nil:
		clauses = append(clauses, "id = ?")
		params = append(params, *layoutID)
	case layoutRevision != nil:
		clauses = append(clauses, "layout_revision = ?")
		params = append(params, *layoutRevision)
	case active:
		clauses = append(clauses, "active = 1")
	default:
		ordered = true
	}
	statement := "SELECT * FROM subtitle_layouts WHERE " + strings.Join(clauses, " AND ")
	if ordered {
		statement += " ORDER BY layout_revision DESC LIMIT 1"
	}
	rows, err := queryLayoutRows(ctx, tx, statement, params...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

// setActiveSubtitleLayout makes one layout the active one for its video.
func setActiveSubtitleLayout(tx *sql.Tx, videoID, layoutID, now string) error {
	if _, err := tx.Exec(
		"UPDATE subtitle_layouts SET active = 0, updated_at = ? WHERE video_id = ? AND active = 1",
		now, videoID); err != nil {
		return err
	}
	_, err := tx.Exec(
		"UPDATE subtitle_layouts SET active = 1, updated_at = ? WHERE id = ? AND video_id = ?",
		now, layoutID, videoID)
	return err
}

// ---------------------------------------------------------------------------
// Payload construction
// ---------------------------------------------------------------------------

// layoutPayloadFor normalises a layout mapping into a payload.
func layoutPayloadFor(layout map[string]any, policy, manualBreaks, lockedRanges any, warnings, reasons []any, layoutContext map[string]any) *layoutPayload {
	payload := copyMapping(layout)
	defaultLines := func(key, parent, nested string) {
		if _, present := payload[key]; present {
			return
		}
		detail := anyMapping(payload[parent])
		value := detail[nested]
		if value == nil {
			payload[key] = []any{}
			return
		}
		payload[key] = value
	}
	defaultLines("source_lines", "source", "lines")
	defaultLines("translated_lines", "translated", "lines")
	defaultLines("source_breaks", "source", "grapheme_breaks")
	defaultLines("translated_breaks", "translated", "grapheme_breaks")

	chosenWarnings := warnings
	if chosenWarnings == nil {
		chosenWarnings = anyList(payload["warnings"])
	}
	payload["warnings"] = chosenWarnings
	version := textOf(payload["policy_version"])
	if version == "" {
		version = textlayout.PolicyVersion
	}
	payload["policy_version"] = version

	inferred := payload["layout_policy"]
	if inferred == nil {
		inferred = map[string]any{}
	}
	if policy == nil {
		policy = inferred
	}
	if manualBreaks == nil {
		manualBreaks = payload["manual_breaks"]
		if manualBreaks == nil {
			manualBreaks = []any{}
		}
	}
	if lockedRanges == nil {
		lockedRanges = payload["locked_ranges"]
		if lockedRanges == nil {
			lockedRanges = []any{}
		}
	}
	if reasons == nil {
		reasons = anyList(payload["reasons"])
	}
	if layoutContext == nil {
		layoutContext = anyMapping(payload["layout_context"])
	}
	return &layoutPayload{
		Layout:        payload,
		Policy:        policy,
		ManualBreaks:  manualBreaks,
		LockedRanges:  lockedRanges,
		Warnings:      chosenWarnings,
		Reasons:       reasons,
		LayoutContext: layoutContext,
	}
}

// layoutCandidateItems splits a payload into its cue items.
func layoutCandidateItems(data map[string]any) ([]any, bool, error) {
	if data == nil {
		return nil, false, validationf("layout 必須是 JSON 物件。")
	}
	for _, key := range layoutCollectionKeys {
		if listed, ok := data[key].([]any); ok {
			return listed, true, nil
		}
	}
	return []any{data}, false, nil
}

// layoutItemMapping unwraps one cue item, refusing nested layout_json.
func layoutItemMapping(item any) (map[string]any, error) {
	mapping, ok := item.(map[string]any)
	if !ok {
		return nil, validationf("字幕排版項目必須是 JSON 物件。")
	}
	if _, present := mapping["layout_json"]; present {
		return nil, validationf("字幕排版項目不可包含另一份 layout_json。")
	}
	if nested, ok := mapping["layout"].(map[string]any); ok {
		if !anyKeyPresent(mapping, "cue_id", "id", "ordinal", "source_text", "translated_text",
			"source_lines", "translated_lines", "source", "translated") {
			return nested, nil
		}
	}
	return mapping, nil
}

// anyKeyPresent reports whether any of the keys is present.
func anyKeyPresent(mapping map[string]any, keys ...string) bool {
	for _, key := range keys {
		if _, present := mapping[key]; present {
			return true
		}
	}
	return false
}

// layoutValue reads a key, distinguishing "absent" from a stored null.
func layoutValue(item map[string]any, key string) (any, bool) {
	value, present := item[key]
	return value, present
}

// layoutLanguageValue reads "<language>_<key>" or the nested language detail.
func layoutLanguageValue(item map[string]any, language, key string) (any, bool) {
	if value, present := layoutValue(item, language+"_"+key); present {
		return value, true
	}
	if detail, ok := item[language].(map[string]any); ok {
		if value, present := detail[key]; present {
			return value, true
		}
	}
	return nil, false
}

// layoutIdentity reads the cue selector an item carries.
func layoutIdentity(item map[string]any) (layoutRef, error) {
	cueID, hasCueID := layoutValue(item, "cue_id")
	itemID, hasItemID := layoutValue(item, "id")
	if hasCueID && hasItemID && cueID != nil && itemID != nil && textOf(cueID) != textOf(itemID) {
		return layoutRef{}, validationf("字幕排版項目的 cue id 不一致。")
	}
	ref := layoutRef{Ordinal: nil, HasOrdinal: false}
	if hasCueID {
		ref.ID, ref.HasID = cueID, true
	} else if hasItemID {
		ref.ID, ref.HasID = itemID, true
	}
	if ordinal, present := layoutValue(item, "ordinal"); present {
		ref.Ordinal, ref.HasOrdinal = ordinal, true
	}
	return ref, nil
}

// layoutControlForSegment selects one per-cue manual-break or locked-range
// control, never treating cue text as a control.
func layoutControlForSegment(value any, segment map[string]any, index int) any {
	if value == nil {
		return nil
	}
	mapping, ok := value.(map[string]any)
	if !ok {
		return value
	}
	if anyKeyPresent(mapping, "start", "end") {
		return []any{copyMapping(mapping)}
	}
	if anyKeyPresent(mapping, "source", "translated", "all", "default", "*") {
		return mapping
	}
	for _, candidate := range []any{segment["id"], segment["ordinal"], int64(index)} {
		if candidate == nil {
			continue
		}
		if nested, present := mapping[layoutKey(candidate)]; present {
			return nested
		}
	}
	for _, key := range []string{"default", "all", "*"} {
		if nested, present := mapping[key]; present {
			return nested
		}
	}
	return nil
}

// layoutNestedControl reads a per-language control with the Python fallbacks.
func layoutNestedControl(mapping map[string]any, language string) any {
	if value, present := mapping[language]; present {
		return value
	}
	for _, key := range []string{"all", "default", "*"} {
		if value, present := mapping[key]; present {
			return value
		}
	}
	return nil
}

// layoutOptionsForValidation rebuilds the controls a stored item was rendered
// with, so the row can be replayed against the live cues.
func layoutOptionsForValidation(payload *layoutPayload, data map[string]any, segment map[string]any, index int, item map[string]any) (textlayout.SubtitleOptions, error) {
	options := textlayout.SubtitleOptions{}
	manualSource := payload.ManualBreaks
	if !pyTruthy(manualSource) {
		manualSource = item["manual_breaks"]
	}
	manual := layoutControlForSegment(manualSource, segment, index)
	lockedSource := payload.LockedRanges
	if !pyTruthy(lockedSource) {
		lockedSource = item["locked_ranges"]
	}
	locked := layoutControlForSegment(lockedSource, segment, index)

	protection, ok := item["layout_options"].(map[string]any)
	if !pyTruthy(item["layout_options"]) {
		protection, ok = map[string]any{}, true
	}
	if !ok {
		return options, validationf("layout_options 必須是 JSON 物件。")
	}
	for _, field := range []struct {
		key    string
		target *[]string
	}{
		{"source_protected_terms", &options.SourceProtectedTerms},
		{"translated_protected_terms", &options.TranslatedProtectedTerms},
		{"terms", &options.Terms},
		{"phrases", &options.Phrases},
		{"source_names", &options.SourceNames},
		{"translated_names", &options.TranslatedNames},
	} {
		if value, present := protection[field.key]; present {
			*field.target = stringValues(value)
		}
	}
	if mapping, ok := manual.(map[string]any); ok {
		options.SourceManualBreaks = intValues(layoutNestedControl(mapping, "source"))
		options.TranslatedManualBreaks = intValues(layoutNestedControl(mapping, "translated"))
	} else if manual != nil {
		options.ManualBreaks = intValues(manual)
	}
	if mapping, ok := locked.(map[string]any); ok {
		options.SourceLockedRanges = layoutNestedControl(mapping, "source")
		options.TranslatedLockedRanges = layoutNestedControl(mapping, "translated")
	} else if locked != nil {
		options.LockedRanges = locked
	}

	var modes []string
	for _, value := range []any{item["language_mode"], data["language_mode"], payload.LayoutContext["language_mode"]} {
		if value != nil {
			modes = append(modes, textlayout.NormalizeLanguageMode(value).Mode)
		}
	}
	distinct := map[string]bool{}
	for _, mode := range modes {
		distinct[mode] = true
	}
	if len(distinct) > 1 {
		return options, validationf("字幕排版的語言模式不一致。")
	}
	if len(modes) > 0 {
		options.LanguageMode = modes[0]
	} else {
		options.LanguageMode = "bilingual"
	}
	for _, language := range []string{"source", "translated"} {
		detail, ok := item[language].(map[string]any)
		if !ok || !pyTruthy(detail["language"]) {
			continue
		}
		text := textOf(detail["language"])
		if language == "source" {
			options.SourceLanguage = &text
		} else {
			options.TranslatedLanguage = &text
		}
	}
	return options, nil
}

// layoutPolicyForValidation rebuilds the policy a stored item was rendered with.
func layoutPolicyForValidation(payload *layoutPayload, items []any) (*textlayout.LayoutPolicy, error) {
	var mapping map[string]any
	switch typed := payload.Policy.(type) {
	case map[string]any:
		mapping = copyMapping(typed)
	case *textlayout.LayoutPolicy:
		return typed, nil
	case nil:
		mapping = map[string]any{}
	case textlayout.LayoutPolicy:
		copied := typed
		return &copied, nil
	default:
		return nil, validationf("layout policy 必須是 JSON 物件。")
	}
	if len(mapping) == 0 {
		widths := make([]any, 0, len(items)*2)
		for _, raw := range items {
			item, err := layoutItemMapping(raw)
			if err != nil {
				return nil, err
			}
			for _, language := range []string{"source", "translated"} {
				detail, ok := item[language].(map[string]any)
				if !ok {
					continue
				}
				if width := detail["max_width"]; width != nil {
					widths = append(widths, width)
				}
			}
		}
		if len(widths) > 0 {
			uniform := true
			for _, width := range widths[1:] {
				if canonicalJSON(width) != canonicalJSON(widths[0]) {
					uniform = false
					break
				}
			}
			if uniform {
				mapping["max_width"] = widths[0]
			}
		}
	}
	policy, err := textlayout.PolicyFromMapping(mapping)
	if err != nil {
		return nil, validationf("無法重建字幕排版規則：%v", err)
	}
	return &policy, nil
}

// layoutLinesForValidation reads an item's stored display lines.
func layoutLinesForValidation(item map[string]any, language string) ([]string, error) {
	value, present := layoutLanguageValue(item, language, "lines")
	if !present {
		return nil, validationf("字幕排版缺少 %s_lines。", language)
	}
	if _, ok := value.([]any); !ok {
		return nil, validationf("%s_lines 必須是清單。", language)
	}
	return stringValues(value), nil
}

// layoutBreaksForValidation reads an item's stored grapheme breaks.
func layoutBreaksForValidation(item map[string]any, language string) ([]int64, bool, error) {
	value, present := layoutLanguageValue(item, language, "grapheme_breaks")
	if !present {
		value, present = layoutValue(item, language+"_breaks")
	}
	if !present {
		return nil, false, nil
	}
	listed, ok := value.([]any)
	if !ok {
		return nil, false, validationf("%s_breaks 必須是清單。", language)
	}
	breaks := make([]int64, 0, len(listed))
	for _, entry := range listed {
		parsed, err := layoutInt(entry, language+"_breaks")
		if err != nil {
			return nil, false, err
		}
		breaks = append(breaks, parsed)
	}
	return breaks, true, nil
}

// layoutResultLines lists one language's lines from a reconstructed result.
func layoutResultLines(result textlayout.SubtitleLayoutResult, language string) []string {
	if language == "source" {
		return result.Source.Lines
	}
	return result.Translated.Lines
}

// layoutResultBreaks lists one language's grapheme breaks.
func layoutResultBreaks(result textlayout.SubtitleLayoutResult, language string) []int64 {
	if language == "source" {
		return int64Values(result.Source.GraphemeBreaks)
	}
	return int64Values(result.Translated.GraphemeBreaks)
}

// layoutResultDetail renders one language's nested detail like as_dict().
func layoutResultDetail(result textlayout.SubtitleLayoutResult, language string) map[string]any {
	if language == "source" {
		return result.Source.AsDict()
	}
	return result.Translated.AsDict()
}

// sameStrings compares two text slices.
func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

// sameInt64 compares two integer slices.
func sameInt64(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

// layoutValidateItem rejects an item that does not reconstruct its live cue.
func layoutValidateItem(item map[string]any, row map[string]any, result textlayout.SubtitleLayoutResult) error {
	ref, err := layoutIdentity(item)
	if err != nil {
		return err
	}
	if ref.HasID && ref.ID != nil && layoutKey(ref.ID) != layoutKey(row["id"]) {
		return validationf("字幕排版的 cue id 與目前字幕不一致。")
	}
	if ref.HasOrdinal && ref.Ordinal != nil {
		ordinal, err := layoutInt(ref.Ordinal, "ordinal")
		if err != nil {
			return err
		}
		if ordinal != toInt(row["ordinal"]) {
			return validationf("字幕排版的 ordinal 與目前字幕不一致。")
		}
	}
	for _, field := range []struct {
		key    string
		nested string
		isText bool
	}{
		{"source_text", "source", true},
		{"translated_text", "translated", true},
		{"start_ms", "", false},
		{"end_ms", "", false},
	} {
		value, present := layoutValue(item, field.key)
		if !present && field.isText {
			if detail, ok := item[field.nested].(map[string]any); ok {
				if nested, found := detail["text"]; found {
					value, present = nested, true
				}
			}
		}
		if !present {
			return validationf("字幕排版缺少字幕內容或時間。")
		}
		if field.isText {
			if textOf(value) != textOf(row[field.key]) {
				return validationf("字幕排版的字幕內容或時間與目前字幕不一致。")
			}
			continue
		}
		parsed, err := layoutInt(value, field.key)
		if err != nil {
			return err
		}
		if parsed != toInt(row[field.key]) {
			return validationf("字幕排版的字幕內容或時間與目前字幕不一致。")
		}
	}
	for _, language := range []string{"source", "translated"} {
		lines, err := layoutLinesForValidation(item, language)
		if err != nil {
			return err
		}
		if !sameStrings(lines, layoutResultLines(result, language)) {
			return validationf("字幕排版顯示行與目前排版規則不一致。")
		}
		detail := layoutResultDetail(result, language)
		if nested, ok := item[language].(map[string]any); ok {
			for _, key := range []string{"text", "lines", "raw_lines", "grapheme_breaks"} {
				if value, present := nested[key]; present && canonicalJSON(value) != canonicalJSON(detail[key]) {
					return validationf("字幕排版的巢狀語言資料與重建結果不一致。")
				}
			}
		}
		for _, key := range []string{"raw_lines", "grapheme_breaks"} {
			if value, present := item[language+"_"+key]; present && canonicalJSON(value) != canonicalJSON(detail[key]) {
				return validationf("字幕排版的語言資料與重建結果不一致。")
			}
		}
		breaks, present, err := layoutBreaksForValidation(item, language)
		if err != nil {
			return err
		}
		expected := layoutResultBreaks(result, language)
		if present && !sameInt64(breaks, expected) {
			return validationf("字幕排版斷點與目前排版規則不一致。")
		}
		if value, found := item[language+"_breaks"]; found {
			asAny := make([]any, 0, len(expected))
			for _, entry := range expected {
				asAny = append(asAny, entry)
			}
			if canonicalJSON(value) != canonicalJSON(asAny) {
				return validationf("字幕排版斷點與目前排版規則不一致。")
			}
		}
	}
	for _, field := range []struct {
		key      string
		expected bool
	}{
		{"content_preserved", result.ContentPreserved()},
		{"timing_preserved", result.TimingPreserved()},
	} {
		if value, present := item[field.key]; present {
			if pyTruthy(value) != field.expected {
				return validationf("字幕排版未保留字幕內容或時間。")
			}
		}
	}
	return nil
}

// legacyLayoutBreakOptions recovers the per-language breaks a v1.8.1 row lost.
func legacyLayoutBreakOptions(item map[string]any, options textlayout.SubtitleOptions) (textlayout.SubtitleOptions, error) {
	recovered := options
	recovered.ManualBreaks = nil
	for _, language := range []string{"source", "translated"} {
		detail, ok := item[language].(map[string]any)
		if !ok {
			return options, validationf("舊版字幕排版缺少可驗證的原始行或斷點。")
		}
		if _, isList := detail["raw_lines"].([]any); !isList {
			return options, validationf("舊版字幕排版缺少可驗證的原始行或斷點。")
		}
		breaks, present, err := layoutBreaksForValidation(item, language)
		if err != nil {
			return options, err
		}
		if !present {
			return options, validationf("舊版字幕排版缺少可驗證的原始行或斷點。")
		}
		numbers := make([]int, 0, len(breaks))
		for _, entry := range breaks {
			numbers = append(numbers, int(entry))
		}
		if language == "source" {
			recovered.SourceManualBreaks = numbers
		} else {
			recovered.TranslatedManualBreaks = numbers
		}
	}
	return recovered, nil
}

// layoutMetadata reads a selection column from the payload or its context.
func layoutMetadata(data, context map[string]any, key string) (any, bool) {
	if data != nil {
		if value, present := data[key]; present {
			return value, true
		}
	}
	if context != nil {
		if value, present := context[key]; present {
			return value, true
		}
	}
	return nil, false
}

// layoutSelectedRows maps a payload's cue items onto the live cue rows.
func layoutSelectedRows(liveRows []map[string]any, data, context map[string]any, items []any, collection bool) ([]map[string]any, error) {
	byID := make(map[string]map[string]any, len(liveRows))
	byOrdinal := make(map[string]map[string]any, len(liveRows))
	for _, row := range liveRows {
		byID[layoutKey(row["id"])] = row
		byOrdinal[layoutKey(row["ordinal"])] = row
	}
	selectedIDs, hasIDs := layoutMetadata(data, context, "selected_segment_ids")
	selectedOrdinals, hasOrdinals := layoutMetadata(data, context, "selected_ordinals")
	if hasIDs {
		if _, ok := selectedIDs.([]any); !ok {
			return nil, validationf("selected_segment_ids 必須是清單。")
		}
	}
	if hasOrdinals {
		if _, ok := selectedOrdinals.([]any); !ok {
			return nil, validationf("selected_ordinals 必須是清單。")
		}
	}
	if hasIDs && hasOrdinals && len(anyList(selectedIDs)) != len(anyList(selectedOrdinals)) {
		return nil, validationf("字幕排版選取資訊數量不一致。")
	}
	if hasIDs {
		ordinals := anyList(selectedOrdinals)
		rows := make([]map[string]any, 0, len(anyList(selectedIDs)))
		for index, cueID := range anyList(selectedIDs) {
			row, ok := byID[layoutKey(cueID)]
			if !ok {
				return nil, validationf("字幕排版包含不存在的 cue id。")
			}
			if hasOrdinals {
				ordinal, err := layoutInt(ordinals[index], "selected_ordinals")
				if err != nil {
					return nil, err
				}
				if ordinal != toInt(row["ordinal"]) {
					return nil, validationf("字幕排版的 cue id 與 ordinal 不一致。")
				}
			}
			rows = append(rows, row)
		}
		return rows, nil
	}
	if hasOrdinals {
		rows := make([]map[string]any, 0, len(anyList(selectedOrdinals)))
		for _, raw := range anyList(selectedOrdinals) {
			ordinal, err := layoutInt(raw, "selected_ordinals")
			if err != nil {
				return nil, err
			}
			row, ok := byOrdinal[strconv.FormatInt(ordinal, 10)]
			if !ok {
				return nil, validationf("字幕排版包含不存在的 ordinal。")
			}
			rows = append(rows, row)
		}
		return rows, nil
	}

	refs := make([]layoutRef, 0, len(items))
	hasIdentity, hasOrdinal := false, false
	for _, raw := range items {
		item, err := layoutItemMapping(raw)
		if err != nil {
			return nil, err
		}
		ref, err := layoutIdentity(item)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
		if ref.HasID && ref.ID != nil {
			hasIdentity = true
		}
		if ref.HasOrdinal && ref.Ordinal != nil {
			hasOrdinal = true
		}
	}
	if !hasIdentity && !hasOrdinal {
		if len(items) == len(liveRows) || (len(items) == 1 && len(liveRows) == 1) {
			return liveRows, nil
		}
		return nil, validationf("字幕排版無法對應目前的字幕片段。")
	}
	rows := make([]map[string]any, 0, len(refs))
	seen := make(map[int64]bool, len(refs))
	for _, ref := range refs {
		var row map[string]any
		if ref.HasID && ref.ID != nil {
			row = byID[layoutKey(ref.ID)]
		}
		if row == nil && ref.HasOrdinal && ref.Ordinal != nil {
			ordinal, err := layoutInt(ref.Ordinal, "ordinal")
			if err != nil {
				return nil, err
			}
			row = byOrdinal[strconv.FormatInt(ordinal, 10)]
		}
		if row == nil {
			return nil, validationf("字幕排版包含不存在的字幕片段。")
		}
		if ref.HasID && ref.ID != nil && layoutKey(row["id"]) != layoutKey(ref.ID) {
			return nil, validationf("字幕排版的 cue id 不一致。")
		}
		if ref.HasOrdinal && ref.Ordinal != nil {
			ordinal, err := layoutInt(ref.Ordinal, "ordinal")
			if err != nil {
				return nil, err
			}
			if ordinal != toInt(row["ordinal"]) {
				return nil, validationf("字幕排版的 ordinal 不一致。")
			}
		}
		id := toInt(row["id"])
		if seen[id] {
			return nil, validationf("字幕排版包含重複的字幕片段。")
		}
		seen[id] = true
		rows = append(rows, row)
	}
	return rows, nil
}

// layoutLiveRows reads the live cues a payload is validated against.
func layoutLiveRows(ctx context.Context, tx *sql.Tx, videoID string) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, subtitleSnapshotQuery, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	live := make([]map[string]any, 0, 8)
	for rows.Next() {
		var id, ordinal, startMS, endMS int64
		var sourceText, translatedText sql.NullString
		if err := rows.Scan(&id, &ordinal, &startMS, &endMS, &sourceText, &translatedText); err != nil {
			return nil, err
		}
		live = append(live, map[string]any{
			"id":              id,
			"ordinal":         ordinal,
			"start_ms":        startMS,
			"end_ms":          endMS,
			"source_text":     sourceText.String,
			"translated_text": translatedText.String,
		})
	}
	return live, rows.Err()
}

// validateSubtitleLayoutPayload rejects layout data that cannot be rebuilt from
// the current live cues, and rewrites the payload into canonical form.
func validateSubtitleLayoutPayload(ctx context.Context, tx *sql.Tx, videoID string, payload *layoutPayload, recoverLegacyBreaks bool) error {
	data := payload.Layout
	if _, present := data["layout_json"]; present {
		return validationf("請提供排版結果或使用已保存排版的 id，不可巢狀包含 layout_json。")
	}
	items, collection, err := layoutCandidateItems(data)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return validationf("字幕排版至少需要一個字幕片段。")
	}
	context := payload.LayoutContext
	if context == nil {
		context = map[string]any{}
	}
	liveRows, err := layoutLiveRows(ctx, tx, videoID)
	if err != nil {
		return err
	}
	if len(liveRows) == 0 {
		return validationf("目前沒有可供字幕排版的字幕片段。")
	}
	rows, err := layoutSelectedRows(liveRows, data, context, items, collection)
	if err != nil {
		return err
	}
	if len(rows) != len(items) {
		return validationf("字幕排版的 cue 數量與目前字幕不一致。")
	}
	seen := make(map[int64]bool, len(rows))
	for _, row := range rows {
		id := toInt(row["id"])
		if seen[id] {
			return validationf("字幕排版包含重複的字幕片段。")
		}
		seen[id] = true
	}
	if collection && len(rows) > 1 {
		for index := 1; index < len(rows); index++ {
			if toInt(rows[index]["ordinal"]) <= toInt(rows[index-1]["ordinal"]) {
				return validationf("字幕排版的字幕順序與目前字幕不一致。")
			}
		}
	}
	policy, err := layoutPolicyForValidation(payload, items)
	if err != nil {
		return err
	}
	policyVersion := textOf(data["policy_version"])
	if policyVersion == "" {
		policyVersion = textlayout.PolicyVersion
	}
	if policyVersion != textlayout.PolicyVersion {
		return validationf("不支援的字幕排版版本。")
	}
	canonical := make([]map[string]any, 0, len(items))
	modes := make(map[string]bool, 2)
	recoveredControls := false
	for index, rawItem := range items {
		item, err := layoutItemMapping(rawItem)
		if err != nil {
			return err
		}
		row := rows[index]
		options, err := layoutOptionsForValidation(payload, data, row, index, item)
		if err != nil {
			return err
		}
		itemPolicy := policy
		if !pyTruthy(payload.Policy) {
			if nested, ok := item["layout_policy"].(map[string]any); ok && len(nested) > 0 {
				rebuilt, err := textlayout.PolicyFromMapping(nested)
				if err != nil {
					return validationf("無法重建字幕排版規則：%v", err)
				}
				itemPolicy = &rebuilt
			}
		}
		_, hasLayoutOptions := item["layout_options"]
		layout, err := textlayout.LayoutSegment(row, itemPolicy, &options)
		if err == nil {
			err = layoutValidateItem(item, row, layout)
		}
		if err != nil {
			if !recoverLegacyBreaks || hasLayoutOptions {
				return validationf("無法重建字幕排版：%v", err)
			}
			// Only identity/hash-checked legacy rows reach this fallback.
			options, recoverErr := legacyLayoutBreakOptions(item, options)
			if recoverErr != nil {
				return validationf("無法重建字幕排版：%v", recoverErr)
			}
			layout, err = textlayout.LayoutSegment(row, itemPolicy, &options)
			if err == nil {
				err = layoutValidateItem(item, row, layout)
			}
			if err != nil {
				return validationf("無法重建字幕排版：%v", err)
			}
			recoveredControls = true
		}
		rendered := layout.AsDict()
		rendered["id"] = row["id"]
		rendered["ordinal"] = row["ordinal"]
		canonical = append(canonical, rendered)
		modes[layout.LanguageMode] = true
	}
	if len(modes) != 1 {
		return validationf("同一份字幕排版必須使用一致的語言模式。")
	}
	mode := ""
	for value := range modes {
		mode = value
	}
	merged := make(map[string]any, len(context)+1)
	for key, value := range context {
		merged[key] = value
	}
	merged["language_mode"] = mode
	payload.LayoutContext = merged
	if recoveredControls {
		if collection {
			byCue := make(map[string]any, len(canonical))
			for _, item := range canonical {
				byCue[layoutKey(item["id"])] = item["manual_breaks"]
			}
			payload.ManualBreaks = byCue
		} else if len(canonical) > 0 {
			payload.ManualBreaks = canonical[0]["manual_breaks"]
		}
	}
	// Only reconstructed cues are authoritative; a sibling layout alias was
	// never validated and must not survive beside the canonical representation.
	delete(data, "layout")
	if collection {
		for _, key := range layoutCollectionKeys {
			delete(data, key)
		}
		data["layouts"] = toAnyItems(canonical)
	} else {
		for key, value := range canonical[0] {
			data[key] = value
		}
	}
	data["language_mode"] = mode
	return nil
}

// toAnyItems widens rendered cue maps into a JSON list.
func toAnyItems(items []map[string]any) []any {
	listed := make([]any, 0, len(items))
	for _, item := range items {
		listed = append(listed, item)
	}
	return listed
}

// ---------------------------------------------------------------------------
// Persistence
// ---------------------------------------------------------------------------

// layoutInsertColumns is the insert order layoutInsertValues produces.
const layoutInsertColumns = "id, video_id, owner, layout_revision, policy_version, layout_policy, " +
	"base_subtitle_revision, content_hash, manual_breaks, locked_ranges, warnings, reasons, " +
	"layout_context, source_lines, translated_lines, source_breaks, translated_breaks, " +
	"layout_json, active, created_at, updated_at, restored_from"

// layoutInsertValues renders one row for the insert above.
func layoutInsertValues(payload *layoutPayload, videoID, owner string, revision int64, contentHash, now string, active bool, restoredFrom *string) []any {
	data := payload.Layout
	policyVersion := textOf(data["policy_version"])
	if policyVersion == "" {
		policyVersion = textlayout.PolicyVersion
	}
	return []any{
		newUUID(), videoID, owner, revision, policyVersion,
		canonicalJSON(payload.Policy), toInt(data["base_subtitle_revision"]), contentHash,
		canonicalJSON(payload.ManualBreaks), canonicalJSON(payload.LockedRanges),
		canonicalJSON(payload.Warnings), canonicalJSON(payload.Reasons),
		canonicalJSON(payload.LayoutContext), canonicalJSON(data["source_lines"]),
		canonicalJSON(data["translated_lines"]), canonicalJSON(data["source_breaks"]),
		canonicalJSON(data["translated_breaks"]), canonicalJSON(data), boolInt(active),
		now, now, nullableString(restoredFrom),
	}
}

// layoutExpectedContext reads the caller's optimistic-concurrency values
// without mutating the layout.
func layoutExpectedContext(layout map[string]any, baseRevision *int64, contentHash *string) (*int64, *string, error) {
	if layout == nil {
		return baseRevision, contentHash, nil
	}
	metadata := anyMapping(layout["layout_context"])
	if baseRevision == nil {
		if value, present := layout["base_subtitle_revision"]; present {
			baseRevision = int64Pointer(value, metadata["subtitle_revision"])
		} else {
			baseRevision = int64Pointer(metadata["subtitle_revision"], nil)
		}
	}
	if contentHash == nil {
		if value, present := layout["content_hash"]; present {
			contentHash = stringPointer(value, metadata["content_hash"])
		} else {
			contentHash = stringPointer(metadata["content_hash"], nil)
		}
	}
	if baseRevision != nil {
		parsed, err := layoutInt(*baseRevision, "base_subtitle_revision")
		if err != nil {
			return nil, nil, err
		}
		baseRevision = &parsed
	}
	return baseRevision, contentHash, nil
}

// int64Pointer resolves the first non-nil value into an integer pointer.
func int64Pointer(primary, fallback any) *int64 {
	value := primary
	if value == nil {
		value = fallback
	}
	if value == nil {
		return nil
	}
	parsed := toInt(value)
	return &parsed
}

// stringPointer resolves the first non-nil value into a text pointer.
func stringPointer(primary, fallback any) *string {
	value := primary
	if value == nil {
		value = fallback
	}
	if value == nil {
		return nil
	}
	text := textOf(value)
	return &text
}

// layoutConflict reports a stale caller or a stale saved layout.
func layoutConflict(state map[string]any, currentHash, reason string, expectedRevision *int64, expectedHash *string) map[string]any {
	var revision any
	if expectedRevision != nil {
		revision = *expectedRevision
	}
	var hash any
	if expectedHash != nil {
		hash = *expectedHash
	}
	return map[string]any{
		"conflict":              true,
		"reason":                reason,
		"current_revision":      toInt(state["current_subtitle_revision"]),
		"current_content_hash":  currentHash,
		"expected_revision":     revision,
		"expected_content_hash": hash,
	}
}

// layoutCompareValuesOf renders the JSON columns a saved row is compared on.
func layoutCompareValuesOf(payload *layoutPayload) layoutCompareValues {
	data := payload.Layout
	policyVersion := textOf(data["policy_version"])
	if policyVersion == "" {
		policyVersion = textlayout.PolicyVersion
	}
	return layoutCompareValues{fields: []layoutCompareField{
		{"policy_version", policyVersion},
		{"layout_policy", canonicalJSON(payload.Policy)},
		{"manual_breaks", canonicalJSON(payload.ManualBreaks)},
		{"locked_ranges", canonicalJSON(payload.LockedRanges)},
		{"warnings", canonicalJSON(payload.Warnings)},
		{"reasons", canonicalJSON(payload.Reasons)},
		{"layout_context", canonicalJSON(payload.LayoutContext)},
		{"source_lines", canonicalJSON(data["source_lines"])},
		{"translated_lines", canonicalJSON(data["translated_lines"])},
		{"source_breaks", canonicalJSON(data["source_breaks"])},
		{"translated_breaks", canonicalJSON(data["translated_breaks"])},
		{"layout_json", canonicalJSON(data)},
	}}
}

// layoutRowMatches reports whether a stored row is identical to a payload.
func layoutRowMatches(row map[string]any, values layoutCompareValues) bool {
	for _, field := range values.fields {
		if layoutRowValue(field.column, row[field.column]) != field.value {
			return false
		}
	}
	return true
}

// layoutRowValue renders one stored column the way layoutCompareValues expects.
// JSON columns arrive decoded from the row scan, so they are re-canonicalised;
// an absent value falls back to the same empty container the column defaults to.
func layoutRowValue(column string, value any) string {
	if column == "policy_version" {
		return textOf(value)
	}
	switch value.(type) {
	case map[string]any, []any:
		return canonicalJSON(value)
	}
	if stored := textOf(value); stored != "" {
		return stored
	}
	switch column {
	case "layout_policy", "layout_context", "layout_json":
		return "{}"
	}
	return "[]"
}

// prepareLayoutPayload pins the payload to the subtitles it was built from.
func prepareLayoutPayload(payload *layoutPayload, currentRevision int64, currentHash string) {
	data := payload.Layout
	policyVersion := textOf(data["policy_version"])
	if policyVersion == "" {
		policyVersion = textlayout.PolicyVersion
	}
	data["policy_version"] = policyVersion
	data["base_subtitle_revision"] = currentRevision
	data["content_hash"] = currentHash
	data["layout_policy"] = payload.Policy
	data["manual_breaks"] = payload.ManualBreaks
	data["locked_ranges"] = payload.LockedRanges
	data["warnings"] = payload.Warnings
	data["reasons"] = payload.Reasons
	data["layout_context"] = payload.LayoutContext
}

// persistSubtitleLayout validates and stores one layout revision.
func (s *Store) persistSubtitleLayout(ctx context.Context, tx *sql.Tx, videoID string, state map[string]any, currentHash string, payload *layoutPayload, activate, deduplicate bool, restoredFrom *string) (map[string]any, error) {
	if err := validateSubtitleLayoutPayload(ctx, tx, videoID, payload, false); err != nil {
		return nil, err
	}
	currentRevision := toInt(state["current_subtitle_revision"])
	prepareLayoutPayload(payload, currentRevision, currentHash)
	values := layoutCompareValuesOf(payload)
	owner := textOf(state["owner"])
	if deduplicate {
		candidates, err := queryLayoutRows(ctx, tx,
			"SELECT * FROM subtitle_layouts WHERE video_id = ? AND owner = ? "+
				"AND base_subtitle_revision = ? AND content_hash = ? AND policy_version = ? "+
				"ORDER BY layout_revision DESC",
			videoID, owner, currentRevision, currentHash, values.column("policy_version"))
		if err != nil {
			return nil, err
		}
		for _, row := range candidates {
			if !layoutRowMatches(row, values) {
				continue
			}
			if activate {
				if err := setActiveSubtitleLayout(tx, videoID, textOf(row["id"]), s.timestamp()); err != nil {
					return nil, err
				}
			}
			refreshed, err := queryLayoutRow(ctx, tx, textOf(row["id"]))
			if err != nil {
				return nil, err
			}
			refreshed["deduplicated"] = true
			refreshed["created"] = false
			refreshed["applied"] = pyTruthy(refreshed["active"])
			return refreshed, nil
		}
	}
	if activate {
		if _, err := tx.Exec(
			"UPDATE subtitle_layouts SET active = 0, updated_at = ? WHERE video_id = ? AND active = 1",
			s.timestamp(), videoID); err != nil {
			return nil, err
		}
	}
	var revision int64
	if err := tx.QueryRow(
		"SELECT COALESCE(MAX(layout_revision), 0) + 1 FROM subtitle_layouts WHERE video_id = ?",
		videoID).Scan(&revision); err != nil {
		return nil, err
	}
	now := s.timestamp()
	insert := layoutInsertValues(payload, videoID, owner, revision, currentHash, now, activate, restoredFrom)
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(insert)), ", ")
	if _, err := tx.Exec("INSERT INTO subtitle_layouts("+layoutInsertColumns+") VALUES ("+placeholders+")", insert...); err != nil {
		return nil, err
	}
	created, err := queryLayoutRow(ctx, tx, textOf(insert[0]))
	if err != nil {
		return nil, err
	}
	created["deduplicated"] = false
	created["created"] = true
	created["applied"] = pyTruthy(created["active"])
	return created, nil
}

// ---------------------------------------------------------------------------
// Public API
// ---------------------------------------------------------------------------

// SaveSubtitleLayout persists a layout for the video's current subtitles.
//
// The supplied revision and hash are optimistic-concurrency guards: a stale
// caller receives a conflict result and no row or active-state change.
func (s *Store) SaveSubtitleLayout(ctx context.Context, videoID string, layout map[string]any, options LayoutSaveOptions) (map[string]any, error) {
	payload := layoutPayloadFor(layout, options.Policy, options.ManualBreaks, options.LockedRanges,
		options.Warnings, options.Reasons, options.LayoutContext)
	if options.PolicyVersion != nil && *options.PolicyVersion != "" {
		payload.Layout["policy_version"] = *options.PolicyVersion
	}
	expectedRevision, expectedHash, err := layoutExpectedContext(layout, options.BaseSubtitleRevision, options.ContentHash)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	err = s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, options.Owner)
		if err != nil || state == nil {
			return err
		}
		currentRevision := toInt(state["current_subtitle_revision"])
		currentHash, err := subtitleContentHash(ctx, tx, videoID, true)
		if err != nil {
			return err
		}
		if expectedRevision != nil && *expectedRevision != currentRevision {
			result = layoutConflict(state, currentHash, "subtitle_revision", expectedRevision, expectedHash)
			return nil
		}
		if expectedHash != nil && *expectedHash != currentHash {
			result = layoutConflict(state, currentHash, "content_hash", expectedRevision, expectedHash)
			return nil
		}
		result, err = s.persistSubtitleLayout(ctx, tx, videoID, state, currentHash, payload,
			options.Activate, options.Deduplicate, options.RestoredFrom)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// GetSubtitleLayout returns one saved layout, scoped by the video owner.
func (s *Store) GetSubtitleLayout(ctx context.Context, videoID string, layoutID *string, owner *string, layoutRevision *int64) (map[string]any, error) {
	var layout map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		row, err := selectSubtitleLayout(ctx, tx, videoID, textOf(state["owner"]), layoutID, layoutRevision, false)
		if err != nil {
			return err
		}
		layout = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return layout, nil
}

// ListSubtitleLayouts lists layout history newest first for one owner.
func (s *Store) ListSubtitleLayouts(ctx context.Context, videoID string, owner *string, activeOnly bool, limit *int) ([]map[string]any, error) {
	layouts := make([]map[string]any, 0, 8)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		statement := "SELECT * FROM subtitle_layouts WHERE video_id = ? AND owner = ? "
		if activeOnly {
			statement += "AND active = 1 "
		}
		statement += "ORDER BY layout_revision DESC"
		params := []any{videoID, textOf(state["owner"])}
		if limit != nil {
			capped := *limit
			if capped < 1 {
				capped = 1
			}
			if capped > 1000 {
				capped = 1000
			}
			statement += " LIMIT ?"
			params = append(params, capped)
		}
		rows, err := queryLayoutRows(ctx, tx, statement, params...)
		if err != nil {
			return err
		}
		layouts = rows
		return nil
	})
	if err != nil {
		return nil, err
	}
	return layouts, nil
}

// GetActiveSubtitleLayout returns the applied layout for a video, if any.
func (s *Store) GetActiveSubtitleLayout(ctx context.Context, videoID string, owner *string) (map[string]any, error) {
	var layout map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, owner)
		if err != nil || state == nil {
			return err
		}
		row, err := selectSubtitleLayout(ctx, tx, videoID, textOf(state["owner"]), nil, nil, true)
		if err != nil {
			return err
		}
		layout = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return layout, nil
}

// applySavedSubtitleLayout reactivates a layout that already matches the live
// subtitles, refreshing its canonical columns when they drifted.
func (s *Store) applySavedSubtitleLayout(ctx context.Context, tx *sql.Tx, videoID string, state map[string]any, currentHash string, layoutID *string, layoutRevision *int64, baseRevision *int64, contentHash *string) (map[string]any, error) {
	row, err := selectSubtitleLayout(ctx, tx, videoID, textOf(state["owner"]), layoutID, layoutRevision, false)
	if err != nil || row == nil {
		return nil, err
	}
	currentRevision := toInt(state["current_subtitle_revision"])
	expectedRevision, expectedHash, err := layoutExpectedContext(nil, baseRevision, contentHash)
	if err != nil {
		return nil, err
	}
	targetRevision := toInt(row["base_subtitle_revision"])
	targetHash := textOf(row["content_hash"])
	if expectedRevision != nil && *expectedRevision != currentRevision {
		return layoutConflict(state, currentHash, "subtitle_revision", expectedRevision, expectedHash), nil
	}
	if expectedHash != nil && *expectedHash != currentHash {
		return layoutConflict(state, currentHash, "content_hash", expectedRevision, expectedHash), nil
	}
	if targetRevision != currentRevision || targetHash != currentHash {
		return layoutConflict(state, currentHash, "layout_stale", &targetRevision, &targetHash), nil
	}
	payload := layoutRowPayload(row)
	if err := validateSubtitleLayoutPayload(ctx, tx, videoID, payload, false); err != nil {
		return nil, err
	}
	prepareLayoutPayload(payload, currentRevision, currentHash)
	values := layoutCompareValuesOf(payload)
	if !layoutRowMatches(row, values) {
		assignments := make([]string, 0, len(values.fields))
		params := make([]any, 0, len(values.fields)+1)
		for _, field := range values.fields {
			assignments = append(assignments, field.column+" = ?")
			params = append(params, field.value)
		}
		params = append(params, textOf(row["id"]))
		if _, err := tx.Exec("UPDATE subtitle_layouts SET "+strings.Join(assignments, ", ")+" WHERE id = ?", params...); err != nil {
			return nil, err
		}
	}
	if err := setActiveSubtitleLayout(tx, videoID, textOf(row["id"]), s.timestamp()); err != nil {
		return nil, err
	}
	refreshed, err := queryLayoutRow(ctx, tx, textOf(row["id"]))
	if err != nil {
		return nil, err
	}
	refreshed["deduplicated"] = true
	refreshed["created"] = false
	refreshed["applied"] = true
	return refreshed, nil
}

// ApplySubtitleLayout applies a preview layout or activates a saved one.
func (s *Store) ApplySubtitleLayout(ctx context.Context, videoID string, options LayoutApplyOptions) (map[string]any, error) {
	if options.LayoutID != nil || options.LayoutRevision != nil {
		var result map[string]any
		err := s.tx(ctx, func(tx *sql.Tx) error {
			state, err := ownedContextTx(tx, videoID, options.Owner)
			if err != nil || state == nil {
				return err
			}
			currentHash, err := subtitleContentHash(ctx, tx, videoID, true)
			if err != nil {
				return err
			}
			result, err = s.applySavedSubtitleLayout(ctx, tx, videoID, state, currentHash,
				options.LayoutID, options.LayoutRevision, options.BaseSubtitleRevision, options.ContentHash)
			return err
		})
		if err != nil {
			return nil, err
		}
		return result, nil
	}
	if options.Layout == nil {
		return nil, validationf("缺少字幕排版結果。")
	}
	return s.SaveSubtitleLayout(ctx, videoID, options.Layout, LayoutSaveOptions{
		Owner:                options.Owner,
		BaseSubtitleRevision: options.BaseSubtitleRevision,
		ContentHash:          options.ContentHash,
		Policy:               options.Policy,
		PolicyVersion:        options.PolicyVersion,
		ManualBreaks:         options.ManualBreaks,
		LockedRanges:         options.LockedRanges,
		Warnings:             options.Warnings,
		Reasons:              options.Reasons,
		LayoutContext:        options.LayoutContext,
		Activate:             true,
		Deduplicate:          options.Deduplicate,
	})
}

// RestoreSubtitleLayout restores a saved layout as a new revision without
// touching the subtitles themselves.
func (s *Store) RestoreSubtitleLayout(ctx context.Context, videoID string, options LayoutRestoreOptions) (map[string]any, error) {
	var result map[string]any
	err := s.tx(ctx, func(tx *sql.Tx) error {
		state, err := ownedContextTx(tx, videoID, options.Owner)
		if err != nil || state == nil {
			return err
		}
		currentRevision := toInt(state["current_subtitle_revision"])
		currentHash, err := subtitleContentHash(ctx, tx, videoID, true)
		if err != nil {
			return err
		}
		target, err := selectSubtitleLayout(ctx, tx, videoID, textOf(state["owner"]), options.LayoutID, options.LayoutRevision, false)
		if err != nil || target == nil {
			return err
		}
		expectedRevision, expectedHash, err := layoutExpectedContext(nil, options.BaseSubtitleRevision, options.ContentHash)
		if err != nil {
			return err
		}
		if expectedRevision != nil && *expectedRevision != currentRevision {
			result = layoutConflict(state, currentHash, "subtitle_revision", expectedRevision, expectedHash)
			return nil
		}
		if expectedHash != nil && *expectedHash != currentHash {
			result = layoutConflict(state, currentHash, "content_hash", expectedRevision, expectedHash)
			return nil
		}
		targetRevision := toInt(target["base_subtitle_revision"])
		targetHash := textOf(target["content_hash"])
		if targetRevision != currentRevision || targetHash != currentHash {
			result = layoutConflict(state, currentHash, "layout_stale", &targetRevision, &targetHash)
			return nil
		}
		restoredFrom := textOf(target["id"])
		payload := layoutRowPayload(target)
		result, err = s.persistSubtitleLayout(ctx, tx, videoID, state, currentHash, payload, true, false, &restoredFrom)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// sortLayoutRevisions orders decoded rows newest first, which the history
// endpoints rely on when they are assembled by hand.
func sortLayoutRevisions(rows []map[string]any) {
	sort.SliceStable(rows, func(left, right int) bool {
		return toInt(rows[left]["layout_revision"]) > toInt(rows[right]["layout_revision"])
	})
}
