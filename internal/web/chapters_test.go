package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
)

// chapterBody is a chapter list that spans exactly the seeded 2000 ms video:
// the validator requires contiguous bounds that end at the video's end.
func chapterBody(revision int, titles ...string) map[string]any {
	span := 2000 / len(titles)
	chapters := make([]any, 0, len(titles))
	for index, title := range titles {
		chapters = append(chapters, map[string]any{
			"id":       fmt.Sprintf("chapter-%c", 'a'+index),
			"title":    title,
			"points":   []any{"重點"},
			"start_ms": index * span,
			"end_ms":   (index + 1) * span,
		})
	}
	return map[string]any{"expected_revision": json.Number(fmt.Sprintf("%d", revision)), "chapters": chapters}
}

// seedChapterVideo gives the video a duration, which chapters.validate needs
// before it will accept any timestamp.
func seedChapterVideo(t *testing.T, server *Server) string {
	t.Helper()
	videoID, _ := seedVideo(t, server)
	if _, err := server.db.ExecContext(context.Background(),
		"UPDATE videos SET duration_ms = ? WHERE id = ?", 2000, videoID); err != nil {
		t.Fatalf("set duration: %v", err)
	}
	return videoID
}

func TestChaptersRoutesNeedAnOwnedVideo(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	missing := "00000000-0000-4000-8000-000000000000"

	cases := []struct {
		method string
		target string
		body   any
	}{
		{http.MethodGet, "/api/videos/" + missing + "/chapters", nil},
		{http.MethodGet, "/api/videos/" + missing + "/chapters/revisions", nil},
		{http.MethodPut, "/api/videos/" + missing + "/chapters", chapterBody(0, "第一節")},
		{http.MethodPost, "/api/videos/" + missing + "/chapters/generate", map[string]any{}},
	}
	for _, testCase := range cases {
		recorder := adminRequest(t, server, testCase.method, testCase.target, cookie, "application/json", testCase.body)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s %s: status = %d, want 404 (%s)", testCase.method, testCase.target, recorder.Code, recorder.Body)
		}
		if message := textValue(decodeJSON(t, recorder)["error"]); message != messageVideoNotFound {
			t.Fatalf("%s %s: error = %q", testCase.method, testCase.target, message)
		}
	}
}

func TestSaveChaptersRequiresTheTwoFields(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)

	extra := chapterBody(0, "第一節")
	extra["title"] = "多餘的欄位"
	for _, body := range []any{
		map[string]any{},
		map[string]any{"chapters": []any{}},
		map[string]any{"expected_revision": 0},
		extra,
	} {
		recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/chapters", cookie, "application/json", body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %v: status = %d, want 400 (%s)", body, recorder.Code, recorder.Body)
		}
		if message := textValue(decodeJSON(t, recorder)["error"]); message != messageChapterList {
			t.Fatalf("body %v: error = %q", body, message)
		}
	}
}

func TestSaveChaptersThenReadAndListRevisions(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)

	empty := adminRequest(t, server, http.MethodGet, "/api/videos/"+videoID+"/chapters", cookie, "", nil)
	if empty.Code != http.StatusOK {
		t.Fatalf("initial read: status = %d (%s)", empty.Code, empty.Body)
	}
	if revision := numberOf(decodeJSON(t, empty)["revision"]); revision != 0 {
		t.Fatalf("initial revision = %d, want 0", revision)
	}

	saved := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/chapters", cookie, "application/json",
		chapterBody(0, "第一節", "第二節"))
	if saved.Code != http.StatusOK {
		t.Fatalf("save: status = %d (%s)", saved.Code, saved.Body)
	}
	payload := decodeJSON(t, saved)
	if revision := numberOf(payload["revision"]); revision != 1 {
		t.Fatalf("revision = %d, want 1", revision)
	}
	chapters := payload["chapters"]
	list, ok := chapters.([]any)
	if !ok || len(list) != 2 {
		t.Fatalf("chapters = %#v", chapters)
	}

	read := adminRequest(t, server, http.MethodGet, "/api/videos/"+videoID+"/chapters", cookie, "", nil)
	if read.Code != http.StatusOK {
		t.Fatalf("read: status = %d (%s)", read.Code, read.Body)
	}
	if revision := numberOf(decodeJSON(t, read)["revision"]); revision != 1 {
		t.Fatalf("read revision = %d, want 1", revision)
	}

	history := adminRequest(t, server, http.MethodGet, "/api/videos/"+videoID+"/chapters/revisions", cookie, "", nil)
	if history.Code != http.StatusOK {
		t.Fatalf("revisions: status = %d (%s)", history.Code, history.Body)
	}
	revisions, ok := decodeJSON(t, history)["revisions"].([]any)
	if !ok || len(revisions) != 1 {
		t.Fatalf("revisions = %#v", decodeJSON(t, history)["revisions"])
	}
}

func TestSaveChaptersRejectsAStaleRevision(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)

	first := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/chapters", cookie, "application/json",
		chapterBody(0, "第一節"))
	if first.Code != http.StatusOK {
		t.Fatalf("first save: status = %d (%s)", first.Code, first.Body)
	}

	stale := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/chapters", cookie, "application/json",
		chapterBody(0, "覆寫"))
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale save: status = %d, want 409 (%s)", stale.Code, stale.Body)
	}
}

func TestGenerateChaptersChecksTheBodyFields(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/chapters/generate", cookie,
		"application/json", map[string]any{"kind": "chapters"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != messageChapterFields {
		t.Fatalf("error = %q", message)
	}
}

func TestGenerateChaptersNeedsAnAPIKey(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/chapters/generate", cookie,
		"application/json", map[string]any{})
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != fmt.Sprintf(messageChapterNoAIKey, ai.ChatKeyHint) {
		t.Fatalf("error = %q", message)
	}
}

func TestChapterRevisionParsing(t *testing.T) {
	cases := []struct {
		value   any
		want    int64
		wantErr bool
	}{
		{json.Number("0"), 0, false},
		{json.Number("7"), 7, false},
		{json.Number("-1"), 0, true},
		{json.Number("1.5"), 0, true},
		{float64(0), 0, true},
		{"1", 0, true},
		{true, 0, true},
		{nil, 0, true},
	}
	for _, testCase := range cases {
		got, err := chapters.Revision(testCase.value)
		if testCase.wantErr {
			if err == nil {
				t.Fatalf("%#v: expected an error, got %d", testCase.value, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%#v: %v", testCase.value, err)
		}
		if got != testCase.want {
			t.Fatalf("%#v: got %d, want %d", testCase.value, got, testCase.want)
		}
	}
}

// TestSaveChaptersRejectsAGapWithTheValidationMessage pins the ValueError
// mapping: a validation refusal answers 400 with its message, never the
// internal-error envelope.
func TestSaveChaptersRejectsAGapWithTheValidationMessage(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)

	body := map[string]any{
		"expected_revision": json.Number("0"),
		"chapters": []any{
			map[string]any{"id": "part-a", "title": "第一節", "points": []any{"重點"},
				"start_ms": 0, "end_ms": 500},
			map[string]any{"id": "part-b", "title": "第二節", "points": []any{"重點"},
				"start_ms": 600, "end_ms": 2000},
		},
	}
	recorder := adminRequest(t, server, http.MethodPut, "/api/videos/"+videoID+"/chapters", cookie,
		"application/json", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	message := textValue(decodeJSON(t, recorder)["error"])
	if message != "小節時間必須依序完整涵蓋影片，不可重疊、留空或超出影片長度。" {
		t.Fatalf("error = %q", message)
	}
}

// TestGenerateChaptersQueuesAJobForValidSubtitles pins the store-to-module
// boundary: the segment rows the store hands over must be read as cues, so a
// healthy video queues its generation instead of failing the request.
func TestGenerateChaptersQueuesAJobForValidSubtitles(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)
	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key"}
	if _, err := server.db.ExecContext(context.Background(),
		"UPDATE videos SET media_key = ? WHERE id = ?", "media/test.mkv", videoID); err != nil {
		t.Fatalf("set media key: %v", err)
	}

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/chapters/generate", cookie,
		"application/json", map[string]any{"expected_revision": json.Number("0")})
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", recorder.Code, recorder.Body)
	}
	if job := decodeJSON(t, recorder)["job"]; job == nil {
		t.Fatalf("no job in the response: %s", recorder.Body)
	}
}

// TestGenerateChaptersReportsBrokenSubtitleTiming pins the generate route: a
// cue with invalid timing answers 400 with the fix-it message instead of the
// generic internal error.
func TestGenerateChaptersReportsBrokenSubtitleTiming(t *testing.T) {
	server, manager := videoTestServer(t)
	cookie := signedIn(t, manager, adminTestStaff)
	videoID := seedChapterVideo(t, server)
	server.environment = map[string]string{"VIDORA_CHAT_API_KEY": "test-key"}
	ctx := context.Background()
	if _, err := server.db.ExecContext(ctx,
		"UPDATE videos SET media_key = ? WHERE id = ?", "media/test.mkv", videoID); err != nil {
		t.Fatalf("set media key: %v", err)
	}
	if _, err := server.db.ExecContext(ctx,
		"UPDATE transcript_segments SET end_ms = start_ms WHERE video_id = ? AND start_ms = 0", videoID); err != nil {
		t.Fatalf("break a cue: %v", err)
	}

	recorder := adminRequest(t, server, http.MethodPost, "/api/videos/"+videoID+"/chapters/generate", cookie,
		"application/json", map[string]any{"expected_revision": json.Number("0")})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", recorder.Code, recorder.Body)
	}
	if message := textValue(decodeJSON(t, recorder)["error"]); message != "字幕時間不正確，請先修正字幕。" {
		t.Fatalf("error = %q", message)
	}
}
