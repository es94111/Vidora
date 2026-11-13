package store

// In-place upgrade tests live in the store package so they can replay the
// recorded steps up to the Python upgrader's ceiling (v43) exactly the way a
// fresh build does, then verify Apply's populated-database path.

import (
	"context"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

// buildAtVersion replays the manifest's recorded steps up to version, the way
// Apply builds a fresh database and the way v1.45.0's Python upgrader leaves a
// long-lived database at v43.
func buildAtVersion(t *testing.T, version int) *sql.DB {
	t.Helper()
	ctx := context.Background()
	key, err := hex.DecodeString(strings.Repeat("2f", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open encrypted database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	manifest, err := LoadManifest()
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	for _, step := range manifest.Steps {
		if step.Version > version {
			break
		}
		if err := applyStep(ctx, handle, manifest, step); err != nil {
			t.Fatalf("replay v%d (%s): %v", step.Version, step.Name, err)
		}
	}
	return handle
}

// TestInPlaceUpgradeFromPythonCeiling covers the upgrade path a long-lived
// deployment takes: v1.45.0 leaves the database at v43, and every later step
// (44..55, all hand-written and flagged InPlace) must apply in place and
// reproduce the fresh-build schema exactly.
func TestInPlaceUpgradeFromPythonCeiling(t *testing.T) {
	ctx := context.Background()
	handle := buildAtVersion(t, 43)

	version, err := CurrentVersion(ctx, handle)
	if err != nil || version != 43 {
		t.Fatalf("built version = %d (%v), want 43", version, err)
	}
	populated, err := Populated(ctx, handle)
	if err != nil || !populated {
		t.Fatalf("populated = %v (%v), want true", populated, err)
	}

	applied, err := Apply(ctx, handle)
	if err != nil {
		t.Fatalf("in-place upgrade must apply the hand-written steps: %v", err)
	}
	if len(applied) != 12 || applied[0] != 44 || applied[1] != 45 || applied[2] != 46 ||
		applied[3] != 47 || applied[4] != 48 || applied[5] != 49 || applied[6] != 50 || applied[7] != 51 ||
		applied[8] != 52 || applied[9] != 53 || applied[10] != 54 || applied[11] != 55 {
		t.Fatalf("applied %v, want exactly [44 45 46 47 48 49 50 51 52 53 54 55]", applied)
	}
	version, err = CurrentVersion(ctx, handle)
	if err != nil || version != 55 {
		t.Fatalf("upgraded version = %d (%v), want 55", version, err)
	}

	upgraded, err := SchemaFingerprint(ctx, handle)
	if err != nil {
		t.Fatalf("read upgraded schema: %v", err)
	}
	fresh := buildAtVersion(t, LatestVersion())
	reference, err := SchemaFingerprint(ctx, fresh)
	if err != nil {
		t.Fatalf("read fresh schema: %v", err)
	}
	if len(upgraded) != len(reference) {
		t.Fatalf("schema object count: upgraded %d, fresh %d", len(upgraded), len(reference))
	}
	for index := range reference {
		if upgraded[index] != reference[index] {
			t.Fatalf("upgraded schema differs from fresh build at %d:\n fresh:    %s\n upgraded: %s",
				index, reference[index], upgraded[index])
		}
	}
}
