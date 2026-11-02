package archive

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// legacyKey reads the database key of the archive under test. It is only needed
// when VIDORA_ARCHIVE_IN points at a real archive; the package test key is used
// otherwise.
func legacyKey(t *testing.T) []byte {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("VIDORA_ARCHIVE_KEY"))
	if raw == "" {
		return testKey
	}
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) == 0 {
		t.Fatalf("VIDORA_ARCHIVE_KEY is not hex: %v", err)
	}
	return key
}

// TestReadsAPythonArchive proves the Go verifier still accepts an archive that
// vidora.backups produced before v1.46.0, which is what an operator restoring a
// pre-cutover backup actually holds. Point VIDORA_ARCHIVE_IN at such an archive
// (and VIDORA_ARCHIVE_KEY at the key it was written with) to exercise it; the
// test skips when the variable is unset so the normal suite stays hermetic.
func TestReadsAPythonArchive(t *testing.T) {
	path := os.Getenv("VIDORA_ARCHIVE_IN")
	if path == "" {
		t.Skip("VIDORA_ARCHIVE_IN is not set")
	}
	stage := t.TempDir()
	key := legacyKey(t)
	verified, err := VerifyArchive(path, stage, VerifyOptions{
		Key:   key,
		Limit: HardBytes,
		CheckDatabase: func(database string, schema int) ([]string, error) {
			_, references, err := CheckDB(context.Background(), database, key, &schema)
			return references, err
		},
	})
	if err != nil {
		t.Fatalf("verify legacy archive: %v", err)
	}
	if verified.Manifest.Format != ManifestFormat {
		t.Fatalf("unexpected manifest format %d", verified.Manifest.Format)
	}
	if verified.Manifest.StorageMode != ModeLocal {
		t.Fatalf("unexpected storage mode %q", verified.Manifest.StorageMode)
	}
	if _, err := os.Stat(filepath.Join(stage, "database.sqlite3")); err != nil {
		t.Fatalf("staged database missing: %v", err)
	}
	for _, reference := range verified.References {
		if _, err := os.Stat(filepath.Join(stage, "media", filepath.FromSlash(reference))); err != nil {
			t.Fatalf("staged media %q missing: %v", reference, err)
		}
	}
}
