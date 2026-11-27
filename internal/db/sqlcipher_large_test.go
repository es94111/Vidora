package db

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLargeEncryptedDatabase(t *testing.T) {
	if os.Getenv("VIDORA_TEST_LARGE_SQLITE") != "1" {
		t.Skip("requires the patched SQLCipher and 2.2 GiB of scratch space")
	}
	ctx := context.Background()
	key, err := KeyBytes(strings.Repeat("a3", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "large.sqlite3")
	handle, err := Open(ctx, path, key, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := handle.Exec("CREATE TABLE payload (value BLOB)"); err != nil {
		t.Fatal(err)
	}
	tx, err := handle.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT INTO payload VALUES (zeroblob(1048576))")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	const rows = 2049
	for i := 0; i < rows; i++ {
		if _, err := stmt.Exec(); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= 1<<31 {
		t.Fatalf("test file is only %d bytes", info.Size())
	}
	check, err := Open(ctx, path, key, Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var count int
	if err := check.QueryRow("SELECT count(*) FROM payload").Scan(&count); err != nil || count != rows {
		t.Fatalf("read %d encrypted rows: %v", count, err)
	}
}
