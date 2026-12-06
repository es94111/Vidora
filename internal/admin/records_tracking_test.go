package admin

import (
	"context"
	"strings"
	"testing"
)

// TestListRecordsEventAndProviderFilters covers the issue-248 filters: the
// event code a user quotes finds the same failure in both logs, and the
// usage log can be narrowed by provider (service_id) and function
// (operation). The CSV export carries the new tracking columns and keeps
// redacting secrets planted in the error text.
func TestListRecordsEventAndProviderFilters(t *testing.T) {
	service := adminStore(t, nil)
	ctx := context.Background()
	const eventID = "1a2b3c4d-0000-4000-8000-000000000000"
	mustExec(t, service, "INSERT INTO ai_usage(id, owner, kind, model, operation, video_id, status, created_at, "+
		"service_id, service_name, request_id, provider_request_id, upstream_status, error_code, reported_chars, estimated_chars, segment_ref, error) "+
		"VALUES (?, ?, 'tts', 'eleven_multilingual_v2', 'reading_tts', 'video-1', 'error', ?, "+
		"'reading-tts-elevenlabs', '朗讀 TTS / ElevenLabs', 'playback-1', 'el-req-1', 404, 'voice_unavailable', 120, 118, 'part:3', ?)",
		eventID, adminOwner, "2026-05-01T00:00:00+00:00", "failed while holding sk-live-CANARYKEY")
	mustExec(t, service, "INSERT INTO ai_usage(id, owner, kind, model, operation, video_id, status, created_at, service_id) "+
		"VALUES ('2b3c4d5e-0000-4000-8000-000000000000', ?, 'chat', 'm', 'ask', 'video-1', 'success', ?, 'svc-chat')",
		adminOwner, "2026-05-01T01:00:00+00:00")
	mustExec(t, service, "INSERT INTO service_errors(id, owner, source, operation, service_id, video_id, message, created_at) "+
		"VALUES (?, ?, 'reading-tts', 'reading_tts', 'reading-tts-elevenlabs', 'video-1', '所選音色無法使用。', ?)",
		eventID, adminOwner, "2026-05-01T00:00:01+00:00")

	if got := EventCode(eventID); got != "EVT-1A2B3C4D" {
		t.Fatalf("event code = %q", got)
	}
	for _, form := range []string{"EVT-1A2B3C4D", "evt-1a2b3c4d", "1a2b3c4d", eventID} {
		page, err := service.ListRecords(ctx, "usage", map[string]string{"event": form}, 100)
		if err != nil {
			t.Fatalf("event filter %q: %v", form, err)
		}
		items := page["items"].([]map[string]any)
		if len(items) != 1 || stringValue(items[0]["id"]) != eventID {
			t.Fatalf("event filter %q = %v", form, items)
		}
		row := items[0]
		if stringValue(row["error_code"]) != "voice_unavailable" ||
			stringValue(row["provider_request_id"]) != "el-req-1" ||
			stringValue(row["segment_ref"]) != "part:3" {
			t.Fatalf("tracked fields missing from the row: %v", row)
		}
		if strings.Contains(stringValue(row["error"]), "CANARYKEY") {
			t.Fatalf("list leaked the planted key: %v", row["error"])
		}
	}
	if _, err := service.ListRecords(ctx, "usage", map[string]string{"event": "not-an-event!"}, 100); StatusOf(err) != 400 {
		t.Fatalf("bad event filter = %v, want 400", err)
	}
	page, err := service.ListRecords(ctx, "errors", map[string]string{"event": "EVT-1A2B3C4D"}, 100)
	if err != nil {
		t.Fatalf("errors event filter: %v", err)
	}
	if items := page["items"].([]map[string]any); len(items) != 1 || stringValue(items[0]["id"]) != eventID {
		t.Fatalf("errors event filter = %v", items)
	}
	page, err = service.ListRecords(ctx, "usage", map[string]string{"service_id": "reading-tts-elevenlabs"}, 100)
	if err != nil || len(page["items"].([]map[string]any)) != 1 {
		t.Fatalf("service filter = %v, %v", page, err)
	}
	page, err = service.ListRecords(ctx, "usage", map[string]string{"operation": "reading_tts"}, 100)
	if err != nil || len(page["items"].([]map[string]any)) != 1 {
		t.Fatalf("operation filter = %v, %v", page, err)
	}

	body, _, err := service.ExportCSV(ctx, adminStaff, "usage", map[string]string{})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	csv := string(body)
	for _, column := range []string{"request_id", "provider_request_id", "upstream_status", "error_code", "reported_chars", "estimated_chars", "segment_ref"} {
		if !strings.Contains(csv, column) {
			t.Fatalf("CSV is missing the %s column:\n%s", column, csv)
		}
	}
	if !strings.Contains(csv, "voice_unavailable") || !strings.Contains(csv, "playback-1") {
		t.Fatalf("CSV is missing the tracked values:\n%s", csv)
	}
	if strings.Contains(csv, "CANARYKEY") {
		t.Fatalf("CSV leaked the planted key:\n%s", csv)
	}
}

// TestParseEventPrefix pins the accepted shapes of an event filter.
func TestParseEventPrefix(t *testing.T) {
	for value, want := range map[string]string{
		"EVT-1A2B3C4D":  "1a2b3c4d",
		"evt-1a2b3c4d":  "1a2b3c4d",
		"1A2B3C4D":      "1a2b3c4d",
		"  EVT-AB12  ":  "ab12",
		"1a2b3c4d-9999": "1a2b3c4d",
	} {
		if got, ok := ParseEventPrefix(value); !ok || got != want {
			t.Fatalf("ParseEventPrefix(%q) = %q, %v; want %q", value, got, ok, want)
		}
	}
	for _, value := range []string{"", "EVT-", "EVT-XYZ", "ab", "事件編號"} {
		if _, ok := ParseEventPrefix(value); ok {
			t.Fatalf("ParseEventPrefix(%q) unexpectedly accepted", value)
		}
	}
}
