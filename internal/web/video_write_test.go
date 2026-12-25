package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/store"
)

// videoTestServer builds the admin harness with a store attached, which the
// video routes need: adminTestServer alone passes the DB but no store.
func videoTestServer(t *testing.T) (*Server, *auth.Manager) {
	t.Helper()
	server, manager, _ := adminTestServerWith(t, func(options *Options) {
		options.Store = store.New(options.DB)
	})
	return server, manager
}

func TestDeleteFolderChecksConfirmedLibraryRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	ctx := context.Background()
	owner := adminTestStaff
	cookie := signedIn(t, manager, owner)
	folder, err := server.store.CreateFolder(ctx, "待刪除資料夾", owner)
	if err != nil {
		t.Fatal(err)
	}
	folderID := textValue(folder["id"])
	createVideo := func(title string) {
		t.Helper()
		if _, err := server.store.CreateVideo(ctx, title, &folderID, nil, owner, ""); err != nil {
			t.Fatal(err)
		}
	}
	setArchived := func(archived bool) map[string]any {
		t.Helper()
		result, err := server.store.UpdateFolder(ctx, folderID, map[string]any{"archived": archived}, &owner)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	createVideo("確認時的影片")
	confirmed := setArchived(true)

	setArchived(false)
	createVideo("確認之後加入的影片")
	current := setArchived(true)
	target := "/api/folders/" + folderID + "?expected_revision="
	stale := adminRequest(t, server, http.MethodDelete,
		target+strconv.Itoa(int(numberOf(confirmed["library_revision"]))), cookie, "", nil)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale revision status = %d, want 409 (%s)", stale.Code, stale.Body)
	}
	retained, err := server.store.GetFolder(ctx, folderID, &owner)
	if err != nil || numberOf(retained["video_count"]) != 2 {
		t.Fatalf("folder and both videos must remain: %v (%v)", retained, err)
	}

	fresh := adminRequest(t, server, http.MethodDelete,
		target+strconv.Itoa(int(numberOf(current["library_revision"]))), cookie, "", nil)
	if fresh.Code != http.StatusOK || numberOf(decodeJSON(t, fresh)["video_count"]) != 2 {
		t.Fatalf("current revision status = %d, want deletion of both videos (%s)", fresh.Code, fresh.Body)
	}
}

// seedVideo creates an owned video with two translated cues so the subtitle
// editors have something to rewrite.
func seedVideo(t *testing.T, server *Server) (string, []int64) {
	t.Helper()
	ctx := context.Background()
	owner := adminTestStaff
	video, err := server.store.CreateVideo(ctx, "測試影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID := textValue(video["id"])
	if _, err := server.store.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "你好", "translated_text": "Hello"},
		{"start_ms": 1000, "end_ms": 2000, "source_text": "世界", "translated_text": "World"},
	}, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	segments, err := server.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	ids := make([]int64, 0, len(segments))
	for _, segment := range segments {
		ids = append(ids, int64(numberOf(segment["id"])))
	}
	return videoID, ids
}

func decodeJSON(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode body %q: %v", recorder.Body, err)
	}
	return payload
}

func cueIDs(t *testing.T, server *Server, videoID string) []int64 {
	t.Helper()
	cues, err := server.store.ListTranslationCues(context.Background(), videoID, nil)
	if err != nil {
		t.Fatalf("list cues: %v", err)
	}
	ids := make([]int64, 0, len(cues))
	for _, cue := range cues {
		ids = append(ids, int64(numberOf(cue["id"])))
	}
	return ids
}

func TestPrivatePlaybackProgressIsSharedAcrossSessionsAndBoundToTheFile(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	path := "/api/videos/" + videoID
	writer := signedIn(t, manager, adminTestStaff)
	reader := signedIn(t, manager, adminTestStaff)
	other := signedIn(t, manager, adminTestViewer)
	ctx := context.Background()
	key := "admin/first.mp4"
	if _, _, err := server.store.ReplaceMedia(ctx, videoID, "first.mp4", key, "video/mp4"); err != nil {
		t.Fatal(err)
	}

	put := func(cookie *http.Cookie, position any, mediaKey string, want int) {
		t.Helper()
		response := adminRequest(t, server, http.MethodPut, path, cookie, "application/json", map[string]any{
			"last_played_ms": position, "playback_media_key": mediaKey,
		})
		if response.Code != want {
			t.Fatalf("PUT position %v = %d, want %d: %s", position, response.Code, want, response.Body)
		}
	}
	read := func(cookie *http.Cookie, position int) {
		t.Helper()
		response := adminRequest(t, server, http.MethodGet, path, cookie, "", nil)
		if response.Code != http.StatusOK {
			t.Fatalf("GET = %d: %s", response.Code, response.Body)
		}
		video, ok := decodeJSON(t, response)["video"].(map[string]any)
		if !ok || video["last_played_ms"] != float64(position) {
			t.Fatalf("video = %v, want position %d", video, position)
		}
	}

	playedAt := func() string {
		t.Helper()
		response := adminRequest(t, server, http.MethodGet, path, reader, "", nil)
		video, _ := decodeJSON(t, response)["video"].(map[string]any)
		return textOf(video["last_played_at"])
	}
	if got := playedAt(); got != "" {
		t.Fatalf("an unwatched video was last played at %q", got)
	}

	put(writer, 18500, key, http.StatusOK)
	read(reader, 18500)
	if playedAt() == "" {
		t.Fatal("saving a position did not record when it was watched")
	}
	put(reader, 4300, key, http.StatusOK)
	read(writer, 4300)
	put(other, 20000, key, http.StatusNotFound)
	put(writer, -1000, key, http.StatusBadRequest)
	read(reader, 4300)

	replacementKey := "admin/second.mp4"
	if _, _, err := server.store.ReplaceMedia(ctx, videoID, "second.mp4", replacementKey, "video/mp4"); err != nil {
		t.Fatal(err)
	}
	put(writer, 22500, key, http.StatusConflict)
	read(reader, 0)
	if got := playedAt(); got != "" {
		t.Fatalf("a replaced file was last played at %q", got)
	}
	put(reader, 4100, replacementKey, http.StatusOK)
	put(writer, 0, replacementKey, http.StatusOK)
	read(reader, 0)
}

func TestUpdateLanguageStoresThePreference(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/language",
		cookie, "application/json", map[string]any{"mode": "fixed", "ids": []any{"ja"}})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	video, ok := decodeJSON(t, recorder)["video"].(map[string]any)
	if !ok {
		t.Fatalf("video = %v", recorder.Body)
	}
	language, ok := video["language"].(map[string]any)
	if !ok {
		t.Fatalf("language = %v", video["language"])
	}
	if language["mode"] != "fixed" || language["code"] != "ja" {
		t.Fatalf("language = %v", language)
	}
}

func TestUpdateLanguageRejectsUnknownVideo(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodPut,
		"/api/videos/00000000-0000-4000-8000-000000000000/language",
		cookie, "application/json", map[string]any{"mode": "fixed", "ids": []any{"ja"}})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messageVideoNotFound {
		t.Fatalf("error = %v", got)
	}
}

func TestSubtitleBatchAppliesSetText(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles",
		cookie, "application/json", map[string]any{
			"operations": []any{map[string]any{
				"type": "set_text", "id": ids[0], "translated_text": "Hi",
			}},
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["applied"] != true {
		t.Fatalf("applied = %v", payload["applied"])
	}
	if payload["revision"] != float64(2) {
		t.Fatalf("revision = %v", payload["revision"])
	}
	segments, ok := payload["segments"].([]any)
	if !ok || len(segments) != 2 {
		t.Fatalf("segments = %v", payload["segments"])
	}
	if first := segments[0].(map[string]any); first["translated_text"] != "Hi" {
		t.Fatalf("translated_text = %v", first["translated_text"])
	}
	cues, ok := payload["translation_cues"].([]any)
	if !ok || len(cues) != 2 {
		t.Fatalf("translation_cues = %v", payload["translation_cues"])
	}
	if cue := cues[0].(map[string]any); cue["text"] != "Hi" {
		t.Fatalf("cue text = %v", cue["text"])
	}
}

func TestSubtitleBatchWithoutChangesReportsTheCurrentRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles",
		cookie, "application/json", map[string]any{
			"operations": []any{map[string]any{
				"type": "set_text", "id": ids[0], "translated_text": "Hello",
			}},
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["applied"] != false {
		t.Fatalf("applied = %v", payload["applied"])
	}
	if payload["summary"] != "沒有需要變更的內容。" {
		t.Fatalf("summary = %v", payload["summary"])
	}
	if payload["revision"] != float64(1) {
		t.Fatalf("revision = %v", payload["revision"])
	}
}

func TestSubtitleBatchPreviewLeavesSubtitlesAlone(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/subtitles/preview",
		cookie, "application/json", map[string]any{
			"operations": []any{map[string]any{"type": "delete", "id": ids[1]}},
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["preview"] != true {
		t.Fatalf("preview = %v", payload["preview"])
	}
	if segments, _ := payload["segments"].([]any); len(segments) != 1 {
		t.Fatalf("preview segments = %v", payload["segments"])
	}
	stored, err := server.store.ListSegments(context.Background(), videoID, nil)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("stored segments = %d", len(stored))
	}
}

func TestSubtitleBatchReportsStaleRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles",
		cookie, "application/json", map[string]any{
			"base_revision": 99,
			"operations": []any{map[string]any{
				"type": "set_text", "id": ids[0], "translated_text": "Hi",
			}},
		})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["error"] != "字幕已在其他分頁修改，請重新載入後再套用。" {
		t.Fatalf("error = %v", payload["error"])
	}
	if payload["current_revision"] != float64(1) {
		t.Fatalf("current_revision = %v", payload["current_revision"])
	}
	stored, err := server.store.ListSegments(context.Background(), videoID, nil)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	if stored[0]["translated_text"] != "Hello" {
		t.Fatalf("translated_text = %v", stored[0]["translated_text"])
	}
}

func TestSubtitleBatchRejectsUnknownOperation(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles",
		cookie, "application/json", map[string]any{
			"operations": []any{map[string]any{"type": "explode", "id": ids[0]}},
		})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "不支援的操作類型：explode" {
		t.Fatalf("error = %v", got)
	}
}

func TestUpdateTranscriptSegmentWritesSourceText(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	target := "/api/videos/" + videoID + "/transcript/" + strconv.FormatInt(ids[0], 10)
	recorder := adminRequest(t, server, http.MethodPut, target, cookie, "application/json",
		map[string]any{"source_text": "您好"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	segment, ok := payload["segment"].(map[string]any)
	if !ok {
		t.Fatalf("segment = %v", payload["segment"])
	}
	if segment["source_text"] != "您好" {
		t.Fatalf("source_text = %v", segment["source_text"])
	}
	if payload["revision"] != float64(2) {
		t.Fatalf("revision = %v", payload["revision"])
	}
}

func TestUpdateTranscriptSegmentRejectsUnknownCue(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)
	recorder := adminRequest(t, server, http.MethodPut,
		"/api/videos/"+videoID+"/transcript/999999", cookie, "application/json",
		map[string]any{"source_text": "您好"})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestMergeTranslationCuesJoinsTheSelection(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)
	ids := cueIDs(t, server, videoID)
	if len(ids) != 2 {
		t.Fatalf("seeded cues = %v", ids)
	}

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/translation-cues/merge", cookie, "application/json",
		map[string]any{"cue_ids": []any{ids[0], ids[1]}})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	cues, ok := decodeJSON(t, recorder)["translation_cues"].([]any)
	if !ok || len(cues) != 1 {
		t.Fatalf("translation_cues = %v", cues)
	}
	if cue := cues[0].(map[string]any); cue["text"] != "HelloWorld" {
		t.Fatalf("text = %v", cue["text"])
	}
}

func TestSplitTranslationCueDividesOneCueInTwo(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)
	ids := cueIDs(t, server, videoID)
	target := "/api/videos/" + videoID + "/translation-cues/" +
		strconv.FormatInt(ids[0], 10) + "/split"

	recorder := adminRequest(t, server, http.MethodPost, target, cookie, "application/json",
		map[string]any{"first_text": "Hel", "second_text": "lo", "split_at_ms": 500})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	cues, ok := decodeJSON(t, recorder)["translation_cues"].([]any)
	if !ok || len(cues) != 3 {
		t.Fatalf("translation_cues = %v", cues)
	}
}

// A signed-in account that does not own the video must not see or edit it.
func TestVideoWritesAreScopedToTheOwner(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	other := signedIn(t, manager, adminTestViewer)
	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/subtitles",
		other, "application/json", map[string]any{
			"operations": []any{map[string]any{
				"type": "set_text", "id": ids[0], "translated_text": "Hi",
			}},
		})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

// seedPreview stores a candidate translation for the seeded video, which is what
// the translation job produces before a reviewer accepts it.
func seedPreview(t *testing.T, server *Server, videoID string, texts []string) *store.TranslationPreview {
	t.Helper()
	ctx := context.Background()
	owner := adminTestStaff
	segments, err := server.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	translations := make([]store.TranslationText, 0, len(segments))
	for index, segment := range segments {
		translations = append(translations, store.TranslationText{
			ID:   int64(numberOf(segment["id"])),
			Text: texts[index],
		})
	}
	revision, err := server.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("revision: %v", err)
	}
	preview, err := server.store.SaveTranslationPreview(ctx, videoID, translations, nil,
		&owner, revision, store.TranslationSourceDigest(segments))
	if err != nil {
		t.Fatalf("save preview: %v", err)
	}
	if preview == nil {
		t.Fatal("save preview returned nil")
	}
	return preview
}

func TestTranslationPreviewRoundTripAppliesAsOneRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)
	preview := seedPreview(t, server, videoID, []string{"Hi", "Earth"})

	recorder := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/translation-previews/"+preview.ID, cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	stored, ok := decodeJSON(t, recorder)["preview"].(map[string]any)
	if !ok {
		t.Fatalf("preview = %v", recorder.Body)
	}
	if stale, _ := stored["stale"].(bool); stale {
		t.Fatalf("stale = %v", stored["stale"])
	}
	if items, _ := stored["items"].([]any); len(items) != 2 {
		t.Fatalf("items = %v", stored["items"])
	}

	recorder = adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/translation-previews/"+preview.ID+"/apply", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("apply status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["applied_preview_id"] != preview.ID {
		t.Fatalf("applied_preview_id = %v", payload["applied_preview_id"])
	}
	if got := numberOf(payload["revision"]); got != preview.BaseRevision+1 {
		t.Fatalf("revision = %v, want %d", payload["revision"], preview.BaseRevision+1)
	}
	segments, _ := payload["segments"].([]any)
	if len(segments) != 2 {
		t.Fatalf("segments = %v", payload["segments"])
	}
	if text := segments[0].(map[string]any)["translated_text"]; text != "Hi" {
		t.Fatalf("translated_text = %v", text)
	}
	if cues, _ := payload["translation_cues"].([]any); len(cues) != 2 {
		t.Fatalf("translation_cues = %v", payload["translation_cues"])
	}
	// The candidate is spent once applied: a second apply must not double-write.
	recorder = adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/translation-previews/"+preview.ID+"/apply", cookie, "", nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("second apply status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestTranslationPreviewReportsStaleRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)
	preview := seedPreview(t, server, videoID, []string{"Hi", "Earth"})

	// Another tab edits a subtitle, which advances the live revision.
	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/subtitles",
		cookie, "application/json", map[string]any{
			"operations": []any{map[string]any{
				"type": "set_text", "id": ids[0], "translated_text": "Hey",
			}},
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("edit status = %d, body = %s", recorder.Code, recorder.Body)
	}

	recorder = adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/translation-previews/"+preview.ID, cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	stored, _ := decodeJSON(t, recorder)["preview"].(map[string]any)
	if stale, _ := stored["stale"].(bool); !stale {
		t.Fatalf("stale = %v", stored["stale"])
	}

	recorder = adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/translation-previews/"+preview.ID+"/apply", cookie, "", nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messagePreviewStale {
		t.Fatalf("error = %v", got)
	}
}

func TestTranslationPreviewRejectsChangedSources(t *testing.T) {
	server, _ := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	segments, err := server.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	revision, err := server.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("revision: %v", err)
	}
	translations := []store.TranslationText{
		{ID: int64(numberOf(segments[0]["id"])), Text: "Hi"},
		{ID: int64(numberOf(segments[1]["id"])), Text: "Earth"},
	}
	_, err = server.store.SaveTranslationPreview(ctx, videoID, translations, nil, &owner,
		revision, "0000000000000000000000000000000a")
	var validation *store.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("err = %v, want a validation error", err)
	}
	if validation.Reason != "字幕內容已在翻譯期間變更，候選結果未儲存。" {
		t.Fatalf("reason = %q", validation.Reason)
	}
}

func TestTranslationPreviewRejectsPartialBatch(t *testing.T) {
	server, _ := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	segments, err := server.store.ListSegments(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("list segments: %v", err)
	}
	revision, err := server.store.SubtitleRevision(ctx, videoID, &owner)
	if err != nil {
		t.Fatalf("revision: %v", err)
	}
	_, err = server.store.SaveTranslationPreview(ctx, videoID,
		[]store.TranslationText{{ID: ids[0], Text: "Hi"}}, nil, &owner,
		revision, store.TranslationSourceDigest(segments))
	var validation *store.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("err = %v, want a validation error", err)
	}
	if validation.Reason != "字幕內容已在翻譯期間變更，候選結果未儲存。" {
		t.Fatalf("reason = %q", validation.Reason)
	}
}

func TestTranslationPreviewUnknownIDsAnswer404(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)
	missing := "00000000-0000-4000-8000-000000000000"

	recorder := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/translation-previews/"+missing, cookie, "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messagePreviewNotFound {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/translation-previews/"+missing+"/apply", cookie, "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("apply status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messagePreviewNotFound {
		t.Fatalf("error = %v", got)
	}
}

// TestSaveTranscriptSplitsParagraphCues pins the import promise (一句一段): a
// paragraph import that carries its own translation cues is cut into
// one-sentence cues instead of being stored verbatim, and each translation
// travels with the source sentence it belongs to.
func TestSaveTranscriptSplitsParagraphCues(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/transcript",
		cookie, "application/json", map[string]any{
			"segments": []any{map[string]any{
				"id": "500", "start_ms": 0, "end_ms": 20000,
				"source_text": "甲部是第一句。乙部是第二句。",
			}},
			"translation_cues": []any{map[string]any{
				"id": "900", "start_ms": 0, "end_ms": 20000,
				"text":               "前半翻譯一句。後半翻譯一句。",
				"source_segment_ids": []any{"500"},
			}},
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	segments, _ := payload["segments"].([]any)
	if len(segments) != 2 {
		t.Fatalf("segments = %d (%v), want 2", len(segments), segments)
	}
	first := segments[0].(map[string]any)
	second := segments[1].(map[string]any)
	if first["source_text"] != "甲部是第一句。" || second["source_text"] != "乙部是第二句。" {
		t.Errorf("source texts = %q / %q", first["source_text"], second["source_text"])
	}
	if first["translated_text"] != "前半翻譯一句。" || second["translated_text"] != "後半翻譯一句。" {
		t.Errorf("translated texts = %q / %q", first["translated_text"], second["translated_text"])
	}
	cues, _ := payload["translation_cues"].([]any)
	if len(cues) != 2 {
		t.Fatalf("translation cues = %d (%v), want 2", len(cues), cues)
	}
	for index, want := range []string{"前半翻譯一句。", "後半翻譯一句。"} {
		if text := cues[index].(map[string]any)["text"]; text != want {
			t.Errorf("cue %d text = %v, want %q", index, text, want)
		}
	}
}

// TestSubtitleBatchSplitLongUsesCaptionBudget pins that a split_long request
// naming no width is cut to the video's own caption budget (one 16-character
// line by default), while an explicit width keeps the caller's legacy cut.
func TestSubtitleBatchSplitLongUsesCaptionBudget(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	if _, err := server.store.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 9000, "source_text": "", "translated_text": strings.Repeat("字", 50)},
	}, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	cookie := signedIn(t, manager, adminTestStaff)
	preview := func(operation map[string]any) int {
		t.Helper()
		recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/subtitles/preview",
			cookie, "application/json", map[string]any{"operations": []any{operation}})
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
		}
		segments, _ := decodeJSON(t, recorder)["segments"].([]any)
		return len(segments)
	}
	if got := preview(map[string]any{"type": "split_long"}); got != 3 {
		t.Errorf("default budget pieces = %d, want 3 one-line pieces", got)
	}
	if got := preview(map[string]any{"type": "split_long", "max_width": 68}); got != 2 {
		t.Errorf("explicit legacy width pieces = %d, want 2", got)
	}
	if _, err := server.store.UpdateSettings(ctx, videoID,
		map[string]any{"max_line_chars": 30, "max_lines": 2}, &owner); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if got := preview(map[string]any{"type": "split_long"}); got != 1 {
		t.Errorf("two 30-character lines pieces = %d, want the cue kept whole", got)
	}
}

func TestDeleteFolderAndVideoRespectActiveJobs(t *testing.T) {
	server, manager := videoTestServer(t)
	ctx, owner := t.Context(), adminTestStaff
	cookie := signedIn(t, manager, owner)
	f, err := server.store.CreateFolder(ctx, "測試", owner)
	if err != nil {
		t.Fatal(err)
	}
	folderID := textValue(f["id"])
	v, err := server.store.CreateVideo(ctx, "匯入中", &folderID, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	id := textValue(v["id"])
	if _, err := server.store.CreateJob(ctx, store.JobOptions{VideoID: id, Kind: "pipeline", Owner: &owner}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.store.UpdateFolder(ctx, folderID, map[string]any{"archived": true}, &owner); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/folders/" + folderID, "/api/videos/" + id} {
		res := adminRequest(t, server, http.MethodDelete, path, cookie, "", nil)
		if res.Code != 409 {
			t.Errorf("%s got %d: %s", path, res.Code, res.Body)
		}
	}
	if _, err := server.store.GetVideo(ctx, id, &owner); err != nil {
		t.Fatal(err)
	}
}
