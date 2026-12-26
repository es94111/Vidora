package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/store"
)

// importMessages are the refusals the import route shares.
const (
	messageMissingURL        = "請貼上影片網址。"
	messageURITooLong        = "影片網址不能超過 2048 個字元。"
	messageImportMode        = "請選擇匯入目前影片或預覽播放清單。"
	messageNotPlaylist       = "這個網址沒有 YouTube 播放清單。"
	messagePlaylistNoCurrent = "這個播放清單網址沒有目前影片；請預覽播放清單。"
	messageMissingPreview    = "缺少播放清單預覽識別碼。"
	messageSelectionShape    = "語音語言設定不正確。"
	messageImportResolution  = "下載解析度不正確，請選擇最高解析度或清單中的解析度上限。"
	messageImportShortEdge   = "下載解析度不正確，請重新選擇影片提供的解析度。"
	messageSingleResolution  = "請選擇匯入目前影片，再查詢這部影片的解析度。"
)

func (s *Server) readImportURL(w http.ResponseWriter, body map[string]any) (string, bool) {
	raw := strings.TrimSpace(textOf(body["url"]))
	if raw == "" {
		s.writeError(w, http.StatusBadRequest, messageMissingURL)
		return "", false
	}
	if len([]rune(raw)) > 2048 {
		s.writeError(w, http.StatusBadRequest, messageURITooLong)
		return "", false
	}
	return raw, true
}

func (s *Server) importOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return "", false
	}
	if owner == noOwner || owner == "" {
		s.writeError(w, http.StatusUnauthorized, messageSignInRequired)
		return "", false
	}
	return owner, true
}

// apiImportURLResolutions reads just the source metadata for a single video.
func (s *Server) apiImportURLResolutions(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.importOwner(w, r)
	if !ok {
		return
	}
	// A format lookup uses the import policy without consuming a slot in the
	// subsequent import's rate window.
	decision, allowed := s.admitRequest(w, r, "import", "resolutions:"+owner)
	if !allowed {
		return
	}
	defer decision.Release()
	body, ok := readJSONBody(w, r, 65536)
	if !ok {
		return
	}
	raw, ok := s.readImportURL(w, body)
	if !ok {
		return
	}
	mode, hasMode := body["import_mode"]
	if hasMode && mode != "single" {
		s.writeError(w, http.StatusBadRequest, messageSingleResolution)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	guard := s.importGuard()
	target, err := guard.Validate(ctx, raw)
	if err == nil && downloader.IsYouTubePlaylistURL(target) {
		if !hasMode {
			s.writeError(w, http.StatusBadRequest, messageSingleResolution)
			return
		}
		var found bool
		target, found = downloader.YouTubeSingleVideoURL(target)
		if !found {
			s.writeError(w, http.StatusBadRequest, messagePlaylistNoCurrent)
			return
		}
	}
	var resolutions []int
	if canonical := s.workerTarget(target); err == nil && canonical != "" {
		resolutions, err = s.workerResolutions(ctx, canonical)
	} else if err == nil {
		resolutions, err = (&downloader.Fetcher{Guard: guard, Logf: s.downloadLogf}).SourceResolutions(ctx, target)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		s.writeError(w, http.StatusGatewayTimeout, "讀取可下載的解析度逾時，請重試。")
		return
	}
	if err != nil {
		s.writeImportFailure(w, err, "無法讀取可下載的解析度：")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resolutions": resolutions})
}

// apiImportURL is POST /api/import-url: one URL becomes a library entry plus a
// queued pipeline job, or a playlist preview the interface confirms.
func (s *Server) apiImportURL(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.importOwner(w, r)
	if !ok {
		return
	}
	decision, allowed := s.admitRequest(w, r, "import", owner)
	if !allowed {
		return
	}
	defer decision.Release()
	body, ok := readJSONBody(w, r, 65536)
	if !ok {
		return
	}
	raw, ok := s.readImportURL(w, body)
	if !ok {
		return
	}
	resolution, ok := s.importResolution(w, body)
	if !ok {
		return
	}
	quality, ok := s.importQuality(w, body)
	if !ok {
		return
	}
	var shortEdge int
	if value, present := body["download_short_edge"]; present {
		pixels, valid := strictInteger(value)
		if !valid || pixels <= 0 || int64(int(pixels)) != pixels || resolution != "" {
			s.writeError(w, http.StatusBadRequest, messageImportShortEdge)
			return
		}
		shortEdge = int(pixels)
	}
	ctx := r.Context()
	safe, err := s.importGuard().Validate(ctx, raw)
	if err != nil {
		s.writeImportFailure(w, err, "")
		return
	}
	// Python's import handler reads the selection from the body only.
	selection, err := selectionPayload(body, nil)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	importMode := textOf(body["import_mode"])
	if importMode != "" && importMode != "single" && importMode != "playlist" {
		s.writeError(w, http.StatusBadRequest, messageImportMode)
		return
	}
	isPlaylist := downloader.IsYouTubePlaylistURL(safe)
	if importMode == "playlist" && !isPlaylist {
		s.writeError(w, http.StatusBadRequest, messageNotPlaylist)
		return
	}
	if isPlaylist && importMode == "single" {
		single, found := downloader.YouTubeSingleVideoURL(safe)
		if !found {
			s.writeError(w, http.StatusBadRequest, messagePlaylistNoCurrent)
			return
		}
		safe = single
	} else if isPlaylist {
		if _, present := body["auto_process"]; present {
			s.writeError(w, http.StatusBadRequest, "auto_process 只適用於單部影片。")
			return
		}
		if shortEdge != 0 {
			s.writeError(w, http.StatusBadRequest, messageSingleResolution)
			return
		}
		playlist, err := (&downloader.Fetcher{Logf: s.downloadLogf}).Playlist(ctx, safe)
		if err != nil {
			s.writeImportFailure(w, err, "")
			return
		}
		corrections, err := s.store.CorrectionSnapshot(ctx, owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		preview, err := s.store.CreatePlaylistImportPreview(ctx, owner, safe, playlistPayload(playlist),
			optionalFolderID(body["folder_id"]), selection, corrections)
		if err != nil {
			s.writeImportStoreFailure(w, err, "無法下載這部影片：")
			return
		}
		writeJSON(w, http.StatusOK, preview)
		return
	}
	autoProcess := s.autoProcessReady(ctx)
	if value, present := body["auto_process"]; present {
		enabled, valid := value.(bool)
		if !valid {
			s.writeError(w, http.StatusBadRequest, "auto_process 必須是布林值。")
			return
		}
		autoProcess = enabled && autoProcess
	}
	corrections, err := s.store.CorrectionSnapshot(ctx, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	parsed, parseErr := url.Parse(safe)
	fallback := "網路影片"
	if parseErr == nil && parsed.Hostname() != "" {
		fallback = parsed.Hostname()
	}
	video, job, err := s.store.CreateURLImportJob(ctx, owner, safe, fallback,
		optionalFolderID(body["folder_id"]), selection, autoProcess, corrections,
		store.URLImportQuality{Resolution: resolution, ShortEdge: shortEdge, ProcessingQuality: quality})
	if err != nil {
		s.writeImportStoreFailure(w, err, "無法下載這部影片：")
		return
	}
	s.startJob(job)
	writeJSON(w, http.StatusAccepted, map[string]any{"video": video, "job": job})
}

// apiConfirmPlaylistImport is POST /api/import-url/confirm.
func (s *Server) apiConfirmPlaylistImport(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.importOwner(w, r)
	if !ok {
		return
	}
	decision, allowed := s.admitRequest(w, r, "import", owner)
	if !allowed {
		return
	}
	defer decision.Release()
	body, ok := readJSONBody(w, r, 16*1024*1024)
	if !ok {
		return
	}
	ctx := r.Context()
	previewID := textOf(body["preview_id"])
	if previewID == "" {
		s.writeError(w, http.StatusBadRequest, messageMissingPreview)
		return
	}
	resolution, ok := s.importResolution(w, body)
	if !ok {
		return
	}
	if _, present := body["download_short_edge"]; present {
		s.writeError(w, http.StatusBadRequest, messageSingleResolution)
		return
	}
	quality, ok := s.importQuality(w, body)
	if !ok {
		return
	}
	options := store.PlaylistImportOptions{Resolution: resolution, ProcessingQuality: quality}
	if raw, present := body["folder_id"]; present {
		options.FolderProvided = true
		if text := textOf(raw); text != "" {
			options.FolderID = &text
		}
	}
	if _, present := body["language_selection"]; present {
		if _, isObject := body["language_selection"].(map[string]any); !isObject {
			s.writeError(w, http.StatusBadRequest, messageSelectionShape)
			return
		}
		options.SelectionProvided = true
	} else if _, present := body["language"]; present {
		options.SelectionProvided = true
	}
	if options.SelectionProvided {
		// Python's import handler reads the selection from the body only.
		selection, err := selectionPayload(body, nil)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		options.Selection = selection
	}
	if principalOf(r) != nil {
		quantity, _ := strconv.Atoi(r.Header.Get("X-Vidora-AI-Quantity"))
		if selected := len(anyListOf(body["selected_ids"])); selected > 0 && selected != quantity {
			s.writeError(w, http.StatusPreconditionRequired, "同意的數量必須與這次選擇的影片數相同。")
			return
		}
	}
	outcome, replayed, err := s.store.ConsumePlaylistImportPreview(ctx, previewID,
		body["selected_ids"], owner, s.autoProcessReady(ctx), options)
	if err != nil {
		s.writeImportStoreFailure(w, err, "無法匯入這份播放清單：")
		return
	}
	for _, raw := range anyListOf(outcome["jobs"]) {
		if job, ok := raw.(map[string]any); ok {
			s.startJob(job)
		}
	}
	payload := map[string]any{}
	for key, value := range outcome {
		payload[key] = value
	}
	payload["replayed"] = replayed
	writeJSON(w, http.StatusAccepted, payload)
}

// importQuality reads how much AI review an import asks for. A playlist preview
// does not enqueue work: the confirmation owns these settings, so retrying an
// older confirmation can still return its old jobs.
func (s *Server) importQuality(w http.ResponseWriter, body map[string]any) (quality store.ProcessingQuality, ok bool) {
	var err error
	if _, present := body["review_rounds"]; present {
		var rounds int
		rounds, err = bodyReviewRounds(body)
		quality.ReviewRounds = &rounds
	}
	if err == nil {
		quality.CorrectionPasses, err = bodyCorrectionPasses(body)
	}
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
	}
	return quality, err == nil
}

func (s *Server) importResolution(w http.ResponseWriter, body map[string]any) (downloader.DownloadResolution, bool) {
	raw, present := body["download_resolution"]
	if !present {
		return "", true
	}
	value, isString := raw.(string)
	resolution := downloader.DownloadResolution(value)
	if !isString || !resolution.Valid() {
		s.writeError(w, http.StatusBadRequest, messageImportResolution)
		return "", false
	}
	return resolution, true
}

// apiCancelPlaylistImport is POST /api/import-url/cancel.
func (s *Server) apiCancelPlaylistImport(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.importOwner(w, r)
	if !ok {
		return
	}
	decision, allowed := s.admitRequest(w, r, "import", owner)
	if !allowed {
		return
	}
	defer decision.Release()
	body, ok := readJSONBody(w, r, 65536)
	if !ok {
		return
	}
	previewID := textOf(body["preview_id"])
	if previewID == "" {
		s.writeError(w, http.StatusBadRequest, messageMissingPreview)
		return
	}
	result, err := s.store.CancelPlaylistImportPreview(r.Context(), previewID, owner)
	if err != nil {
		s.writeImportStoreFailure(w, err, "無法取消這份播放清單預覽：")
		return
	}
	if result == nil {
		s.writeError(w, http.StatusNotFound, "找不到這份播放清單預覽。")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// importGuard is the URL policy every fetch goes through.
func (s *Server) importGuard() *downloader.Guard {
	if s.importGuardOverride != nil {
		return s.importGuardOverride
	}
	return downloader.NewGuard()
}

// writeImportFailure maps an extractor refusal onto the status the interface
// expects.
func (s *Server) writeImportFailure(w http.ResponseWriter, err error, prefix string) {
	var blocked *downloader.BlockedError
	if errors.As(err, &blocked) {
		s.writeError(w, http.StatusBadRequest, blocked.Error())
		return
	}
	var validation *downloader.ValidationError
	if errors.As(err, &validation) {
		s.writeError(w, http.StatusBadRequest, validation.Error())
		return
	}
	var sizeLimit *downloader.SizeLimitError
	var durationLimit *downloader.DurationLimitError
	if errors.As(err, &sizeLimit) || errors.As(err, &durationLimit) {
		s.writeError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if errors.Is(err, downloader.ErrYouTubeVerification) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"code":  "youtube_verification_required",
			"error": downloader.ErrYouTubeVerification.Error(),
		})
		return
	}
	if errors.Is(err, errWorkerUnavailable) || errors.Is(err, errWorkerBusy) || errors.Is(err, downloader.ErrMissingYtDlp) {
		s.writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if prefix == "" {
		prefix = "無法下載這部影片："
	}
	s.writeError(w, http.StatusUnprocessableEntity, prefix+err.Error())
}

// writeImportStoreFailure maps a store refusal onto the import status codes.
func (s *Server) writeImportStoreFailure(w http.ResponseWriter, err error, prefix string) {
	var missing *store.PlaylistPreviewNotFound
	if errors.As(err, &missing) {
		s.writeError(w, http.StatusNotFound, missing.Error())
		return
	}
	var conflict *store.PlaylistPreviewConflict
	if errors.As(err, &conflict) {
		s.writeError(w, http.StatusConflict, conflict.Error())
		return
	}
	var validation *store.ValidationError
	if errors.As(err, &validation) {
		s.writeError(w, http.StatusBadRequest, validation.Error())
		return
	}
	var rule *store.JobRuleError
	if errors.As(err, &rule) {
		s.writeError(w, http.StatusConflict, rule.Message)
		return
	}
	s.writeError(w, http.StatusUnprocessableEntity, prefix+err.Error())
}

// playlistPayload renders the extractor result the way the store expects it.
func playlistPayload(playlist *downloader.Playlist) map[string]any {
	if playlist == nil {
		return nil
	}
	entries := make([]any, 0, len(playlist.Entries))
	for _, entry := range playlist.Entries {
		item := map[string]any{
			"id": entry.ID, "title": entry.Title, "url": entry.URL,
			"position": entry.Position, "thumbnail_url": entry.ThumbnailURL,
		}
		if entry.DurationMS != nil {
			item["duration_ms"] = *entry.DurationMS
		}
		entries = append(entries, item)
	}
	skipped := make([]any, 0, len(playlist.Skipped))
	for _, entry := range playlist.Skipped {
		skipped = append(skipped, map[string]any{
			"position": entry.Position, "title": entry.Title, "reason": entry.Reason,
		})
	}
	return map[string]any{
		"title":           playlist.Title,
		"entries":         entries,
		"skipped_entries": skipped,
		"skipped_count":   playlist.SkippedCount,
		"truncated":       playlist.Truncated,
		"total_count":     playlist.TotalCount,
	}
}

// optionalFolderID is body.get("folder_id") or None.
func optionalFolderID(value any) *string {
	text := strings.TrimSpace(textOf(value))
	if text == "" {
		return nil
	}
	return &text
}

// anyListOf reads a decoded JSON array field.
func anyListOf(value any) []any {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	return items
}

// transcriptionKeyConfigured reports whether speech requests can run.
func (s *Server) transcriptionKeyConfigured() bool {
	provider, err := s.transcriptionProvider(nil)
	if err != nil {
		return false
	}
	return ai.HasAPIKey(provider)
}
