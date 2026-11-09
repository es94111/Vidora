package limits

import (
	"strings"
	"testing"
)

func TestSeedDocumentIsValid(t *testing.T) {
	document, err := Parse(string(Seed()))
	if err != nil {
		t.Fatalf("seed document must validate: %v", err)
	}
	if document.SchemaVersion != SchemaVersion {
		t.Fatalf("seed schema_version = %d, want %d", document.SchemaVersion, SchemaVersion)
	}
	byID := map[string]Provider{}
	for _, provider := range document.Providers {
		byID[provider.ID] = provider
	}
	for _, id := range []string{"openai", "anthropic", "google", "azure-speech"} {
		provider, ok := byID[id]
		if !ok {
			t.Fatalf("seed is missing provider %q", id)
		}
		if len(provider.Tiers) < 2 || len(provider.Models) == 0 {
			t.Fatalf("seed provider %q looks empty: %d tiers, %d models",
				id, len(provider.Tiers), len(provider.Models))
		}
	}
}

func TestParseRejectsBadDocuments(t *testing.T) {
	const valid = `{
      "schema_version": 1,
      "providers": [
        {
          "id": "openai",
          "name": "OpenAI",
          "tiers": [{"id": "build", "name": "Build"}],
          "models": [
            {
              "id": "gpt-5.5",
              "limits": {"build": {"rpm": 5000, "tpm": null, "rpd": 0}}
            }
          ]
        }
      ]
    }`
	if _, err := Parse(valid); err != nil {
		t.Fatalf("valid document rejected: %v", err)
	}
	wrap := func(tiers, models string) string {
		return `{
      "schema_version": 1,
      "providers": [
        {"id": "openai", "name": "OpenAI", "tiers": [` + tiers + `], "models": [` + models + `]}
      ]
    }`
	}
	const tier = `{"id": "build", "name": "Build"}`
	const model = `{"id": "gpt-5.5", "limits": {"build": {"rpm": 5000, "tpm": null, "rpd": 0}}}`
	cases := []struct {
		name string
		text string
	}{
		{"unknown field", strings.Replace(valid, `"schema_version": 1`, `"schema_version": 1, "bogus": 1`, 1)},
		{"wrong schema", strings.Replace(valid, `"schema_version": 1`, `"schema_version": 2`, 1)},
		{"bad json", `{"schema_version": 1,`},
		{"duplicate tier id", wrap(`{"id": "build", "name": "A"}, {"id": "build", "name": "B"}`, model)},
		{"undeclared tier reference", wrap(tier, `{"id": "gpt-5.5", "limits": {"grow": {"rpm": 1}}}`)},
		{"rpm out of range", wrap(tier, `{"id": "gpt-5.5", "limits": {"build": {"rpm": 1000001}}}`)},
		{"negative rpd", wrap(tier, `{"id": "gpt-5.5", "limits": {"build": {"rpd": -1}}}`)},
		{"fractional tpm", wrap(tier, `{"id": "gpt-5.5", "limits": {"build": {"tpm": 1.5}}}`)},
		{"bad model id", wrap(tier, `{"id": "ft:gpt:org", "limits": {"build": {"rpm": 1}}}`)},
		{"duplicate model id", wrap(tier, model+", "+model)},
		{"bad kind", wrap(tier, `{"id": "gpt-5.5", "kind": "embedding", "limits": {"build": {}}}`)},
		{"control char in note", wrap(tier, `{"id": "gpt-5.5", "note": "bad\u0007note", "limits": {"build": {}}}`)},
		{"trailing content", valid + ` {}`},
		{"trailing garbage", valid + ` trailing`},
		{"second document", valid + "\n" + valid},
		{"duplicate provider id", `{
      "schema_version": 1,
      "providers": [
        {"id": "openai", "name": "A", "tiers": [], "models": []},
        {"id": "openai", "name": "B", "tiers": [], "models": []}
      ]
    }`},
		{"javascript docs url", strings.Replace(valid, `"name": "OpenAI"`, `"name": "OpenAI", "docs": "javascript:alert(1)"`, 1)},
		{"javascript source url", wrap(tier, `{"id": "gpt-5.5", "limits": {"build": {}}, "source": {"url": "javascript:alert(1)"}}`)},
		{"data source url", wrap(tier, `{"id": "gpt-5.5", "limits": {"build": {}}, "source": {"url": "data:text/html,x"}}`)},
	}
	for _, item := range cases {
		if _, err := Parse(item.text); err == nil {
			t.Errorf("%s: document must be rejected", item.name)
		}
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	document, err := Parse(string(Seed()))
	if err != nil {
		t.Fatalf("parse seed: %v", err)
	}
	data, err := Marshal(document)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(data) == 0 || data[len(data)-1] != '\n' {
		t.Fatal("marshalled document must end with a newline")
	}
	again, err := Parse(string(data))
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	second, err := Marshal(again)
	if err != nil {
		t.Fatalf("re-marshal: %v", err)
	}
	if string(data) != string(second) {
		t.Fatal("marshal must round-trip to identical bytes")
	}
}

func TestSplitTier(t *testing.T) {
	cases := []struct {
		reference          string
		providerID, tierID string
		ok                 bool
	}{
		{"openai:build", "openai", "build", true},
		{"azure-speech:F0", "azure-speech", "F0", true},
		{"", "", "", false},
		{"manual", "", "", false},
		{"openai", "", "", false},
		{"openai:build:extra", "", "", false},
		{":build", "", "", false},
		{"openai:", "", "", false},
	}
	for _, item := range cases {
		providerID, tierID, ok := SplitTier(item.reference)
		if providerID != item.providerID || tierID != item.tierID || ok != item.ok {
			t.Errorf("SplitTier(%q) = %q,%q,%v want %q,%q,%v",
				item.reference, providerID, tierID, ok,
				item.providerID, item.tierID, item.ok)
		}
	}
}
