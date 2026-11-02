package access

import "testing"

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
