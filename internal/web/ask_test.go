package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/activity"
	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/share"
)

// The workspace ask surface: @_rate_limited("ask") admits one account's
// questions, and every viewer-facing notice stays operational only.

func TestLongVideoPlaybackTimeIsAcceptedForOwnerAndViewer(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", shareTestOwner)
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	const seconds = 8*24*3600 + 1
	if _, err := fixture.handle.ExecContext(context.Background(),
		"UPDATE videos SET duration_ms = ? WHERE id = ?", int64(seconds)*1000, videoID); err != nil {
		t.Fatalf("set video duration: %v", err)
	}
	login := signedIn(t, fixture.auth, shareTestOwner)
	ownerCookies := map[string]string{login.Name: login.Value}
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true})
	view, _ := openShareView(t, fixture, token, `{}`)
	viewerCookies := map[string]string{share.ViewCookie: view}

	watchBody := fmt.Sprintf(`{"session_id":"longvideo1","event":"start","position":%d,"duration":%d,"watch_seconds":0}`,
		seconds-1, seconds)
	for name, target := range map[string]string{
		"owner":  "/api/videos/" + videoID + "/watch",
		"viewer": "/s/" + token + "/watch",
	} {
		cookies := ownerCookies
		if name == "viewer" {
			cookies = viewerCookies
		}
		response := fixture.do(http.MethodPost, target, watchBody, cookies)
		if response.Code != http.StatusOK {
			t.Fatalf("%s watch = %d %s", name, response.Code, response.Body.String())
		}
	}

	askBody := fmt.Sprintf(`{"question":"這個時間點發生什麼事？","request_id":"long-video","snapshot_time_ms":%d}`,
		int64(seconds-1)*1000)
	for name, target := range map[string]string{
		"owner":  "/api/videos/" + videoID + "/ask",
		"viewer": "/s/" + token + "/ai",
	} {
		cookies := ownerCookies
		if name == "viewer" {
			cookies = viewerCookies
		}
		response := fixture.do(http.MethodPost, target, askBody, cookies)
		if response.Code != http.StatusOK {
			t.Fatalf("%s ask = %d %s", name, response.Code, response.Body.String())
		}
	}
	tooLate := fmt.Sprintf(`{"question":"影片結尾之後？","request_id":"after-long-video","snapshot_time_ms":%d}`,
		int64(seconds+1)*1000)
	for name, target := range map[string]string{
		"owner":  "/api/videos/" + videoID + "/ask",
		"viewer": "/s/" + token + "/ai",
	} {
		cookies := ownerCookies
		if name == "viewer" {
			cookies = viewerCookies
		}
		response := fixture.do(http.MethodPost, target, tooLate, cookies)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s ask beyond video = %d %s, want 400", name, response.Code, response.Body.String())
		}
	}
}

func TestAskSnapshotWithinVideoUsesKnownDuration(t *testing.T) {
	short := map[string]any{"duration_ms": int64(60_000)}
	if !askSnapshotWithinVideo(60_000, short) || askSnapshotWithinVideo(60_001, short) {
		t.Fatal("snapshot must not extend past a video's known duration")
	}
	unknown := map[string]any{"duration_ms": int64(0)}
	if !askSnapshotWithinVideo(activity.MaxDurationSeconds*1000, unknown) ||
		askSnapshotWithinVideo((activity.MaxDurationSeconds+1)*1000, unknown) {
		t.Fatal("unknown-duration videos must keep a bounded fallback")
	}
}

func TestVideoAskIsRateLimited(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	login := signedIn(t, fixture.auth, shareTestOwner)
	cookies := map[string]string{login.Name: login.Value}

	for attempt := 1; attempt <= 30; attempt++ {
		ask := fixture.do(http.MethodPost, "/api/videos/"+videoID+"/ask",
			fmt.Sprintf(`{"question":"測試問題 %d","snapshot_time_ms":0}`, attempt), cookies)
		if ask.Code != http.StatusOK {
			t.Fatalf("ask %d = %d %s", attempt, ask.Code, ask.Body.String())
		}
	}

	refused := fixture.do(http.MethodPost, "/api/videos/"+videoID+"/ask",
		`{"question":"超出限流的問題","snapshot_time_ms":0}`, cookies)
	if refused.Code != http.StatusTooManyRequests {
		t.Fatalf("refused ask = %d %s", refused.Code, refused.Body.String())
	}
	if got := refused.Header().Get("Retry-After"); got == "" {
		t.Fatal("refusal is missing Retry-After")
	}
	payload := map[string]any{}
	if err := json.Unmarshal(refused.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode refusal: %v", err)
	}
	if payload["error"] != "請求過於頻繁，請稍後再試。" || payload["retry_after"] == nil {
		t.Fatalf("refusal body = %v", payload)
	}
}

func TestVideoAskCancelledNoticeStaysOperational(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	login := signedIn(t, fixture.auth, shareTestOwner)

	generationID := "11111111-2222-3333-4444-555555555555"
	owner := shareTestOwner
	if _, err := fixture.store.StartChatGeneration(context.Background(),
		generationID, videoID, "舊的問題", &owner, nil, false); err != nil {
		t.Fatalf("start generation: %v", err)
	}
	if _, err := fixture.store.CancelChatGeneration(context.Background(), generationID, &owner); err != nil {
		t.Fatalf("cancel generation: %v", err)
	}

	ask := fixture.do(http.MethodPost, "/api/videos/"+videoID+"/ask",
		fmt.Sprintf(`{"question":"取消後的問題","generation_id":%q,"snapshot_time_ms":0}`, generationID),
		map[string]string{login.Name: login.Value})
	if ask.Code != http.StatusOK {
		t.Fatalf("cancelled ask = %d %s", ask.Code, ask.Body.String())
	}
	assertNoDisclosure(t, ask.Body.String())
	payload := map[string]any{}
	if err := json.Unmarshal(ask.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if payload["cancelled"] != true || payload["notice"] != "這次生成已取消，未產生回答。" {
		t.Fatalf("cancelled reply = %v", payload)
	}
}

// refuseOnceProvider is one fake chat provider: the first request is refused
// for exceeding the model's window and the next answers plainly. The returned
// reader reports the call count and the payload sizes seen.
func refuseOnceProvider(t *testing.T) (*httptest.Server, func() (int, []int)) {
	t.Helper()
	calls := 0
	sizes := []int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls++
		sizes = append(sizes, len(body))
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"context_length_exceeded",`+
				`"message":"This model's maximum context length is 8192 tokens"}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"簡介完成"}}]}`)
	}))
	t.Cleanup(server.Close)
	return server, func() (int, []int) { return calls, sizes }
}

// seedLongTranscript gives the video one cue far past the fallback budget, so
// the shortened rebuilt request must really send less.
func seedLongTranscript(t *testing.T, fixture *shareServer, videoID string) {
	t.Helper()
	text := strings.Repeat("顯微鏡的點擴散函數決定影像解析度。", 2000)
	if _, err := fixture.handle.ExecContext(context.Background(),
		"INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text) VALUES (?, 0, 0, 60000, ?)",
		videoID, text); err != nil {
		t.Fatalf("seed transcript: %v", err)
	}
}

// An unbounded request the model refuses for length is rebuilt once inside the
// fallback budget, and the viewer is told what happened.
func TestVideoAskDegradesWhenTheModelRefusesLongRequest(t *testing.T) {
	provider, calls := refuseOnceProvider(t)
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	seedLongTranscript(t, fixture, videoID)
	fixture.server.environment = map[string]string{
		"VIDORA_CHAT_API_KEY":  "test-key",
		"VIDORA_CHAT_BASE_URL": provider.URL,
	}
	login := signedIn(t, fixture.auth, shareTestOwner)

	ask := fixture.do(http.MethodPost, "/api/videos/"+videoID+"/ask",
		`{"question":"請簡介這部影片的核心內容與重點","snapshot_time_ms":0}`,
		map[string]string{login.Name: login.Value})
	if ask.Code != http.StatusOK {
		t.Fatalf("ask = %d %s", ask.Code, ask.Body.String())
	}
	assertNoDisclosure(t, ask.Body.String())
	payload := map[string]any{}
	if err := json.Unmarshal(ask.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if payload["answer"] != "簡介完成" {
		t.Fatalf("answer = %v", payload["answer"])
	}
	notice, _ := payload["notice"].(string)
	if !strings.Contains(notice, "已自動縮短後重試") {
		t.Fatalf("notice = %q", notice)
	}
	count, sizes := calls()
	if count != 2 {
		t.Fatalf("provider calls = %d, want 2", count)
	}
	if len(sizes) != 2 || sizes[1] >= sizes[0] {
		t.Fatalf("payload sizes = %v, the rebuilt request must send less", sizes)
	}
	turn, _ := payload["context"].(map[string]any)
	if turn["budget_tokens"] != float64(ai.FallbackBudgetTokens) {
		t.Fatalf("budget_tokens = %v", turn["budget_tokens"])
	}
	if turn["transcript_status"] != "partial" {
		t.Fatalf("transcript_status = %v", turn["transcript_status"])
	}
}
