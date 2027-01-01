package store

// In-place upgrade tests live in the store package so they can replay the
// recorded steps up to the Python upgrader's ceiling (v43) exactly the way a
// fresh build does, then verify Apply's populated-database path.

import (
	"context"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

// buildAtVersion replays the manifest's recorded steps up to version, the way
// Apply builds a fresh database and the way v1.45.0's Python upgrader leaves a
// long-lived database at v43.
func buildAtVersion(t *testing.T, version int) *sql.DB {
	t.Helper()
	ctx := context.Background()
	key, err := hex.DecodeString(strings.Repeat("2f", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open encrypted database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	manifest, err := LoadManifest()
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	for _, step := range manifest.Steps {
		if step.Version > version {
			break
		}
		if err := applyStep(ctx, handle, manifest, step); err != nil {
			t.Fatalf("replay v%d (%s): %v", step.Version, step.Name, err)
		}
	}
	return handle
}

// TestInPlaceUpgradeFromPythonCeiling covers the upgrade path a long-lived
// deployment takes: v1.45.0 leaves the database at v43, and every later step
// (44..70, all hand-written and flagged InPlace) must apply in place and
// reproduce the fresh-build schema exactly.
func TestInPlaceUpgradeFromPythonCeiling(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 43)

	version, err := CurrentVersion(ctx, handle)
	if err != nil || version != 43 {
		t.Fatalf("built version = %d (%v), want 43", version, err)
	}
	populated, err := Populated(ctx, handle)
	if err != nil || !populated {
		t.Fatalf("populated = %v (%v), want true", populated, err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade must apply the hand-written steps: %v", err)
	}
	want := []int{44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}
	if !slices.Equal(applied, want) {
		t.Fatalf("applied %v, want %v", applied, want)
	}
	version, err = CurrentVersion(ctx, handle)
	if err != nil || version != 78 {
		t.Fatalf("upgraded version = %d (%v), want 78", version, err)
	}

	upgraded, err := SchemaFingerprint(ctx, handle)
	if err != nil {
		t.Fatalf("read upgraded schema: %v", err)
	}
	fresh := buildAtVersion(t, LatestVersion())
	reference, err := SchemaFingerprint(ctx, fresh)
	if err != nil {
		t.Fatalf("read fresh schema: %v", err)
	}
	if len(upgraded) != len(reference) {
		t.Fatalf("schema object count: upgraded %d, fresh %d", len(upgraded), len(reference))
	}
	for index := range reference {
		if upgraded[index] != reference[index] {
			t.Fatalf("upgraded schema differs from fresh build at %d:\n fresh:    %s\n upgraded: %s",
				index, reference[index], upgraded[index])
		}
	}
}

// TestPushDevicesUpgradeFromV55 is the v1.87.0 upgrade a running deployment
// takes when it installs the new image: a populated v55 database gains the
// push_devices table (and the later steps), keeps its rows, and no step is ever
// applied twice.
func TestPushDevicesUpgradeFromV55(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 55)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO caption_defaults(owner, payload, updated_at) VALUES ('owner@example.com', '{}', 'now')"); err != nil {
		t.Fatalf("seed v55 row: %v", err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("upgrade v55: %v", err)
	}
	if !slices.Equal(applied, []int{56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [56 57 58 59 60 61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	var kept int
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM caption_defaults").Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("existing rows = %d (%v), want 1", kept, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO push_devices(device_token, owner, session_jti, environment, created_at, updated_at) "+
			"VALUES ('ab', 'owner@example.com', '', 'production', 'now', 'now')"); err != nil {
		t.Fatalf("push_devices must exist after the upgrade: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO push_devices(device_token, owner, session_jti, environment, created_at, updated_at) "+
			"VALUES ('cd', 'owner@example.com', '', 'staging', 'now', 'now')"); err == nil {
		t.Fatal("push_devices must reject an unknown environment")
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// TestReadingClientEventClaimsUpgradeFromV65 is the upgrade a deployment
// takes when client-event dedupe becomes a database claim: v66 adds the
// reading_client_event_claims table whose (owner, event_key) primary key
// arbitrates concurrent reports of the same browser failure.
func TestReadingClientEventClaimsUpgradeFromV65(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 65)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('owner@example.test', 'key-1', 'err-1', '2026-01-01T00:00:00.000000+00:00')"); err == nil {
		t.Fatal("v65 schema must not have the claims table yet")
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("upgrade v65: %v", err)
	}
	if !slices.Equal(applied, []int{66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('owner@example.test', 'key-1', 'err-1', '2026-01-01T00:00:00.000000+00:00')"); err != nil {
		t.Fatalf("claim must be storable after the upgrade: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('owner@example.test', 'key-1', 'err-2', '2026-01-01T00:00:01.000000+00:00')"); err == nil {
		t.Fatal("the claims primary key must reject a second claim for the same owner and key")
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_client_event_claims(owner, event_key, error_id, created_at) "+
			"VALUES ('other@example.test', 'key-1', 'err-3', '2026-01-01T00:00:00.000000+00:00')"); err != nil {
		t.Fatalf("the same key under another owner must be claimable: %v", err)
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// TestMediaWebPlayableUpgradeFromV56 is the v1.88.0 upgrade a running
// deployment takes when it installs the new image: existing videos keep their
// rows and start as "not directly playable", so they stay on the WebM path, and
// the step is never applied twice.
func TestMediaWebPlayableUpgradeFromV56(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 56)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO videos(id, title, settings_json, created_at, owner, media_key, media_type) "+
			"VALUES ('v1', '舊影片', '{}', 'now', 'owner@example.com', 'v1/old.mkv', 'video/x-matroska')"); err != nil {
		t.Fatalf("seed v56 video: %v", err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("upgrade v56: %v", err)
	}
	if !slices.Equal(applied, []int{57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [57 58 59 60 61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	var title, key string
	var playable int
	if err := handle.QueryRowContext(ctx,
		"SELECT title, media_key, media_web_playable FROM videos WHERE id = 'v1'").Scan(&title, &key, &playable); err != nil {
		t.Fatalf("read upgraded video: %v", err)
	}
	if title != "舊影片" || key != "v1/old.mkv" || playable != 0 {
		t.Fatalf("upgraded video = %q %q %d, want the original row with media_web_playable 0", title, key, playable)
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// The new evaluation tables leave existing installs on the built-in prompt.
func TestAskPromptLearningUpgradeFromV57(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 57)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO admin_users(email,created_at,updated_at) VALUES ('owner@example.com','now','now')"); err != nil {
		t.Fatal(err)
	}
	applied, err := Apply(ctx, handle)
	if err != nil || !slices.Equal(applied, []int{58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("upgrade v57 = %v (%v), want [58 59 60 61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied, err)
	}
	active, err := New(handle).AskPromptActive(ctx)
	if err != nil || active.Revision != 0 || active.ID != "" || active.Guidance != "" {
		t.Fatalf("initial active prompt = %+v (%v)", active, err)
	}
	var users int
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_users WHERE email='owner@example.com'").Scan(&users); err != nil || users != 1 {
		t.Fatalf("retained users = %d (%v)", users, err)
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

func TestMediaStageQueuesUpgradeFromV58(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 58)
	for _, videoID := range []string{"video-a", "video-b", "video-c"} {
		if _, err := handle.ExecContext(ctx,
			"INSERT INTO videos(id, title, settings_json, created_at, owner) VALUES (?, ?, '{}', 'now', 'owner@example.com')",
			videoID, videoID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := handle.ExecContext(ctx, `INSERT INTO processing_jobs(
		id, video_id, kind, status, step, created_at, updated_at, checkpoint_json)
		VALUES ('first', 'video-a', 'transcribe', 'queued', '等待處理', 'a', 'a', '{}'),
		('second', 'video-b', 'transcribe', 'queued', '等待處理', 'b', 'b', '{}'),
		('resuming', 'video-c', 'transcribe', 'queued', '等待接續處理', 'c', 'c', '{"transcribe":true}')`); err != nil {
		t.Fatal(err)
	}
	applied, err := Apply(ctx, handle)
	if err != nil || !slices.Equal(applied, []int{59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("upgrade v58 = %v (%v), want [59 60 61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied, err)
	}
	records := New(handle)
	for range 2 {
		if err := records.AdoptQueuedJobStages(ctx); err != nil {
			t.Fatal(err)
		}
	}
	runnable, err := records.RunnableJobIDs(ctx)
	if err != nil || !slices.Equal(runnable, []string{"first", "resuming"}) {
		t.Fatalf("runnable after adoption = %v (%v)", runnable, err)
	}
	resuming, err := records.ClaimJob(ctx, "resuming", "ready-worker", 30)
	if err != nil || textOf(resuming["step"]) != "等待接續處理" {
		t.Fatalf("resuming remains eligible for correction preflight: %v (%v)", resuming, err)
	}
	admission, err := records.SetJobStage(ctx, "resuming", "ready-worker", StageAICorrect)
	if err != nil || admission != StageAdmitted {
		t.Fatalf("resumed correction cannot enter its lane: %v (%v)", admission, err)
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v)", again, err)
	}
}

// TestCloudflareTunnelUpgradeFromV60 is the upgrade a deployment at the
// MEGA S4 release (v60) takes: the tunnel_settings table appears in
// place, existing rows survive, and the step never applies twice.
func TestCloudflareTunnelUpgradeFromV60(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 60)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO megas4_settings(id, payload, updated_at) VALUES (1, '{}', 'now')"); err != nil {
		t.Fatalf("seed v60 row: %v", err)
	}
	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("upgrade v60: %v", err)
	}
	if !slices.Equal(applied, []int{61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [61 62 63 64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO tunnel_settings(id, payload, updated_at) VALUES (1, '{}', 'now')"); err != nil {
		t.Fatalf("tunnel_settings must exist after the upgrade: %v", err)
	}
	var kept int
	if err := handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM megas4_settings").Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("existing rows = %d (%v), want 1", kept, err)
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// TestReadingTTSGeminiProviderUpgradeFromV63 is the upgrade a deployment
// with stored reading-TTS keys takes: v63's CHECK limited provider to
// openai/elevenlabs, which rejected the Gemini key the admin settings save,
// so v64 rebuilds the table with gemini admitted, keeps the stored keys,
// and still rejects unknown providers.
func TestReadingTTSGeminiProviderUpgradeFromV63(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 63)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('openai', 'ciphertext', 'fingerprint')"); err != nil {
		t.Fatalf("seed v63 key: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('gemini', 'ciphertext', 'fingerprint')"); err == nil {
		t.Fatal("v63 schema must still reject the gemini provider")
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("upgrade v63: %v", err)
	}
	if !slices.Equal(applied, []int{64, 65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [64 65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	var ciphertext string
	if err := handle.QueryRowContext(ctx,
		"SELECT ciphertext FROM reading_tts_keys WHERE provider = 'openai'").Scan(&ciphertext); err != nil || ciphertext != "ciphertext" {
		t.Fatalf("existing key = %q (%v), want it preserved", ciphertext, err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('gemini', 'ciphertext', 'fingerprint')"); err != nil {
		t.Fatalf("gemini key must be storable after the upgrade: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint) VALUES ('unknown', 'ciphertext', 'fingerprint')"); err == nil {
		t.Fatal("reading_tts_keys must still reject an unknown provider")
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}

// TestAIUsageTrackingFieldsUpgradeFromV64 is the upgrade a deployment with
// existing AI usage rows takes: v65 adds the tracking columns (request and
// provider request ids, upstream status, error code, character counts) with
// empty/NULL defaults, so old rows stay readable and new rows can carry the
// fields.
func TestAIUsageTrackingFieldsUpgradeFromV64(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 64)
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, kind, model, status, created_at) "+
			"VALUES ('usage-1', 'owner@example.test', 'chat', 'model-1', 'success', '2026-01-01T00:00:00+00:00')"); err != nil {
		t.Fatalf("seed v64 usage row: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, kind, model, status, created_at, request_id) "+
			"VALUES ('usage-x', 'owner@example.test', 'chat', 'model-1', 'success', '2026-01-01T00:00:00+00:00', 'req')"); err == nil {
		t.Fatal("v64 schema must not have the request_id column yet")
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("upgrade v64: %v", err)
	}
	if !slices.Equal(applied, []int{65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
		t.Fatalf("applied %v, want exactly [65 66 67 68 69 70 71 72 73 74 75 76 77 78]", applied)
	}
	var requestID, providerRequestID, errorCode string
	var upstreamStatus, reportedChars, estimatedChars sql.NullInt64
	if err := handle.QueryRowContext(ctx,
		"SELECT request_id, provider_request_id, upstream_status, error_code, reported_chars, estimated_chars "+
			"FROM ai_usage WHERE id = 'usage-1'").Scan(
		&requestID, &providerRequestID, &upstreamStatus, &errorCode, &reportedChars, &estimatedChars); err != nil {
		t.Fatalf("read upgraded row: %v", err)
	}
	if requestID != "" || providerRequestID != "" || errorCode != "" ||
		upstreamStatus.Valid || reportedChars.Valid || estimatedChars.Valid {
		t.Fatalf("old row defaults = %q %q %v %q %v %v, want empty strings and NULLs",
			requestID, providerRequestID, upstreamStatus, errorCode, reportedChars, estimatedChars)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO ai_usage(id, owner, kind, model, status, created_at, request_id, provider_request_id, "+
			"upstream_status, error_code, reported_chars, estimated_chars) VALUES "+
			"('usage-2', 'owner@example.test', 'tts', 'eleven_multilingual_v2', 'error', '2026-01-02T00:00:00+00:00', "+
			"'req-1', 'provider-req-1', 404, 'voice_unavailable', 120, 118)"); err != nil {
		t.Fatalf("tracked row must be storable after the upgrade: %v", err)
	}
	var found int
	if err := handle.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM ai_usage WHERE request_id = 'req-1'").Scan(&found); err != nil || found != 1 {
		t.Fatalf("request lookup = %d (%v), want 1", found, err)
	}
	again, err := Apply(ctx, handle)
	if err != nil || len(again) != 0 {
		t.Fatalf("second apply = %v (%v), want nothing", again, err)
	}
}
