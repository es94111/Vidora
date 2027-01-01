package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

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
			if applied, err := Apply(ctx, handle); err != nil || !slices.Equal(applied, []int{68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78}) {
				t.Fatalf("v67 upgrade = %v (%v), want v68 through v76", applied, err)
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

func TestSavedReadingMeteringQueueRotatesUnfinishedReceipts(t *testing.T) {
	ctx := context.Background()
	data := New(buildAtVersion(t, ReadingSpeechSchemaVersion))
	now := time.Now()
	data.SetClock(func() time.Time { return now })
	for i := range 31 {
		id := fmt.Sprintf("metering-fixture-%02d", i)
		started := now.Add(time.Duration(i-31) * time.Second)
		_, err := data.db.ExecContext(ctx, `INSERT INTO reading_speech_attempts
			(id,generation_id,part,object_key,started_at,request_id,owner,video_id,provider,model,dispatched)
			VALUES (?, 'generation', 0, ?, ?, 'request', 'owner', 'video', 'openai', 'model', 1)`,
			id, id, started.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
	}
	first, err := data.ReadingSpeechUnmeteredAttempts(ctx)
	if err != nil || len(first) != 30 {
		t.Fatalf("first receipt batch: %d (%v)", len(first), err)
	}
	for _, item := range first {
		if admitted, err := data.DeferReadingSpeechMetering(ctx, item.Work.AttemptID); err != nil || !admitted {
			t.Fatalf("defer receipt: %v (%v)", admitted, err)
		}
	}
	rest, err := data.ReadingSpeechUnmeteredAttempts(ctx)
	if err != nil || len(rest) != 1 || rest[0].Work.AttemptID != "metering-fixture-30" {
		t.Fatalf("receipts beyond first batch: %v (%v)", rest, err)
	}
}
