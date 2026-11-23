package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/usage"
)

type askProviderReply struct {
	content any
	finish  string
}

type recordedAskPrompt struct {
	Messages       []ai.Message   `json:"messages"`
	ResponseFormat map[string]any `json:"response_format"`
}

func mockAskReplies(t *testing.T, fixture *shareServer, replies []askProviderReply, onCall func(int)) func() []recordedAskPrompt {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedAskPrompt
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request recordedAskPrompt
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode model request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls = append(calls, request)
		attempt := len(calls)
		mu.Unlock()
		if attempt > len(replies) {
			t.Errorf("unexpected model call %d", attempt)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		onCall(attempt)
		reply := replies[attempt-1]
		choice := map[string]any{"message": map[string]any{"content": reply.content}}
		if reply.finish != "" {
			choice["finish_reason"] = reply.finish
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{choice},
			"usage":   map[string]int{"prompt_tokens": 250, "completion_tokens": 100},
		})
	}))
	t.Cleanup(provider.Close)
	fixture.server.environment = map[string]string{
		"VIDORA_CHAT_API_KEY":  "test-key",
		"VIDORA_CHAT_BASE_URL": provider.URL,
	}
	return func() []recordedAskPrompt {
		mu.Lock()
		defer mu.Unlock()
		return append([]recordedAskPrompt(nil), calls...)
	}
}

func TestAskReplyRecovery(t *testing.T) {
	const question = "請簡介這部影片的核心內容與重點"
	const cue = "數值孔徑影響解析度。"
	const detailed = "# 解析度\n\n- [00:00:00] 數值孔徑影響解析度。\n- 保留引號 \"NA\" 與反斜線 `\\`。\n\n" +
		`波長為 \(\lambda\)，解析度為` + "\n\n" + `\[\frac{\lambda}{2\mathrm{NA}}\]`
	const codeExample = "# 參數範例\n\n```json\n{\"aperture\":1.4}\n```"
	const fallback = "根據影片字幕，相關片段如下：\n• [00:00:00] " + cue
	encoded, err := json.Marshal(detailed)
	if err != nil {
		t.Fatal(err)
	}
	answerField := `{"answer":` + string(encoded)
	truncated := askProviderReply{`{"answer":"# 解析度\n\n- 數值孔徑`, "length"}
	markdown := askProviderReply{detailed, "stop"}
	for _, shared := range []bool{false, true} {
		surface := "workspace"
		if shared {
			surface = "share"
		}
		t.Run(surface, func(t *testing.T) {
			for _, test := range []struct {
				name           string
				replies        []askProviderReply
				want           string
				stopOn         int
				stopBeforeSave bool
				stopAfterSave  bool
				suggested      string
				frame          string
			}{
				{name: "structured", replies: []askProviderReply{{answerField + `,"suggestions":{"similar":["能解釋數值孔徑嗎？"]}}`, "stop"}}, want: detailed, stopAfterSave: true, suggested: "能解釋數值孔徑嗎？"},
				{name: "suggestions truncated", replies: []askProviderReply{{answerField + `,"suggestions":{"similar":["下一題`, "length"}}, want: detailed},
				{name: "prefaced answer without suggestions", replies: []askProviderReply{{"整理結果如下：\n```json\n" + answerField + "}\n```", "stop"}}, want: detailed},
				{name: "prefaced JSON truncated", replies: []askProviderReply{{"整理結果如下：\n```json\n" + answerField + `,"suggestions":{"similar":["下一題`, "length"}}, want: detailed},
				{name: "answer truncated", replies: []askProviderReply{truncated, markdown}, want: detailed, frame: askTestFrame},
				{name: "plain text truncated", replies: []askProviderReply{{"# 解析度\n\n範例 `{\"answer\":\"範例文字\"}`\n\n- 數值孔徑", "length"}, markdown}, want: detailed},
				{name: "markdown with JSON example", replies: []askProviderReply{truncated, {codeExample, "stop"}}, want: codeExample},
				{name: "empty answer", replies: []askProviderReply{{" \n", "stop"}, markdown}, want: detailed},
				{name: "unusable answer", replies: []askProviderReply{{`{"suggestions":{}}`, "stop"}, markdown}, want: detailed},
				{name: "retry unsuccessful", replies: []askProviderReply{truncated, {nil, "stop"}}, want: fallback},
				{name: "short answer", replies: []askProviderReply{{`{"answer":"是。"}`, "stop"}}, want: "是。"},
				{name: "legacy plain text", replies: []askProviderReply{{detailed, ""}}, want: detailed},
				{name: "legacy JSON example", replies: []askProviderReply{{codeExample, ""}}, want: codeExample},
				{name: "stopped before retry", replies: []askProviderReply{truncated}, stopOn: 1},
				{name: "stopped during retry", replies: []askProviderReply{truncated, markdown}, stopOn: 2},
				{name: "stopped before saving", replies: []askProviderReply{truncated, markdown}, stopBeforeSave: true},
			} {
				t.Run(test.name, func(t *testing.T) {
					fixture := newShareServer(t)
					fixture.server.usage = usage.New(fixture.handle, fixture.shares, nil)
					videoID := fixture.seedVideo()
					if _, err := fixture.handle.Exec(`INSERT INTO transcript_segments(video_id, ordinal, start_ms, end_ms, source_text) VALUES (?, 0, 0, 10000, ?)`, videoID, cue); err != nil {
						t.Fatalf("seed transcript: %v", err)
					}
					const generation = "11111111-2222-3333-4444-555555555555"
					const requestID = "recover-answer"
					path := "/api/videos/" + videoID + "/ask"
					historyPath := "/api/videos/" + videoID + "/chat"
					stopPath := "/api/chat/generations/" + generation + "/cancel"
					stopBody := `{}`
					quotaQuery := "SELECT COALESCE(SUM(requests), 0) FROM ai_monthly_usage"
					var cookies map[string]string
					if shared {
						token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true, "ai_anonymous_limit": 1})
						view, _ := openShareView(t, fixture, token, `{}`)
						cookies = map[string]string{share.ViewCookie: view, guestCookieName: strings.Repeat("a", 32)}
						path = "/s/" + token + "/ai"
						historyPath = path
						stopPath = path + "/stop"
						stopBody = fmt.Sprintf(`{"request_id":%q}`, requestID)
						quotaQuery = "SELECT ai_anonymous_used FROM video_shares"
					} else {
						login := signedIn(t, fixture.auth, shareTestOwner)
						cookies = map[string]string{login.Name: login.Value}
					}
					stop := func(wantCancelled bool) {
						reply := fixture.do(http.MethodPost, stopPath, stopBody, cookies)
						marker := `"status":"cancelled"`
						if shared {
							marker = `"cancelled":true`
						}
						if reply.Code != http.StatusOK || strings.Contains(reply.Body.String(), marker) != wantCancelled {
							t.Errorf("stop = %d %s, want cancelled %v", reply.Code, reply.Body.String(), wantCancelled)
						}
					}
					var stopOnNextWrite atomic.Bool
					if test.stopBeforeSave {
						fixture.store.SetClock(func() time.Time {
							if stopOnNextWrite.Swap(false) {
								stop(true)
							}
							return time.Now()
						})
					}
					calls := mockAskReplies(t, fixture, test.replies, func(attempt int) {
						if attempt == test.stopOn {
							stop(true)
						}
						if test.stopBeforeSave && attempt == len(test.replies) {
							stopOnNextWrite.Store(true)
						}
					})
					body := fmt.Sprintf(`{"question":%q,"generation_id":%q,"request_id":%q,"snapshot_time_ms":5000,"frame_data_url":%q}`, question, generation, requestID, test.frame)
					response := decodeAskTestResponse(t, fixture.do(http.MethodPost, path, body, cookies))
					if test.stopAfterSave {
						stop(false)
					}
					history := decodeAskTestResponse(t, fixture.do(http.MethodGet, historyPath, "", cookies))
					seen := calls()
					if len(seen) != len(test.replies) {
						t.Errorf("model calls = %d, want %d", len(seen), len(test.replies))
					}
					if len(seen) > 0 {
						parts := askPromptParts(t, seen[0].Messages)
						elements := decodeAskPromptXML(t, parts)
						if len(elements) == 0 || elements[0].XMLName.Local != "question" || elements[0].Text != question {
							t.Error("model must receive the question in the XML context")
						}
						if test.frame != "" {
							assertAskPromptImage(t, parts)
						}
					}
					for _, call := range seen {
						instruction, _ := call.Messages[0].Content.(string)
						if !strings.Contains(instruction, `\(...\)`) || !strings.Contains(instruction, `\[...\]`) {
							t.Error("model must receive the math format instructions on every answer attempt")
						}
					}
					if len(seen) == 2 {
						if seen[0].ResponseFormat["type"] != "json_object" || seen[1].ResponseFormat != nil {
							t.Errorf("request formats = %v, %v", seen[0].ResponseFormat, seen[1].ResponseFormat)
						}
						if !reflect.DeepEqual(seen[0].Messages[1:], seen[1].Messages[1:]) {
							t.Error("retry changed the video context")
						}
						instruction, _ := seen[1].Messages[0].Content.(string)
						if !strings.Contains(instruction, "只回傳 Markdown 格式的回答正文。") || strings.Contains(instruction, "只回傳 JSON") {
							t.Error("retry must request Markdown without the JSON envelope")
						}
					}
					assertAskCounts(t, fixture, quotaQuery, len(seen))
					if test.stopOn > 0 || test.stopBeforeSave {
						if !response.Cancelled || len(response.Messages) != 0 || len(history.Messages) != 0 {
							t.Fatalf("stopped question left a reply: response %+v, history %+v", response, history)
						}
						return
					}
					if response.Answer != test.want {
						t.Errorf("answer = %q, want %q", response.Answer, test.want)
					}
					for _, messages := range [][]askTestMessage{response.Messages, history.Messages} {
						if len(messages) != 2 || messages[1] != (askTestMessage{Role: "assistant", Content: test.want}) {
							t.Errorf("saved turn = %+v, want the same answer as the response", messages)
						}
					}
					wantNotice := ""
					if test.want == fallback {
						wantNotice = "AI 未能產生完整回答，以下為相關字幕片段。"
					}
					if response.Notice != wantNotice {
						t.Errorf("notice = %q, want %q", response.Notice, wantNotice)
					}
					wantSuggestions := ai.NormalizeSuggestions(nil, question)
					if test.suggested != "" {
						wantSuggestions = ai.NormalizeSuggestions(map[string]any{"similar": []any{test.suggested}}, question)
					}
					if !reflect.DeepEqual(response.Suggestions, wantSuggestions) {
						t.Errorf("suggestions = %+v, want %+v", response.Suggestions, wantSuggestions)
					}
				})
			}
		})
	}
}

type askTestMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type askTestResponse struct {
	Answer      string              `json:"answer"`
	Notice      string              `json:"notice"`
	Cancelled   bool                `json:"cancelled"`
	Messages    []askTestMessage    `json:"messages"`
	Suggestions ai.SuggestionGroups `json:"suggestions"`
}

func decodeAskTestResponse(t *testing.T, response *httptest.ResponseRecorder) askTestResponse {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	assertNoDisclosure(t, response.Body.String())
	var decoded askTestResponse
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return decoded
}

func assertAskCounts(t *testing.T, fixture *shareServer, quotaQuery string, attempts int) {
	t.Helper()
	for _, item := range []struct {
		query string
		want  int
	}{
		{quotaQuery, 1},
		{"SELECT COUNT(*) FROM ai_usage", attempts},
		{"SELECT COUNT(*) FROM ai_activity_questions", 1},
	} {
		var count int
		if err := fixture.handle.QueryRowContext(context.Background(), item.query).Scan(&count); err != nil || count != item.want {
			t.Errorf("%s = %d, %v, want %d", item.query, count, err, item.want)
		}
	}
}
