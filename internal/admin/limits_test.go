package admin

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/es94111/vidora/internal/limits"
)

const adminTestLimitsDocument = `{
  "schema_version": 1,
  "providers": [
    {
      "id": "openai",
      "name": "OpenAI",
      "tiers": [{"id": "build", "name": "Build"}],
      "models": [
        {
          "id": "gpt-5.5",
          "name": "GPT-5.5",
          "kind": "chat",
          "match": ["gpt-5.5*"],
          "limits": {"build": {"rpm": 5000, "tpm": 1000000, "rpd": null}}
        }
      ]
    }
  ]
}`

func adminLimitsCatalog(t *testing.T) *limits.Catalog {
	t.Helper()
	catalog := limits.New(filepath.Join(t.TempDir(), limits.FileName))
	document, err := limits.Parse(adminTestLimitsDocument)
	if err != nil {
		t.Fatalf("fixture must parse: %v", err)
	}
	if err := catalog.Save(document); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}
	return catalog
}

func TestServiceLimitsTierResolution(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	service.Limits = adminLimitsCatalog(t)
	ctx := context.Background()

	saved, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "tiered", "kind": "chat", "base_url": "https://api.example.com/v1",
		"model": "gpt-5.5", "key_id": "environment:chat",
		"limits_tier": "openai:build", "rpm": 7, "tpm": 8, "rpd": 9,
	}, nil)
	if err != nil {
		t.Fatalf("save tiered service: %v", err)
	}

	// The catalog's figures pace the call; only RPD (published as null) falls
	// back to the service's own column.
	provider, err := service.ManagedProvider(ctx, "chat")
	if err != nil || provider == nil {
		t.Fatalf("managed provider = %v, %v", provider, err)
	}
	if provider.Limits.RPM != 5000 || provider.Limits.TPM != 1000000 || provider.Limits.RPD != 9 {
		t.Fatalf("effective limits = %+v, want catalog rpm/tpm with manual rpd", provider.Limits)
	}

	listed, err := service.ListServices(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	row := serviceRow(t, listed, stringValue(saved["id"]))
	if row["limits_tier"] != "openai:build" || row["limits_source"] != "catalog" {
		t.Fatalf("row tier/source = %v/%v", row["limits_tier"], row["limits_source"])
	}
	if row["rpm_effective"] != 5000 || row["tpm_effective"] != 1000000 || row["rpd_effective"] != 9 {
		t.Fatalf("row effective = %v/%v/%v", row["rpm_effective"], row["tpm_effective"], row["rpd_effective"])
	}

	// A model the catalog cannot match keeps the manual columns entirely.
	manual, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "unmatched", "kind": "chat", "base_url": "https://api.example.com/v1",
		"model": "unknown-model", "key_id": "environment:chat",
		"limits_tier": "openai:build", "rpm": 11, "tpm": 12, "rpd": 13,
	}, nil)
	if err != nil {
		t.Fatalf("save unmatched service: %v", err)
	}
	row = serviceRow(t, mustList(t, service), stringValue(manual["id"]))
	if row["limits_source"] != "manual" || row["rpm_effective"] != 11 {
		t.Fatalf("unmatched row = %v", row)
	}

	// Binding 自訂 (manual) stores the empty tier and always paces by columns.
	custom, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "custom", "kind": "chat", "base_url": "https://api.example.com/v1",
		"model": "gpt-5.5", "key_id": "environment:chat",
		"limits_tier": "manual", "rpm": 21, "tpm": 22, "rpd": 23,
	}, nil)
	if err != nil {
		t.Fatalf("save manual service: %v", err)
	}
	row = serviceRow(t, mustList(t, service), stringValue(custom["id"]))
	if row["limits_tier"] != "" || row["limits_source"] != "manual" || row["rpm_effective"] != 21 {
		t.Fatalf("manual row = %v", row)
	}
}

func TestSaveServiceLimitsTierValidation(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	service.Limits = adminLimitsCatalog(t)
	save := func(tier any) error {
		_, err := service.SaveService(context.Background(), adminStaff, map[string]any{
			"name": "x", "kind": "chat", "base_url": "https://api.example.com/v1",
			"model": "gpt-5.5", "key_id": "environment:chat", "limits_tier": tier,
		}, nil)
		return err
	}
	statusMessage(t, save("openai"), 400)
	statusMessage(t, save("openai:build:extra"), 400)
	statusMessage(t, save("openai:nope"), 400)
	statusMessage(t, save("nope:build"), 400)
	statusMessage(t, save(42), 400)
	if err := save("openai:build"); err != nil {
		t.Fatalf("valid tier rejected: %v", err)
	}
	if err := save("manual"); err != nil {
		t.Fatalf("manual tier rejected: %v", err)
	}
	if err := save(""); err != nil {
		t.Fatalf("empty tier rejected: %v", err)
	}
}

func TestModelLimitsDocumentRoundTrip(t *testing.T) {
	service := adminStore(t, map[string]string{})
	service.Limits = adminLimitsCatalog(t)
	ctx := context.Background()

	result, err := service.ModelLimitsDocument(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if _, ok := result["document"].(*limits.Document); !ok {
		t.Fatalf("document type = %T", result["document"])
	}
	if result["path"] == "" {
		t.Fatal("read must report the file path")
	}

	replacement := map[string]any{
		"document": map[string]any{
			"schema_version": 1,
			"providers": []any{map[string]any{
				"id": "google", "name": "Google",
				"tiers": []any{map[string]any{"id": "paid", "name": "付費層"}},
				"models": []any{map[string]any{
					"id": "gemini-3", "match": []any{"gemini-3*"},
					"limits": map[string]any{"paid": map[string]any{"rpm": 360}},
				}},
			}},
		},
	}
	saved, err := service.SaveModelLimits(ctx, adminStaff, replacement)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved["saved"] != true {
		t.Fatalf("save result = %v", saved)
	}
	entry := service.Limits.Resolve("gemini-3.1-flash", "chat", "google:paid")
	if !entry.Found || entry.Limits.RPM == nil || *entry.Limits.RPM != 360 {
		t.Fatalf("resolve after save = %+v", entry)
	}

	// Unknown fields are rejected and the file is left alone.
	bad := map[string]any{"document": map[string]any{
		"schema_version": 1, "bogus": true, "providers": []any{},
	}}
	statusMessage(t, func() error {
		_, err := service.SaveModelLimits(ctx, adminStaff, bad)
		return err
	}(), 400)
	if !service.Limits.Resolve("gemini-3.1-flash", "chat", "google:paid").Found {
		t.Fatal("rejected save must leave the catalog in place")
	}
	statusMessage(t, func() error {
		_, err := service.SaveModelLimits(ctx, adminStaff, map[string]any{})
		return err
	}(), 400)
}

func serviceRow(t *testing.T, listed map[string]any, id string) map[string]any {
	t.Helper()
	items, _ := listed["items"].([]map[string]any)
	for _, item := range items {
		if stringValue(item["id"]) == id {
			return item
		}
	}
	t.Fatalf("no row %q in %v", id, listed)
	return nil
}

func mustList(t *testing.T, service *Service) map[string]any {
	t.Helper()
	listed, err := service.ListServices(context.Background(), map[string]string{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return listed
}
