package db_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

// plaintextFixture writes a small unencrypted database with an index and a
// user_version, which is the shape a pre-v1.46.0 installation leaves behind.
func plaintextFixture(t *testing.T, path string, version int) {
	t.Helper()
	ctx := context.Background()
	handle, err := db.OpenLegacy(ctx, path)
	if err != nil {
		t.Fatalf("OpenLegacy(%s): %v", path, err)
	}
	defer handle.Close()
	for _, statement := range []string{
		"CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE INDEX t_name ON t(name)",
		"INSERT INTO t (name) VALUES ('alpha'), ('beta')",
		"PRAGMA user_version = " + strconv.Itoa(version),
	} {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func TestConvertPlaintextProducesUsableEncryptedDatabase(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	source := filepath.Join(directory, "legacy.sqlite3")
	encrypted := filepath.Join(directory, "encrypted.sqlite3")
	plaintextFixture(t, source, 7)

	if err := db.ConvertPlaintext(ctx, source, encrypted, key(t, testKey)); err != nil {
		t.Fatalf("ConvertPlaintext: %v", err)
	}
	handle, err := db.Open(ctx, encrypted, key(t, testKey), db.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("Open(encrypted): %v", err)
	}
	defer handle.Close()
	var count int
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM t").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("row count = %d, want 2", count)
	}
	var version int
	if err := handle.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("user_version: %v", err)
	}
	if version != 7 {
		t.Fatalf("user_version = %d, want 7", version)
	}
	var name string
	if err := handle.QueryRowContext(ctx, "SELECT name FROM t WHERE id = 2").Scan(&name); err != nil || name != "beta" {
		t.Fatalf("indexed lookup: %q, %v", name, err)
	}
	// The source must survive byte for byte: the conversion never writes to it.
	var header [16]byte
	file, err := os.Open(source)
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	defer file.Close()
	if _, err := file.Read(header[:]); err != nil {
		t.Fatalf("read source header: %v", err)
	}
	if string(header[:]) != "SQLite format 3\x00" {
		t.Fatalf("source is no longer a plaintext database")
	}
}

func TestConvertPlaintextRefusesUnsafeInputs(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	source := filepath.Join(directory, "legacy.sqlite3")
	plaintextFixture(t, source, 0)
	encrypted := filepath.Join(directory, "encrypted.sqlite3")

	if err := db.ConvertPlaintext(ctx, source, encrypted, key(t, testKey)); err != nil {
		t.Fatalf("ConvertPlaintext: %v", err)
	}
	// An existing destination would silently truncate an earlier conversion.
	if err := db.ConvertPlaintext(ctx, source, encrypted, key(t, testKey)); err == nil {
		t.Fatalf("ConvertPlaintext overwrote an existing destination")
	}
	// A second pass over an already-encrypted file must not "succeed".
	second := filepath.Join(directory, "second.sqlite3")
	if err := db.ConvertPlaintext(ctx, encrypted, second, key(t, testKey)); !errors.Is(err, db.ErrNotPlaintext) {
		t.Fatalf("converting an encrypted source: %v", err)
	}
	if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused conversion left %s behind", second)
	}
	// Symlinked sources are refused outright.
	link := filepath.Join(directory, "link.sqlite3")
	if err := os.Symlink(source, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := db.ConvertPlaintext(ctx, link, filepath.Join(directory, "third.sqlite3"), key(t, testKey)); err == nil {
		t.Fatalf("ConvertPlaintext accepted a symlinked source")
	}
	// A short key is rejected before any file is touched.
	if err := db.ConvertPlaintext(ctx, source, filepath.Join(directory, "fourth.sqlite3"), make([]byte, 8)); err == nil {
		t.Fatalf("ConvertPlaintext accepted a short key")
	}
}

func TestOpenLegacyReadsPlaintextButOpenStillRefuses(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.sqlite3")
	plaintextFixture(t, path, 0)
	handle, err := db.OpenLegacy(ctx, path)
	if err != nil {
		t.Fatalf("OpenLegacy: %v", err)
	}
	var count int
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM t").Scan(&count); err != nil || count != 2 {
		t.Fatalf("OpenLegacy read: %d, %v", count, err)
	}
	handle.Close()
	if _, err := db.Open(ctx, path, key(t, testKey), db.Options{}); !errors.Is(err, db.ErrPlaintext) {
		t.Fatalf("Open accepted a plaintext database: %v", err)
	}
}
