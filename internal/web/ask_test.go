package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// The workspace ask surface: @_rate_limited("ask") admits one account's
// questions, and every viewer-facing notice stays operational only.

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
