package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

func TestReadingVoicePresetsUpgradeFromV66(t *testing.T) {
	for _, engine := range []string{"sqlcipher", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			var handle *sql.DB
			if engine == "postgres" {
				var err error
				handle, err = db.OpenPostgres(ctx, testpg.URL(t))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { handle.Close() })
				manifest, err := loadPostgresManifest()
				if err != nil {
					t.Fatal(err)
				}
				released := *manifest
				released.LatestVersion = 66
				released.Steps = manifest.Steps[:66]
				for {
					applied, err := applyNextPostgresSteps(ctx, handle, &released)
					if err != nil {
						t.Fatalf("build v66: %v", err)
					}
					if len(applied) == 0 {
						break
					}
				}
			} else {
				handle = buildAtVersion(t, 66)
			}
			if version, err := CurrentVersion(ctx, handle); err != nil || version != 66 {
				t.Fatalf("starting version = %d (%v)", version, err)
			}
			if _, err := handle.ExecContext(ctx, `INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint)
				VALUES ('elevenlabs', 'existing-ciphertext', 'existing-fingerprint')`); err != nil {
				t.Fatal(err)
			}
			if applied, err := Apply(ctx, handle); err != nil || len(applied) != 6 || applied[0] != 67 || applied[1] != 68 || applied[2] != 69 || applied[3] != 70 || applied[4] != 71 || applied[5] != 72 {
				t.Fatalf("v66 upgrade = %v (%v), want v67 through v72", applied, err)
			}
			if applied, err := Apply(ctx, handle); err != nil || len(applied) != 0 {
				t.Fatalf("reapplying = %v (%v), want nothing", applied, err)
			}
			var fingerprint string
			if err := handle.QueryRowContext(ctx, "SELECT fingerprint FROM reading_tts_keys WHERE provider = 'elevenlabs'").
				Scan(&fingerprint); err != nil || fingerprint != "existing-fingerprint" {
				t.Fatalf("existing key fingerprint = %q (%v)", fingerprint, err)
			}

			// The schema is live after an in-place upgrade and keeps the default
			// tied to one exact account, provider and case-sensitive Voice ID.
			s := New(handle)
			const owner, provider, voice = "owner@example.test", "elevenlabs", "CaseID"
			if err := s.CreateReadingVoicePreset(ctx, owner, provider, voice, "試聽"); err != nil {
				t.Fatal(err)
			}
			if err := s.SetDefaultReadingVoice(ctx, "other@example.test", provider, voice); !errors.Is(err, ErrNotFound) {
				t.Fatalf("foreign default = %v, want missing", err)
			}
			if err := s.SetDefaultReadingVoice(ctx, owner, provider, voice); err != nil {
				t.Fatal(err)
			}
			if err := s.UpdateReadingVoicePreset(ctx, owner, provider, voice, "caseId", "改名"); err != nil {
				t.Fatal(err)
			}
			if id, err := s.DefaultReadingVoice(ctx, owner, provider); err != nil || id != "caseId" {
				t.Fatalf("renamed default = %q (%v)", id, err)
			}
			if err := s.DeleteReadingVoicePreset(ctx, owner, provider, "caseId"); err != nil {
				t.Fatal(err)
			}
			if id, err := s.DefaultReadingVoice(ctx, owner, provider); err != nil || id != "" {
				t.Fatalf("deleted default = %q (%v)", id, err)
			}
		})
	}
}

func TestReadingVoicePresetLimitWithConcurrentCreates(t *testing.T) {
	ctx := t.Context()
	handle, err := testpg.OpenForParity(t, ctx, t.TempDir()+"/reading-voices.sqlite3", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	s := New(handle)
	const owner, provider = "owner@example.test", "elevenlabs"
	const attempts = MaxReadingVoicePresets + 5
	results := make(chan error, attempts)
	var group sync.WaitGroup
	for index := range attempts {
		group.Go(func() {
			results <- s.CreateReadingVoicePreset(ctx, owner, provider, fmt.Sprintf("Voice%d", index), "試聽")
		})
	}
	group.Wait()
	close(results)

	var created, conflicts int
	for err := range results {
		var conflict *ConflictError
		switch {
		case err == nil:
			created++
		case errors.As(err, &conflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	prefs, err := s.ReadingVoicePreferences(ctx, owner, provider)
	if err != nil || len(prefs.Presets) != MaxReadingVoicePresets ||
		created != MaxReadingVoicePresets || conflicts != attempts-MaxReadingVoicePresets {
		t.Fatalf("presets=%d created=%d conflicts=%d (%v)", len(prefs.Presets), created, conflicts, err)
	}
}
