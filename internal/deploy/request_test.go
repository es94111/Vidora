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
	if err != nil || info.Mode().Perm() != 0o666 {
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

// The keeper pre-creates the shared state files so the unprivileged app writes
// them without any directory write access — and the journal stays a
// root-written record the app cannot forge.
func TestEnsureSharedState(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	EnsureSharedState(stateDir)
	for _, name := range sharedStateFiles {
		info, err := os.Stat(filepath.Join(stateDir, name))
		if err != nil || info.Mode().Perm() != 0o666 {
			t.Fatalf("%s = %v, %v", name, info, err)
		}
	}
	if _, err := os.Stat(filepath.Join(stateDir, "deploy-journal.json")); !os.IsNotExist(err) {
		t.Fatal("the journal must never be pre-created writable")
	}
	// An empty pre-created request file reads as "no request".
	if request, err := ReadRequest(stateDir); err != nil || request != nil {
		t.Fatalf("pre-created file = %v, %v", request, err)
	}
	// The switch reads as disabled and can then be flipped.
	if AutoUpdateEnabled(stateDir) {
		t.Fatal("pre-created switch must read disabled")
	}
	if err := SetAutoUpdate(stateDir, true); err != nil || !AutoUpdateEnabled(stateDir) {
		t.Fatalf("switch = %v", err)
	}
}

// A keeper-driven run carries the request id into the journal, so the keeper
// can later tell its own interrupted or finished transaction from a foreign
// one and settle the right request against it.
func TestUpdateCarriesTheRequestTxnID(t *testing.T) {
	c, stager := newUpdateController(t, map[string]int{"green": 0})
	journal, err := c.Update("img-target", stager, Hooks{
		Verify:  func(string) error { return nil },
		Observe: func(string) error { return nil },
		TxnID:   "req-42",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if journal == nil || journal.TxnID != "req-42" {
		t.Fatalf("journal txn = %v, want req-42", journal)
	}

	// Without an outer id the controller still mints its own.
	again, stager2 := newUpdateController(t, map[string]int{"green": 0})
	minted, err := again.Update("img-target", stager2, Hooks{
		Verify:  func(string) error { return nil },
		Observe: func(string) error { return nil },
	})
	if err != nil || minted == nil || minted.TxnID == "" || minted.TxnID == "req-42" {
		t.Fatalf("minted txn = %v, %v", minted, err)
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
