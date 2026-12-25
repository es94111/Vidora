package share

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

const (
	testOwner = "owner@example.com"
	testOther = "other@example.com"
	// clockStart is an arbitrary instant in the past so expiry arithmetic is
	// obvious at a glance.
	clockStart int64 = 1_700_000_000
)

// harness is one migrated, encrypted database plus a controllable clock, so a
// test can prove that a grant expires rather than waiting for one.
type harness struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	share *Service
	guard sync.Mutex
	clock int64
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("VIDORA_SESSION_SECRET", strings.Repeat("s", 40))
	t.Setenv("VIDORA_GOOGLE_CLIENT_ID", "client")
	t.Setenv("VIDORA_GOOGLE_CLIENT_SECRET", "test-secret")
	t.Setenv("VIDORA_GOOGLE_REDIRECT_URI", "http://localhost/auth/callback")
	t.Setenv("VIDORA_AUTH_ALLOWED_EMAILS", testOwner+","+testOther)

	path := filepath.Join(t.TempDir(), "vidora.sqlite3")
	key, err := hex.DecodeString(strings.Repeat("2f", 32))
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	ctx := context.Background()
	handle, err := testpg.OpenForParity(t, ctx, path, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	current := &harness{t: t, ctx: ctx, store: store.New(handle), clock: clockStart}
	current.share = New(current.store)
	current.share.SetClock(current.now)
	return current
}

func (h *harness) now() int64 {
	h.guard.Lock()
	defer h.guard.Unlock()
	return h.clock
}

func (h *harness) advance(seconds int64) {
	h.guard.Lock()
	defer h.guard.Unlock()
	h.clock += seconds
}

// seedVideo creates a playable video owned by the given account.
func (h *harness) seedVideo(owner, title string) string {
	h.t.Helper()
	video, err := h.store.CreateVideo(h.ctx, title, nil, nil, owner, "")
	if err != nil {
		h.t.Fatalf("create video: %v", err)
	}
	id := textOf(video["id"])
	if _, _, err := h.store.ReplaceMedia(h.ctx, id, "clip.mp4", owner+"/clip.mp4", "video/mp4"); err != nil {
		h.t.Fatalf("replace media: %v", err)
	}
	return id
}

func (h *harness) seedFolder(owner, name string) string {
	h.t.Helper()
	folder, err := h.store.CreateFolder(h.ctx, name, owner)
	if err != nil {
		h.t.Fatalf("create folder: %v", err)
	}
	return textOf(folder["id"])
}

func (h *harness) addToFolder(videoID, folderID, owner string) {
	h.t.Helper()
	if _, err := h.store.UpdateVideo(h.ctx, videoID, map[string]any{"folder_id": folderID}, &owner); err != nil {
		h.t.Fatalf("move video: %v", err)
	}
}

// placeInFolder writes a folder assignment straight to the table. The store
// refuses to move another owner's video, so the stray-row case that folder
// selection has to defend against is seeded directly.
func (h *harness) placeInFolder(videoID, folderID string) {
	h.t.Helper()
	if _, err := h.store.DB().ExecContext(h.ctx,
		"UPDATE videos SET folder_id = ? WHERE id = ?", folderID, videoID); err != nil {
		h.t.Fatalf("place video: %v", err)
	}
}

// create makes a link and hands back both the owner payload and the token from
// its path.
func (h *harness) create(scope Scope, payload map[string]any) (map[string]any, string) {
	h.t.Helper()
	if payload == nil {
		payload = map[string]any{}
	}
	created, err := h.share.Create(h.ctx, scope, testOwner, payload)
	if err != nil {
		h.t.Fatalf("create share: %v", err)
	}
	path, _ := created["path"].(string)
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] != "s" {
		h.t.Fatalf("unexpected path %q", path)
	}
	return created, parts[1]
}

func (h *harness) openWith(token string, payload, identity map[string]any) (Grant, error) {
	return h.share.OpenView(h.ctx, token, payload, "198.51.100.7", identity)
}

func (h *harness) open(token string, payload map[string]any) (Grant, error) {
	return h.openWith(token, payload, nil)
}

func (h *harness) mustOpen(token string, payload map[string]any) Grant {
	h.t.Helper()
	grant, err := h.open(token, payload)
	if err != nil {
		h.t.Fatalf("open view: %v", err)
	}
	return grant
}

func (h *harness) spendAnonymous(shareID string) {
	h.t.Helper()
	err := h.share.transaction(h.ctx, func(tx *sql.Tx) error {
		return SpendAnonymous(h.ctx, tx, shareID)
	})
	if err != nil {
		h.t.Fatalf("spend anonymous: %v", err)
	}
}

func (h *harness) requireOpen(shareID string, anonymous bool) error {
	return h.share.transaction(h.ctx, func(tx *sql.Tx) error {
		return h.share.RequireOpen(h.ctx, tx, shareID, h.now(), anonymous, false)
	})
}

// viewCount reads video_shares.view_count directly: that column is the only
// place capacity is spent.
func (h *harness) viewCount(shareID string) int64 {
	h.t.Helper()
	var count int64
	if err := h.store.DB().QueryRowContext(h.ctx,
		"SELECT view_count FROM video_shares WHERE id = ?", shareID).Scan(&count); err != nil {
		h.t.Fatalf("view count: %v", err)
	}
	return count
}

func (h *harness) rowCount(query string, args ...any) int {
	h.t.Helper()
	var count int
	if err := h.store.DB().QueryRowContext(h.ctx, query, args...).Scan(&count); err != nil {
		h.t.Fatalf("count: %v", err)
	}
	return count
}

func (h *harness) changes(shareID string) []map[string]any {
	h.t.Helper()
	rows, err := changeHistory(h.ctx, h.store.DB(), shareID)
	if err != nil {
		h.t.Fatalf("change history: %v", err)
	}
	return rows
}

// expectStatus asserts a share error's status and user-facing message.
func expectStatus(t *testing.T, err error, status int, message string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %d %q, got nil", status, message)
	}
	gotStatus, gotMessage := StatusOf(err)
	if gotStatus != status || gotMessage != message {
		t.Fatalf("got %d %q, want %d %q", gotStatus, gotMessage, status, message)
	}
}

func TestOpeningALinkIssuesOneGrant(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), map[string]any{"label": "Client"})
	shareID := textOf(created["id"])

	grant := h.mustOpen(token, nil)
	if !ValidToken(grant.Session) {
		t.Fatalf("session %q is not a viewer token", grant.Session)
	}
	if grant.ExpiresAt != clockStart+ViewTTL {
		t.Fatalf("expires_at = %d, want %d", grant.ExpiresAt, clockStart+ViewTTL)
	}
	if grant.ViewerEmail != "" {
		t.Fatalf("viewer_email = %q, want empty", grant.ViewerEmail)
	}
	if count := h.viewCount(shareID); count != 1 {
		t.Fatalf("view_count = %d, want 1", count)
	}
	access, err := h.share.AuthorizedView(h.ctx, token, grant.Session)
	if err != nil {
		t.Fatalf("authorized view: %v", err)
	}
	if access.Share.ID != shareID {
		t.Fatalf("share id = %q, want %q", access.Share.ID, shareID)
	}
	if access.ExpiresAt != grant.ExpiresAt {
		t.Fatalf("access expires_at = %d, want %d", access.ExpiresAt, grant.ExpiresAt)
	}
	// Reusing a grant must not spend capacity a second time.
	if count := h.viewCount(shareID); count != 1 {
		t.Fatalf("view_count = %d after reuse, want 1", count)
	}
}

func TestGrantNeverOutlivesTheLink(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	expiry := clockStart + 600
	_, token := h.create(VideoScope(video), map[string]any{"expires_at": isoOf(expiry)})
	grant := h.mustOpen(token, nil)
	if grant.ExpiresAt != expiry {
		t.Fatalf("expires_at = %d, want the link's %d", grant.ExpiresAt, expiry)
	}
	access, err := h.share.AuthorizedView(h.ctx, token, grant.Session)
	if err != nil {
		t.Fatalf("authorized view: %v", err)
	}
	if access.ExpiresAt != expiry {
		t.Fatalf("access expires_at = %d, want %d", access.ExpiresAt, expiry)
	}
}

func TestExhaustedLinkKeepsExistingGrantsButIssuesNoNewOnes(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), map[string]any{"max_views": 1})
	shareID := textOf(created["id"])

	first := h.mustOpen(token, nil)
	_, err := h.open(token, nil)
	expectStatus(t, err, StatusGone, "這個分享連結已達觀看次數上限。")
	if count := h.viewCount(shareID); count != 1 {
		t.Fatalf("view_count = %d, want 1", count)
	}
	if count := h.rowCount("SELECT COUNT(*) FROM share_views WHERE share_id = ?", shareID); count != 1 {
		t.Fatalf("grants = %d, want 1", count)
	}
	if _, err := h.share.AuthorizedView(h.ctx, token, first.Session); err != nil {
		t.Fatalf("existing grant was rejected after the cap: %v", err)
	}
	if _, err := h.share.ChapterViewPayload(h.ctx, token, first.Session, video); err != nil {
		t.Fatalf("chapter payload was rejected after the cap: %v", err)
	}
}

func TestConcurrentOpenOfOneViewLinkIssuesExactlyOneGrant(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), map[string]any{"max_views": 1})
	shareID := textOf(created["id"])

	const attempts = 8
	var wait sync.WaitGroup
	var guard sync.Mutex
	granted := 0
	rejected := make(map[int]int)
	for index := 0; index < attempts; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			grant, err := h.share.OpenView(h.ctx, token, nil, "198.51.100.7", nil)
			guard.Lock()
			defer guard.Unlock()
			if err != nil {
				status, _ := StatusOf(err)
				rejected[status]++
				return
			}
			if grant.Session == "" {
				t.Errorf("grant has no session")
			}
			granted++
		}()
	}
	wait.Wait()
	if granted != 1 {
		t.Fatalf("granted %d views, want exactly 1 (rejections: %v)", granted, rejected)
	}
	if count := h.rowCount("SELECT COUNT(*) FROM share_views WHERE share_id = ?", shareID); count != 1 {
		t.Fatalf("grants = %d, want 1", count)
	}
	if count := h.viewCount(shareID); count != 1 {
		t.Fatalf("view_count = %d, want 1", count)
	}
}

func TestRevocationAndExpiryAreImmediate(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)

	if err := h.share.Revoke(h.ctx, VideoScope(video), shareID, testOwner); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	_, err := h.share.AuthorizedView(h.ctx, token, grant.Session)
	expectStatus(t, err, StatusGone, "這個分享連結已取消。")
	_, err = h.open(token, nil)
	expectStatus(t, err, StatusGone, "這個分享連結已取消。")

	other := h.seedVideo(testOwner, "Second clip")
	_, token = h.create(VideoScope(other), map[string]any{"expires_at": isoOf(clockStart + 60)})
	grant = h.mustOpen(token, nil)
	h.advance(60)
	_, err = h.share.AuthorizedView(h.ctx, token, grant.Session)
	expectStatus(t, err, StatusGone, "這個分享連結已到期。")
}

func TestPermanentDeleteRemovesEveryShareRecord(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), map[string]any{"allow_ai": true})
	shareID := textOf(created["id"])
	h.mustOpen(token, nil)

	exec := func(statement string, args ...any) {
		h.t.Helper()
		if _, err := h.store.DB().ExecContext(h.ctx, statement, args...); err != nil {
			h.t.Fatalf("exec %s: %v", statement, err)
		}
	}
	// Records that hang off the link without a foreign key, plus the watch and
	// ask history the owner expects to vanish with the link.
	exec("INSERT INTO shared_video_history(viewer_email, share_id, video_id, position_ms, updated_at) VALUES (?, ?, ?, ?, ?)",
		"guest@example.net", shareID, video, 5, "2026-01-01T00:00:00Z")
	exec("INSERT INTO share_ai_requests(share_id, request_hash, scope, owner, month, usage_id, created_at) VALUES (?, ?, 'anonymous', ?, '2026-01', 'usage-1', '2026-01-01T00:00:00Z')",
		shareID, "request-hash", testOwner)
	exec("INSERT INTO share_chat_messages(id, share_id, video_id, viewer_key, role, content, created_at) VALUES (?, ?, ?, 'viewer-1', 'user', '問題', '2026-01-01T00:00:00Z')",
		"msg-1", shareID, video)
	exec("INSERT INTO video_watch_activity(id, session_key, scope_key, session_id, owner, video_id, video_title, share_id, created_at, updated_at, event, status, position, duration, watch_seconds) VALUES (?, 'session-1', 'scope-1', 'sid-1', ?, ?, '標題', ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', 'start', 'playing', 0, 10, 0)",
		"watch-1", testOwner, video, shareID)
	exec("INSERT INTO video_watch_events(id, activity_id, sequence, created_at, received_at, event, position, duration, watch_seconds) VALUES (?, 'watch-1', 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', 'start', 0, 10, 0)", "event-1")
	exec("INSERT INTO ai_activity(id, owner, viewer_type, created_at, updated_at, status, video_id, video_title, share_id, operation, kind, service_name, model) VALUES (?, ?, 'anonymous', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', 'running', ?, '標題', ?, '分享連結提問', 'retrieval', '', '')",
		"ask-1", testOwner, video, shareID)
	exec("INSERT INTO ai_activity_questions(activity_id, request_key, question, snapshot_time_ms) VALUES ('ask-1', 'ask-key-1', '問題文字', 0)")
	exec("INSERT INTO ai_usage(id, owner, kind, model, status, created_at, activity_share_id) VALUES ('usage-1', ?, 'ask', 'test-model', 'ok', '2026-01-01T00:00:00Z', ?)",
		testOwner, shareID)

	// A stranger cannot delete the link, and the failed attempt removes nothing.
	expectStatus(t, h.share.Delete(h.ctx, VideoScope(video), shareID, testOther),
		StatusNotFound, "找不到這個分享連結。")
	if count := h.rowCount("SELECT COUNT(*) FROM video_shares WHERE id = ?", shareID); count != 1 {
		t.Fatalf("shares = %d after foreign delete, want 1", count)
	}

	if err := h.share.Delete(h.ctx, VideoScope(video), shareID, testOwner); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, table := range []struct{ name, column, value string }{
		{"video_shares", "id", shareID},
		{"share_views", "share_id", shareID},
		{"share_daily_views", "share_id", shareID},
		{"shared_video_history", "share_id", shareID},
		{"share_ai_requests", "share_id", shareID},
		{"share_chat_messages", "share_id", shareID},
		{"video_watch_events", "activity_id", "watch-1"},
		{"video_watch_activity", "id", "watch-1"},
		{"ai_activity", "id", "ask-1"},
		{"ai_activity_questions", "activity_id", "ask-1"},
	} {
		if count := h.rowCount("SELECT COUNT(*) FROM "+table.name+" WHERE "+table.column+" = ?", table.value); count != 0 {
			t.Fatalf("%s rows = %d after delete, want 0", table.name, count)
		}
	}
	// The cost ledger is accounting, not link state: it survives the delete.
	if count := h.rowCount("SELECT COUNT(*) FROM ai_usage WHERE activity_share_id = ?", shareID); count != 1 {
		t.Fatalf("ai_usage rows = %d, want 1", count)
	}

	// The token is dead and a second delete reports the link as missing.
	_, err := h.share.OpenView(h.ctx, token, nil, "198.51.100.7", nil)
	expectStatus(t, err, StatusNotFound, "找不到這個分享連結。")
	expectStatus(t, h.share.Delete(h.ctx, VideoScope(video), shareID, testOwner),
		StatusNotFound, "找不到這個分享連結。")
}

func TestPermanentDeleteCleansFolderLinkRecords(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Batch")
	first := h.seedVideo(testOwner, "First clip")
	second := h.seedVideo(testOwner, "Second clip")
	h.addToFolder(first, folder, testOwner)
	h.addToFolder(second, folder, testOwner)
	created, token := h.create(FolderScope(folder), map[string]any{"video_ids": []any{first, second}})
	shareID := textOf(created["id"])
	h.mustOpen(token, nil)

	if count := h.rowCount("SELECT COUNT(*) FROM folder_share_videos WHERE share_id = ?", shareID); count != 2 {
		t.Fatalf("selection rows = %d, want 2", count)
	}
	if count := h.rowCount("SELECT COUNT(*) FROM share_content_changes WHERE share_id = ?", shareID); count != 0 {
		t.Fatalf("initial selection must not journal changes, got %d rows", count)
	}
	// Narrowing the selection journals a removal, so the delete below has
	// change rows (and their deliveries) to sweep.
	if _, err := h.share.UpdateSelection(h.ctx, folder, shareID, testOwner, []any{first}, nil); err != nil {
		t.Fatalf("update selection: %v", err)
	}
	if count := h.rowCount("SELECT COUNT(*) FROM share_content_changes WHERE share_id = ?", shareID); count < 1 {
		t.Fatalf("change journal rows = %d, want at least 1", count)
	}

	if err := h.share.Delete(h.ctx, FolderScope(folder), shareID, testOwner); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, table := range []struct{ name, column, value string }{
		{"video_shares", "id", shareID},
		{"folder_share_videos", "share_id", shareID},
		{"share_content_changes", "share_id", shareID},
		{"share_views", "share_id", shareID},
	} {
		if count := h.rowCount("SELECT COUNT(*) FROM "+table.name+" WHERE "+table.column+" = ?", table.value); count != 0 {
			t.Fatalf("%s rows = %d after delete, want 0", table.name, count)
		}
	}
	if count := h.rowCount("SELECT COUNT(*) FROM share_change_deliveries"); count != 0 {
		t.Fatalf("share_change_deliveries rows = %d after delete, want 0", count)
	}
}

func TestPasswordChangeInvalidatesExistingGrants(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)

	// Protect the link. The grant already handed out must stop working, because
	// it was minted before the link was protected.
	if _, err := h.share.Update(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_settings_revision": 0,
		"password":                   "correct horse battery",
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	_, err := h.share.AuthorizedView(h.ctx, token, grant.Session)
	expectStatus(t, err, StatusUnauthorized, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。")
	_, err = h.open(token, map[string]any{"password": "wrong password"})
	expectStatus(t, err, StatusForbidden, "分享密碼不正確。")
	_, err = h.open(token, nil)
	expectStatus(t, err, StatusForbidden, "分享密碼不正確。")

	fresh := h.mustOpen(token, map[string]any{"password": "correct horse battery"})
	if _, err := h.share.AuthorizedView(h.ctx, token, fresh.Session); err != nil {
		t.Fatalf("fresh grant rejected: %v", err)
	}
}

func TestAllowlistChangeInvalidatesExistingGrants(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)

	if _, err := h.share.Update(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_settings_revision": 0,
		"allowed_emails":             []any{"Guest@Example.NET"},
	}); err != nil {
		t.Fatalf("update allowlist: %v", err)
	}
	_, err := h.share.AuthorizedView(h.ctx, token, grant.Session)
	expectStatus(t, err, StatusUnauthorized, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。")
	_, err = h.open(token, nil)
	expectStatus(t, err, StatusForbidden, "請使用獲准觀看此分享的 Google 帳號登入。")
	denied := map[string]any{"email": "stranger@example.net", "sub": "google-2", "email_verified": true}
	_, err = h.openWith(token, nil, denied)
	expectStatus(t, err, StatusForbidden, "請使用獲准觀看此分享的 Google 帳號登入。")

	allowed := map[string]any{"email": "guest@example.net", "sub": "google-1", "email_verified": true}
	permitted, err := h.openWith(token, nil, allowed)
	if err != nil {
		t.Fatalf("open with the allowlisted address: %v", err)
	}
	if permitted.ViewerEmail != "guest@example.net" {
		t.Fatalf("viewer_email = %q", permitted.ViewerEmail)
	}
	if _, err := h.share.AuthorizedView(h.ctx, token, permitted.Session); err != nil {
		t.Fatalf("allowlisted grant rejected: %v", err)
	}
}

func TestCosmeticChangeKeepsGrantsUsable(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)

	if _, err := h.share.Update(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_settings_revision": 0,
		"label":                      "renamed",
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := h.share.AuthorizedView(h.ctx, token, grant.Session); err != nil {
		t.Fatalf("a cosmetic change expired the grant: %v", err)
	}
	var revision int64
	if err := h.store.DB().QueryRowContext(h.ctx,
		"SELECT settings_revision FROM video_shares WHERE id = ?", shareID).Scan(&revision); err != nil {
		t.Fatalf("revision: %v", err)
	}
	if revision != 1 {
		t.Fatalf("settings_revision = %d, want 1", revision)
	}
}

func TestNormalisingLegacyCapabilitiesKeepsGrantsUsable(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	if _, err := h.store.DB().ExecContext(h.ctx,
		"UPDATE video_shares SET watermark_enabled = 1, watermark_text = ?, subtitles_enabled = 0, allow_chapters = 0 WHERE id = ?",
		"legacy watermark", shareID); err != nil {
		t.Fatalf("set legacy capabilities: %v", err)
	}
	grant := h.mustOpen(token, nil)

	if _, err := h.share.Update(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_settings_revision": 0,
		"label":                      "renamed",
	}); err != nil {
		t.Fatalf("normalise legacy capabilities: %v", err)
	}
	if _, err := h.share.AuthorizedView(h.ctx, token, grant.Session); err != nil {
		t.Fatalf("normalising legacy capabilities expired the grant: %v", err)
	}

	var watermarkEnabled, subtitlesEnabled, allowChapters int
	var watermarkText string
	if err := h.store.DB().QueryRowContext(h.ctx,
		"SELECT watermark_enabled, watermark_text, subtitles_enabled, allow_chapters FROM video_shares WHERE id = ?",
		shareID).Scan(&watermarkEnabled, &watermarkText, &subtitlesEnabled, &allowChapters); err != nil {
		t.Fatalf("read normalised capabilities: %v", err)
	}
	if watermarkEnabled != 0 || watermarkText != DefaultWatermark || subtitlesEnabled != 1 || allowChapters != 1 {
		t.Fatalf("stored capabilities = (%d, %q, %d, %d), want (0, %q, 1, 1)",
			watermarkEnabled, watermarkText, subtitlesEnabled, allowChapters, DefaultWatermark)
	}
}

func TestUpdateRejectsAStaleSettingsRevision(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, _ := h.create(VideoScope(video), nil)
	_, err := h.share.Update(h.ctx, VideoScope(video), textOf(created["id"]), testOwner, map[string]any{
		"expected_settings_revision": 7,
		"label":                      "renamed",
	})
	expectStatus(t, err, StatusConflict, "分享設定已被其他視窗更新，請重新載入後再儲存。")
	_, err = h.share.Update(h.ctx, VideoScope(video), textOf(created["id"]), testOwner, map[string]any{
		"label": "renamed",
	})
	expectStatus(t, err, StatusBadRequest, "請提供正確的分享設定版本。")
}

func TestSourceChangeInvalidatesTheLink(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), nil)
	grant := h.mustOpen(token, nil)

	if _, _, err := h.store.ReplaceMedia(h.ctx, video, "new-clip.mp4", testOwner+"/new-clip.mp4", "video/mp4"); err != nil {
		t.Fatalf("replace media: %v", err)
	}
	_, err := h.share.AuthorizedView(h.ctx, token, grant.Session)
	expectStatus(t, err, StatusGone, "影片來源已變更，請向分享者索取新連結。")
}

func TestFolderShareSelectsOnlyOwnPlayableVideos(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	first := h.seedVideo(testOwner, "Episode one")
	second := h.seedVideo(testOwner, "Episode two")
	foreign := h.seedVideo(testOther, "Someone else's clip")
	h.addToFolder(first, folder, testOwner)
	h.addToFolder(second, folder, testOwner)
	h.placeInFolder(foreign, folder)

	created, token := h.create(FolderScope(folder), map[string]any{"video_ids": []any{first, second}})
	if isFolder, err := h.share.ShareIsFolder(h.ctx, token); err != nil || !isFolder {
		t.Fatalf("ShareIsFolder = %v, %v, want true", isFolder, err)
	}

	grant := h.mustOpen(token, nil)
	view, err := h.share.FolderView(h.ctx, token, grant.Session)
	if err != nil {
		t.Fatalf("folder view: %v", err)
	}
	videos, _ := view["videos"].([]map[string]any)
	if len(videos) != 2 {
		t.Fatalf("folder view returned %d videos, want 2", len(videos))
	}
	for _, entry := range videos {
		if textOf(entry["id"]) == foreign {
			t.Fatal("a foreign video was exposed through the folder share")
		}
	}
	access, err := h.share.AuthorizedVideo(h.ctx, token, grant.Session, first)
	if err != nil {
		t.Fatalf("authorized video: %v", err)
	}
	if access.Share.VideoID == nil || *access.Share.VideoID != first {
		t.Fatalf("authorized video id = %v, want %q", access.Share.VideoID, first)
	}
	if access.Share.ID != textOf(created["id"]) {
		t.Fatalf("authorized video kept share id %q", access.Share.ID)
	}
	_, err = h.share.AuthorizedVideo(h.ctx, token, grant.Session, foreign)
	expectStatus(t, err, StatusGone, "這部影片已不在此分享範圍。")
}

func TestFolderSelectionEditsAreImmediate(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	first := h.seedVideo(testOwner, "Episode one")
	second := h.seedVideo(testOwner, "Episode two")
	h.addToFolder(first, folder, testOwner)
	h.addToFolder(second, folder, testOwner)
	created, token := h.create(FolderScope(folder), map[string]any{"video_ids": []any{first}})
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)

	if _, err := h.share.UpdateSelection(h.ctx, folder, shareID, testOwner,
		[]any{first, second}, nil); err != nil {
		t.Fatalf("update selection: %v", err)
	}
	summary, err := h.share.FolderView(h.ctx, token, grant.Session)
	if err != nil {
		t.Fatalf("folder view: %v", err)
	}
	changes, _ := summary["changes"].(map[string]any)
	if changes == nil || intOf(changes["added"]) != 1 || intOf(changes["removed"]) != 0 {
		t.Fatalf("changes = %v, want one addition", changes)
	}
	history := h.changes(shareID)
	if len(history) != 1 || textOf(history[0]["action"]) != "added" {
		t.Fatalf("change history = %v, want one addition", history)
	}

	// Dropping a video is an immediate change of contents: the existing grant
	// survives, but it no longer reaches the removed video.
	if _, err := h.share.UpdateSelection(h.ctx, folder, shareID, testOwner, []any{first}, nil); err != nil {
		t.Fatalf("update selection: %v", err)
	}
	_, err = h.share.AuthorizedVideo(h.ctx, token, grant.Session, second)
	expectStatus(t, err, StatusGone, "這部影片已不在此分享範圍。")
	if _, err := h.share.AuthorizedVideo(h.ctx, token, grant.Session, first); err != nil {
		t.Fatalf("kept video became unreachable: %v", err)
	}
	if count := h.rowCount("SELECT COUNT(*) FROM share_content_changes WHERE share_id = ?", shareID); count != 2 {
		t.Fatalf("change rows = %d, want 2", count)
	}
}

func TestUpdateSelectionRejectsAStaleContentRevision(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	first := h.seedVideo(testOwner, "Episode one")
	h.addToFolder(first, folder, testOwner)
	created, _ := h.create(FolderScope(folder), map[string]any{"video_ids": []any{first}})
	_, err := h.share.UpdateSelection(h.ctx, folder, textOf(created["id"]), testOwner,
		[]any{first}, 9)
	expectStatus(t, err, StatusConflict, "分享內容已變更，請重新整理後再選取。")
}

func TestFolderSelectionRejectsInvalidVideos(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	foreign := h.seedVideo(testOther, "Someone else's clip")
	h.placeInFolder(foreign, folder)
	_, err := h.share.Create(h.ctx, FolderScope(folder), testOwner, map[string]any{"video_ids": []any{foreign}})
	expectStatus(t, err, StatusBadRequest, "只能選取此資料夾內自己擁有且可播放的影片。")
	_, err = h.share.Create(h.ctx, FolderScope(folder), testOwner, map[string]any{"video_ids": []any{"dup", "dup"}})
	expectStatus(t, err, StatusBadRequest, "請提供不重複的影片清單（最多 1000 部）。")
}

func TestAnonymousAIPolicy(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), map[string]any{
		"allow_ai":           true,
		"ai_anonymous_limit": 1,
	})
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)
	if _, err := h.share.AuthorizedView(h.ctx, token, grant.Session); err != nil {
		t.Fatalf("authorized view: %v", err)
	}

	policy, err := h.share.PolicyFor(h.ctx, shareID)
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	if remaining := policy.Remaining(); remaining == nil || *remaining != 1 {
		t.Fatalf("remaining = %v, want one anonymous request", remaining)
	}
	if err := h.requireOpen(shareID, true); err != nil {
		t.Fatalf("first anonymous request: %v", err)
	}
	h.spendAnonymous(shareID)
	err = h.requireOpen(shareID, true)
	expectStatus(t, err, StatusTooMany, "這個分享連結的匿名 AI 次數已用完。")

	// A signed-in viewer is not limited by the anonymous budget.
	if _, err := h.share.UpdateAI(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_revision":  0,
		"allow_ai":           true,
		"ai_anonymous_limit": nil,
	}); err != nil {
		t.Fatalf("update ai: %v", err)
	}
	err = h.requireOpen(shareID, true)
	expectStatus(t, err, StatusForbidden, "這個分享連結只開放給已登入的觀看者使用 AI。")
	if err := h.requireOpen(shareID, false); err != nil {
		t.Fatalf("signed-in viewer was blocked: %v", err)
	}

	if _, err := h.share.UpdateAI(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_revision": 1,
		"allow_ai":          false,
	}); err != nil {
		t.Fatalf("disable ai: %v", err)
	}
	err = h.requireOpen(shareID, false)
	expectStatus(t, err, StatusForbidden, "分享者未開放這個連結使用 AI。")
}

func TestSearchAllowancePreservesQuestionQuota(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Shared lesson")
	created, _ := h.create(VideoScope(video), map[string]any{
		"allow_ai": true, "ai_anonymous_limit": 1,
	})
	id := textOf(created["id"])
	if _, err := h.store.DB().ExecContext(h.ctx,
		"INSERT INTO admin_users(email, enabled, monthly_limit, created_at, updated_at) VALUES (?, 1, 2, ?, ?)",
		testOther, store.Now(), store.Now()); err != nil {
		t.Fatal(err)
	}
	month := UTCMonth(h.now())
	if _, err := h.store.DB().ExecContext(h.ctx,
		"INSERT INTO ai_monthly_usage(owner, month, requests) VALUES (?, ?, 1)", testOther, month); err != nil {
		t.Fatal(err)
	}
	for _, viewer := range []string{"", testOther} {
		if err := h.share.CheckSearchAllowance(h.ctx, id, viewer); err != nil {
			t.Fatalf("search allowance: %v", err)
		}
	}
	policy, err := h.share.PolicyFor(h.ctx, id)
	if err != nil || policy.AnonymousUsed != 0 {
		t.Fatalf("anonymous usage = %d, err = %v", policy.AnonymousUsed, err)
	}
	if h.rowCount("SELECT COUNT(*) FROM ai_monthly_usage WHERE owner = ? AND month = ? AND requests = 1", testOther, month) != 1 {
		t.Fatal("search check changed monthly usage")
	}
}

func TestUpdateAIRequiresTheCurrentRevision(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, _ := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	_, err := h.share.UpdateAI(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"expected_revision": 4,
		"allow_ai":          true,
	})
	expectStatus(t, err, StatusConflict, "分享 AI 設定已變更，請重新整理後再儲存。")
	if count := h.rowCount("SELECT COUNT(*) FROM admin_audit WHERE action = 'share.ai.policy'"); count != 0 {
		t.Fatalf("a rejected policy change was audited %d times", count)
	}
	if _, err := h.share.UpdateAI(h.ctx, VideoScope(video), shareID, testOwner, map[string]any{
		"allow_ai": true,
	}); err != nil {
		t.Fatalf("update ai: %v", err)
	}
	if count := h.rowCount("SELECT COUNT(*) FROM admin_audit WHERE action = 'share.ai.policy'"); count != 1 {
		t.Fatalf("audit rows = %d, want 1", count)
	}
}

func TestAccessLimitBlocksRepeatedAttempts(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), nil)

	// An open link allows sixty attempts per minute per client.
	for index := 0; index < 60; index++ {
		h.mustOpen(token, nil)
	}
	_, err := h.open(token, nil)
	expectStatus(t, err, StatusTooMany, "嘗試次數過多，請稍後再試。")
	h.advance(61)
	if _, err := h.open(token, nil); err != nil {
		t.Fatalf("the window did not reset: %v", err)
	}
}

func TestProtectedLinkHasATighterAttemptBudget(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), map[string]any{"password": "correct horse battery"})
	for index := 0; index < 10; index++ {
		_, err := h.open(token, map[string]any{"password": "wrong password"})
		expectStatus(t, err, StatusForbidden, "分享密碼不正確。")
	}
	_, err := h.open(token, map[string]any{"password": "correct horse battery"})
	expectStatus(t, err, StatusTooMany, "嘗試次數過多，請稍後再試。")
}

// TestProtectedRateWindowSlidesAcrossTheBucketBoundary pins review 低風險 #15:
// a burst straddling the bucket change must not double the allowance. The
// protected budget is 10 attempts per 600s; clockStart sits 200s into its
// bucket, so +405 lands 5s past the boundary where a fixed window would reset
// while the sliding one still weighs the previous bucket (10 × 595/600 + 1 > 10).
func TestProtectedRateWindowSlidesAcrossTheBucketBoundary(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), map[string]any{"password": "correct horse battery"})
	for index := 0; index < 10; index++ {
		_, err := h.open(token, map[string]any{"password": "wrong password"})
		expectStatus(t, err, StatusForbidden, "分享密碼不正確。")
	}
	h.advance(405)
	_, err := h.open(token, map[string]any{"password": "correct horse battery"})
	expectStatus(t, err, StatusTooMany, "嘗試次數過多，請稍後再試。")
}

func TestOpenViewNeedsACompleteGoogleSetup(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), nil)
	t.Setenv("VIDORA_GOOGLE_CLIENT_ID", "")
	_, err := h.open(token, nil)
	expectStatus(t, err, StatusUnavailable,
		"對外分享需要先設定完整的 Google 登入，才能確保訪客僅有觀看權限。")
}

func TestGoogleIdentityCookieRoundTrip(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), map[string]any{
		"allowed_emails": []any{"Guest@Example.NET"},
	})
	shareID := textOf(created["id"])
	identity := map[string]any{"email": "guest@example.net", "sub": "google-1", "email_verified": true}

	credential, err := h.share.CreateGoogleIdentity(h.ctx, token, identity)
	if err != nil {
		t.Fatalf("create identity: %v", err)
	}
	read, err := h.share.ReadGoogleIdentity(h.ctx, token, credential)
	if err != nil {
		t.Fatalf("read identity: %v", err)
	}
	if read == nil || textOf(read["share_id"]) != shareID || textOf(read["email"]) != "guest@example.net" {
		t.Fatalf("identity = %v", read)
	}
	// The payload is signed, so a flipped byte must not buy access. Flip a
	// character in the middle: the last base64 character only carries a few
	// significant bits, so replacing it can decode to identical bytes.
	tampered := []byte(credential)
	index := len(tampered) / 2
	if tampered[index] == 'A' {
		tampered[index] = 'B'
	} else {
		tampered[index] = 'A'
	}
	if value, err := h.share.ReadGoogleIdentity(h.ctx, token, string(tampered)); err != nil || value != nil {
		t.Fatalf("tampered identity = %v, %v, want nil", value, err)
	}
	// A credential minted for one link must not open another.
	other := h.seedVideo(testOwner, "Second clip")
	_, otherToken := h.create(VideoScope(other), nil)
	if value, err := h.share.ReadGoogleIdentity(h.ctx, otherToken, credential); err != nil || value != nil {
		t.Fatalf("credential crossed links: %v, %v", value, err)
	}
	h.advance(ViewTTL)
	if value, err := h.share.ReadGoogleIdentity(h.ctx, token, credential); err != nil || value != nil {
		t.Fatalf("expired identity = %v, %v, want nil", value, err)
	}
}

func TestInfoReportsTheRequiredFactors(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), map[string]any{
		"password":       "correct horse battery",
		"allowed_emails": []any{"guest@example.net"},
	})
	info, err := h.share.Info(h.ctx, token, nil)
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !info.PasswordRequired || !info.EmailRequired || info.GoogleAuthorized {
		t.Fatalf("info = %+v, want both factors required and no identity yet", info)
	}
	info, err = h.share.Info(h.ctx, token,
		map[string]any{"email": "guest@example.net", "sub": "google-1", "email_verified": true})
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !info.GoogleAuthorized || info.GoogleEmail != "guest@example.net" {
		t.Fatalf("info = %+v, want the allowlisted address authorized", info)
	}
}

func TestNotifyFolderChangesNeedsAMailerButKeepsContent(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	first := h.seedVideo(testOwner, "Episode one")
	second := h.seedVideo(testOwner, "Episode two")
	h.addToFolder(first, folder, testOwner)
	h.addToFolder(second, folder, testOwner)
	created, _ := h.create(FolderScope(folder), map[string]any{"video_ids": []any{first}})
	shareID := textOf(created["id"])
	if _, err := h.share.UpdateSelection(h.ctx, folder, shareID, testOwner,
		[]any{first, second}, nil); err != nil {
		t.Fatalf("update selection: %v", err)
	}
	history := h.changes(shareID)
	if len(history) == 0 {
		t.Fatal("no change records were written")
	}
	changeID := intOf(history[0]["id"])
	request := map[string]any{
		"change_ids": []any{changeID},
		"recipients": []any{"guest@example.net"},
	}

	_, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, request)
	expectStatus(t, err, StatusUnavailable, "SMTP 尚未設定完成；分享內容已保留，未嘗試寄信。")
	// Nothing was claimed, so the content is still intact and a later attempt
	// with a transport can still send.
	if count := h.rowCount(
		"SELECT COUNT(*) FROM share_change_deliveries WHERE change_id = ?", changeID); count != 0 {
		t.Fatalf("a failed request claimed %d deliveries", count)
	}

	mailer := &recordingMailer{}
	h.share.SetMailer(mailer)
	delivered, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, request)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	entries, _ := delivered["deliveries"].([]map[string]any)
	if len(entries) != 1 || textOf(entries[0]["status"]) != "sent" {
		t.Fatalf("deliveries = %v, want one sent delivery", delivered["deliveries"])
	}
	if mailer.sent != 1 {
		t.Fatalf("mailer was called %d times, want 1", mailer.sent)
	}
	// A repeated request must not resend what was already delivered.
	again, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, request)
	if err != nil {
		t.Fatalf("second notify: %v", err)
	}
	entries, _ = again["deliveries"].([]map[string]any)
	if len(entries) != 1 || textOf(entries[0]["status"]) != "sent" {
		t.Fatalf("deliveries after a repeat = %v, want the earlier sent status", again["deliveries"])
	}
	if mailer.sent != 1 {
		t.Fatalf("the repeat sent %d messages, want no resend", mailer.sent)
	}
}

func TestNotifyFolderChangesRecordsUnknownOnTransportFailure(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	first := h.seedVideo(testOwner, "Episode one")
	second := h.seedVideo(testOwner, "Episode two")
	h.addToFolder(first, folder, testOwner)
	h.addToFolder(second, folder, testOwner)
	created, _ := h.create(FolderScope(folder), map[string]any{"video_ids": []any{first}})
	shareID := textOf(created["id"])
	if _, err := h.share.UpdateSelection(h.ctx, folder, shareID, testOwner,
		[]any{first, second}, nil); err != nil {
		t.Fatalf("update selection: %v", err)
	}
	changeID := intOf(h.changes(shareID)[0]["id"])
	mailer := &recordingMailer{fail: true}
	h.share.SetMailer(mailer)
	delivered, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, map[string]any{
		"change_ids": []any{changeID},
		"recipients": []any{"guest@example.net"},
	})
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	entries, _ := delivered["deliveries"].([]map[string]any)
	if len(entries) != 1 || textOf(entries[0]["status"]) != "unknown" {
		t.Fatalf("deliveries = %v, want one unknown outcome", delivered["deliveries"])
	}
	// An unknown outcome is never retried: SMTP may have accepted DATA before
	// the connection broke, so a resend could duplicate mail.
	if _, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, map[string]any{
		"change_ids": []any{changeID},
		"recipients": []any{"guest@example.net"},
	}); err != nil {
		t.Fatalf("second notify: %v", err)
	}
	if mailer.sent != 1 {
		t.Fatalf("the unknown outcome was retried (%d sends)", mailer.sent)
	}
}

func TestNotifyFolderChangesStaysInsideTheAllowlist(t *testing.T) {
	h := newHarness(t)
	folder := h.seedFolder(testOwner, "Series")
	first := h.seedVideo(testOwner, "Episode one")
	second := h.seedVideo(testOwner, "Episode two")
	h.addToFolder(first, folder, testOwner)
	h.addToFolder(second, folder, testOwner)
	created, _ := h.create(FolderScope(folder), map[string]any{
		"video_ids":      []any{first},
		"allowed_emails": []any{"Guest@Example.NET"},
	})
	shareID := textOf(created["id"])
	if _, err := h.share.UpdateSelection(h.ctx, folder, shareID, testOwner,
		[]any{first, second}, nil); err != nil {
		t.Fatalf("update selection: %v", err)
	}
	changeID := intOf(h.changes(shareID)[0]["id"])
	mailer := &recordingMailer{}
	h.share.SetMailer(mailer)

	// A recipient outside the link's allowlist is refused before anything is
	// claimed or sent: the notification audience may never exceed the audience
	// allowed to view the link.
	_, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, map[string]any{
		"change_ids": []any{changeID},
		"recipients": []any{"stranger@example.net"},
	})
	expectStatus(t, err, StatusBadRequest, "通知收件者必須是此分享的指定觀看者。")
	if count := h.rowCount(
		"SELECT COUNT(*) FROM share_change_deliveries WHERE change_id = ?", changeID); count != 0 {
		t.Fatalf("a refused request claimed %d deliveries", count)
	}
	// One stray address vetoes the whole request, even beside a valid one.
	_, err = h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, map[string]any{
		"change_ids": []any{changeID},
		"recipients": []any{"guest@example.net", "stranger@example.net"},
	})
	expectStatus(t, err, StatusBadRequest, "通知收件者必須是此分享的指定觀看者。")
	if mailer.sent != 0 {
		t.Fatalf("mailer was called %d times for refused recipients", mailer.sent)
	}
	// The allowlisted address — matched case-insensitively, like Google
	// sign-in does — still receives the notification.
	delivered, err := h.share.NotifyFolderChanges(h.ctx, folder, shareID, testOwner, map[string]any{
		"change_ids": []any{changeID},
		"recipients": []any{"guest@example.net"},
	})
	if err != nil {
		t.Fatalf("notify allowlisted recipient: %v", err)
	}
	entries, _ := delivered["deliveries"].([]map[string]any)
	if len(entries) != 1 || textOf(entries[0]["status"]) != "sent" || mailer.sent != 1 {
		t.Fatalf("deliveries = %v, sends = %d, want one sent delivery",
			delivered["deliveries"], mailer.sent)
	}
}

// recordingMailer counts messages and can simulate a broken transport.
type recordingMailer struct {
	sent int
	fail bool
}

func (m *recordingMailer) Send(to, subject, body string) error {
	if to == "" || subject == "" || body == "" {
		return errors.New("incomplete message")
	}
	m.sent++
	if m.fail {
		return errors.New("smtp unavailable")
	}
	return nil
}

func TestRequestCodeIsRetired(t *testing.T) {
	err := RequestCode("token", map[string]any{"email": "guest@example.net"}, "1.2.3.4")
	expectStatus(t, err, StatusGone, "已停止寄送電子郵件驗證碼，請改用 Google 登入驗證。")
}

func TestViewerSessionsMustBeReal(t *testing.T) {
	h := newHarness(t)
	video := h.seedVideo(testOwner, "Private source title")
	_, token := h.create(VideoScope(video), nil)
	_, err := h.share.AuthorizedView(h.ctx, token, "short")
	expectStatus(t, err, StatusUnauthorized, "請先通過分享驗證以觀看影片。")
	_, err = h.share.AuthorizedView(h.ctx, token, tokenURLSafe(32))
	expectStatus(t, err, StatusUnauthorized, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。")
}

// TestAdminRevokeNeedsTheAdminRoleAndLeavesATrail covers the cross-account path:
// an administrator cancels someone else's link, and only an administrator may.
func TestAdminRevokeNeedsTheAdminRoleAndLeavesATrail(t *testing.T) {
	h := newHarness(t)
	t.Setenv("VIDORA_ADMIN_EMAILS", "root@example.com")
	video := h.seedVideo(testOwner, "Private source title")
	created, token := h.create(VideoScope(video), nil)
	shareID := textOf(created["id"])
	grant := h.mustOpen(token, nil)

	_, err := h.share.AdminRevoke(h.ctx, testOwner, testOwner, shareID)
	expectStatus(t, err, StatusForbidden, "只有完整管理員可以撤銷其他帳號的分享連結。")
	if _, err := h.share.AuthorizedView(h.ctx, token, grant.Session); err != nil {
		t.Fatalf("a rejected admin revoke still cut the grant: %v", err)
	}

	_, err = h.share.AdminRevoke(h.ctx, "root@example.com", testOwner, "no-such-share")
	expectStatus(t, err, StatusNotFound, "找不到這個分享連結。")

	result, err := h.share.AdminRevoke(h.ctx, "root@example.com", testOwner, shareID)
	if err != nil {
		t.Fatalf("admin revoke: %v", err)
	}
	if revoked, _ := result["revoked"].(bool); !revoked {
		t.Fatalf("result = %v, want revoked", result)
	}
	_, err = h.share.AuthorizedView(h.ctx, token, grant.Session)
	expectStatus(t, err, StatusGone, "這個分享連結已取消。")

	audit, found, err := queryOne(h.ctx, h.store.DB(),
		"SELECT actor, action, target, detail FROM admin_audit WHERE action = 'share.revoke_admin'")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if !found {
		t.Fatal("no audit row for the admin revoke")
	}
	if textOf(audit["actor"]) != "root@example.com" || textOf(audit["target"]) != shareID ||
		textOf(audit["detail"]) != "owner="+testOwner {
		t.Fatalf("audit = %v", audit)
	}
}

// isoOf formats an epoch second the way the API accepts expiry hints.
func isoOf(timestamp int64) string {
	return time.Unix(timestamp, 0).UTC().Format("2006-01-02T15:04:05+00:00")
}
