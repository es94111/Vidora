package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/store"
)

// The library surface: folders, videos, manual order and moves.

// objectID is the VIDEO_ID / FOLDER_ID guard from vidora/server.py.
var objectID = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// moveBodyLimit is the 128 KiB cap the batch move and reorder routes use.
const moveBodyLimit int64 = 128 * 1024

// storeFailure maps a store error onto the status the Python route returns.
// ValidationError is a 400, ConflictError a 409, ErrNotFound a 404 and anything
// else is reported as an internal error.
func (s *Server) storeFailure(w http.ResponseWriter, err error) {
	var validation *store.ValidationError
	var conflict *store.ConflictError
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "找不到資料。")
	case errors.As(err, &validation):
		s.writeError(w, http.StatusBadRequest, validation.Reason)
	case errors.As(err, &conflict):
		s.writeError(w, http.StatusConflict, conflict.Reason)
	default:
		s.logger.Error("資料庫操作失敗", "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
	}
}

// ownedVideo loads one video, returning nil when it is missing or belongs to
// somebody else.
func (s *Server) ownedVideo(r *http.Request, videoID string) (map[string]any, error) {
	owner, err := s.owner(r)
	if err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, errDatabaseNotSet
	}
	video, err := s.store.GetVideo(r.Context(), videoID, &owner)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return video, err
}

// errDatabaseNotSet reports a route that needs the application database.
var errDatabaseNotSet = errors.New(MessageInternal)

// storeReady writes the shared 503 when the data layer is not configured.
func (s *Server) storeReady(w http.ResponseWriter) bool {
	if s.store != nil {
		return true
	}
	s.writeError(w, http.StatusInternalServerError, MessageInternal)
	return false
}

func (s *Server) apiFoldersList(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	var archived *bool
	if raw := strings.TrimSpace(r.URL.Query().Get("archived")); raw != "" {
		value := raw == "1" || raw == "true"
		archived = &value
	}
	folders, err := s.store.ListFolders(r.Context(), archived, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}

func (s *Server) apiFolderOrder(w http.ResponseWriter, r *http.Request, folderID string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	snapshot, err := s.store.FolderOrderSnapshot(r.Context(), folderID, owner)
	if err != nil {
		var validation *store.ValidationError
		if errors.As(err, &validation) {
			s.writeError(w, http.StatusNotFound, validation.Reason)
			return
		}
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) apiVideosList(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	queryValues := r.URL.Query()
	query := store.LibraryQuery{Owner: &owner, TagMode: "and"}
	if folder := queryValues.Get("folder_id"); folder != "" {
		query.FolderID = &folder
	}
	if raw := queryValues.Get("archived"); raw != "" {
		value := raw == "1" || raw == "true"
		query.Archived = &value
	}
	query.Search = queryValues.Get("q")
	if raw := queryValues.Get("tags"); raw != "" {
		query.Tags = strings.Split(raw, ",")
	}
	if mode := strings.ToLower(strings.TrimSpace(queryValues.Get("tag_mode"))); mode != "" {
		query.TagMode = mode
	}
	rawLimit := strings.TrimSpace(queryValues.Get("limit"))
	rawOffset := strings.TrimSpace(queryValues.Get("offset"))
	if rawOffset == "" {
		rawOffset = "0"
	}
	limit, offset := 0, 0
	if rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "分頁參數不正確。")
			return
		}
		limit = parsed
	}
	if parsed, err := strconv.Atoi(rawOffset); err != nil {
		s.writeError(w, http.StatusBadRequest, "分頁參數不正確。")
		return
	} else {
		offset = parsed
	}
	query.Limit = limit
	query.Offset = offset
	videos, err := s.store.ListVideos(r.Context(), query)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	countQuery := query
	countQuery.Limit = 0
	countQuery.Offset = 0
	total, err := s.store.CountVideos(r.Context(), countQuery)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	waiting, err := s.store.OpenProofreading(r.Context(), owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	for _, video := range videos {
		video["proofreading_open"] = waiting[textOf(video["id"])]
		video["poster_url"] = posterURL(video)
	}
	writeJSON(w, http.StatusOK, map[string]any{"videos": videos, "total": total})
}

func (s *Server) apiMoveUndos(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	undos, err := s.store.ListMoveUndos(r.Context(), owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"undos": undos})
}

func (s *Server) apiUndoMove(w http.ResponseWriter, r *http.Request, undoID string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	result, err := s.store.UndoMove(r.Context(), undoID, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) apiMoveVideos(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	body, ok := readJSONBody(w, r, moveBodyLimit)
	if !ok {
		return
	}
	videoIDs := stringList(body["video_ids"])
	folderID, _ := body["folder_id"].(string)
	result, err := s.store.MoveVideos(r.Context(), videoIDs, folderID, owner, true)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) apiCreateFolder(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	name, _ := body["name"].(string)
	folder, err := s.store.CreateFolder(r.Context(), name, owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"folder": folder})
}

func (s *Server) apiCreateVideo(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	title, _ := body["title"].(string)
	var folderID *string
	if raw, present := body["folder_id"]; present {
		if text, ok := raw.(string); ok && text != "" {
			folderID = &text
		} else if raw != nil {
			s.writeError(w, http.StatusBadRequest, "資料夾參數不正確。")
			return
		}
	}
	video, err := s.store.CreateVideo(r.Context(), title, folderID, nil, owner, "")
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"video": video})
}

func (s *Server) apiReorderFolder(w http.ResponseWriter, r *http.Request, folderID string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	body, ok := readJSONBody(w, r, moveBodyLimit)
	if !ok {
		return
	}
	var expected int64
	if raw, present := body["expected_revision"]; present && raw != nil {
		number, ok := numericValue(raw)
		if !ok {
			s.writeError(w, http.StatusBadRequest, "排序版本不正確。")
			return
		}
		expected = int64(number)
	}
	videos, err := s.store.ReorderFolderVideos(r.Context(), folderID, stringList(body["video_ids"]), owner, expected)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"videos": videos})
}

func (s *Server) apiUpdateFolder(w http.ResponseWriter, r *http.Request, folderID string) {
	if !s.storeReady(w) {
		return
	}
	if !objectID.MatchString(folderID) {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	folder, err := s.store.UpdateFolder(r.Context(), folderID, body, &owner)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if folder == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder": folder})
}

func (s *Server) apiDeleteFolder(w http.ResponseWriter, r *http.Request, folderID string) {
	if !s.storeReady(w) {
		return
	}
	if !objectID.MatchString(folderID) {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	var expectedRevision *int64
	if query := r.URL.Query(); query.Has("expected_revision") {
		revision, err := strconv.ParseInt(query.Get("expected_revision"), 10, 64)
		if err != nil || revision < 0 {
			s.writeError(w, http.StatusBadRequest, "資料夾版本無效。")
			return
		}
		expectedRevision = &revision
	}
	folder, err := s.store.GetFolder(r.Context(), folderID, &owner)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if !truthy(folder["archived"]) {
		s.writeError(w, http.StatusConflict, "請先封存資料夾，再永久刪除。")
		return
	}
	active, err := s.store.ListJobs(r.Context(), true, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	videos, err := s.store.ListVideos(r.Context(), store.LibraryQuery{FolderID: &folderID, Owner: &owner})
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	videoIDs := make(map[string]bool, len(videos))
	for _, video := range videos {
		if id, ok := video["id"].(string); ok {
			videoIDs[id] = true
		}
	}
	for _, job := range active {
		if id, ok := job["video_id"].(string); ok && videoIDs[id] {
			s.writeError(w, http.StatusConflict, "資料夾內有影片正在背景處理，請等待完成或取消後再刪除。")
			return
		}
	}
	summary, err := s.store.DeleteFolder(r.Context(), folderID, &owner, expectedRevision)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if summary == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個資料夾。")
		return
	}
	removed := s.discardMedia(r.Context(), summary["media_keys"])
	delete(summary, "media_keys")
	payload := map[string]any{"deleted": true, "media_removed": removed}
	for key, value := range summary {
		payload[key] = value
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) apiUpdateVideo(w http.ResponseWriter, r *http.Request, videoID string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	video, err := s.store.GetVideo(r.Context(), videoID, &owner)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return
	}
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	body, ok := readJSONBody(w, r, maxJSONBytes)
	if !ok {
		return
	}
	if rawKey, guarded := body["playback_media_key"]; guarded {
		key, validKey := rawKey.(string)
		position, validPosition := integerValue(body["last_played_ms"])
		if !validKey || key == "" || !validPosition || position < 0 || len(body) != 2 {
			s.writeError(w, http.StatusBadRequest, "播放進度需要目前的影片檔案與有效的播放時間。")
			return
		}
		updated, err := s.store.UpdateVideo(r.Context(), videoID, map[string]any{
			"last_played_ms": position, "playback_media_key": key,
		}, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"video": updated})
		return
	}
	if settings, ok := body["settings"].(map[string]any); ok {
		video, err = s.store.UpdateSettings(r.Context(), videoID, settings, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	values := map[string]any{}
	for _, key := range []string{"title", "translated_title", "duration_ms", "folder_id",
		"favorite", "last_played_ms", "tags"} {
		if value, present := body[key]; present {
			values[key] = value
		}
	}
	if len(values) > 0 {
		video, err = s.store.UpdateVideo(r.Context(), videoID, values, &owner)
		if err != nil {
			s.storeFailure(w, err)
			return
		}
	}
	if video == nil {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"video": video})
}

func (s *Server) apiDeleteVideo(w http.ResponseWriter, r *http.Request, videoID string) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if _, err := s.store.GetVideo(r.Context(), videoID, &owner); errors.Is(err, store.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "找不到這部影片。")
		return
	} else if err != nil {
		s.storeFailure(w, err)
		return
	}
	job, err := s.store.LatestJob(r.Context(), videoID, &owner)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.storeFailure(w, err)
		return
	}
	if status, _ := job["status"].(string); status == "queued" || status == "running" {
		s.writeError(w, http.StatusConflict, "影片正在背景處理，完成前不能刪除。")
		return
	}
	mediaKeys, err := s.store.DeleteVideo(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	// Objects are deleted now where possible; anything that fails stays
	// in the pending-deletion outbox for the background sweep, so the
	// response reports the video deleted either way.
	removed := s.discardMedia(r.Context(), mediaKeys)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":       true,
		"media_removed": removed,
	})
}

// truthy reads a SQLite boolean that may arrive as bool or integer.
func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case int64:
		return typed != 0
	case int:
		return typed != 0
	case float64:
		return typed != 0
	default:
		return false
	}
}

// stringList flattens whatever the JSON decoder produced into a string slice.
func stringList(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		listed := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				listed = append(listed, text)
			}
		}
		return listed
	default:
		return nil
	}
}

// numericValue accepts the JSON number forms the interface sends.
func numericValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	default:
		return 0, false
	}
}
