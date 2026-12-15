package admin

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

// These scenarios mirror the branches tests/test_admin*.py exercises against
// the real schema: the guards only matter when a row already exists, so the
// service is driven through a migrated SQLite file rather than stubs.

const (
	adminOwner  = "owner@example.test"
	adminStaff  = "admin@example.test"
	adminOther  = "other@example.test"
	adminSecret = "sk-test-0123456789"
)

var adminNow = time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)

func adminStore(t *testing.T, environment map[string]string) *Service {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := testpg.OpenForParity(t, context.Background(), filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	if environment == nil {
		environment = map[string]string{}
	}
	if _, ok := environment["VIDORA_KEY_ENCRYPTION_KEY"]; !ok {
		environment["VIDORA_KEY_ENCRYPTION_KEY"] = base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	}
	service := NewService(store.New(handle), environment)
	service.Now = func() time.Time { return adminNow }
	return service
}

func ptr(value string) *string { return &value }

func mustExec(t *testing.T, service *Service, statement string, args ...any) {
	t.Helper()
	if _, err := service.Store.DB().ExecContext(context.Background(), statement, args...); err != nil {
		t.Fatalf("exec %q: %v", statement, err)
	}
}

func auditRows(t *testing.T, service *Service, action string) []map[string]any {
	t.Helper()
	rows, err := queryMaps(context.Background(), service.Store.DB(),
		"SELECT actor, action, target, detail FROM admin_audit WHERE action = ? ORDER BY created_at", action)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	return rows
}

func TestListUsersDerivesEffectiveFields(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", adminStaff)
	service := adminStore(t, map[string]string{"VIDORA_AUTH_ALLOWED_EMAILS": "invited@example.test"})
	ctx := context.Background()
	mustExec(t, service, "INSERT INTO videos(id, title, owner, settings_json, created_at) VALUES (?, ?, ?, '{}', ?)",
		"video-1", "First", adminOwner, pythonISO(adminNow))
	mustExec(t, service, "INSERT INTO ai_monthly_usage(owner, month, requests) VALUES (?, '2026-05', 7)", adminOwner)
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "display_name": "Owner"}, nil); err != nil {
		t.Fatalf("create user: %v", err)
	}
	result, err := service.ListUsers(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	items := result["items"].([]map[string]any)
	byEmail := map[string]map[string]any{}
	for _, item := range items {
		byEmail[stringValue(item["email"])] = item
	}
	owner := byEmail[adminOwner]
	if owner["video_count"] != int64(1) || owner["month_used"] != int64(7) {
		t.Fatalf("counters = %v/%v", owner["video_count"], owner["month_used"])
	}
	if owner["membership_role"] != "user" || owner["is_admin"] != false {
		t.Fatalf("owner role = %v/%v", owner["membership_role"], owner["is_admin"])
	}
	staff := byEmail[adminStaff]
	if staff["is_admin"] != true || staff["admin_role"] != "admin" || staff["membership_role"] != "admin" {
		t.Fatalf("staff row = %v", staff)
	}
	if staff["enabled"] != true && staff["enabled"] != int64(1) {
		t.Fatalf("staff enabled = %v", staff["enabled"])
	}
	if _, ok := byEmail["invited@example.test"]; ok {
		t.Fatal("environment allowlist entries must not be synced unless they are staff")
	}
}

func TestListUsersFilters(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", adminStaff)
	t.Setenv("VIDORA_OPERATOR_EMAILS", "operator@example.test")
	service := adminStore(t, nil)
	ctx := context.Background()
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "membership_role": "guest"}, nil); err != nil {
		t.Fatalf("create guest: %v", err)
	}
	guests, err := service.ListUsers(ctx, map[string]string{"membership_role": "guest"})
	if err != nil || guests["total"] != 1 {
		t.Fatalf("guest filter = %v, %v", guests["total"], err)
	}
	if _, err := service.ListUsers(ctx, map[string]string{"membership_role": "owner"}); StatusOf(err) != 400 {
		t.Fatalf("bad membership filter = %v", err)
	}
	if _, err := service.ListUsers(ctx, map[string]string{"enabled": "2"}); StatusOf(err) != 400 {
		t.Fatalf("bad enabled filter = %v", err)
	}
	operators, err := service.ListUsers(ctx, map[string]string{"membership_role": "user", "q": "operator"})
	if err != nil {
		t.Fatalf("operator filter: %v", err)
	}
	if operators["total"] != 1 {
		t.Fatalf("operator rows = %v", operators["total"])
	}
}

func TestSaveUserRejectsReservedFieldsAndStaffChanges(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", adminStaff)
	t.Setenv("VIDORA_OPERATOR_EMAILS", "operator@example.test")
	service := adminStore(t, nil)
	ctx := context.Background()
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "role": "admin"}, nil); StatusOf(err) != 400 {
		t.Fatalf("reserved field = %v", err)
	}
	if _, err := service.SaveUser(ctx, "operator@example.test", map[string]any{
		"email": adminOther, "membership_role": "guest"}, ptr(adminOther)); StatusOf(err) != 403 {
		t.Fatalf("operator membership = %v", err)
	}
	if _, err := service.SaveUser(ctx, "operator@example.test", map[string]any{
		"email": adminStaff}, nil); StatusOf(err) != 403 {
		t.Fatalf("operator staff target = %v", err)
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "enabled": false}, ptr(adminStaff)); StatusOf(err) != 409 {
		t.Fatalf("disable staff = %v", err)
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "membership_role": "guest"}, ptr(adminStaff)); StatusOf(err) != 409 {
		t.Fatalf("demote staff = %v", err)
	}
}

func TestSaveUserValidatesMembership(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", adminStaff)
	service := adminStore(t, nil)
	ctx := context.Background()
	for _, payload := range []map[string]any{
		{"email": adminOwner, "membership_role": "owner"},
		{"email": "not-an-email"},
	} {
		if _, err := service.SaveUser(ctx, adminStaff, payload, nil); StatusOf(err) != 400 {
			t.Fatalf("payload %v = %v", payload, err)
		}
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOther, "monthly_limit": nil}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOther}, nil); StatusOf(err) != 409 {
		t.Fatalf("duplicate = %v", err)
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "display_name": "x"}, ptr("missing@example.test")); StatusOf(err) != 404 {
		t.Fatalf("missing update = %v", err)
	}
}

func TestSaveUserGuestCancelsQueuedJobs(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", adminStaff)
	service := adminStore(t, nil)
	ctx := context.Background()
	mustExec(t, service, "INSERT INTO videos(id, title, owner, settings_json, created_at) VALUES ('v1', 't', ?, '{}', ?)",
		adminOwner, pythonISO(adminNow))
	mustExec(t, service, "INSERT INTO processing_jobs(id, video_id, status, step, kind, created_at, updated_at) "+
		"VALUES ('job-queued', 'v1', 'queued', '排隊中', 'pipeline', ?, ?)", pythonISO(adminNow), pythonISO(adminNow))
	mustExec(t, service, "INSERT INTO videos(id, title, owner, settings_json, created_at) VALUES ('v2', 't', ?, '{}', ?)",
		adminOwner, pythonISO(adminNow))
	mustExec(t, service, "INSERT INTO processing_jobs(id, video_id, status, step, kind, created_at, updated_at) "+
		"VALUES ('job-running', 'v2', 'running', '轉錄', 'pipeline', ?, ?)", pythonISO(adminNow), pythonISO(adminNow))
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{"email": adminOwner}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "membership_role": "guest"}, ptr(adminOwner)); err != nil {
		t.Fatalf("guest save: %v", err)
	}
	rows, err := queryMaps(ctx, service.Store.DB(),
		"SELECT id, status, cancel_requested, membership_cancel_on_requeue FROM processing_jobs ORDER BY id")
	if err != nil {
		t.Fatalf("read jobs: %v", err)
	}
	if rows[0]["id"] != "job-queued" || rows[0]["status"] != "cancelled" || rows[0]["cancel_requested"] != int64(1) {
		t.Fatalf("queued job = %v", rows[0])
	}
	if rows[1]["status"] != "running" || rows[1]["membership_cancel_on_requeue"] != int64(1) {
		t.Fatalf("running job = %v", rows[1])
	}
	logs, err := queryMaps(ctx, service.Store.DB(), "SELECT message FROM job_events WHERE job_id = 'job-queued'")
	if err != nil || len(logs) != 1 {
		t.Fatalf("job events = %v, %v", logs, err)
	}
}

func TestDisableAndRevokeWriteRevokedAccounts(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{"email": adminOwner}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.SaveUser(ctx, adminStaff, map[string]any{
		"email": adminOwner, "enabled": false}, ptr(adminOwner)); err != nil {
		t.Fatalf("disable: %v", err)
	}
	allowed, err := service.AccountAllowed(ctx, adminOwner)
	if err != nil || allowed {
		t.Fatalf("disabled account allowed = %v, %v", allowed, err)
	}
	if _, err := service.RevokeUser(ctx, adminStaff, "missing@example.test"); StatusOf(err) != 404 {
		t.Fatalf("revoke missing = %v", err)
	}
	if err := service.Store.RegisterPushDevice(ctx, "ab", adminOwner, "jti", "production"); err != nil {
		t.Fatalf("register push device: %v", err)
	}
	if err := service.Store.RegisterPushDevice(ctx, "cd", "other@example.test", "jti", "production"); err != nil {
		t.Fatalf("register push device: %v", err)
	}
	if _, err := service.RevokeUser(ctx, adminStaff, adminOwner); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	rows, err := queryMaps(ctx, service.Store.DB(),
		"SELECT revoked_before FROM revoked_accounts WHERE email = ?", adminOwner)
	if err != nil || len(rows) != 1 {
		t.Fatalf("revoked row = %v, %v", rows, err)
	}
	if devices, _ := service.Store.PushDevicesFor(ctx, adminOwner); len(devices) != 0 {
		t.Fatalf("revoking sessions must forget the account's phones, kept %v", devices)
	}
	if devices, _ := service.Store.PushDevicesFor(ctx, "other@example.test"); len(devices) != 1 {
		t.Fatalf("other accounts' phones must stay, got %v", devices)
	}
	if len(auditRows(t, service, "user.revoke_sessions")) != 1 {
		t.Fatal("revoke must be audited")
	}
}

func TestKeyEncryptionRoundTrip(t *testing.T) {
	service := adminStore(t, nil)
	ciphertext, err := service.encrypt(adminSecret, "key-1")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if strings.Contains(ciphertext, adminSecret) {
		t.Fatal("ciphertext leaked the secret")
	}
	plain, err := service.decrypt(ciphertext, "key-1", ciphertextLabel)
	if err != nil || plain != adminSecret {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	if _, err := service.decrypt(ciphertext, "key-2", ciphertextLabel); StatusOf(err) != 503 {
		t.Fatalf("wrong key id = %v", err)
	}
	broken := adminStore(t, map[string]string{"VIDORA_KEY_ENCRYPTION_KEY": "short"})
	if _, err := broken.encrypt(adminSecret, "key-1"); StatusOf(err) != 503 {
		t.Fatalf("bad key = %v", err)
	}
}

func TestSaveAndListKeys(t *testing.T) {
	t.Setenv("VIDORA_CHAT_API_KEY", "sk-environment")
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": "sk-environment"})
	ctx := context.Background()
	created, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "Primary", "secret": adminSecret}, nil)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	keyID := stringValue(created["id"])
	if created["masked"] != "••••••••" || created["source"] != "database" || created["enabled"] != true {
		t.Fatalf("public key = %v", created)
	}
	if created["fingerprint"] != "0d3b560722915d2f" {
		t.Fatalf("fingerprint = %v", created["fingerprint"])
	}
	listed, err := service.ListKeys(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list keys: %v", err)
	}
	items := listed["items"].([]map[string]any)
	if len(items) != 3 {
		t.Fatalf("key count = %d", len(items))
	}
	byID := map[string]map[string]any{}
	for _, item := range items {
		byID[stringValue(item["id"])] = item
	}
	if _, ok := byID[keyID]["ciphertext"]; ok {
		t.Fatal("ciphertext must never leave the service")
	}
	if byID["environment:chat"]["masked"] != "已設定" || byID["environment:chat"]["read_only"] != true {
		t.Fatalf("environment chat = %v", byID["environment:chat"])
	}
	// Speech-to-text follows the chat provider until it gets its own key.
	if byID["environment:transcription"]["masked"] != "已設定" {
		t.Fatalf("environment transcription = %v", byID["environment:transcription"])
	}
	paged, err := service.ListKeys(ctx, map[string]string{"q": "primary", "limit": "1"})
	if err != nil || paged["total"] != 1 {
		t.Fatalf("search = %v, %v", paged["total"], err)
	}
	if _, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "X", "secret": adminSecret}, ptr("environment:chat")); StatusOf(err) != 409 {
		t.Fatalf("environment save = %v", err)
	}
	if _, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "X"}, nil); StatusOf(err) != 400 {
		t.Fatalf("missing secret = %v", err)
	}
}

func TestDeleteKeyGuardsReferences(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	created, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "Primary", "secret": adminSecret}, nil)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	keyID := stringValue(created["id"])
	mustExec(t, service, "INSERT INTO ai_services(id, name, kind, base_url, model, key_id, created_at, updated_at) "+
		"VALUES ('service-1', 'Chat', 'chat', 'https://api.example.test/v1', 'gpt', ?, ?, ?)",
		keyID, pythonISO(adminNow), pythonISO(adminNow))
	if _, err := service.DeleteKey(ctx, adminStaff, keyID); StatusOf(err) != 409 {
		t.Fatalf("referenced delete = %v", err)
	}
	mustExec(t, service, "DELETE FROM ai_services WHERE id = 'service-1'")
	if _, err := service.DeleteKey(ctx, adminStaff, keyID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := service.DeleteKey(ctx, adminStaff, keyID); StatusOf(err) != 404 {
		t.Fatalf("second delete = %v", err)
	}
	if _, err := service.DeleteKey(ctx, adminStaff, "environment:chat"); StatusOf(err) != 409 {
		t.Fatalf("environment delete = %v", err)
	}
}

func TestListRecordsFiltersAndRedacts(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	ctx := context.Background()
	mustExec(t, service, "INSERT INTO ai_usage(id, owner, kind, model, operation, video_id, status, created_at) "+
		"VALUES ('usage-1', ?, 'chat', 'm', 'chat', 'video-1', 'success', ?)", adminOwner, "2026-05-01T00:00:00+00:00")
	mustExec(t, service, "INSERT INTO service_errors(id, owner, source, message, created_at) VALUES ('error-1', ?, 'api', ?, ?)",
		adminOwner, "boom "+adminSecret, "2026-05-02T00:00:00+00:00")
	if _, err := service.ListRecords(ctx, "errors", map[string]string{"resolved": "maybe"}, 100); StatusOf(err) != 400 {
		t.Fatalf("resolved filter = %v", err)
	}
	if _, err := service.ListRecords(ctx, "errors", map[string]string{"from": "2026/05/01"}, 100); StatusOf(err) != 400 {
		t.Fatalf("date format = %v", err)
	}
	if _, err := service.ListRecords(ctx, "usage", map[string]string{"from": "2026-05-03", "to": "2026-05-01"}, 100); StatusOf(err) != 400 {
		t.Fatalf("date order = %v", err)
	}
	errorsPage, err := service.ListRecords(ctx, "errors", map[string]string{"resolved": "0", "q": "boom"}, 100)
	if err != nil {
		t.Fatalf("list errors: %v", err)
	}
	items := errorsPage["items"].([]map[string]any)
	if len(items) != 1 || strings.Contains(stringValue(items[0]["message"]), adminSecret) {
		t.Fatalf("error row = %v", items)
	}
	if !strings.Contains(stringValue(items[0]["message"]), "[已隱藏金鑰]") {
		t.Fatalf("redaction = %v", items[0]["message"])
	}
	groups, err := service.UsageGroups(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("usage groups: %v", err)
	}
	if groups["total"] != 1 || groups["events"] != 1 || groups["grouped_by"] != "video" {
		t.Fatalf("groups = %v", groups)
	}
	if _, err := service.ListRecords(ctx, "usage", map[string]string{"group": "owner"}, 100); StatusOf(err) != 400 {
		t.Fatalf("unknown group = %v", err)
	}
	if _, err := service.ListRecords(ctx, "usage", map[string]string{"group": "video", "video_id": UsageNoVideo}, 100); err != nil {
		t.Fatalf("no-video group: %v", err)
	}
	if _, err := service.ListRecords(ctx, "usage", map[string]string{"limit": "x"}, 100); StatusOf(err) != 400 {
		t.Fatalf("paging = %v", err)
	}
}

func TestJobLogsAndResolveError(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	mustExec(t, service, "INSERT INTO videos(id, title, owner, settings_json, created_at) VALUES ('v1', 't', ?, '{}', ?)",
		adminOwner, pythonISO(adminNow))
	mustExec(t, service, "INSERT INTO processing_jobs(id, video_id, status, step, kind, created_at, updated_at) "+
		"VALUES ('job-1', 'v1', 'failed', '轉錄', 'pipeline', ?, ?)", pythonISO(adminNow), pythonISO(adminNow))
	mustExec(t, service, "INSERT INTO job_events(job_id, level, stage, message, created_at) "+
		"VALUES ('job-1', 'error', '轉錄', 'failed with token=abc', ?)", pythonISO(adminNow))
	if _, err := service.JobLogs(ctx, "missing", map[string]string{}); StatusOf(err) != 404 {
		t.Fatalf("missing job = %v", err)
	}
	logs, err := service.JobLogs(ctx, "job-1", map[string]string{})
	if err != nil || logs["total"] != 1 {
		t.Fatalf("logs = %v, %v", logs, err)
	}
	if _, err := service.JobLogs(ctx, "job-1", map[string]string{"after": "x"}); StatusOf(err) != 400 {
		t.Fatalf("cursor = %v", err)
	}
	mustExec(t, service, "INSERT INTO service_errors(id, source, message, created_at) VALUES ('error-1', 'api', 'x', ?)",
		pythonISO(adminNow))
	if _, err := service.ResolveError(ctx, adminStaff, "missing", true); StatusOf(err) != 404 {
		t.Fatalf("resolve missing = %v", err)
	}
	if _, err := service.ResolveError(ctx, adminStaff, "error-1", "yes"); StatusOf(err) != 400 {
		t.Fatalf("resolve type = %v", err)
	}
	result, err := service.ResolveError(ctx, adminStaff, "error-1", true)
	if err != nil || result["resolved"] != true {
		t.Fatalf("resolve = %v, %v", result, err)
	}
	if len(auditRows(t, service, "error.resolve")) != 1 {
		t.Fatal("resolve must be audited")
	}
}

func TestExportCSVNeutralisesFormulas(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	mustExec(t, service, "INSERT INTO ai_usage(id, owner, kind, model, operation, status, error, created_at) "+
		"VALUES ('usage-1', ?, 'chat', 'm', 'chat', 'error', '=cmd|calc', ?)", adminOwner, "2026-05-01T00:00:00+00:00")
	body, total, err := service.ExportCSV(ctx, adminStaff, "usage", map[string]string{})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if total != 1 {
		t.Fatalf("total = %d", total)
	}
	text := string(body)
	if !strings.HasPrefix(text, "\ufeffid,owner,service_name") {
		t.Fatalf("header = %q", text[:40])
	}
	if !strings.Contains(text, "'=cmd|calc") {
		t.Fatalf("formula not neutralised: %q", text)
	}
	if !strings.Contains(text, "\r\n") {
		t.Fatal("CSV must use CRLF row endings")
	}
	if _, _, err := service.ExportCSV(ctx, adminStaff, "jobs", nil); StatusOf(err) != 404 {
		t.Fatalf("unknown kind = %v", err)
	}
	if len(auditRows(t, service, "logs.export")) != 0 {
		t.Fatal("log export must not write an audit row")
	}
}

func TestRetentionSettingsAndCleanup(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	current, err := service.Retention(ctx)
	if err != nil {
		t.Fatalf("retention: %v", err)
	}
	if current["usage_days"] != int64(90) || current["audit_days"] != int64(365) || current["minimum_audit_days"] != 30 {
		t.Fatalf("defaults = %v", current)
	}
	if _, err := service.SaveRetention(ctx, adminStaff, map[string]any{"audit_days": 29}); StatusOf(err) != 400 {
		t.Fatalf("audit floor = %v", err)
	}
	saved, err := service.SaveRetention(ctx, adminStaff, map[string]any{"usage_days": 7, "error_days": 8})
	if err != nil || saved["usage_days"] != int64(7) || saved["audit_days"] != int64(365) {
		t.Fatalf("saved = %v, %v", saved, err)
	}
	if len(auditRows(t, service, "retention.update")) != 1 {
		t.Fatal("retention change must be audited")
	}
	mustExec(t, service, "INSERT INTO ai_usage(id, owner, kind, model, status, created_at) VALUES ('old', 'a', 'chat', 'm', 'success', ?)",
		"2020-01-01T00:00:00+00:00")
	result, err := service.Cleanup(ctx, "system", false)
	if err != nil || result["deleted"].(map[string]int)["usage"] != 1 {
		t.Fatalf("cleanup = %v, %v", result, err)
	}
	skipped, err := service.Cleanup(ctx, "system", false)
	if err != nil || skipped["skipped"] != true {
		t.Fatalf("second cleanup = %v, %v", skipped, err)
	}
}

// TestCleanupGuardsMissingAndZeroRetention pins review 中風險 #3: a missing
// settings row or a zero window must never read as "cutoff = now", which would
// wipe every log table — including the audit trail itself.
func TestCleanupGuardsMissingAndZeroRetention(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	mustExec(t, service,
		"INSERT INTO ai_usage(id, owner, kind, model, status, created_at) VALUES ('old', 'a', 'chat', 'm', 'success', ?)",
		"2020-01-01T00:00:00+00:00")
	mustExec(t, service,
		"INSERT INTO service_errors(id, owner, source, operation, service_id, job_id, video_id, message, resolved, created_at) "+
			"VALUES ('e1', 'a', 'ask', 'op', '', '', '', 'boom', 0, ?)", "2020-01-01T00:00:00+00:00")
	mustExec(t, service, "DELETE FROM admin_settings WHERE id = 1")
	countOf := func(table string) int {
		var count int
		if err := service.Store.DB().QueryRowContext(ctx,
			"SELECT COUNT(*) FROM "+table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return count
	}

	result, err := service.Cleanup(ctx, "system", true)
	if err != nil || result["skipped"] != true {
		t.Fatalf("cleanup without settings = %v, %v", result, err)
	}
	if count := countOf("ai_usage"); count != 1 {
		t.Fatalf("ai_usage rows = %d after missing-settings cleanup, want 1", count)
	}
	if count := countOf("service_errors"); count != 1 {
		t.Fatalf("service_errors rows = %d after missing-settings cleanup, want 1", count)
	}

	// A zero window skips its own table; the others still prune normally.
	mustExec(t, service,
		"INSERT INTO admin_settings(id, usage_days, error_days, audit_days) VALUES (1, 0, 7, 30)")
	result, err = service.Cleanup(ctx, "system", true)
	if err != nil {
		t.Fatalf("cleanup with zero usage window: %v", err)
	}
	deleted := result["deleted"].(map[string]int)
	if deleted["usage"] != 0 || deleted["errors"] != 1 {
		t.Fatalf("deleted = %v, want usage skipped and errors pruned", deleted)
	}
	if count := countOf("ai_usage"); count != 1 {
		t.Fatalf("ai_usage rows = %d after zero-window cleanup, want 1", count)
	}
}

func TestTranscriptionRetrySettings(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	current, err := service.TranscriptionRetrySettings(ctx)
	if err != nil || current["transcription_retry_count"] != int64(3) {
		t.Fatalf("defaults = %v, %v", current, err)
	}
	if _, err := service.SaveTranscriptionRetrySettings(ctx, adminStaff,
		map[string]any{"transcription_retry_count": 1}); StatusOf(err) != 400 {
		t.Fatalf("field set = %v", err)
	}
	if _, err := service.SaveTranscriptionRetrySettings(ctx, adminStaff, map[string]any{
		"transcription_retry_count": 11, "transcription_retry_delay_seconds": 30}); StatusOf(err) != 400 {
		t.Fatalf("range = %v", err)
	}
	saved, err := service.SaveTranscriptionRetrySettings(ctx, adminStaff, map[string]any{
		"transcription_retry_count": 5, "transcription_retry_delay_seconds": 45})
	if err != nil || saved["transcription_retry_count"] != int64(5) || saved["transcription_retry_delay_seconds"] != int64(45) {
		t.Fatalf("saved = %v, %v", saved, err)
	}
	if len(auditRows(t, service, "transcription_retries.update")) != 1 {
		t.Fatal("retry change must be audited")
	}
}

func TestPageLikeAndInteger(t *testing.T) {
	limit, offset, err := Page(map[string]string{"limit": "500", "offset": "-3"}, 100)
	if err != nil || limit != 100 || offset != 0 {
		t.Fatalf("page clamp = %d/%d, %v", limit, offset, err)
	}
	if _, _, err := Page(map[string]string{"limit": "1.5"}, 100); StatusOf(err) != 400 {
		t.Fatalf("page parse = %v", err)
	}
	if value, err := Integer(json.Number("12"), "值", 0, 20); err != nil || value != 12 {
		t.Fatalf("json number = %d, %v", value, err)
	}
	if _, err := Integer(true, "值", 0, 20); StatusOf(err) != 400 {
		t.Fatalf("bool = %v", err)
	}
	if _, err := Integer(1.5, "值", 0, 20); StatusOf(err) != 400 {
		t.Fatalf("float = %v", err)
	}
	if Like("50%_\\") != "%50\\%\\_\\\\%" {
		t.Fatalf("like = %q", Like("50%_\\"))
	}
	var target *Error
	if !errors.As(Errorf(403, "no"), &target) || target.Status != 403 {
		t.Fatal("Errorf must carry the status")
	}
}
