// The fts5 virtual table needs the sqlite_fts5 build tag the driver wires up,
// so this round trip lives in its own file: the rest of sqlcipher_test.go runs
// without any tags.
//go:build sqlite_fts5 || fts5

package db_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
)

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
