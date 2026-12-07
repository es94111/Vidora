package store

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

func TestSavedReadingSpeechUpgradeFromV67(t *testing.T) {
	for _, backend := range []string{"sqlcipher", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			var handle *sql.DB
			if backend == "sqlcipher" {
				handle = buildAtVersion(t, 67)
			} else {
				if os.Getenv("VIDORA_TEST_POSTGRES_URL") == "" {
					t.Skip("set VIDORA_TEST_POSTGRES_URL to test PostgreSQL")
				}
				var err error
				handle, err = db.OpenPostgres(ctx, testpg.URL(t))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = handle.Close() })
				m, err := loadPostgresManifest()
				if err != nil {
					t.Fatal(err)
				}
				m.Steps, m.LatestVersion = m.Steps[:67], 67
				for {
					next, err := applyNextPostgresSteps(ctx, handle, m)
					if err != nil {
						t.Fatal(err)
					}
					if len(next) == 0 {
						break
					}
				}
			}
			data := New(handle)
			if err := data.CreateReadingVoicePreset(ctx, "owner", "elevenlabs", "SavedVoice", "原音色"); err != nil {
				t.Fatal(err)
			}
			if applied, err := Apply(ctx, handle); err != nil || !slices.Equal(applied, []int{68}) {
				t.Fatalf("v67 upgrade = %v (%v), want v68", applied, err)
			}
			if applied, err := Apply(ctx, handle); err != nil || len(applied) != 0 {
				t.Fatalf("reapplying = %v (%v)", applied, err)
			}
			if found, err := data.HasReadingVoicePreset(ctx, "owner", "elevenlabs", "SavedVoice"); !found || err != nil {
				t.Fatalf("old voice lost: %v (%v)", found, err)
			}
			var tokens []string
			for range ReadingSpeechSlots {
				token, err := data.AcquireReadingSpeechSlot(ctx)
				if err != nil || token == "" {
					t.Fatalf("slot: %s (%v)", token, err)
				}
				tokens = append(tokens, token)
			}
			if token, err := data.AcquireReadingSpeechSlot(ctx); token != "" || err != nil {
				t.Fatalf("extra slot: %s (%v)", token, err)
			}
			if err := data.ReleaseReadingSpeechSlot(ctx, tokens[0]); err != nil {
				t.Fatal(err)
			}
			if token, err := data.AcquireReadingSpeechSlot(ctx); token == "" || err != nil {
				t.Fatalf("released slot: %s (%v)", token, err)
			}
		})
	}
}
