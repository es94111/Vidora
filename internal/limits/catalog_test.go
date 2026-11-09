package limits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testDocument = `{
  "schema_version": 1,
  "providers": [
    {
      "id": "openai",
      "name": "OpenAI",
      "tiers": [{"id": "build", "name": "Build"}, {"id": "grow", "name": "Grow"}],
      "models": [
        {
          "id": "gpt-5.5",
          "name": "GPT-5.5",
          "kind": "chat",
          "match": ["gpt-5.5*"],
          "limits": {
            "build": {"rpm": 5000, "tpm": 1000000, "rpd": null},
            "grow": {"rpm": 15000, "tpm": null, "rpd": null}
          }
        }
      ]
    }
  ]
}`

func newTestCatalog(t *testing.T) *Catalog {
	t.Helper()
	return New(filepath.Join(t.TempDir(), FileName))
}

func writeTestDocument(t *testing.T, catalog *Catalog) *Document {
	t.Helper()
	document, err := Parse(testDocument)
	if err != nil {
		t.Fatalf("fixture must parse: %v", err)
	}
	if err := catalog.Save(document); err != nil {
		t.Fatalf("save fixture: %v", err)
	}
	return document
}

func TestEnsureWritesSeedOnce(t *testing.T) {
	catalog := newTestCatalog(t)
	if err := catalog.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !catalog.Status().SeedWritten {
		t.Fatal("first Ensure must report the seed copy")
	}
	data, err := os.ReadFile(catalog.Path)
	if err != nil {
		t.Fatalf("read written seed: %v", err)
	}
	if _, err := Parse(string(data)); err != nil {
		t.Fatalf("written seed must validate: %v", err)
	}
	// A second Ensure keeps an operator's edits intact.
	if err := os.WriteFile(catalog.Path, []byte(testDocument), 0o644); err != nil {
		t.Fatalf("edit file: %v", err)
	}
	if err := catalog.Ensure(); err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	data, err = os.ReadFile(catalog.Path)
	if err != nil || string(data) != testDocument {
		t.Fatal("Ensure must not overwrite an existing catalog")
	}
}

func TestResolveByModelAndTier(t *testing.T) {
	catalog := newTestCatalog(t)
	writeTestDocument(t, catalog)

	cases := []struct {
		model, kind, reference string
		found                  bool
		rpm, tpm, rpd          int
	}{
		{"gpt-5.5", "chat", "openai:build", true, 5000, 1000000, 0},
		{"gpt-5.5-20260101", "chat", "openai:build", true, 5000, 1000000, 0},
		{"gpt-5.5", "chat", "openai:grow", true, 15000, 0, 0},
		{"gpt-5.5", "chat", "openai:missing", false, 0, 0, 0},
		{"gpt-5.5", "chat", "other:build", false, 0, 0, 0},
		{"claude-x", "chat", "openai:build", false, 0, 0, 0},
		{"gpt-5.5", "chat", "manual", false, 0, 0, 0},
		{"gpt-5.5", "chat", "", false, 0, 0, 0},
	}
	for _, item := range cases {
		entry := catalog.Resolve(item.model, item.kind, item.reference)
		if entry.Found != item.found {
			t.Fatalf("Resolve(%q, %q, %q) found = %v, want %v",
				item.model, item.kind, item.reference, entry.Found, item.found)
		}
		if !item.found {
			continue
		}
		got := [3]int{deref(entry.Limits.RPM), deref(entry.Limits.TPM), deref(entry.Limits.RPD)}
		want := [3]int{item.rpm, item.tpm, item.rpd}
		if got != want {
			t.Errorf("Resolve(%q, %q, %q) = %v, want %v",
				item.model, item.kind, item.reference, got, want)
		}
	}
}

func deref(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func TestHasTier(t *testing.T) {
	catalog := newTestCatalog(t)
	writeTestDocument(t, catalog)
	for reference, want := range map[string]bool{
		"openai:build":  true,
		"openai:grow":   true,
		"openai:nope":   false,
		"other:build":   false,
		"manual":        false,
		"malformed-ref": false,
	} {
		got, err := catalog.HasTier(reference)
		if err != nil {
			t.Fatalf("HasTier(%q): %v", reference, err)
		}
		if got != want {
			t.Errorf("HasTier(%q) = %v, want %v", reference, got, want)
		}
	}
}

func TestReloadsOnFileChangeAndSurvivesBrokenEdit(t *testing.T) {
	catalog := newTestCatalog(t)
	writeTestDocument(t, catalog)
	if _, err := catalog.Document(); err != nil {
		t.Fatalf("first load: %v", err)
	}
	// An operator edits the file directly; the next read picks it up.
	edited := strings.Replace(testDocument, `"rpm": 5000`, `"rpm": 1234`, 1)
	if err := os.WriteFile(catalog.Path, []byte(edited), 0o644); err != nil {
		t.Fatalf("edit: %v", err)
	}
	document, err := catalog.Document()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := deref(document.Providers[0].Models[0].Limits["build"].RPM); got != 1234 {
		t.Fatalf("reloaded rpm = %d, want 1234", got)
	}
	// A broken edit keeps the last good document and reports the failure.
	if err := os.WriteFile(catalog.Path, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("break: %v", err)
	}
	document, err = catalog.Document()
	if err == nil {
		t.Fatal("broken edit must report an error")
	}
	if document == nil || deref(document.Providers[0].Models[0].Limits["build"].RPM) != 1234 {
		t.Fatal("broken edit must keep the last good document")
	}
	if catalog.Status().Error == "" {
		t.Fatal("Status must carry the failure text")
	}
}

func TestSaveValidatesBeforeWriting(t *testing.T) {
	catalog := newTestCatalog(t)
	writeTestDocument(t, catalog)
	bad := &Document{SchemaVersion: SchemaVersion, Providers: []Provider{{
		ID: "x", Name: "X",
		Tiers:  []Tier{{ID: "t", Name: "T"}},
		Models: []Model{{ID: "m", Limits: map[string]Limits{"missing-tier": {}}}},
	}}}
	if err := catalog.Save(bad); err == nil {
		t.Fatal("Save must reject an invalid document")
	}
	document, err := catalog.Document()
	if err != nil || deref(document.Providers[0].Models[0].Limits["build"].RPM) != 5000 {
		t.Fatalf("rejected Save must leave the file alone: %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	if got := DefaultPath(env(nil), "/data"); got != filepath.Join("/data", FileName) {
		t.Errorf("data dir path = %q", got)
	}
	if got := DefaultPath(env(map[string]string{EnvFile: "/custom/limits.json"}), "/data"); got != "/custom/limits.json" {
		t.Errorf("env override path = %q", got)
	}
	if got := DefaultPath(env(nil), ""); got != filepath.Join("data", FileName) {
		t.Errorf("default path = %q", got)
	}
}
