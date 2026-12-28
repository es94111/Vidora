package web

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/activity"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
	"github.com/es94111/vidora/internal/transport"
)

const (
	shareTestOwner      = "owner@example.com"
	shareTestVideoTitle = "分享影片"
)

// shareServer is a migrated, encrypted database plus the whole /s surface, so a
// test drives the same dispatcher a guest browser reaches.
type shareServer struct {
	t      *testing.T
	server *Server
	handle *sql.DB
	store  *store.Store
	shares *share.Service
	auth   *auth.Manager
	root   string
}

func newShareServer(t *testing.T) *shareServer {
	t.Helper()
	t.Setenv("VIDORA_SESSION_SECRET", strings.Repeat("s", 40))
	t.Setenv("VIDORA_GOOGLE_CLIENT_ID", "client")
	t.Setenv("VIDORA_GOOGLE_CLIENT_SECRET", "test-secret")
	t.Setenv("VIDORA_GOOGLE_REDIRECT_URI", "http://localhost/auth/callback")
	t.Setenv("VIDORA_AUTH_ALLOWED_EMAILS", shareTestOwner)

	static := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(static, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("share.html", "<!doctype html><title>share</title><script>__VIDORA_APP_REVISION__</script>")
	write("share-login.html", "<!doctype html><title>share login</title>")
	write("index.html", "<!doctype html><title>index</title>")
	write("home.html", "<!doctype html><title>home</title>")
	write("app.js", "console.log(1);")
	write("styles.css", "body{}")

	data := t.TempDir()
	key, err := hex.DecodeString(strings.Repeat("2f", 32))
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	ctx := context.Background()
	handle, err := testpg.OpenForParity(t, ctx, filepath.Join(data, "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database := store.New(handle)
	shares := share.New(database)
	originals, err := media.NewLocalStorage(filepath.Join(data, "media"))
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	activityService := activity.New(admin.NewService(database, nil))
	activityService.Shares = shares
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	manager := auth.NewManager(database,
		auth.WithConfig(func() auth.Config {
			return auth.Config{
				ClientID:      "client",
				SessionSecret: strings.Repeat("s", 40),
				AllowedEmails: map[string]bool{shareTestOwner: true},
			}
		}),
		auth.WithClock(func() time.Time { return now }, func() time.Time { return now }),
		auth.WithAllow(func(context.Context, string, map[string]bool) (bool, error) { return true, nil }),
	)
	server, err := New(Options{
		StaticDir:   static,
		Version:     "9.9.9",
		Revision:    "abc123",
		Policy:      &transport.Policy{},
		Store:       database,
		Media:       originals,
		Playback:    media.NewPlaybackCache(originals, filepath.Join(data, "playback")),
		Storyboards: media.NewStoryboardCache(originals, filepath.Join(data, "storyboards")),
		Shares:      shares,
		Activity:    activityService,
		Sessions:    manager,
		LoginLimits: auth.NewLoginLimits(database, func() time.Time { return now }),
		RateLimits:  auth.NewRateLimits(database, func() time.Time { return now }),
		DataDir:     data,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return &shareServer{t: t, server: server, handle: handle, store: database, shares: shares, auth: manager, root: data}
}

// seedVideo creates a playable video owned by the test account.
func (f *shareServer) seedVideo() string {
	f.t.Helper()
	video, err := f.store.CreateVideo(context.Background(), shareTestVideoTitle, nil, nil, shareTestOwner, "")
	if err != nil {
		f.t.Fatalf("create video: %v", err)
	}
	id, _ := video["id"].(string)
	if _, _, err := f.store.ReplaceMedia(context.Background(), id, "clip.mp4", shareTestOwner+"/clip.mp4", "video/mp4"); err != nil {
		f.t.Fatalf("replace media: %v", err)
	}
	return id
}

// shareLink creates a link and returns its token.
func (f *shareServer) shareLink(scope share.Scope, payload map[string]any) string {
	f.t.Helper()
	created, err := f.shares.Create(context.Background(), scope, shareTestOwner, payload)
	if err != nil {
		f.t.Fatalf("create share: %v", err)
	}
	path, _ := created["path"].(string)
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] != "s" {
		f.t.Fatalf("unexpected path %q", path)
	}
	return parts[1]
}

// do issues a request with an optional JSON body and cookies against the whole
// handler stack, including /s header middleware.
func (f *shareServer) do(method, target, body string, cookies map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range cookies {
		request.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func shareErrorOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	payload := map[string]any{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	message, _ := payload["error"].(string)
	return message
}

func TestShareLinkNormalisesAndServesThePage(t *testing.T) {
	fixture := newShareServer(t)
	token := fixture.shareLink(share.VideoScope(fixture.seedVideo()), map[string]any{})

	bare := fixture.do(http.MethodGet, "/s/"+token, "", nil)
	if bare.Code != http.StatusFound {
		t.Fatalf("bare link status = %d, body %s", bare.Code, bare.Body.String())
	}
	if got := bare.Header().Get("Location"); got != "/s/"+token+"/" {
		t.Fatalf("Location = %q", got)
	}

	page := fixture.do(http.MethodGet, "/s/"+token+"/", "", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("page status = %d, body %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "<title>share</title>") {
		t.Fatalf("page body = %s", page.Body.String())
	}
	if got := page.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	if got := page.Header().Get("X-Robots-Tag"); got == "" {
		t.Fatal("X-Robots-Tag is missing")
	}
	if got := page.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
		t.Fatalf("Content-Security-Policy = %q", got)
	}
	// The sharing pages never describe watch records or retention windows.
	if body := page.Body.String(); strings.Contains(body, "90 天") || strings.Contains(body, "觀看事件") {
		t.Fatalf("share page discloses management records: %s", body)
	}
}

func TestShareFrameImagesAreAllowedOnlyOnTheViewingPage(t *testing.T) {
	fixture := newShareServer(t)
	token := fixture.shareLink(share.VideoScope(fixture.seedVideo()),
		map[string]any{"allowed_emails": []string{"viewer@example.com"}})
	for _, tc := range []struct {
		name       string
		pathSuffix string
		status     int
		imgSrc     string
	}{
		{"viewing page", "/", http.StatusOK, "img-src 'self' data:"},
		{"bare link redirect", "", http.StatusFound, "img-src 'self'"},
		{"share login page", "/login", http.StatusOK, "img-src 'self'"},
		{"share info API", "/info", http.StatusOK, "img-src 'self'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := fixture.do(http.MethodGet, "/s/"+token+tc.pathSuffix, "", nil)
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d", response.Code, tc.status)
			}
			policy := response.Header().Get("Content-Security-Policy")
			imgSrc := ""
			for _, entry := range strings.Split(policy, ";") {
				directive := strings.TrimSpace(entry)
				if strings.HasPrefix(directive, "img-src ") {
					imgSrc = directive
					break
				}
			}
			if imgSrc != tc.imgSrc {
				t.Fatalf("image policy = %q, want %q", imgSrc, tc.imgSrc)
			}
			if strings.Count(policy, "data:") != strings.Count(tc.imgSrc, "data:") {
				t.Fatalf("unexpected data: source outside the image policy: %q", policy)
			}
		})
	}
}

func TestShareUnknownLinkAndActionAreNotFound(t *testing.T) {
	fixture := newShareServer(t)

	missing := fixture.do(http.MethodGet, "/s/too-short", "", nil)
	if missing.Code != http.StatusNotFound || shareErrorOf(t, missing) != messageShareLinkMissing {
		t.Fatalf("malformed link = %d %s", missing.Code, missing.Body.String())
	}

	token := fixture.shareLink(share.VideoScope(fixture.seedVideo()), map[string]any{})
	for _, target := range []string{"/s/" + token + "/ai/stop", "/s/" + token + "/nonsense"} {
		recorder := fixture.do(http.MethodGet, target, "", nil)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, body %s", target, recorder.Code, recorder.Body.String())
		}
		if got := shareErrorOf(t, recorder); got != messageShareActionMissing {
			t.Fatalf("%s message = %q", target, got)
		}
	}
}

func TestShareInfoAndLoginPageReportRequirements(t *testing.T) {
	fixture := newShareServer(t)
	token := fixture.shareLink(share.VideoScope(fixture.seedVideo()), map[string]any{"password": "s3cret-pass"})

	info := fixture.do(http.MethodGet, "/s/"+token+"/info", "", nil)
	if info.Code != http.StatusOK {
		t.Fatalf("info status = %d, body %s", info.Code, info.Body.String())
	}
	payload := map[string]any{}
	if err := json.Unmarshal(info.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode info: %v", err)
	}
	if payload["password_required"] != true {
		t.Fatalf("password_required = %v", payload["password_required"])
	}

	// A password link is opened on the share page itself, so the dedicated
	// Google login page only renders for an allowlisted link.
	passwordLogin := fixture.do(http.MethodGet, "/s/"+token+"/login", "", nil)
	if passwordLogin.Code != http.StatusFound {
		t.Fatalf("password login status = %d, body %s", passwordLogin.Code, passwordLogin.Body.String())
	}
	if got := passwordLogin.Header().Get("Location"); got != "/s/"+token+"/" {
		t.Fatalf("password login Location = %q", got)
	}

	allowlisted := fixture.shareLink(share.VideoScope(fixture.seedVideo()),
		map[string]any{"allowed_emails": []string{"viewer@example.com"}})
	page := fixture.do(http.MethodGet, "/s/"+allowlisted+"/login", "", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("google login status = %d, body %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "<title>share login</title>") {
		t.Fatalf("google login body = %s", page.Body.String())
	}
	if got := page.Header().Get("Content-Security-Policy"); !strings.Contains(got, "https://challenges.cloudflare.com") {
		t.Fatalf("login Content-Security-Policy = %q", got)
	}
}

func TestShareOpenIssuesAViewCookieAndDisabledAI(t *testing.T) {
	fixture := newShareServer(t)
	token := fixture.shareLink(share.VideoScope(fixture.seedVideo()), map[string]any{"password": "s3cret-pass"})

	denied := fixture.do(http.MethodGet, "/s/"+token+"/view", "", nil)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated view status = %d, body %s", denied.Code, denied.Body.String())
	}

	wrong := fixture.do(http.MethodPost, "/s/"+token+"/open", `{"password":"wrong-pass"}`, nil)
	if wrong.Code != http.StatusForbidden {
		t.Fatalf("wrong password status = %d, body %s", wrong.Code, wrong.Body.String())
	}

	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{"password":"s3cret-pass"}`, nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	payload := map[string]any{}
	if err := json.Unmarshal(opened.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode open: %v", err)
	}
	view, ok := payload["view"].(map[string]any)
	if !ok {
		t.Fatalf("open payload = %v", payload)
	}
	// A closed link answers with the policy block still present but disabled,
	// which is what the guest page hides the panel on.
	if block, ok := view["ai"].(map[string]any); !ok || block["enabled"] != false {
		t.Fatalf("share view ai block = %v", view["ai"])
	}
	cookie := ""
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			cookie = header
		}
	}
	if cookie == "" {
		t.Fatalf("open did not set %s: %v", share.ViewCookie, opened.Result().Header)
	}
	if !strings.Contains(cookie, "Path=/s/"+token+"/") || !strings.Contains(cookie, "SameSite=Strict") {
		t.Fatalf("view cookie = %q", cookie)
	}
	session := strings.SplitN(strings.SplitN(cookie, ";", 2)[0], "=", 2)[1]

	authorized := fixture.do(http.MethodGet, "/s/"+token+"/view", "",
		map[string]string{share.ViewCookie: session})
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorized view status = %d, body %s", authorized.Code, authorized.Body.String())
	}
	body := map[string]any{}
	if err := json.Unmarshal(authorized.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode view: %v", err)
	}
	view, ok = body["view"].(map[string]any)
	if !ok {
		t.Fatalf("view payload = %v", body)
	}
	if block, ok := view["ai"].(map[string]any); !ok || block["enabled"] != false {
		t.Fatalf("share view ai block = %v", view["ai"])
	}
	if _, ok := view["watermark"]; ok {
		t.Fatalf("share view must not expose visual watermark data: %v", view["watermark"])
	}
}

func TestShareWatchOnlyAcceptsJSON(t *testing.T) {
	fixture := newShareServer(t)
	token := fixture.shareLink(share.VideoScope(fixture.seedVideo()), map[string]any{})

	request := httptest.NewRequest(http.MethodPost, "/s/"+token+"/watch", strings.NewReader("play=1"))
	request.Host = "localhost"
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	fixture.server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("watch status = %d, body %s", recorder.Code, recorder.Body.String())
	}
	if got := shareErrorOf(t, recorder); got != "觀看事件只接受 application/json。" {
		t.Fatalf("watch message = %q", got)
	}
}

// TestShareWatchBelongsToWhoActuallyWatched keeps every playback record with
// the person who watched: a signed-in visitor's own account, while a viewer
// without any identity stays in the anonymous pool — never the content owner.
func TestShareWatchBelongsToWhoActuallyWatched(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", shareTestOwner)
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})

	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open = %d %s", opened.Code, opened.Body.String())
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

	anonymous := fixture.do(http.MethodPost, "/s/"+token+"/watch",
		`{"session_id":"guest-session","event":"start","position":0,"duration":30,"watch_seconds":0}`,
		map[string]string{share.ViewCookie: session})
	if anonymous.Code != http.StatusOK {
		t.Fatalf("anonymous watch = %d %s", anonymous.Code, anonymous.Body.String())
	}

	member := "guest-member@example.test"
	login := signedIn(t, fixture.auth, member)
	watched := fixture.do(http.MethodPost, "/s/"+token+"/watch",
		`{"session_id":"member-session","event":"start","position":0,"duration":30,"watch_seconds":0}`,
		map[string]string{share.ViewCookie: session, login.Name: login.Value})
	if watched.Code != http.StatusOK {
		t.Fatalf("member watch = %d %s", watched.Code, watched.Body.String())
	}

	records, err := fixture.server.activity.ListRecords(context.Background(),
		shareTestOwner, map[string]string{"type": "watch"}, 25)
	if err != nil {
		t.Fatalf("ListRecords: %v", err)
	}
	if records["total"] != 2 {
		t.Fatalf("total = %v", records["total"])
	}
	items, _ := records["items"].([]map[string]any)
	seen := map[string]map[string]any{}
	for _, item := range items {
		if id, _ := item["session_id"].(string); id != "" {
			seen[id] = item
		}
	}
	if row := seen["guest-session"]; row["owner"] != "anonymous" || row["viewer_type"] != "anonymous" {
		t.Fatalf("anonymous row = %v", row)
	}
	if row := seen["member-session"]; row["owner"] != member || row["viewer_type"] != "account" {
		t.Fatalf("member row = %v", row)
	}
}

func TestShareProgressValidatesPositions(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})

	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	cookie := ""
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			cookie = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	if cookie == "" {
		t.Fatal("open did not set a view cookie")
	}
	cookies := map[string]string{share.ViewCookie: cookie}

	bad := fixture.do(http.MethodPost, "/s/"+token+"/progress", `{"position_ms":"1000"}`, cookies)
	if bad.Code != http.StatusBadRequest || shareErrorOf(t, bad) != messageShareBadPosition {
		t.Fatalf("string position = %d %s", bad.Code, bad.Body.String())
	}

	negative := fixture.do(http.MethodPost, "/s/"+token+"/progress", `{"position_ms":-1}`, cookies)
	if negative.Code != http.StatusBadRequest || shareErrorOf(t, negative) != messageShareBadPosition {
		t.Fatalf("negative position = %d %s", negative.Code, negative.Body.String())
	}

	saved := fixture.do(http.MethodPost, "/s/"+token+"/progress", `{"position_ms":1500}`, cookies)
	if saved.Code != http.StatusOK {
		t.Fatalf("save status = %d, body %s", saved.Code, saved.Body.String())
	}
	// Resume positions belong to signed-in members, so an anonymous guest is
	// answered without storing anything.
	payload := map[string]any{}
	if err := json.Unmarshal(saved.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode save: %v", err)
	}
	if payload["saved"] != false {
		t.Fatalf("saved = %v", payload["saved"])
	}

	read := fixture.do(http.MethodGet, "/s/"+token+"/progress", "", cookies)
	if read.Code != http.StatusOK {
		t.Fatalf("read status = %d, body %s", read.Code, read.Body.String())
	}
	position := map[string]any{}
	if err := json.Unmarshal(read.Body.Bytes(), &position); err != nil {
		t.Fatalf("decode read: %v", err)
	}
	if position["position_ms"] != nil {
		t.Fatalf("position_ms = %v", position["position_ms"])
	}
}

// TestSharePlaybackRecordsUseSavedPositions: the view payload and the folder
// listing carry the saved resume position back, so both video lists can mark
// finished playback from the same record the resume point uses.
func TestSharePlaybackRecordsUseSavedPositions(t *testing.T) {
	fixture := newShareServer(t)
	ctx := context.Background()
	viewSession := func(token string) string {
		fixture.t.Helper()
		opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
		if opened.Code != http.StatusOK {
			fixture.t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
		}
		for _, header := range opened.Result().Header.Values("Set-Cookie") {
			if strings.HasPrefix(header, share.ViewCookie+"=") {
				return strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
			}
		}
		fixture.t.Fatal("open did not set a view cookie")
		return ""
	}
	signedCookies := func(view string) map[string]string {
		cookies := map[string]string{share.ViewCookie: view}
		for name, value := range fixture.cookie() {
			cookies[name] = value
		}
		return cookies
	}

	videoID := fixture.seedVideo()
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	anonymous := map[string]string{share.ViewCookie: viewSession(token)}
	signed := signedCookies(anonymous[share.ViewCookie])

	anonymousView := fixture.do(http.MethodGet, "/s/"+token+"/view", "", anonymous)
	if anonymousView.Code != http.StatusOK {
		t.Fatalf("anonymous view status = %d, body %s", anonymousView.Code, anonymousView.Body.String())
	}
	anonymousBody := map[string]any{}
	if err := json.Unmarshal(anonymousView.Body.Bytes(), &anonymousBody); err != nil {
		t.Fatalf("decode anonymous view: %v", err)
	}
	anonymousPayload, _ := anonymousBody["view"].(map[string]any)
	if anonymousPayload["position_ms"] != nil {
		t.Fatalf("anonymous position_ms = %v", anonymousPayload["position_ms"])
	}

	save := fixture.do(http.MethodPost, "/s/"+token+"/progress", `{"position_ms":1500}`, signed)
	if save.Code != http.StatusOK || !strings.Contains(save.Body.String(), `"saved":true`) {
		t.Fatalf("save = %d %s", save.Code, save.Body.String())
	}
	signedView := fixture.do(http.MethodGet, "/s/"+token+"/view", "", signed)
	if signedView.Code != http.StatusOK {
		t.Fatalf("signed view status = %d, body %s", signedView.Code, signedView.Body.String())
	}
	signedBody := map[string]any{}
	if err := json.Unmarshal(signedView.Body.Bytes(), &signedBody); err != nil {
		t.Fatalf("decode signed view: %v", err)
	}
	signedPayload, _ := signedBody["view"].(map[string]any)
	if signedPayload["position_ms"] != float64(1500) {
		t.Fatalf("signed position_ms = %v", signedPayload["position_ms"])
	}

	folder, err := fixture.store.CreateFolder(ctx, "課程", shareTestOwner)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	folderID, _ := folder["id"].(string)
	folderVideo := func(title string) string {
		fixture.t.Helper()
		created, err := fixture.store.CreateVideo(ctx, title, &folderID, nil, shareTestOwner, "")
		if err != nil {
			fixture.t.Fatalf("create video: %v", err)
		}
		id, _ := created["id"].(string)
		if _, _, err := fixture.store.ReplaceMedia(ctx, id, "clip.mp4", shareTestOwner+"/clip.mp4", "video/mp4"); err != nil {
			fixture.t.Fatalf("replace media: %v", err)
		}
		return id
	}
	first := folderVideo("第一課")
	second := folderVideo("第二課")
	folderToken := fixture.shareLink(share.FolderScope(folderID),
		map[string]any{"video_ids": []any{first, second}})
	folderCookies := signedCookies(viewSession(folderToken))

	saved := fixture.do(http.MethodPost, "/s/"+folderToken+"/videos/"+first+"/progress", `{"position_ms":119500}`, folderCookies)
	if saved.Code != http.StatusOK || !strings.Contains(saved.Body.String(), `"saved":true`) {
		t.Fatalf("folder save = %d %s", saved.Code, saved.Body.String())
	}
	listing := fixture.do(http.MethodGet, "/s/"+folderToken+"/videos", "", folderCookies)
	if listing.Code != http.StatusOK {
		t.Fatalf("listing status = %d, body %s", listing.Code, listing.Body.String())
	}
	listed := map[string]any{}
	if err := json.Unmarshal(listing.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode listing: %v", err)
	}
	folderPayload, _ := listed["folder"].(map[string]any)
	videos, _ := folderPayload["videos"].([]any)
	if len(videos) != 2 {
		t.Fatalf("folder videos = %v", folderPayload["videos"])
	}
	positions := map[string]any{}
	for _, entry := range videos {
		item, _ := entry.(map[string]any)
		id, _ := item["id"].(string)
		positions[id] = item["position_ms"]
	}
	if positions[first] != float64(119500) {
		t.Fatalf("finished video position_ms = %v", positions[first])
	}
	if positions[second] != nil {
		t.Fatalf("unwatched video position_ms = %v", positions[second])
	}
}

// cookie signs the fixture owner in, so /api requests pass the access gate.
func (f *shareServer) cookie() map[string]string {
	f.t.Helper()
	token := f.auth.CreateSession(context.Background(), shareTestOwner, "subject-owner", "go-test", "127.0.0.1")
	return map[string]string{auth.CookieName: token}
}

// TestShareManagementRoutesReachTheirHandlers pins the /api/videos/{id}/shares
// collection and item routes; a dispatcher that only matched the item form used
// to answer 找不到這個路徑。 for the collection.
func TestShareManagementRoutesReachTheirHandlers(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	cookies := fixture.cookie()
	base := "/api/videos/" + videoID + "/shares"

	list := fixture.do(http.MethodGet, base, "", cookies)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, body %s", list.Code, list.Body.String())
	}
	listed := map[string]any{}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if _, ok := listed["shares"].([]any); !ok {
		t.Fatalf("list payload = %v", listed)
	}
	if _, ok := listed["sharing_enabled"].(bool); !ok {
		t.Fatalf("list payload = %v", listed)
	}

	create := fixture.do(http.MethodPost, base, `{"password":"s3cret-pass"}`, cookies)
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.Code, create.Body.String())
	}
	created := map[string]any{}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	sharePayload, _ := created["share"].(map[string]any)
	shareID, _ := sharePayload["id"].(string)
	if shareID == "" {
		t.Fatalf("create payload = %v", created)
	}

	revision, ok := sharePayload["settings_revision"].(float64)
	if !ok {
		t.Fatalf("create payload has no settings revision: %v", created)
	}
	update := fixture.do(http.MethodPut, base+"/"+shareID,
		fmt.Sprintf(`{"label":"新標籤","expected_settings_revision":%d}`, int(revision)), cookies)
	if update.Code != http.StatusOK {
		t.Fatalf("update status = %d, body %s", update.Code, update.Body.String())
	}

	revoke := fixture.do(http.MethodDelete, base+"/"+shareID, "", cookies)
	if revoke.Code != http.StatusOK || !strings.Contains(revoke.Body.String(), `"revoked":true`) {
		t.Fatalf("revoke = %d %s", revoke.Code, revoke.Body.String())
	}

	// ?permanent=1 deletes the link and its records instead of cancelling it.
	deleted := fixture.do(http.MethodDelete, base+"/"+shareID+"?permanent=1", "", cookies)
	if deleted.Code != http.StatusOK || !strings.Contains(deleted.Body.String(), `"deleted":true`) {
		t.Fatalf("delete = %d %s", deleted.Code, deleted.Body.String())
	}
	relister := map[string]any{}
	rel := fixture.do(http.MethodGet, base, "", cookies)
	if err := json.Unmarshal(rel.Body.Bytes(), &relister); err != nil {
		t.Fatalf("decode list after delete: %v", err)
	}
	if remaining, _ := relister["shares"].([]any); len(remaining) != 0 {
		t.Fatalf("shares after delete = %v, want empty", remaining)
	}
	again := fixture.do(http.MethodDelete, base+"/"+shareID+"?permanent=1", "", cookies)
	if again.Code != http.StatusNotFound || shareErrorOf(t, again) != "找不到這個分享連結。" {
		t.Fatalf("repeat delete = %d %s", again.Code, again.Body.String())
	}

	if other := fixture.do(http.MethodPost, base+"/"+shareID, `{}`, cookies); other.Code != http.StatusNotFound {
		t.Fatalf("unexpected method = %d %s", other.Code, other.Body.String())
	}
}

// TestFolderShareManagementRoutes mirrors the video routes for folders.
func TestFolderShareManagementRoutes(t *testing.T) {
	fixture := newShareServer(t)
	folder, err := fixture.store.CreateFolder(context.Background(), "資料夾", shareTestOwner)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	folderID, _ := folder["id"].(string)
	cookies := fixture.cookie()
	base := "/api/folders/" + folderID + "/shares"

	list := fixture.do(http.MethodGet, base, "", cookies)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, body %s", list.Code, list.Body.String())
	}

	create := fixture.do(http.MethodPost, base, `{}`, cookies)
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.Code, create.Body.String())
	}
	created := map[string]any{}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	sharePayload, _ := created["share"].(map[string]any)
	shareID, _ := sharePayload["id"].(string)
	if shareID == "" {
		t.Fatalf("create payload = %v", created)
	}

	if unknown := fixture.do(http.MethodGet, "/api/folders/nope/shares", "", cookies); unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown folder = %d %s", unknown.Code, unknown.Body.String())
	}

	// Folder links answer the same permanent delete as video links.
	deleted := fixture.do(http.MethodDelete, base+"/"+shareID+"?permanent=1", "", cookies)
	if deleted.Code != http.StatusOK || !strings.Contains(deleted.Body.String(), `"deleted":true`) {
		t.Fatalf("delete = %d %s", deleted.Code, deleted.Body.String())
	}
	again := fixture.do(http.MethodDelete, base+"/"+shareID+"?permanent=1", "", cookies)
	if again.Code != http.StatusNotFound || shareErrorOf(t, again) != "找不到這個分享連結。" {
		t.Fatalf("repeat delete = %d %s", again.Code, again.Body.String())
	}
}

// TestWatchActivityNeedsASessionAndAJSONBody mirrors server.py's
// _watch_activity, whose 401 message differs from the generic one.
func TestWatchActivityNeedsASessionAndAJSONBody(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	target := "/api/videos/" + videoID + "/watch"

	// Sign-in is enabled here, so the API gate answers before the handler; the
	// handler's own 記錄觀看活動需要登入。 only shows up while sign-in is off.
	anonymous := fixture.do(http.MethodPost, target, `{"event":"heartbeat"}`, nil)
	if anonymous.Code != http.StatusUnauthorized || shareErrorOf(t, anonymous) != messageSignInRequired {
		t.Fatalf("anonymous = %d %s", anonymous.Code, anonymous.Body.String())
	}

	signedIn := fixture.do(http.MethodPost, target, `{"event":"heartbeat"}`, fixture.cookie())
	if signedIn.Code != http.StatusBadRequest {
		t.Fatalf("bad body = %d %s", signedIn.Code, signedIn.Body.String())
	}
}

// TestShareCaptionsSplitParagraphCues pins the guest-side one-sentence rule
// (一句一段): paragraph cues stored before segmentation existed reach the
// guest caption track and view payload already cut into sentences.
func TestShareCaptionsSplitParagraphCues(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	owner := shareTestOwner
	if _, err := fixture.store.ReplaceSegments(context.Background(), videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 20000,
			"source_text":     "第一句原文在這裡。第二句原文在這裡。",
			"translated_text": "第一句翻譯在這裡。第二句翻譯在這裡。",
		},
	}, &owner, nil); err != nil {
		fixture.t.Fatalf("replace segments: %v", err)
	}
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		fixture.t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	session := ""
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			session = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	if session == "" {
		fixture.t.Fatal("open did not set a view cookie")
	}
	cookies := map[string]string{share.ViewCookie: session}

	view := fixture.do(http.MethodGet, "/s/"+token+"/view", "", cookies)
	if view.Code != http.StatusOK {
		fixture.t.Fatalf("view status = %d, body %s", view.Code, view.Body.String())
	}
	body := map[string]any{}
	if err := json.Unmarshal(view.Body.Bytes(), &body); err != nil {
		fixture.t.Fatalf("decode view: %v", err)
	}
	payload, _ := body["view"].(map[string]any)
	captionsPayload, _ := payload["captions"].(map[string]any)
	segments, _ := captionsPayload["segments"].([]any)
	if len(segments) != 2 {
		fixture.t.Fatalf("view segments = %d (%v), want 2", len(segments), segments)
	}
	cues, _ := captionsPayload["translation_cues"].([]any)
	if len(cues) != 2 {
		fixture.t.Fatalf("view translation cues = %d (%v), want 2", len(cues), cues)
	}

	track := fixture.do(http.MethodGet, "/s/"+token+"/captions/translated.vtt", "", cookies)
	if track.Code != http.StatusOK {
		fixture.t.Fatalf("track status = %d, body %s", track.Code, track.Body.String())
	}
	text := track.Body.String()
	if got := strings.Count(text, " --> "); got != 2 {
		t.Fatalf("guest cues = %d, want 2:\n%s", got, text)
	}
	for _, want := range []string{"第一句翻譯在這裡", "第二句翻譯在這裡"} {
		if !strings.Contains(text, want+"\n") && !strings.HasSuffix(strings.TrimRight(text, "\n"), want) {
			t.Errorf("guest track misses %q as its own cue:\n%s", want, text)
		}
	}
}

// One sentence with long pauses used to join the lines of the whole video to sentences.
func TestSharedChineseLinesFitTheirWidth(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	owner := shareTestOwner
	rows, at := []map[string]any{}, 0
	say := func(pause int, clauses ...string) {
		start, words := at, []any{}
		for _, clause := range clauses {
			for _, r := range clause {
				words = append(words, map[string]any{"text": string(r), "start_ms": at, "end_ms": at + 90})
				at += 150
			}
			at += pause
		}
		at -= pause
		rows = append(rows, map[string]any{"start_ms": start, "end_ms": at, "source_text": strings.Join(clauses, ""), "word_timings": words})
	}
	say(2800, "先把課本闔上，", "輕輕地閉上眼睛，", "再想一想答案。")
	say(0, "這個實驗為什麼重要，是因為如果每個人都用同一台儀器量測的，大家就可以互相比較結果，誤差就會變小，最後也會更容易找到原因。")
	if _, err := fixture.store.ReplaceSegments(context.Background(), videoID, rows, &owner, nil); err != nil {
		t.Fatal(err)
	}
	payload, err := fixture.server.shareCaptionPayload(context.Background(), &share.Share{ID: "test", VideoID: &videoID, Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	lines, field := payload["translation_cues"].([]any), "text"
	if len(lines) == 0 {
		lines, field = payload["segments"].([]any), "translated_text"
	}
	for _, raw := range lines {
		if line := textOf(raw.(map[string]any)[field]); line == "" || utf8.RuneCountInString(line) > 20 {
			t.Errorf("a line of %d characters: %q", utf8.RuneCountInString(line), line)
		}
	}
}

func TestSharedGroupedCaptionsKeepTheBilingualSentenceTogether(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	owner := shareTestOwner
	start, end := int64(280), int64(4280)
	const translated = "Windows 和 Mac 的世紀對決，看看哪一台筆電更適合你的日常使用"
	if _, err := fixture.store.ReplaceSegments(context.Background(), videoID, []map[string]any{
		{"id": "first", "start_ms": start, "end_ms": 640, "source_text": "Windows", "translated_text": translated},
		{"id": "second", "start_ms": 640, "end_ms": end, "source_text": "versus Mac."},
	}, &owner, []store.TranslationCueInput{{
		StartMs: &start, EndMs: &end, Text: translated, SourceSegmentIDs: []string{"first", "second"},
	}}); err != nil {
		t.Fatal(err)
	}
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", "{}", nil)
	cookies := map[string]string{}
	for _, cookie := range opened.Result().Cookies() {
		cookies[cookie.Name] = cookie.Value
	}
	if opened.Code != http.StatusOK || cookies[share.ViewCookie] == "" {
		t.Fatalf("open returned %d: %s", opened.Code, opened.Body)
	}
	view := fixture.do(http.MethodGet, "/s/"+token+"/view", "", cookies)
	if view.Code != http.StatusOK {
		t.Fatalf("view returned %d: %s", view.Code, view.Body)
	}
	payload := decodeJSON(t, view)["view"].(map[string]any)["captions"].(map[string]any)
	cues := mapsOf(payload["translation_cues"].([]any))
	if len(cues) != 1 || cues[0]["source_text"] != "Windows versus Mac." || cues[0]["source_segment_ids"] != nil {
		t.Fatalf("shared grouped cue = %+v", cues)
	}
	trackPath := "/s/" + token + "/captions/bilingual.vtt"
	paged := fixture.do(http.MethodGet, trackPath, "", cookies)
	if pages := strings.Count(paged.Body.String(), " --> "); paged.Code != http.StatusOK || pages != 1 ||
		strings.Count(paged.Body.String(), "Windows versus Mac.\n"+translated) != 1 {
		t.Errorf("shared VTT must match the single player cue without repeating the source, got %d: %s", paged.Code, paged.Body)
	}

	if _, err := fixture.store.UpdateSettings(context.Background(), videoID, map[string]any{"max_line_chars": 40}, &owner); err != nil {
		t.Fatal(err)
	}
	track := fixture.do(http.MethodGet, trackPath, "", cookies)
	if track.Code != http.StatusOK || strings.Count(track.Body.String(), " --> ") != 1 ||
		!strings.Contains(track.Body.String(), "00:00:00.280 --> 00:00:04.280\nWindows versus Mac.\n"+translated) {
		t.Fatalf("bilingual share track returned %d: %s", track.Code, track.Body)
	}
}

// TestShareCaptionsFollowCaptionBudget pins that the guest caption track is
// cut to the owner's caption budget — one 16-character line by default — like
// every owner download.
func TestShareCaptionsFollowCaptionBudget(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	owner := shareTestOwner
	if _, err := fixture.store.ReplaceSegments(context.Background(), videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 9000, "source_text": "", "translated_text": strings.Repeat("字", 50)},
	}, &owner, nil); err != nil {
		fixture.t.Fatalf("replace segments: %v", err)
	}
	token := fixture.shareLink(share.VideoScope(videoID), map[string]any{})
	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		fixture.t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	session := ""
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			session = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	if session == "" {
		fixture.t.Fatal("open did not set a view cookie")
	}
	track := fixture.do(http.MethodGet, "/s/"+token+"/captions/translated.vtt", "",
		map[string]string{share.ViewCookie: session})
	if track.Code != http.StatusOK {
		fixture.t.Fatalf("track status = %d, body %s", track.Code, track.Body.String())
	}
	if got := strings.Count(track.Body.String(), " --> "); got != 3 {
		t.Errorf("guest cues = %d, want 3 one-line cues:\n%s", got, track.Body.String())
	}
}
