package access

import (
	"reflect"
	"testing"
)

func TestRedactRecordsAlertPage(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", "")
	t.Setenv("VIDORA_OPERATOR_EMAILS", "")
	t.Setenv("VIDORA_VIEWER_EMAILS", "viewer@example.test")
	page := map[string]any{"items": []any{map[string]any{
		"title": "Title", "message": "Message", "acknowledged_by": "admin@example.test",
		"metadata": map[string]any{"count": 2}, "dedup_key": "budget-1", "severity": "warning",
	}}}
	const hidden = "（唯讀角色已遮蔽內容）"
	want := map[string]any{"items": []any{map[string]any{
		"title": hidden, "message": hidden, "acknowledged_by": "•••@example.test", "severity": "warning",
	}}}
	if got := RedactRecords(page, "alerts", "viewer@example.test"); !reflect.DeepEqual(got, want) {
		t.Errorf("alert page = %v, want %v", got, want)
	}
}

func TestRedactRecordsAdminRows(t *testing.T) {
	t.Setenv("VIDORA_ADMIN_EMAILS", "admin@example.test")
	t.Setenv("VIDORA_OPERATOR_EMAILS", "operator@example.test")
	t.Setenv("VIDORA_VIEWER_EMAILS", "viewer@example.test")
	page := func() map[string]any {
		return map[string]any{"total": 2, "items": []map[string]any{
			{"id": "1", "owner": "owner@example.test", "video_title": "title"},
			{"id": "2", "owner": "other@example.test", "error": "sample"},
		}}
	}
	for _, role := range []string{"viewer", "operator", "admin"} {
		t.Run(role, func(t *testing.T) {
			got := RedactRecords(page(), "jobs", role+"@example.test")
			want := page()
			if role == "viewer" {
				const hidden = "（唯讀角色已遮蔽內容）"
				want["items"] = []map[string]any{
					{"id": "1", "owner": "•••@example.test", "video_title": hidden},
					{"id": "2", "owner": "•••@example.test", "error": hidden},
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("page = %v, want %v", got, want)
			}
		})
	}
}

// The admin service builds its lists as []map[string]any. A failed []any type
// assertion here used to silently drop every record, which showed up as an
// empty services table for staff and a null services field on the dashboard.
func TestPublicServicesAcceptsMapItems(t *testing.T) {
	result := map[string]any{"items": []map[string]any{
		{"id": "1", "name": "主要對話", "base_url": "https://v1.example", "model": "m"},
	}}
	items, ok := PublicServices(result, "viewer@example.test")["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items = %#v", items)
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("item = %#v", items[0])
	}
	if item["id"] != "1" || item["name"] != "主要對話" {
		t.Fatalf("item = %v", item)
	}
	if _, ok := item["base_url"]; ok {
		t.Fatalf("base_url must be trimmed for non-admins: %v", item)
	}
}

// TestModelLimitsEndpointCapability pins the admin catalog routes to the AI
// service capabilities: reading the catalog needs services.read, writing it
// needs services.write.
func TestModelLimitsEndpointCapability(t *testing.T) {
	if got := EndpointCapability("GET", "model-limits"); got != "services.read" {
		t.Fatalf("GET model-limits capability = %q", got)
	}
	if got := EndpointCapability("PUT", "model-limits"); got != "services.write" {
		t.Fatalf("PUT model-limits capability = %q", got)
	}
}

func TestRemovedEndpointCapabilities(t *testing.T) {
	for _, route := range []struct{ method, suffix string }{
		{"GET", "tunnel"},
		{"PUT", "tunnel"},
		{"GET", "updates"},
		{"POST", "updates/check"},
		{"POST", "updates/install"},
	} {
		if got := EndpointCapability(route.method, route.suffix); got != "" {
			t.Errorf("%s %s capability = %q, want no route", route.method, route.suffix, got)
		}
	}
}
