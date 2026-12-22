package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/downloader"
)

// PlaylistPreviewTTL is how long a preview may be consumed.
const PlaylistPreviewTTL = 30 * 60

// PlaylistPreviewNotFound reports an unknown or expired preview.
type PlaylistPreviewNotFound struct{ Message string }

func (e *PlaylistPreviewNotFound) Error() string { return e.Message }

// PlaylistPreviewConflict reports a preview that was already used differently.
type PlaylistPreviewConflict struct{ Message string }

func (e *PlaylistPreviewConflict) Error() string { return e.Message }

// ProcessingQuality is how much AI review an import asks for. Nil means the
// request left the choice to the server.
type ProcessingQuality struct {
	ReviewRounds     *int
	CorrectionPasses *int
}

// PlaylistImportOptions carries the confirmation body fields, keeping
// "absent" distinct from "explicitly empty" the way the Python sentinel does.
type PlaylistImportOptions struct {
	ProcessingQuality
	FolderProvided    bool
	FolderID          *string
	SelectionProvided bool
	Selection         any
	Resolution        downloader.DownloadResolution
}

// CreatePlaylistImportPreview persists an immutable owner-scoped playlist
// snapshot for a later selection.
func (s *Store) CreatePlaylistImportPreview(ctx context.Context, owner, sourceURL string, playlist map[string]any, folderID *string, selection map[string]any, corrections map[string]any) (map[string]any, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" || playlist == nil {
		return nil, validationf("播放清單預覽資料不正確。")
	}
	entries := []any{}
	skipped := []any{}
	seen := map[string]bool{}
	position := 0
	for _, raw := range anySlice(playlist["entries"]) {
		position++
		item, _ := raw.(map[string]any)
		videoID := textOf(item["id"])
		if at := toInt(item["position"]); at > 0 {
			position = int(at)
		}
		if !playlistIDPattern.MatchString(videoID) || seen[videoID] {
			skipped = append(skipped, map[string]any{
				"position": position,
				"title":    "無法提供或重複的影片",
				"reason":   "項目已略過。",
			})
			continue
		}
		seen[videoID] = true
		title := clipRunes(collapseWhitespace(textOfDefault(item["title"], "YouTube 影片")), 200)
		var duration any
		if raw := item["duration_ms"]; raw != nil {
			if value := toInt(raw); value > 0 {
				duration = value
			} else {
				duration = int64(0)
			}
		}
		entries = append(entries, map[string]any{
			"id":            videoID,
			"title":         title,
			"url":           "https://www.youtube.com/watch?v=" + videoID,
			"position":      position,
			"duration_ms":   duration,
			"thumbnail_url": downloader.YouTubeThumbnailURL(textOf(item["thumbnail_url"]), videoID),
		})
	}
	extraSkipped := len(skipped)
	for _, raw := range anySlice(playlist["skipped_entries"]) {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		skipped = append(skipped, map[string]any{
			"position": item["position"],
			"title":    clipRunes(collapseWhitespace(textOfDefault(item["title"], "無法提供的影片")), 200),
			"reason":   clipRunes(collapseWhitespace(textOfDefault(item["reason"], "YouTube 未提供此項目。")), 300),
		})
	}
	if len(entries) == 0 && len(skipped) == 0 {
		return nil, validationf("播放清單中沒有可選取的影片。")
	}
	var normalised map[string]any
	if len(selection) > 0 {
		value, err := NormaliseSelectionValue(selection)
		if err != nil {
			return nil, err
		}
		normalised = map[string]any{"mode": value.Mode, "ids": stringSliceAny(value.IDs)}
	}
	var target *string
	if folderID != nil && strings.TrimSpace(*folderID) != "" {
		trimmed := strings.TrimSpace(*folderID)
		target = &trimmed
	}
	previewID := newUUID()
	createdAt, expiresAt := s.previewWindow()
	entriesJSON, _ := json.Marshal(entries)
	skippedJSON, _ := json.Marshal(skipped)
	var selectionJSON any
	if normalised != nil {
		encoded, _ := json.Marshal(normalised)
		selectionJSON = string(encoded)
	}
	snapshot := corrections
	if snapshot == nil {
		snapshot = map[string]any{"revision": 0, "rules": []any{}}
	}
	correctionsJSON, _ := json.Marshal(snapshot)
	totalCount := optionalCount(playlist["total_count"])
	skippedCount := len(skipped)
	if declared := toInt(playlist["skipped_count"]); declared+int64(extraSkipped) > int64(skippedCount) {
		skippedCount = int(declared) + extraSkipped
	}
	observed := len(entries) + skippedCount
	truncated := truthyBool(playlist["truncated"]) || (totalCount != nil && *totalCount > int64(observed))
	title := clipRunes(collapseWhitespace(textOfDefault(playlist["title"], "YouTube 播放清單")), 300)
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		if target != nil {
			if err := requireActiveFolder(tx, *target, owner); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO playlist_import_previews(id, owner, source_url, folder_id, playlist_title, "+
				"entries_json, skipped_entries_json, skipped_count, total_count, truncated, "+
				"language_selection_json, corrections_json, created_at, expires_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			previewID, owner, sourceURL, nullableString(target), title, string(entriesJSON),
			string(skippedJSON), skippedCount, totalCount, boolInt(truncated),
			nullableAny(selectionJSON), string(correctionsJSON), createdAt, expiresAt)
		return err
	}); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"preview_id":         previewID,
		"playlist_title":     title,
		"entries":            entries,
		"skipped_entries":    skipped,
		"skipped_count":      skippedCount,
		"total_count":        derefNumber(totalCount),
		"truncated":          truncated,
		"folder_id":          derefString(target),
		"language_selection": normalised,
		"expires_at":         expiresAt,
	}
	if normalised == nil {
		payload["language_selection"] = defaultSelectionValue()
	}
	return payload, nil
}

// CancelPlaylistImportPreview drops a pending preview without creating any
// library or job records.
func (s *Store) CancelPlaylistImportPreview(ctx context.Context, previewID, owner string) (map[string]any, error) {
	// SELECT 與 UPDATE 必須用同一組正規化後的鍵值，否則帶空白的呼叫
	// 會「查得到卻取消不到」，回報 cancelled 但實際仍是 active。
	previewID, owner = strings.TrimSpace(previewID), strings.TrimSpace(owner)
	var result map[string]any
	conflict := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		row, err := txRow(ctx, tx,
			"SELECT state, expires_at FROM playlist_import_previews WHERE id = ? AND owner = ?",
			previewID, owner)
		if err != nil {
			return err
		}
		if row == nil {
			return nil
		}
		state := textOf(row["state"])
		if state == "consumed" {
			conflict = true
			return nil
		}
		if state == "active" && textOf(row["expires_at"]) <= s.timestamp() {
			if _, err := tx.ExecContext(ctx,
				"UPDATE playlist_import_previews SET state = 'expired' WHERE id = ? AND owner = ?",
				previewID, owner); err != nil {
				return err
			}
			result = map[string]any{"cancelled": false, "state": "expired"}
			return nil
		}
		if state == "active" {
			if _, err := tx.ExecContext(ctx,
				"UPDATE playlist_import_previews SET state = 'cancelled' WHERE id = ? AND owner = ?",
				previewID, owner); err != nil {
				return err
			}
			result = map[string]any{"cancelled": true, "state": "cancelled"}
			return nil
		}
		result = map[string]any{"cancelled": state == "cancelled", "state": state}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if conflict {
		return nil, &PlaylistPreviewConflict{Message: "這份播放清單已匯入，不能取消。"}
	}
	return result, nil
}

// ConsumePlaylistImportPreview turns the selected positions into videos and
// queued pipeline jobs. Identical retries replay the stored outcome.
func (s *Store) ConsumePlaylistImportPreview(ctx context.Context, previewID string, selectedIDs any, owner string, autoProcess bool, opts PlaylistImportOptions) (map[string]any, bool, error) {
	requested := anySlice(selectedIDs)
	if len(requested) == 0 {
		return nil, false, validationf("請至少選取一部影片。")
	}
	owner = strings.TrimSpace(owner)
	row, err := s.getRow(ctx,
		"SELECT * FROM playlist_import_previews WHERE id = ? AND owner = ?",
		strings.TrimSpace(previewID), owner)
	if err != nil {
		return nil, false, err
	}
	if row == nil {
		return nil, false, &PlaylistPreviewNotFound{Message: "找不到這份播放清單預覽；它可能已過期。"}
	}
	if textOf(row["state"]) == "active" && textOf(row["expires_at"]) <= s.timestamp() {
		if _, err := s.db.ExecContext(ctx,
			"UPDATE playlist_import_previews SET state = 'expired' WHERE id = ? AND owner = ?",
			strings.TrimSpace(previewID), owner); err != nil {
			return nil, false, err
		}
		return nil, false, &PlaylistPreviewConflict{Message: "這份播放清單預覽已過期，請重新貼上網址。"}
	}
	entries := []any{}
	for _, raw := range decodeAnyList(row["entries_json"]) {
		if item, ok := raw.(map[string]any); ok {
			entries = append(entries, item)
		}
	}
	byID := map[string]map[string]any{}
	order := make([]string, 0, len(entries))
	for _, raw := range entries {
		item := raw.(map[string]any)
		id := textOf(item["id"])
		byID[id] = item
		order = append(order, id)
	}
	wanted := map[string]bool{}
	for _, raw := range requested {
		id, ok := raw.(string)
		if !ok {
			return nil, false, validationf("選取的影片清單不正確。")
		}
		if _, known := byID[id]; !known {
			return nil, false, validationf("選取的影片不在這份播放清單預覽中。")
		}
		wanted[id] = true
	}
	canonical := make([]string, 0, len(wanted))
	for _, id := range order {
		if wanted[id] {
			canonical = append(canonical, id)
		}
	}
	var confirmationFolder *string
	if opts.FolderProvided {
		if opts.FolderID != nil && strings.TrimSpace(*opts.FolderID) != "" {
			trimmed := strings.TrimSpace(*opts.FolderID)
			confirmationFolder = &trimmed
		}
	} else if raw := textOf(row["folder_id"]); raw != "" {
		confirmationFolder = &raw
	}
	storedSelection := decodeAnyObject(row["language_selection_json"])
	var selection map[string]any
	if opts.SelectionProvided {
		if opts.Selection != nil {
			value, err := NormaliseSelectionValue(opts.Selection)
			if err != nil {
				return nil, false, err
			}
			selection = map[string]any{"mode": value.Mode, "ids": stringSliceAny(value.IDs)}
		}
	} else {
		selection = storedSelection
	}
	state := textOf(row["state"])
	if state == "consumed" {
		outcome := decodeAnyObject(row["outcome_json"])
		jobs := anySlice(outcome["jobs"])
		confirmedAuto := false
		var confirmed map[string]any
		if len(jobs) > 0 {
			if first, ok := jobs[0].(map[string]any); ok {
				confirmedAuto = truthyBool(first["auto_process"])
				confirmed, _ = first["params"].(map[string]any)
			}
		}
		stored := textList(decodeAnyList(row["selected_ids_json"]))
		if !equalStrings(stored, canonical) || !equalPointers(confirmationFolder, textPointer(row["folder_id"])) ||
			!equalSelections(selection, storedSelection) || autoProcess != confirmedAuto ||
			string(opts.Resolution) != textOf(confirmed["download_resolution"]) || !opts.matches(confirmed) {
			return nil, false, &PlaylistPreviewConflict{Message: "這份播放清單已用不同選取內容或匯入設定匯入，不能再次變更。"}
		}
		return outcome, true, nil
	}
	if state != "active" {
		return nil, false, &PlaylistPreviewConflict{Message: "這份播放清單預覽已取消或失效。"}
	}
	correctionsSnapshot := decodeAnyObject(row["corrections_json"])
	if len(correctionsSnapshot) == 0 {
		correctionsSnapshot = map[string]any{"revision": 0, "rules": []any{}}
	}
	glossary, err := s.playlistGlossary(ctx, owner)
	if err != nil {
		return nil, false, err
	}
	videos := make([]any, 0, len(canonical))
	jobs := make([]any, 0, len(canonical))
	created := make([]string, 0, len(canonical))
	// 中途失敗或輸在併發的守門寫回時，必須撤回本次已建立的影片與工作，
	// 否則重試會把整批重複匯入（CreateURLImportJob 的 rollback 同款契約）。
	rollback := func() {
		for index := len(created) - 1; index >= 0; index-- {
			_, _ = s.DeleteVideo(ctx, created[index], &owner)
		}
	}
	summary := ""
	if len(selection) > 0 {
		summary, err = SummaryLanguageSelection(selection)
		if err != nil {
			return nil, false, err
		}
	}
	for _, id := range canonical {
		entry := byID[id]
		sourceURL := textOf(entry["url"])
		title := clipRunes(collapseWhitespace(textOfDefault(entry["title"], "YouTube 影片")), 160)
		video, err := s.CreateVideo(ctx, title, confirmationFolder, &sourceURL, owner, "")
		if err != nil {
			rollback()
			return nil, false, err
		}
		if video == nil {
			rollback()
			return nil, false, validationf("找不到這部影片。")
		}
		created = append(created, textOf(video["id"]))
		if len(selection) > 0 {
			if replaced, err := s.UpdateLanguage(ctx, textOf(video["id"]), selection, &owner); err == nil && replaced != nil {
				video = replaced
			}
		}
		params := urlImportParams(sourceURL, opts.Resolution, opts.ProcessingQuality)
		if len(selection) > 0 {
			params["language"] = selection
		}
		job, err := s.CreateJob(ctx, JobOptions{
			VideoID: textOf(video["id"]), Language: summary, AutoProcess: autoProcess,
			Owner: &owner, Kind: "pipeline", Params: params, Glossary: glossary,
			Corrections: correctionsSnapshot,
		})
		if err != nil {
			rollback()
			return nil, false, err
		}
		if job == nil {
			rollback()
			return nil, false, validationf("找不到這部影片。")
		}
		videos = append(videos, video)
		jobs = append(jobs, job)
	}
	// Python reports the folder the videos actually landed in, which is the
	// account's default folder when the request named none.
	folder := ""
	if len(videos) > 0 {
		first, _ := videos[0].(map[string]any)
		folder = textOf(first["folder_id"])
	}
	outcome := map[string]any{
		"preview_id":         textOf(row["id"]),
		"playlist_title":     textOf(row["playlist_title"]),
		"videos":             videos,
		"jobs":               jobs,
		"imported_count":     len(videos),
		"skipped_count":      toInt(row["skipped_count"]),
		"total_count":        nullableCount(row["total_count"]),
		"folder_id":          nil,
		"language_selection": selection,
	}
	if folder != "" {
		outcome["folder_id"] = folder
	}
	selectedJSON, _ := json.Marshal(canonical)
	selectionJSON, _ := json.Marshal(selection)
	outcomeJSON, _ := json.Marshal(outcome)
	// 守門寫回必須確認真的佔到 active → consumed：兩個同時送出的相同請求
	// 都會通過上方的狀態檢查，只有一個能寫回成功，輸的那個撤回建立的影片。
	result, err := s.db.ExecContext(ctx,
		"UPDATE playlist_import_previews SET state = 'consumed', selected_ids_json = ?, "+
			"folder_id = ?, language_selection_json = ?, outcome_json = ? "+
			"WHERE id = ? AND owner = ? AND state = 'active'",
		string(selectedJSON), nullableString(confirmationFolder), string(selectionJSON),
		string(outcomeJSON), textOf(row["id"]), owner)
	if err != nil {
		rollback()
		return nil, false, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		rollback()
		return nil, false, &PlaylistPreviewConflict{Message: "這份播放清單已匯入或已失效，請重新整理後再試。"}
	}
	return outcome, false, nil
}

// playlistGlossary is the merged lexicon the queue snapshot needs.
func (s *Store) playlistGlossary(ctx context.Context, owner string) ([]any, error) {
	rows, err := s.getRows(ctx, "SELECT source, target, note FROM lexicon WHERE owner = ? ORDER BY lower(source) ASC LIMIT 50000", owner)
	if err != nil {
		return nil, err
	}
	merged := map[string]map[string]any{}
	for _, row := range rows {
		source := textOf(row["source"])
		merged[strings.ToLower(source)] = map[string]any{
			"source": source, "target": textOf(row["target"]), "note": textOf(row["note"]),
		}
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	glossary := make([]any, 0, len(keys))
	for _, key := range keys {
		glossary = append(glossary, merged[key])
	}
	return glossary, nil
}

// previewWindow returns the created/expiry timestamps of a new preview.
func (s *Store) previewWindow() (string, string) {
	start := s.now()
	return FormatTimestamp(start), FormatTimestamp(start.Add(time.Duration(PlaylistPreviewTTL) * time.Second))
}

type URLImportQuality struct {
	ProcessingQuality
	Resolution downloader.DownloadResolution
	ShortEdge  int
}

// CreateURLImportJob creates the video and the pipeline job for a single URL.
func (s *Store) CreateURLImportJob(ctx context.Context, owner, sourceURL, title string, folderID *string, selection map[string]any, autoProcess bool, corrections map[string]any, quality URLImportQuality) (map[string]any, map[string]any, error) {
	video, err := s.CreateVideo(ctx, title, folderID, &sourceURL, owner, "")
	if err != nil {
		return nil, nil, err
	}
	if video == nil {
		return nil, nil, validationf("找不到這部影片。")
	}
	videoID := textOf(video["id"])
	rollback := func() {
		if _, deleteErr := s.DeleteVideo(ctx, videoID, &owner); deleteErr != nil {
			_ = deleteErr
		}
	}
	summary := ""
	params := urlImportParams(sourceURL, quality.Resolution, quality.ProcessingQuality)
	if quality.ShortEdge > 0 {
		params["download_short_edge"] = quality.ShortEdge
	}
	if len(selection) > 0 {
		if replaced, err := s.UpdateLanguage(ctx, videoID, selection, &owner); err == nil && replaced != nil {
			video = replaced
		}
		summary, err = SummaryLanguageSelection(selection)
		if err != nil {
			rollback()
			return nil, nil, err
		}
		params["language"] = selection
	}
	job, err := s.CreateJob(ctx, JobOptions{
		VideoID: videoID, Language: summary, AutoProcess: autoProcess, Owner: &owner,
		Kind: "pipeline", Params: params, Corrections: corrections,
	})
	if err != nil {
		rollback()
		return nil, nil, err
	}
	if job == nil {
		rollback()
		return nil, nil, validationf("找不到這部影片。")
	}
	return video, job, nil
}

// DefaultReviewRounds is pinned only when accepting new work. Existing jobs
// without this field, including retries, still perform zero reviews.
const DefaultReviewRounds = 2

func urlImportParams(sourceURL string, resolution downloader.DownloadResolution, quality ProcessingQuality) map[string]any {
	params := map[string]any{"source_url": sourceURL, "review_rounds": DefaultReviewRounds}
	if quality.ReviewRounds != nil {
		params["review_rounds"] = *quality.ReviewRounds
	}
	PinCorrectionPasses(params, quality.CorrectionPasses)
	if resolution != "" {
		params["download_resolution"] = string(resolution)
	}
	return params
}

// PinCorrectionPasses records the proofreading limit chosen for a job. Nil
// leaves it to the deployment default at the time the stage runs.
func PinCorrectionPasses(params map[string]any, passes *int) {
	if passes != nil {
		params["ai_correction"] = map[string]any{"passes": *passes}
	}
}

// matches reports whether a job was started with the choices made here; what
// was left open agrees with anything.
func (q ProcessingQuality) matches(params map[string]any) bool {
	correction, _ := params["ai_correction"].(map[string]any)
	if q.CorrectionPasses != nil && (correction["passes"] == nil || int(toInt(correction["passes"])) != *q.CorrectionPasses) {
		return false
	}
	return q.ReviewRounds == nil || int(toInt(params["review_rounds"])) == *q.ReviewRounds
}

// playlistIDPattern is the YouTube video id shape the preview keeps.
var playlistIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func collapseWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func textOfDefault(value any, fallback string) string {
	text := strings.TrimSpace(textOf(value))
	if text == "" {
		return fallback
	}
	return text
}

func stringSliceAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func nullableAny(value any) any {
	if value == nil {
		return nil
	}
	if text, ok := value.(string); ok && text == "" {
		return nil
	}
	return value
}

func optionalCount(value any) *int64 {
	if value == nil {
		return nil
	}
	number := toInt(value)
	if number < 0 {
		number = 0
	}
	return &number
}

func nullableCount(value any) any {
	if value == nil || textOf(value) == "" {
		return nil
	}
	return toInt(value)
}

func truthyBool(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case nil:
		return false
	}
	return toInt(value) != 0
}

// derefString renders an optional identifier the way Python's None does: the
// value itself, or nil, never a Go pointer.
func derefString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// derefNumber is derefString for optional counts.
func derefNumber(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func decodeAnyList(value any) []any {
	text := textOf(value)
	if text == "" {
		return nil
	}
	var out []any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil
	}
	return out
}

func decodeAnyObject(value any) map[string]any {
	text := textOf(value)
	if text == "" {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil
	}
	return out
}

func textList(values []any) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := value.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func textPointer(value any) *string {
	text := textOf(value)
	if text == "" {
		return nil
	}
	return &text
}

func equalStrings(left, right []string) bool {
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

func equalPointers(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func equalSelections(left, right map[string]any) bool {
	leftMode, leftIDs := selectionParts(left)
	rightMode, rightIDs := selectionParts(right)
	return leftMode == rightMode && equalStrings(leftIDs, rightIDs)
}

func selectionParts(value map[string]any) (string, []string) {
	if len(value) == 0 {
		return "", nil
	}
	return textOf(value["mode"]), textList(anySlice(value["ids"]))
}

func defaultSelectionValue() map[string]any {
	return map[string]any{"mode": LanguageAuto, "ids": []any{}}
}
