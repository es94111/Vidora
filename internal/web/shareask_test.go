package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/share"
)

// openShareView redeems a link and returns the view cookie plus the decoded
// body, so a test can also read the policy block the guest page receives.
func openShareView(t *testing.T, fixture *shareServer, token, body string) (string, map[string]any) {
	t.Helper()
	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", body, nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open = %d %s", opened.Code, opened.Body.String())
	}
	payload := map[string]any{}
	if err := json.Unmarshal(opened.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode open: %v", err)
	}
	session := ""
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			session = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	if session == "" {
		t.Fatal("open did not set the view cookie")
	}
	return session, payload
}

// viewerDisclosure is the management vocabulary the viewer-facing answers must
// never carry, per AGENTS.md.
var viewerDisclosure = []string{"觀看事件", "管理紀錄", "保存 90 天", "活動紀錄", "本次觀看有效至"}

func assertNoDisclosure(t *testing.T, body string) {
	t.Helper()
	for _, token := range viewerDisclosure {
		if strings.Contains(body, token) {
			t.Errorf("viewer-facing answer discloses %q: %s", token, body)
		}
	}
}

func TestShareAskRecordsTheQuestionForEveryViewer(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", shareTestOwner)
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true})
	view, _ := openShareView(t, fixture, token, `{}`)

	anonymous := fixture.do(http.MethodPost, "/s/"+token+"/ai",
		`{"question":"這支影片在說什麼？","request_id":"request-anon","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view})
	if anonymous.Code != http.StatusOK {
		t.Fatalf("anonymous ask = %d %s", anonymous.Code, anonymous.Body.String())
	}
	assertNoDisclosure(t, anonymous.Body.String())

	member := "guest-member@example.test"
	login := signedIn(t, fixture.auth, member)
	memberAsk := fixture.do(http.MethodPost, "/s/"+token+"/ai",
		`{"question":"重點是什麼？","request_id":"request-member","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view, login.Name: login.Value})
	if memberAsk.Code != http.StatusOK {
		t.Fatalf("member ask = %d %s", memberAsk.Code, memberAsk.Body.String())
	}
	assertNoDisclosure(t, memberAsk.Body.String())

	type activityRow struct{ owner, viewerType, operation, status, kind string }
	rows := []activityRow{}
	result, err := fixture.handle.QueryContext(context.Background(),
		"SELECT owner, viewer_type, operation, status, kind FROM ai_activity ORDER BY created_at, rowid")
	if err != nil {
		t.Fatalf("query activity: %v", err)
	}
	for result.Next() {
		var row activityRow
		if err := result.Scan(&row.owner, &row.viewerType, &row.operation, &row.status, &row.kind); err != nil {
			t.Fatalf("scan activity: %v", err)
		}
		rows = append(rows, row)
	}
	result.Close()
	if len(rows) != 2 {
		t.Fatalf("activity rows = %+v", rows)
	}
	if rows[0] != (activityRow{"anonymous", "anonymous", "分享連結提問", "retrieval", "retrieval"}) {
		t.Fatalf("anonymous row = %+v", rows[0])
	}
	if rows[1] != (activityRow{member, "account", "分享連結提問", "retrieval", "retrieval"}) {
		t.Fatalf("member row = %+v", rows[1])
	}

	// A retrieval-only question runs no inference, so it costs nothing.
	usage := 0
	if err := fixture.handle.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM ai_usage").Scan(&usage); err != nil {
		t.Fatalf("usage count: %v", err)
	}
	if usage != 0 {
		t.Fatalf("ai_usage rows = %d", usage)
	}

	// The questions reach the administrator activity list with their text.
	records, err := fixture.server.activity.ListRecords(context.Background(),
		shareTestOwner, map[string]string{"type": "ai"}, 25)
	if err != nil {
		t.Fatalf("ListRecords: %v", err)
	}
	if records["total"] != 2 {
		t.Fatalf("total = %v", records["total"])
	}
	items, _ := records["items"].([]map[string]any)
	questions := map[string]map[string]any{}
	for _, item := range items {
		if text, _ := item["question"].(string); text != "" {
			questions[text] = item
		}
	}
	if row := questions["這支影片在說什麼？"]; row == nil || row["owner"] != "anonymous" || row["viewer_type"] != "anonymous" {
		t.Fatalf("anonymous question = %v", row)
	}
	if row := questions["重點是什麼？"]; row == nil || row["owner"] != member || row["viewer_type"] != "account" {
		t.Fatalf("member question = %v", row)
	}
}

func TestShareAskPolicyMemoryAndHistory(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()

	closed := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	closedView, closedPayload := openShareView(t, fixture, closed, `{}`)
	if block, _ := closedPayload["view"].(map[string]any); block == nil {
		t.Fatalf("closed view = %v", closedPayload)
	} else if ai, _ := block["ai"].(map[string]any); ai == nil || ai["enabled"] != false {
		t.Fatalf("closed ai block = %v", block["ai"])
	}
	ask := fixture.do(http.MethodPost, "/s/"+closed+"/ai",
		`{"question":"可以問嗎？","request_id":"request-closed","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: closedView})
	if ask.Code != http.StatusForbidden || shareErrorOf(t, ask) != "分享者未開放這個連結使用 AI。" {
		t.Fatalf("closed ask = %d %s", ask.Code, ask.Body.String())
	}

	token := fixture.shareLink(share.VideoScope(videoID),
		map[string]any{"allow_ai": true, "ai_anonymous_limit": 2})
	view, payload := openShareView(t, fixture, token, `{}`)
	block, _ := payload["view"].(map[string]any)
	ai, _ := block["ai"].(map[string]any)
	if ai == nil || ai["enabled"] != true {
		t.Fatalf("open ai block = %v", block["ai"])
	}
	anonymous, _ := ai["anonymous"].(map[string]any)
	if anonymous == nil || anonymous["configured"] != true || anonymous["limit"] != float64(2) ||
		anonymous["remaining"] != float64(2) {
		t.Fatalf("anonymous pool = %v", anonymous)
	}

	// A signed-out visitor keeps the turn under a guest cookie key, exactly
	// like a signed-in visitor keeps one under their viewer key.
	guest := fixture.do(http.MethodPost, "/s/"+token+"/ai",
		`{"question":"匿名的問題","request_id":"request-guest","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view})
	if guest.Code != http.StatusOK {
		t.Fatalf("guest ask = %d %s", guest.Code, guest.Body.String())
	}
	var guestReply map[string]any
	if err := json.Unmarshal(guest.Body.Bytes(), &guestReply); err != nil {
		t.Fatalf("decode guest reply: %v", err)
	}
	if messages, _ := guestReply["messages"].([]any); len(messages) != 2 {
		t.Fatalf("anonymous memory = %v", messages)
	}
	if memory, _ := guestReply["memory"].(map[string]any); memory == nil || memory["enabled"] != true ||
		memory["authenticated"] != false || memory["scope"] != "guest" {
		t.Fatalf("anonymous memory state = %v", guestReply["memory"])
	}
	guestID := ""
	for _, header := range guest.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, guestCookieName+"=") {
			guestID = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	if !guestIDPattern.MatchString(guestID) {
		t.Fatalf("guest cookie = %q", guestID)
	}

	// A signed-in visitor keeps the turn under their own viewer key.
	member := "guest-member@example.test"
	login := signedIn(t, fixture.auth, member)
	saved := fixture.do(http.MethodPost, "/s/"+token+"/ai",
		`{"question":"登入者的問題","request_id":"request-member","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view, login.Name: login.Value})
	if saved.Code != http.StatusOK {
		t.Fatalf("member ask = %d %s", saved.Code, saved.Body.String())
	}
	var savedReply map[string]any
	if err := json.Unmarshal(saved.Body.Bytes(), &savedReply); err != nil {
		t.Fatalf("decode saved reply: %v", err)
	}
	messages, _ := savedReply["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("saved turn = %v", messages)
	}
	if memory, _ := savedReply["memory"].(map[string]any); memory == nil || memory["enabled"] != true ||
		memory["scope"] != "viewer" {
		t.Fatalf("member memory state = %v", savedReply["memory"])
	}

	// Each visitor reloads their own conversation after a fresh page load.
	memberCookies := map[string]string{share.ViewCookie: view, login.Name: login.Value}
	history := fixture.do(http.MethodGet, "/s/"+token+"/ai", "", memberCookies)
	if history.Code != http.StatusOK {
		t.Fatalf("history = %d %s", history.Code, history.Body.String())
	}
	var historyReply map[string]any
	if err := json.Unmarshal(history.Body.Bytes(), &historyReply); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if items, _ := historyReply["messages"].([]any); len(items) != 2 {
		t.Fatalf("history messages = %v", items)
	}
	guestCookies := map[string]string{share.ViewCookie: view, guestCookieName: guestID}
	guestHistory := fixture.do(http.MethodGet, "/s/"+token+"/ai", "", guestCookies)
	if err := json.Unmarshal(guestHistory.Body.Bytes(), &historyReply); err != nil {
		t.Fatalf("decode guest history: %v", err)
	}
	if items, _ := historyReply["messages"].([]any); len(items) != 2 {
		t.Fatalf("restored guest history = %v", items)
	}

	cleared := fixture.do(http.MethodDelete, "/s/"+token+"/ai", "", guestCookies)
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", cleared.Code, cleared.Body.String())
	}
	var clearReply map[string]any
	if err := json.Unmarshal(cleared.Body.Bytes(), &clearReply); err != nil {
		t.Fatalf("decode clear: %v", err)
	}
	if clearReply["deleted"] != float64(2) {
		t.Fatalf("deleted = %v", clearReply["deleted"])
	}
	after := fixture.do(http.MethodGet, "/s/"+token+"/ai", "", guestCookies)
	if err := json.Unmarshal(after.Body.Bytes(), &historyReply); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if items, _ := historyReply["messages"].([]any); len(items) != 0 {
		t.Fatalf("cleared guest history = %v", items)
	}

	// Clearing one visitor never touches the other, and a visitor who never
	// asked has nothing to read or clear.
	memberHistory := fixture.do(http.MethodGet, "/s/"+token+"/ai", "", memberCookies)
	if err := json.Unmarshal(memberHistory.Body.Bytes(), &historyReply); err != nil {
		t.Fatalf("decode member history: %v", err)
	}
	if items, _ := historyReply["messages"].([]any); len(items) != 2 {
		t.Fatalf("member history after guest clear = %v", items)
	}
	anonymousHistory := fixture.do(http.MethodGet, "/s/"+token+"/ai", "",
		map[string]string{share.ViewCookie: view})
	if err := json.Unmarshal(anonymousHistory.Body.Bytes(), &historyReply); err != nil {
		t.Fatalf("decode anonymous history: %v", err)
	}
	if items, _ := historyReply["messages"].([]any); len(items) != 0 {
		t.Fatalf("anonymous history = %v", items)
	}
}

func TestShareAskRejectsDuplicateRequestsAndStops(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true})
	view, _ := openShareView(t, fixture, token, `{}`)

	body := `{"question":"重複的問題","request_id":"request-repeat","snapshot_time_ms":0}`
	first := fixture.do(http.MethodPost, "/s/"+token+"/ai", body, map[string]string{share.ViewCookie: view})
	if first.Code != http.StatusOK {
		t.Fatalf("first ask = %d %s", first.Code, first.Body.String())
	}
	second := fixture.do(http.MethodPost, "/s/"+token+"/ai", body, map[string]string{share.ViewCookie: view})
	if second.Code != http.StatusConflict ||
		shareErrorOf(t, second) != "這個問題已送出，請勿重複送出；請稍候取得結果。" {
		t.Fatalf("resend = %d %s", second.Code, second.Body.String())
	}
	count := 0
	if err := fixture.handle.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM ai_activity").Scan(&count); err != nil {
		t.Fatalf("count activity: %v", err)
	}
	if count != 1 {
		t.Fatalf("activity rows = %d", count)
	}

	// A stop for a request that never claimed an inference changes nothing.
	stop := fixture.do(http.MethodPost, "/s/"+token+"/ai/stop",
		`{"request_id":"request-repeat"}`, map[string]string{share.ViewCookie: view})
	if stop.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", stop.Code, stop.Body.String())
	}
	var stopReply map[string]any
	if err := json.Unmarshal(stop.Body.Bytes(), &stopReply); err != nil {
		t.Fatalf("decode stop: %v", err)
	}
	if stopReply["cancelled"] != false {
		t.Fatalf("stop reply = %v", stopReply)
	}
	bad := fixture.do(http.MethodPost, "/s/"+token+"/ai/stop",
		`{"request_id":"bad id!"}`, map[string]string{share.ViewCookie: view})
	if bad.Code != http.StatusBadRequest || shareErrorOf(t, bad) != "請求識別碼格式不正確。" {
		t.Fatalf("bad stop = %d %s", bad.Code, bad.Body.String())
	}
}

func TestShareFolderAskNeedsASelectedVideo(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	folder, err := fixture.store.CreateFolder(context.Background(), "資料夾", shareTestOwner)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	folderID, _ := folder["id"].(string)
	if _, err := fixture.store.MoveVideos(context.Background(), []string{videoID}, folderID,
		shareTestOwner, false); err != nil {
		t.Fatalf("move video: %v", err)
	}
	token := fixture.shareLink(share.FolderScope(folderID),
		map[string]any{"allow_ai": true, "video_ids": []string{videoID}})
	view, payload := openShareView(t, fixture, token, `{}`)
	if folder, _ := payload["folder"].(map[string]any); folder == nil ||
		folder["ai"] == nil {
		t.Fatalf("folder open payload = %v", payload)
	}

	topLevel := fixture.do(http.MethodPost, "/s/"+token+"/ai",
		`{"question":"還沒選片","request_id":"request-folder","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view})
	if topLevel.Code != http.StatusNotFound || shareErrorOf(t, topLevel) != messageSharePickVideo {
		t.Fatalf("top-level folder ask = %d %s", topLevel.Code, topLevel.Body.String())
	}

	nested := fixture.do(http.MethodPost, "/s/"+token+"/videos/"+videoID+"/ai",
		`{"question":"資料夾裡的問題","request_id":"request-folder-video","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view})
	if nested.Code != http.StatusOK {
		t.Fatalf("nested ask = %d %s", nested.Code, nested.Body.String())
	}
	count := 0
	if err := fixture.handle.QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM ai_activity").Scan(&count); err != nil {
		t.Fatalf("count activity: %v", err)
	}
	if count != 1 {
		t.Fatalf("activity rows = %d", count)
	}
	assertNoDisclosure(t, nested.Body.String())
}

// The shared question degrades the same way: one shorter rebuilt request after
// a length refusal, with an operational notice and no policy error.
func TestShareAskDegradesWhenTheModelRefusesLongRequest(t *testing.T) {
	provider, calls := refuseOnceProvider(t)
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	seedLongTranscript(t, fixture, videoID)
	fixture.server.environment = map[string]string{
		"VIDORA_CHAT_API_KEY":  "test-key",
		"VIDORA_CHAT_BASE_URL": provider.URL,
	}
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{"allow_ai": true})
	view, _ := openShareView(t, fixture, token, `{}`)

	ask := fixture.do(http.MethodPost, "/s/"+token+"/ai",
		`{"question":"請簡介這部影片的核心內容與重點","request_id":"request-degrade","snapshot_time_ms":0}`,
		map[string]string{share.ViewCookie: view})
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
}
