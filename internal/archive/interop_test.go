package archive

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// interopKey is the key the Python side also uses. tests/test_go_archive.py
// exports VIDORA_ARCHIVE_KEY so both toolchains open the same database.
func interopKey(t *testing.T) []byte {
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

// writeInteropArchive builds a backup with real media and a referencing row, so
// the Python side sees more than an empty database. It is shared by the
// cross-language tests below.
func writeInteropArchive(t *testing.T, service *Service) (string, string) {
	t.Helper()
	ctx := context.Background()
	media := filepath.Join(service.Config.DataDir, "media", "clips")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatalf("mkdir media: %v", err)
	}
	// Slightly over one chunk, so the archive has to use several v3 frames.
	body := bytes.Repeat([]byte("vidora-media-frame"), 74*1024)[:1<<20+4096]
	if err := os.WriteFile(filepath.Join(media, "demo.mp4"), body, 0o644); err != nil {
		t.Fatalf("write media: %v", err)
	}
	if _, err := service.Handle.ExecContext(ctx,
		`INSERT INTO videos (id, title, filename, media_size_bytes, media_key, media_type,
			duration_ms, settings_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"video-1", "示範影片", "demo.mp4", len(body), "clips/demo.mp4", "video/mp4",
		1000, "{}", "2026-01-02T03:04:05Z"); err != nil {
		t.Fatalf("insert video: %v", err)
	}
	return buildBackup(t, service), "clips/demo.mp4"
}

// TestWriteArchiveForPython hands one archive to tests/test_go_archive.py, which
// authenticates and extracts it with vidora.backups.verify_archive. The suite
// skips this unless the Python test asks for a file.
func TestWriteArchiveForPython(t *testing.T) {
	out := os.Getenv("VIDORA_ARCHIVE_OUT_DIR")
	if out == "" {
		t.Skip("VIDORA_ARCHIVE_OUT_DIR is not set")
	}
	service := openServiceWithKey(t, interopKey(t))
	source, mediaKey := writeInteropArchive(t, service)
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	name := "go-backup.vdb"
	if err := os.WriteFile(filepath.Join(out, name), body, 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	if err := os.WriteFile(filepath.Join(out, "go-backup.media-key"), []byte(mediaKey), 0o600); err != nil {
		t.Fatalf("write media key: %v", err)
	}
	digest, err := DigestFile(filepath.Join(out, name))
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(out, "go-backup.sha256"), []byte(digest), 0o600); err != nil {
		t.Fatalf("write digest: %v", err)
	}
}

// TestReadsAPythonArchive proves the Go verifier accepts an archive that was
// produced by vidora.backups; the Python test writes the fixture and the path.
func TestReadsAPythonArchive(t *testing.T) {
	path := os.Getenv("VIDORA_ARCHIVE_IN")
	if path == "" {
		t.Skip("VIDORA_ARCHIVE_IN is not set")
	}
	stage := t.TempDir()
	key := interopKey(t)
	verified, err := VerifyArchive(path, stage, VerifyOptions{
		Key:   key,
		Limit: HardBytes,
		CheckDatabase: func(database string, schema int) ([]string, error) {
			_, references, err := CheckDB(context.Background(), database, key, &schema)
			return references, err
		},
	})
	if err != nil {
		t.Fatalf("verify python archive: %v", err)
	}
	if verified.Manifest.Format != ManifestFormat {
		t.Fatalf("unexpected manifest format %d", verified.Manifest.Format)
	}
	if verified.Manifest.StorageMode != ModeLocal {
		t.Fatalf("unexpected storage mode %q", verified.Manifest.StorageMode)
	}
	if len(verified.References) == 0 {
		t.Fatal("archive reported no media references")
	}
	if _, err := os.Stat(filepath.Join(stage, "database.sqlite3")); err != nil {
		t.Fatalf("staged database missing: %v", err)
	}
	if info, err := os.Stat(filepath.Join(stage, "media", "clips", "demo.mp4")); err != nil || info.Size() != 1<<20+4096 {
		t.Fatalf("staged media missing: %v", err)
	}
}
