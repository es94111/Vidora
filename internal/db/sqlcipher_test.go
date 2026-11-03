package db_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

const (
	testKey  = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	otherKey = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
)

func key(t *testing.T, raw string) []byte {
	t.Helper()
	parsed, err := db.KeyBytes(raw)
	if err != nil {
		t.Fatalf("KeyBytes(%q): %v", raw, err)
	}
	return parsed
}

func open(t *testing.T, path, raw string, options db.Options) (*sql.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	handle, err := db.Open(ctx, path, key(t, raw), options)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { handle.Close() })
	return handle, ctx
}

func TestKeyBytesAcceptsOnlyRawHexKeys(t *testing.T) {
	for _, raw := range []string{"", "a1", strings.Repeat("z", 64), strings.Repeat("a", 63), strings.Repeat("a", 66)} {
		if _, err := db.KeyBytes(raw); err == nil {
			t.Fatalf("KeyBytes(%q) accepted an invalid key", raw)
		}
	}
	if _, err := db.KeyBytes(strings.ToUpper(strings.Repeat("a1", 32))); err != nil {
		t.Fatalf("KeyBytes rejected an uppercase key: %v", err)
	}
}

func TestOpenRejectsMissingReadOnlyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.sqlite3")
	if _, err := db.Open(context.Background(), path, key(t, testKey), db.Options{ReadOnly: true}); !errors.Is(err, db.ErrUnavailable) {
		t.Fatalf("readonly open of a missing file: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readonly open created %s", path)
	}
}

func TestOpenRejectsPlaintextAndEmptyFiles(t *testing.T) {
	directory := t.TempDir()
	plaintext := filepath.Join(directory, "plain.sqlite3")
	if err := os.WriteFile(plaintext, append([]byte("SQLite format 3\x00"), make([]byte, 512)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Open(context.Background(), plaintext, key(t, testKey), db.Options{}); !errors.Is(err, db.ErrPlaintext) {
		t.Fatalf("plaintext database: %v", err)
	}
	empty := filepath.Join(directory, "empty.sqlite3")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Open(context.Background(), empty, key(t, testKey), db.Options{}); !errors.Is(err, db.ErrEmpty) {
		t.Fatalf("empty database: %v", err)
	}
}

func TestOpenRejectsSymlinkedDatabase(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "target.sqlite3")
	openHandle, _ := open(t, target, testKey, db.Options{})
	defer openHandle.Close()
	link := filepath.Join(directory, "link.sqlite3")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := db.Open(context.Background(), link, key(t, testKey), db.Options{}); err == nil {
		t.Fatal("symlinked database was accepted")
	}
}

func TestOpenRejectsWrongKeyWithoutLeakingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.sqlite3")
	created, ctx := open(t, path, testKey, db.Options{})
	if _, err := created.ExecContext(ctx, "CREATE TABLE t (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	created.Close()
	_, err := db.Open(context.Background(), path, key(t, otherKey), db.Options{ReadOnly: true})
	if !errors.Is(err, db.ErrUnavailable) {
		t.Fatalf("wrong key: %v", err)
	}
	if strings.Contains(err.Error(), otherKey) || strings.Contains(err.Error(), testKey) {
		t.Fatalf("error leaked key material: %v", err)
	}
}

// A connection that never writes leaves a zero-length file, and the next open
// refuses it exactly like vidora.database.connect. Operators must recover such
// a file explicitly; silently adopting it would hide a crash.
func TestUnusedNewDatabaseIsRefusedLikePython(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unused.sqlite3")
	handle, _ := open(t, path, testKey, db.Options{})
	handle.Close()
	if _, err := db.Open(context.Background(), path, key(t, testKey), db.Options{}); !errors.Is(err, db.ErrEmpty) {
		t.Fatalf("reopen of an unused database: %v", err)
	}
}

func TestEncryptedRoundTripKeepsRowData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.sqlite3")
	handle, ctx := open(t, path, testKey, db.Options{})
	for _, statement := range []string{
		"CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)",
		"CREATE VIRTUAL TABLE search USING fts5(body)",
		"INSERT INTO t (body) VALUES ('hello-世界')",
		"INSERT INTO search (body) VALUES ('hello-世界')",
	} {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	var body string
	if err := handle.QueryRowContext(ctx, "SELECT body FROM t WHERE id = 1").Scan(&body); err != nil || body != "hello-世界" {
		t.Fatalf("roundtrip: body=%q err=%v", body, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(raw), "SQLite format 3\x00") || strings.Contains(string(raw), "hello-世界") {
		t.Fatal("database file is not encrypted")
	}
}

func TestVerifyAndJournalModeReportRealState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.sqlite3")
	handle, ctx := open(t, path, testKey, db.Options{})
	if err := db.Verify(ctx, handle); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	version, err := db.CipherVersion(ctx, handle)
	if err != nil || !strings.HasPrefix(version, "4.") {
		t.Fatalf("CipherVersion=%q err=%v", version, err)
	}
	// The journal switch needs existing content: an untouched database must
	// stay zero-length, which the unused-database test pins separately.
	if _, err := handle.ExecContext(ctx, "CREATE TABLE t (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	used, err := db.Open(ctx, path, key(t, testKey), db.Options{})
	if err != nil {
		t.Fatalf("reopen used database: %v", err)
	}
	defer used.Close()
	// Read-write opens of a used database switch it to WAL so writers never
	// block readers; the mode persists in the file and reports back here.
	mode, err := db.JournalMode(ctx, used)
	if err != nil || mode != "wal" {
		t.Fatalf("JournalMode=%q err=%v", mode, err)
	}
	var foreignKeys int
	if err := used.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		t.Fatalf("foreign_keys=%d err=%v", foreignKeys, err)
	}
}

func TestReadOnlyConnectionRejectsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.sqlite3")
	first, createCtx := open(t, path, testKey, db.Options{})
	if _, err := first.ExecContext(createCtx, "CREATE TABLE t (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	first.Close()
	ctx := context.Background()
	handle, err := db.Open(ctx, path, key(t, testKey), db.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := handle.ExecContext(ctx, "CREATE TABLE blocked (id INTEGER)"); err == nil {
		t.Fatal("readonly connection accepted a write")
	}
}
