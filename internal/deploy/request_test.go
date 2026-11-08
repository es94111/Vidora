package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The request hand-off (runbook §7): one durable document both sides trust —
// the panel queues it, the keeper admits the image and records the outcome.

func TestRequestRoundTrip(t *testing.T) {
	stateDir := t.TempDir()
	if request, err := ReadRequest(stateDir); err != nil || request != nil {
		t.Fatalf("empty state = %v, %v", request, err)
	}
	original := &Request{
		ID: NewTxnID(), Image: "es94111/vidora:v1.2.3", Actor: "admin",
		RequestedAt: "2026-05-04T12:00:00Z", Status: RequestPending,
		Message: "零中斷更新已排入佇列。",
	}
	if err := SaveRequest(stateDir, original); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := ReadRequest(stateDir)
	if err != nil || loaded == nil {
		t.Fatalf("read = %v, %v", loaded, err)
	}
	if *loaded != *original {
		t.Fatalf("round trip = %+v, want %+v", loaded, original)
	}
	if !loaded.Live() {
		t.Fatal("a pending request must block the next trigger")
	}
	info, err := os.Stat(filepath.Join(stateDir, RequestFileName))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("publication mode = %v, %v", info, err)
	}

	// Terminal states stay readable but stop blocking.
	loaded.Status = RequestFailed
	loaded.Message = "boom"
	if err := SaveRequest(stateDir, loaded); err != nil {
		t.Fatalf("settle: %v", err)
	}
	final, err := ReadRequest(stateDir)
	if err != nil || final == nil || final.Live() || final.Message != "boom" {
		t.Fatalf("settled = %v, %v", final, err)
	}

	// An empty file records no request — exactly like no file.
	if err := os.WriteFile(filepath.Join(stateDir, RequestFileName), []byte("  \n"), 0o644); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if request, err := ReadRequest(stateDir); err != nil || request != nil {
		t.Fatalf("empty file = %v, %v", request, err)
	}
}

// A corrupt request document is an error, never a guessed request.
func TestRequestCorruptDocument(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, RequestFileName), []byte("{\"id\": \"torn"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if request, err := ReadRequest(stateDir); err == nil || request != nil {
		t.Fatalf("corrupt = %v, %v", request, err)
	}
}

// Admission is the keeper's security boundary: a forged request file must not
// be able to deploy an arbitrary image.
func TestAdmitRequestImage(t *testing.T) {
	pinned := "es94111/vidora@sha256:" + strings.Repeat("a", 64)
	admitted := []struct {
		image, pinned, repository, allow string
	}{
		{"es94111/vidora:v1.2.3", "", "", ""},
		{"es94111/vidora:v10.20.30", "", "es94111/vidora", `^v[0-9]+\.[0-9]+\.[0-9]+$`},
		{"es94111/vidora:v1.2.3-rc1", "", "", `^v[12]\.[0-9]+\.[0-9]+-rc[0-9]+$`},
		{pinned, pinned, "", ""},
		{"registry.example:5000/team/vidora:v1.2.3", "", "registry.example:5000/team/vidora", ""},
	}
	for _, test := range admitted {
		if err := AdmitRequestImage(test.image, test.pinned, test.repository, test.allow); err != nil {
			t.Errorf("AdmitRequestImage(%q) = %v, want nil", test.image, err)
		}
	}
	refused := []struct {
		image, pinned, repository, allow string
	}{
		{"example/evil:latest", "", "", ""},                              // wrong repository
		{"es94111/vidora:latest", "", "", ""},                            // tag outside the allowlist
		{"es94111/vidora@sha256:" + strings.Repeat("b", 64), "", "", ""}, // digest without the pinned target
		{pinned, "es94111/vidora:v9.9.9", "", ""},                        // not the pinned target
		{"es94111/vidora:v1.2.3; rm -rf /", "", "", ""},                  // command injection shape
		{"es94111/vidora:v1.2.3\nextra", "", "", ""},                     // newline injection shape
		{"noscheme", "", "", ""},                                         // no tag
		{"", "", "", ""},                                                 // empty
		{"es94111/vidora:v1.2.3", "", "", "("},                           // broken allow rule
	}
	for _, test := range refused {
		if err := AdmitRequestImage(test.image, test.pinned, test.repository, test.allow); err == nil {
			t.Errorf("AdmitRequestImage(%q, pinned %q) = nil, want refusal", test.image, test.pinned)
		}
	}
}
