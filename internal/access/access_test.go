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

// TestTunnelEndpointCapability pins the Cloudflare Tunnel settings routes
// to the settings capabilities, exactly like the megas4 routes beside
// them: an empty mapping would make adminAPI 404 the tunnel panel for
// everyone, full administrators included.
func TestTunnelEndpointCapability(t *testing.T) {
	if got := EndpointCapability("GET", "tunnel"); got != "settings.read" {
		t.Fatalf("GET tunnel capability = %q", got)
	}
	if got := EndpointCapability("PUT", "tunnel"); got != "settings.write" {
		t.Fatalf("PUT tunnel capability = %q", got)
	}
}
