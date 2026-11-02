package web

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/es94111/vidora/internal/textlayout"
)

// previewLayout runs one preview and returns the collection the browser would
// post back to apply it.
func previewLayout(t *testing.T, server *Server, cookie *http.Cookie, videoID string, body map[string]any) (map[string]any, map[string]any) {
	t.Helper()
	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	preview, ok := payload["preview"].(map[string]any)
	if !ok {
		t.Fatalf("preview = %v", payload["preview"])
	}
	return payload, preview
}

func TestSubtitleLayoutPreviewReturnsLiveLines(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	payload, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	if preview["policy_version"] != textLayoutPolicyVersion {
		t.Fatalf("policy_version = %v", preview["policy_version"])
	}
	if numberValue := numberOf(preview["base_subtitle_revision"]); numberValue != 1 {
		t.Fatalf("base_subtitle_revision = %v", preview["base_subtitle_revision"])
	}
	layouts, ok := payload["layouts"].([]any)
	if !ok || len(layouts) != 2 {
		t.Fatalf("layouts = %v", payload["layouts"])
	}
	first, ok := layouts[0].(map[string]any)
	if !ok {
		t.Fatalf("layouts[0] = %v", layouts[0])
	}
	if first["source_text"] != "你好" || first["translated_text"] != "Hello" {
		t.Fatalf("first layout = %v", first)
	}
	if payload["content_preserved"] != true || payload["timing_preserved"] != true {
		t.Fatalf("preserved flags = %v", payload)
	}
	if payload["language_mode"] != "bilingual" {
		t.Fatalf("language_mode = %v", payload["language_mode"])
	}
	if hashText, ok := payload["content_hash"].(string); !ok || hashText == "" {
		t.Fatalf("content_hash = %v", payload["content_hash"])
	}
}

func TestSubtitleLayoutPreviewSelectsOneCue(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, ids := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	payload, preview := previewLayout(t, server, cookie, videoID, map[string]any{
		"segment_ids": []any{strconvFormat(ids[1])},
	})
	layouts, ok := payload["layouts"].([]any)
	if !ok || len(layouts) != 1 {
		t.Fatalf("layouts = %v", payload["layouts"])
	}
	first, ok := layouts[0].(map[string]any)
	if !ok || first["source_text"] != "世界" {
		t.Fatalf("layouts[0] = %v", layouts[0])
	}
	selected, ok := preview["selected_segment_ids"].([]any)
	if !ok || len(selected) != 1 {
		t.Fatalf("selected_segment_ids = %v", preview["selected_segment_ids"])
	}
}

func TestSubtitleLayoutPreviewRejectsStaleRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json",
		map[string]any{"base_subtitle_revision": 99})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["error"] != messageLayoutConflict {
		t.Fatalf("error = %v", payload["error"])
	}
	if payload["reason"] != "subtitle_revision" {
		t.Fatalf("reason = %v", payload["reason"])
	}
	if payload["conflict"] != true {
		t.Fatalf("conflict = %v", payload["conflict"])
	}
}

func TestSubtitleLayoutPreviewRejectsStaleHash(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json",
		map[string]any{"content_hash": "stale"})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if payload := decodeJSON(t, recorder); payload["reason"] != "content_hash" {
		t.Fatalf("reason = %v", payload["reason"])
	}
}

func TestSubtitleLayoutPreviewRejectsBadSelection(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json",
		map[string]any{"segment_ids": []any{}})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != "segment_ids 必須是非空清單。" {
		t.Fatalf("error = %v", got)
	}

	recorder = adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json",
		map[string]any{"segment_ids": []any{"9999"}})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messageLayoutSelection {
		t.Fatalf("error = %v", got)
	}
}

func TestSubtitleLayoutPreviewRejectsBadPolicy(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json",
		map[string]any{"policy": []any{1}})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messageLayoutPolicyNotMap {
		t.Fatalf("error = %v", got)
	}
}

func TestSubtitleLayoutApplyCreatesTheActiveLayout(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	_, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout": preview})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["applied"] != true || payload["source"] != "live" {
		t.Fatalf("payload = %v", payload)
	}
	if payload["layout_revision"] != float64(1) {
		t.Fatalf("layout_revision = %v", payload["layout_revision"])
	}
	if payload["language_mode"] != "bilingual" {
		t.Fatalf("language_mode = %v", payload["language_mode"])
	}
	if payload["content_preserved"] != true || payload["timing_preserved"] != true {
		t.Fatalf("payload = %v", payload)
	}

	recorder = adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/subtitle-layouts/active", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	active, ok := decodeJSON(t, recorder)["active"].(map[string]any)
	if !ok {
		t.Fatalf("active = %v", recorder.Body)
	}
	if numberOf(active["layout_revision"]) != 1 {
		t.Fatalf("active = %v", active)
	}
	if _, ok := active["layouts"].([]any); !ok {
		t.Fatalf("active layout aliases = %v", active)
	}
}

func TestSubtitleLayoutApplyDeduplicates(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	_, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	body := map[string]any{"layout": preview}
	first := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json", body)
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", first.Code, first.Body)
	}
	second := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json", body)
	if second.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", second.Code, second.Body)
	}
	payload := decodeJSON(t, second)
	layout, ok := payload["layout"].(map[string]any)
	if !ok {
		t.Fatalf("layout = %v", payload["layout"])
	}
	if layout["deduplicated"] != true {
		t.Fatalf("layout = %v", layout)
	}

	recorder := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/subtitle-layouts", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	history := decodeJSON(t, recorder)
	layouts, ok := history["layouts"].([]any)
	if !ok || len(layouts) != 1 {
		t.Fatalf("layouts = %v", history["layouts"])
	}
	if numberOf(history["current_revision"]) != 1 {
		t.Fatalf("current_revision = %v", history["current_revision"])
	}
}

func TestSubtitleLayoutApplySavedRowByID(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	_, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	first := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout": preview})
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", first.Code, first.Body)
	}
	saved, ok := decodeJSON(t, first)["layout"].(map[string]any)
	if !ok {
		t.Fatalf("layout = %v", first.Body)
	}
	layoutID, ok := saved["id"].(string)
	if !ok || layoutID == "" {
		t.Fatalf("layout id = %v", saved["id"])
	}

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout_id": layoutID})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["source"] != "saved" || payload["applied"] != true {
		t.Fatalf("payload = %v", payload)
	}
}

func TestSubtitleLayoutApplyRejectsUnknownLayoutID(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout_id": "00000000-0000-4000-8000-000000000000"})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messageLayoutNotFound {
		t.Fatalf("error = %v", got)
	}
}

func TestSubtitleLayoutApplyRejectsStalePreview(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	_, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	// A second editor rewrites the subtitle after the preview was taken.
	owner := adminTestStaff
	if _, err := server.store.UpdateSubtitles(context.Background(), videoID, []any{
		map[string]any{"type": "set_text", "id": numberOf(preview2CueID(preview)), "source_text": "你好呀"},
	}, nil, &owner, false); err != nil {
		t.Fatalf("update subtitles: %v", err)
	}
	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout": preview})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if payload := decodeJSON(t, recorder); payload["error"] != messageLayoutConflict {
		t.Fatalf("error = %v", payload["error"])
	}
}

// preview2CueID reads the first cue id out of a preview collection.
func preview2CueID(preview map[string]any) any {
	layouts, ok := preview["layouts"].([]any)
	if !ok || len(layouts) == 0 {
		return nil
	}
	first, ok := layouts[0].(map[string]any)
	if !ok {
		return nil
	}
	return first["id"]
}

func TestSubtitleLayoutRestoreCreatesNewRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	_, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	first := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout": preview})
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", first.Code, first.Body)
	}

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/restore", cookie, "application/json",
		map[string]any{"layout_revision": 1})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	payload := decodeJSON(t, recorder)
	if payload["restored"] != true || payload["source"] != "restore" {
		t.Fatalf("payload = %v", payload)
	}
	if numberOf(payload["layout_revision"]) != 2 {
		t.Fatalf("layout_revision = %v", payload["layout_revision"])
	}
	layout, ok := payload["layout"].(map[string]any)
	if !ok {
		t.Fatalf("layout = %v", payload["layout"])
	}
	if numberOf(layout["layout_revision"]) != 2 {
		t.Fatalf("layout = %v", layout)
	}
}

func TestSubtitleLayoutRestoreRequiresReference(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/restore", cookie, "application/json",
		map[string]any{})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messageLayoutIDRequired {
		t.Fatalf("error = %v", got)
	}
}

func TestSubtitleLayoutHistoryReturnsRawRows(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	cookie := signedIn(t, manager, adminTestStaff)

	recorder := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/subtitle-layout/active", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if layout, present := decodeJSON(t, recorder)["layout"]; !present || layout != nil {
		t.Fatalf("layout = %v", layout)
	}

	_, preview := previewLayout(t, server, cookie, videoID, map[string]any{})
	apply := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/apply", cookie, "application/json",
		map[string]any{"layout": preview})
	if apply.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", apply.Code, apply.Body)
	}
	recorder = adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/subtitle-layout/history", cookie, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	rows, ok := decodeJSON(t, recorder)["layouts"].([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("layouts = %v", recorder.Body)
	}
	if _, aliased := rows[0].(map[string]any)["layouts"]; aliased {
		t.Fatalf("raw row should not carry layout aliases: %v", rows[0])
	}
}

func TestSubtitleLayoutsHideForeignVideos(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)

	foreign := "somebody-else@example.test"
	video, err := server.store.CreateVideo(context.Background(), "別人的影片", nil, nil, foreign, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID := textValue(video["id"])

	for _, target := range []string{
		"/api/videos/" + videoID + "/subtitle-layouts",
		"/api/videos/" + videoID + "/subtitle-layouts/active",
		"/api/videos/" + videoID + "/subtitle-layout/active",
		"/api/videos/" + videoID + "/subtitle-layout/history",
	} {
		recorder := adminRequest(t, server, http.MethodGet, target, cookie, "", nil)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, body = %s", target, recorder.Code, recorder.Body)
		}
	}

	recorder := adminRequest(t, server, http.MethodPost,
		"/api/videos/"+videoID+"/subtitle-layouts/preview", cookie, "application/json", map[string]any{})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != messageVideoNotFound {
		t.Fatalf("error = %v", got)
	}
}

// textLayoutPolicyVersion is the policy version the layout engine reports.
const textLayoutPolicyVersion = textlayout.PolicyVersion

func strconvFormat(value int64) string { return strconv.FormatInt(value, 10) }
