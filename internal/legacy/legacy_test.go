package legacy_test

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/legacy"
	"github.com/es94111/vidora/internal/store"
)

const testKey = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"

const testVersion = "v1.46.0-test"

func key(t *testing.T) []byte {
	t.Helper()
	parsed, err := db.KeyBytes(testKey)
	if err != nil {
		t.Fatalf("KeyBytes: %v", err)
	}
	return parsed
}

// legacyDatabase writes the pre-v1.46.0 layout: a plaintext SQLite database
// with the full migrated schema and one video that still references media.
func legacyDatabase(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	handle, err := db.OpenLegacy(ctx, path)
	if err != nil {
		t.Fatalf("OpenLegacy(%s): %v", path, err)
	}
	defer handle.Close()
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		"INSERT INTO videos (id,title,settings_json,created_at,media_key) VALUES ('v1','Clip','{}','2024-01-01T00:00:00Z','abc.mp4')"); err != nil {
		t.Fatalf("insert video: %v", err)
	}
}

type zipMember struct {
	name string
	body []byte
	// omitFromManifest writes the member without describing it, which is how a
	// format-1 archive smuggles an extra file past a naive reader.
	omitFromManifest bool
	// declaredHash replaces the digest the manifest claims for this member.
	declaredHash string
}

// legacyZip writes a format-1 archive: a plaintext database plus media,
// described by a manifest that carries sizes and checksums.
func legacyZip(t *testing.T, path string, members []zipMember) {
	t.Helper()
	files := map[string]any{}
	for _, member := range members {
		if member.omitFromManifest {
			continue
		}
		digest := sha256.Sum256(member.body)
		declared := hex.EncodeToString(digest[:])
		if member.declaredHash != "" {
			declared = member.declaredHash
		}
		files[member.name] = map[string]any{"size": len(member.body), "sha256": declared}
	}
	manifest, err := json.Marshal(map[string]any{
		"format":         1,
		"app_version":    "1.45.0",
		"schema_version": store.LatestVersion(),
		"storage_mode":   "local",
		"files":          files,
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	output, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer output.Close()
	writer := zip.NewWriter(output)
	write(t, writer, zipMember{name: "manifest.json", body: manifest})
	for _, member := range members {
		write(t, writer, member)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
}

func write(t *testing.T, writer *zip.Writer, entry zipMember) {
	t.Helper()
	stream, err := writer.Create(entry.name)
	if err != nil {
		t.Fatalf("zip create %s: %v", entry.name, err)
	}
	if _, err := stream.Write(entry.body); err != nil {
		t.Fatalf("zip write %s: %v", entry.name, err)
	}
}

func buildLegacyZip(t *testing.T, path string) {
	t.Helper()
	database := filepath.Join(t.TempDir(), "database.sqlite3")
	legacyDatabase(t, database)
	body, err := os.ReadFile(database)
	if err != nil {
		t.Fatalf("read database: %v", err)
	}
	legacyZip(t, path, []zipMember{
		{name: "database.sqlite3", body: body},
		{name: "media/abc.mp4", body: []byte("not really a video")},
	})
}

func TestConvertDatabaseCreatesAnEncryptedCopy(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	source := filepath.Join(directory, "vidora.sqlite3")
	destination := filepath.Join(directory, "vidora.encrypted")
	legacyDatabase(t, source)

	result, err := legacy.ConvertDatabase(ctx, source, destination, key(t))
	if err != nil {
		t.Fatalf("ConvertDatabase: %v", err)
	}
	if !result.SourcePreserved || result.Encrypted != destination || result.Warning != legacy.SourceWarning {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("source removed: %v", err)
	}
	handle, err := db.Open(ctx, destination, key(t), db.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("open converted database: %v", err)
	}
	defer handle.Close()
	version, err := store.CurrentVersion(ctx, handle)
	if err != nil {
		t.Fatalf("CurrentVersion: %v", err)
	}
	if version != store.LatestVersion() {
		t.Fatalf("schema version = %d, want %d", version, store.LatestVersion())
	}
	var media string
	if err := handle.QueryRowContext(ctx, "SELECT media_key FROM videos WHERE id = 'v1'").Scan(&media); err != nil || media != "abc.mp4" {
		t.Fatalf("media_key = %q, %v", media, err)
	}
}

func TestConvertDatabaseRefusesAnExistingDestination(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	source := filepath.Join(directory, "vidora.sqlite3")
	destination := filepath.Join(directory, "vidora.encrypted")
	legacyDatabase(t, source)
	if err := os.WriteFile(destination, []byte("occupied"), 0o600); err != nil {
		t.Fatalf("seed destination: %v", err)
	}
	if _, err := legacy.ConvertDatabase(ctx, source, destination, key(t)); !errors.Is(err, legacy.ErrDestination) {
		t.Fatalf("existing destination: %v", err)
	}
	body, err := os.ReadFile(destination)
	if err != nil || string(body) != "occupied" {
		t.Fatalf("destination was modified: %q, %v", body, err)
	}
	// Staging directories are removed on the way out, including on refusal.
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".encrypt-stage-") {
			t.Fatalf("staging directory %s leaked", entry.Name())
		}
	}
}

func TestConvertArchiveRepacksIntoAVerifiedArchive(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	source := filepath.Join(directory, "legacy.zip")
	destination := filepath.Join(directory, "vidora.vdb")
	buildLegacyZip(t, source)

	result, err := legacy.ConvertArchive(ctx, source, destination, key(t), testVersion)
	if err != nil {
		t.Fatalf("ConvertArchive: %v", err)
	}
	if !result.SourcePreserved || result.Encrypted != destination {
		t.Fatalf("unexpected result: %+v", result)
	}
	verified, err := archive.VerifyArchive(destination, t.TempDir(), archive.VerifyOptions{
		Key:   key(t),
		Limit: archive.HardBytes,
		CheckDatabase: func(path string, schema int) ([]string, error) {
			_, references, err := archive.CheckDB(ctx, path, key(t), &schema)
			return references, err
		},
	})
	if err != nil {
		t.Fatalf("VerifyArchive: %v", err)
	}
	if verified.Manifest.Format != archive.ManifestFormat {
		t.Fatalf("format = %d, want %d", verified.Manifest.Format, archive.ManifestFormat)
	}
	if verified.Manifest.SchemaVersion != store.LatestVersion() {
		t.Fatalf("schema_version = %d, want %d", verified.Manifest.SchemaVersion, store.LatestVersion())
	}
	if verified.Manifest.StorageMode != archive.ModeLocal {
		t.Fatalf("storage_mode = %q", verified.Manifest.StorageMode)
	}
	if verified.Manifest.AppVersion != testVersion {
		t.Fatalf("app_version = %q", verified.Manifest.AppVersion)
	}
	if _, present := verified.Manifest.Files["media/abc.mp4"]; !present {
		t.Fatalf("media member missing from %v", verified.Manifest.Files)
	}
	if len(verified.References) != 1 || verified.References[0] != "abc.mp4" {
		t.Fatalf("references = %v", verified.References)
	}
}

func TestConvertArchiveRefusesMalformedLegacyArchives(t *testing.T) {
	ctx := context.Background()
	database := filepath.Join(t.TempDir(), "database.sqlite3")
	legacyDatabase(t, database)
	body, err := os.ReadFile(database)
	if err != nil {
		t.Fatalf("read database: %v", err)
	}
	cases := []struct {
		name    string
		members []zipMember
		want    error
	}{
		{
			name: "checksum mismatch",
			members: []zipMember{
				{name: "database.sqlite3", body: body},
				{name: "media/abc.mp4", body: []byte("swapped"), declaredHash: strings.Repeat("0", 64)},
			},
			want: legacy.ErrChecksum,
		},
		{
			name: "missing media member",
			members: []zipMember{
				{name: "database.sqlite3", body: body},
			},
			want: archive.ErrMissingMedia,
		},
		{
			name: "unexpected member",
			members: []zipMember{
				{name: "database.sqlite3", body: body},
				{name: "media/abc.mp4", body: []byte("not really a video")},
				{name: "notes.txt", body: []byte("hello"), omitFromManifest: true},
			},
			want: legacy.ErrMembers,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			source := filepath.Join(directory, "legacy.zip")
			destination := filepath.Join(directory, "vidora.vdb")
			legacyZip(t, source, test.members)
			if _, err := legacy.ConvertArchive(ctx, source, destination, key(t), testVersion); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused conversion created %s", destination)
			}
		})
	}
}

func TestConvertArchiveRefusesDuplicateMembers(t *testing.T) {
	ctx := context.Background()
	database := filepath.Join(t.TempDir(), "database.sqlite3")
	legacyDatabase(t, database)
	body, err := os.ReadFile(database)
	if err != nil {
		t.Fatalf("read database: %v", err)
	}
	directory := t.TempDir()
	source := filepath.Join(directory, "legacy.zip")
	legacyZip(t, source, []zipMember{
		{name: "database.sqlite3", body: body},
		{name: "media/abc.mp4", body: []byte("one")},
		{name: "media/ABC.mp4", body: []byte("two")},
	})
	if _, err := legacy.ConvertArchive(ctx, source, filepath.Join(directory, "vidora.vdb"), key(t), testVersion); !errors.Is(err, legacy.ErrDuplicate) {
		t.Fatalf("duplicate members: %v", err)
	}
}

func TestConvertArchiveRefusesANonPlaintextDatabase(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	encrypted := filepath.Join(directory, "vidora.encrypted")
	plaintext := filepath.Join(directory, "vidora.sqlite3")
	legacyDatabase(t, plaintext)
	if _, err := legacy.ConvertDatabase(ctx, plaintext, encrypted, key(t)); err != nil {
		t.Fatalf("ConvertDatabase: %v", err)
	}
	body, err := os.ReadFile(encrypted)
	if err != nil {
		t.Fatalf("read encrypted: %v", err)
	}
	source := filepath.Join(directory, "legacy.zip")
	legacyZip(t, source, []zipMember{{name: "database.sqlite3", body: body}})
	if _, err := legacy.ConvertArchive(ctx, source, filepath.Join(directory, "out.vdb"), key(t), testVersion); !errors.Is(err, db.ErrNotPlaintext) {
		t.Fatalf("encrypted database member: %v", err)
	}
}
