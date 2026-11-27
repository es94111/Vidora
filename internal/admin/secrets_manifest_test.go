package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// manifestPayload marshals a manifest and decodes it the way the web layer's
// JSON body reader does (plain json.Unmarshal: numbers become float64).
func manifestPayload(t *testing.T, manifest *SecretsManifest) map[string]any {
	t.Helper()
	body, err := MarshalSecretsManifest(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	return payload
}

func TestSecretsManifestCapturesEnvironment(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"VIDORA_SESSION_SECRET":     "session-secret-value",
		"AWS_REGION":                "ap-northeast-1",
		"OPENAI_API_KEY":            "openai-value",
		"UNRELATED_HOME":            "/home/vidora",
		"VIDORA_EMPTY":              "",
	})
	manifest, err := service.SecretsManifest()
	if err != nil {
		t.Fatalf("secrets manifest: %v", err)
	}
	if manifest.Format != SecretsManifestFormat || manifest.FormatVersion != SecretsManifestVersion {
		t.Fatalf("format = %s v%d", manifest.Format, manifest.FormatVersion)
	}
	if manifest.Env["VIDORA_DATABASE_KEY"] != "db-key-value" ||
		manifest.Env["AWS_REGION"] != "ap-northeast-1" ||
		manifest.Env["OPENAI_API_KEY"] != "openai-value" {
		t.Fatalf("env = %v", manifest.Env)
	}
	if _, ok := manifest.Env["UNRELATED_HOME"]; ok {
		t.Fatalf("unrelated env leaked: %v", manifest.Env)
	}
	if _, ok := manifest.Env["VIDORA_EMPTY"]; ok {
		t.Fatalf("empty env value included: %v", manifest.Env)
	}
	if len(manifest.RequiredKeys) == 0 || len(manifest.RestoreSteps) == 0 {
		t.Fatalf("required = %v steps = %v", manifest.RequiredKeys, manifest.RestoreSteps)
	}
	if manifest.KekCheck == "" {
		t.Fatal("kek_check missing although the key-encryption key is set")
	}
}

func TestSecretsManifestCheckRoundTrip(t *testing.T) {
	environment := map[string]string{
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"VIDORA_SESSION_SECRET":     "session-secret-value",
	}
	service := adminStore(t, environment)
	manifest, err := service.SecretsManifest()
	if err != nil {
		t.Fatalf("secrets manifest: %v", err)
	}
	result, err := service.CheckSecretsManifest(manifestPayload(t, manifest))
	if err != nil {
		t.Fatalf("check manifest: %v", err)
	}
	if result["ok"] != true || result["kek_check"] != "match" {
		t.Fatalf("result = %v", result)
	}
	for _, entry := range result["required"].([]map[string]any) {
		if entry["status"] != manifestStatusSet {
			t.Fatalf("required = %v", result["required"])
		}
	}
	// The check response must never echo a secret value.
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	for _, secret := range []string{"db-key-value", "session-secret-value", manifest.KekCheck} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("response leaks %q: %s", secret, encoded)
		}
	}
}

func TestSecretsManifestCheckReportsMissingKeys(t *testing.T) {
	source := adminStore(t, map[string]string{
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"VIDORA_SESSION_SECRET":     "session-secret-value",
		"VIDORA_EXTRA_ONLY":         "extra-value",
	})
	manifest, err := source.SecretsManifest()
	if err != nil {
		t.Fatalf("secrets manifest: %v", err)
	}
	// The destination machine is missing the session secret, and the manifest
	// itself lost its database-key entry. Presence is all that is reported:
	// values are never compared, only names and set/missing.
	target := adminStore(t, map[string]string{
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"AWS_REGION":                "us-east-1",
	})
	payload := manifestPayload(t, manifest)
	delete(payload["env"].(map[string]any), "VIDORA_DATABASE_KEY")
	result, err := target.CheckSecretsManifest(payload)
	if err != nil {
		t.Fatalf("check manifest: %v", err)
	}
	if result["ok"] != false {
		t.Fatalf("ok = %v, want false", result["ok"])
	}
	statuses := map[string]string{}
	for _, entry := range result["keys"].([]map[string]any) {
		statuses[entry["name"].(string)] = entry["status"].(string)
	}
	if statuses["VIDORA_SESSION_SECRET"] != manifestStatusMissing {
		t.Fatalf("session secret status = %q", statuses["VIDORA_SESSION_SECRET"])
	}
	if statuses["VIDORA_KEY_ENCRYPTION_KEY"] != manifestStatusSet {
		t.Fatalf("key-encryption key status = %q", statuses["VIDORA_KEY_ENCRYPTION_KEY"])
	}
	required := map[string]string{}
	for _, entry := range result["required"].([]map[string]any) {
		required[entry["name"].(string)] = entry["status"].(string)
	}
	if required["VIDORA_DATABASE_KEY"] != manifestStatusNotInManifest {
		t.Fatalf("database key status = %q", required["VIDORA_DATABASE_KEY"])
	}
	if required["VIDORA_SESSION_SECRET"] != manifestStatusMissing {
		t.Fatalf("required session secret status = %q", required["VIDORA_SESSION_SECRET"])
	}
	extra := result["extra_keys"].([]string)
	if len(extra) != 1 || extra[0] != "AWS_REGION" {
		t.Fatalf("extra_keys = %v", extra)
	}
}

func TestSecretsManifestKekCheckMismatch(t *testing.T) {
	source := adminStore(t, map[string]string{
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_SESSION_SECRET":     "session-secret-value",
	})
	manifest, err := source.SecretsManifest()
	if err != nil {
		t.Fatalf("secrets manifest: %v", err)
	}
	target := adminStore(t, map[string]string{
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("x", 32))),
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_SESSION_SECRET":     "session-secret-value",
	})
	result, err := target.CheckSecretsManifest(manifestPayload(t, manifest))
	if err != nil {
		t.Fatalf("check manifest: %v", err)
	}
	if result["kek_check"] != "mismatch" || result["ok"] != false {
		t.Fatalf("result = %v", result)
	}
}

func TestSecretsManifestWithoutKek(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_KEY_ENCRYPTION_KEY": "",
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_SESSION_SECRET":     "session-secret-value",
	})
	manifest, err := service.SecretsManifest()
	if err != nil {
		t.Fatalf("secrets manifest: %v", err)
	}
	if manifest.KekCheck != "" {
		t.Fatalf("kek_check = %q, want empty", manifest.KekCheck)
	}
	result, err := service.CheckSecretsManifest(manifestPayload(t, manifest))
	if err != nil {
		t.Fatalf("check manifest: %v", err)
	}
	if result["kek_check"] != "absent" {
		t.Fatalf("kek_check = %v", result["kek_check"])
	}
	if result["ok"] != true {
		t.Fatalf("result = %v", result)
	}
}

func TestSecretsManifestCheckRejectsForeignPayload(t *testing.T) {
	service := adminStore(t, map[string]string{})
	for name, payload := range map[string]map[string]any{
		"wrong format":  {"format": "other", "format_version": float64(1), "env": map[string]any{}},
		"wrong version": {"format": SecretsManifestFormat, "format_version": float64(2), "env": map[string]any{}},
		"missing env":   {"format": SecretsManifestFormat, "format_version": float64(1)},
		"non-string env": {
			"format": SecretsManifestFormat, "format_version": float64(1),
			"env": map[string]any{"VIDORA_DATABASE_KEY": 42},
		},
	} {
		if _, err := service.CheckSecretsManifest(payload); err == nil {
			t.Fatalf("%s: expected rejection", name)
		} else if typed, ok := err.(*Error); !ok || typed.Status != 400 {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestSecretsManifestAuditOmitsContents(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_KEY_ENCRYPTION_KEY": base64.URLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		"VIDORA_DATABASE_KEY":       "db-key-value",
		"VIDORA_SESSION_SECRET":     "session-secret-value",
	})
	manifest, err := service.SecretsManifest()
	if err != nil {
		t.Fatalf("secrets manifest: %v", err)
	}
	if err := Audit(context.Background(), service.Store.DB(), adminStaff,
		"backup.secrets-export", SecretsManifestFilename, ""); err != nil {
		t.Fatalf("audit: %v", err)
	}
	for _, row := range auditRows(t, service, "backup.secrets-export") {
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatalf("marshal audit row: %v", err)
		}
		for _, secret := range []string{"db-key-value", "session-secret-value", manifest.KekCheck} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("audit leaks %q: %s", secret, encoded)
			}
		}
	}
}
