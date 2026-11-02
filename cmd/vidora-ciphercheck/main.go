// Command vidora-ciphercheck reports whether the configured database key opens the
// database. It replaces the `python -m vidora.cipher_check` script that shipped
// before v1.46.0.
// and the cross-language probe used by tests/test_go_sqlcipher.py.
//
// The database key is read from VIDORA_DATABASE_KEY and never from arguments,
// so it cannot leak through the process list.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/db"
)

const (
	sentinel       = "vidora-cipher-smoke"
	goWrittenBody  = "written-by-go"
	usage          = "usage: vidora-ciphercheck [selfcheck|create|read|write|verify|replay] [path]"
	exitFailure    = 1
	openTimeout    = 10 * time.Second
	expectedHeader = "SQLite format 3\x00"
)

func main() {
	if len(os.Args) < 2 {
		fail(errors.New(usage))
	}
	key, err := db.KeyBytes(os.Getenv("VIDORA_DATABASE_KEY"))
	if err != nil {
		fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()

	command := os.Args[1]
	argument := ""
	if len(os.Args) > 2 {
		argument = os.Args[2]
	}
	switch command {
	case "selfcheck":
		fail(selfcheck(ctx, key))
	case "create":
		fail(create(ctx, argument, key))
	case "read":
		fail(read(ctx, argument, key))
	case "write":
		fail(write(ctx, argument, key))
	case "verify":
		fail(verify(ctx, argument, key))
	case "replay":
		fail(replay(ctx, argument, third(os.Args), key))
	default:
		fail(errors.New(usage))
	}
}

func open(ctx context.Context, path string, key []byte) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("missing database path")
	}
	return db.Open(ctx, path, key, db.Options{})
}

func selfcheck(ctx context.Context, key []byte) error {
	directory, err := os.MkdirTemp("", "vidora-ciphercheck-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "check.sqlite3")

	handle, err := open(ctx, path, key)
	if err != nil {
		return err
	}
	marker := sentinel + "-" + strings.ReplaceAll(time.Now().UTC().Format(time.RFC3339Nano), ":", "")
	if _, err := handle.ExecContext(ctx, "CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)"); err != nil {
		return errors.New("create table failed")
	}
	if _, err := handle.ExecContext(ctx, "CREATE VIRTUAL TABLE search USING fts5(body)"); err != nil {
		return errors.New("FTS5 is unavailable")
	}
	if _, err := handle.ExecContext(ctx, "INSERT INTO t (body) VALUES (?)", marker); err != nil {
		return errors.New("insert failed")
	}
	if _, err := handle.ExecContext(ctx, "INSERT INTO search (body) VALUES (?)", marker); err != nil {
		return errors.New("FTS5 insert failed")
	}
	var extracted int
	if err := handle.QueryRowContext(ctx, `SELECT json_extract('{"ok":1}', '$.ok')`).Scan(&extracted); err != nil || extracted != 1 {
		return errors.New("JSON1 is unavailable")
	}
	if _, err := handle.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return errors.New("WAL mode is unavailable")
	}
	var matched int
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM search WHERE search MATCH ?", `"`+marker+`"`).Scan(&matched); err != nil || matched != 1 {
		return errors.New("FTS5 MATCH failed")
	}
	version, err := db.CipherVersion(ctx, handle)
	if err != nil {
		return err
	}
	handle.Close()

	for _, name := range []string{"check.sqlite3", "check.sqlite3-wal", "check.sqlite3-shm"} {
		body, readErr := os.ReadFile(filepath.Join(directory, name))
		if readErr != nil {
			continue
		}
		if strings.Contains(string(body), marker) {
			return fmt.Errorf("plaintext sentinel found in %s", name)
		}
		if name == "check.sqlite3" && strings.HasPrefix(string(body), expectedHeader) {
			return errors.New("database header is plaintext")
		}
	}

	handle, err = db.Open(ctx, path, key, db.Options{ReadOnly: true})
	if err != nil {
		return err
	}
	var stored string
	if err := handle.QueryRowContext(ctx, "SELECT body FROM t WHERE id = 1").Scan(&stored); err != nil || stored != marker {
		handle.Close()
		return errors.New("encrypted roundtrip failed")
	}
	handle.Close()

	wrongKey := make([]byte, len(key))
	for index := range wrongKey {
		wrongKey[index] = key[index] ^ 0xff
	}
	if _, err := db.Open(ctx, path, wrongKey, db.Options{ReadOnly: true}); !errors.Is(err, db.ErrUnavailable) {
		return errors.New("wrong key unexpectedly opened the database")
	}

	fmt.Printf("SQLCipher %s: encrypted roundtrip, FTS5, JSON, WAL, stock/wrong-key refusal OK\n", version)
	return nil
}

func create(ctx context.Context, path string, key []byte) error {
	handle, err := open(ctx, path, key)
	if err != nil {
		return err
	}
	defer handle.Close()
	for _, statement := range []string{
		"CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)",
		"CREATE VIRTUAL TABLE search USING fts5(body)",
	} {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			return errors.New("schema creation failed")
		}
	}
	if _, err := handle.ExecContext(ctx, "INSERT INTO t (id, body) VALUES (1, ?)", sentinel); err != nil {
		return errors.New("insert failed")
	}
	if _, err := handle.ExecContext(ctx, "INSERT INTO search (body) VALUES (?)", sentinel); err != nil {
		return errors.New("FTS5 insert failed")
	}
	fmt.Println("created")
	return nil
}

func read(ctx context.Context, path string, key []byte) error {
	handle, err := open(ctx, path, key)
	if err != nil {
		return err
	}
	defer handle.Close()
	var body string
	if err := handle.QueryRowContext(ctx, "SELECT body FROM t WHERE id = 1").Scan(&body); err != nil {
		return errors.New("row read failed")
	}
	var matched int
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM search WHERE search MATCH ?", `"`+body+`"`).Scan(&matched); err != nil {
		return errors.New("FTS5 MATCH failed")
	}
	mode, err := db.JournalMode(ctx, handle)
	if err != nil {
		return err
	}
	fmt.Printf("body=%s matched=%d journal_mode=%s\n", body, matched, mode)
	return nil
}

func write(ctx context.Context, path string, key []byte) error {
	handle, err := open(ctx, path, key)
	if err != nil {
		return err
	}
	defer handle.Close()
	if _, err := handle.ExecContext(ctx, "INSERT INTO t (id, body) VALUES (2, ?)", goWrittenBody); err != nil {
		return errors.New("go write failed")
	}
	fmt.Println("written")
	return nil
}

func verify(ctx context.Context, path string, key []byte) error {
	handle, err := open(ctx, path, key)
	if err != nil {
		return err
	}
	defer handle.Close()
	version, err := db.CipherVersion(ctx, handle)
	if err != nil {
		return err
	}
	mode, err := db.JournalMode(ctx, handle)
	if err != nil {
		return err
	}
	var foreignKeys int
	if err := handle.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return err
	}
	fmt.Printf("cipher_version=%s journal_mode=%s foreign_keys=%d\n", version, mode, foreignKeys)
	return nil
}

// replay executes a JSON array of DDL statements, in order, against a fresh
// database. tests/test_go_sqlcipher.py uses it to prove that the driver's
// bundled SQLite can rebuild the schema the Python service created.
func replay(ctx context.Context, path, ddl string, key []byte) error {
	if ddl == "" {
		return errors.New("missing DDL file")
	}
	body, err := os.ReadFile(ddl)
	if err != nil {
		return errors.New("ddl file unreadable")
	}
	var statements []string
	if err := json.Unmarshal(body, &statements); err != nil {
		return errors.New("ddl file is not a JSON string array")
	}
	handle, err := open(ctx, path, key)
	if err != nil {
		return err
	}
	defer handle.Close()
	for index, statement := range statements {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("statement %d failed", index)
		}
	}
	var tables, indexes int
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&tables); err != nil {
		return errors.New("schema count failed")
	}
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'index'").Scan(&indexes); err != nil {
		return errors.New("schema count failed")
	}
	fmt.Printf("replayed=%d tables=%d indexes=%d\n", len(statements), tables, indexes)
	return nil
}

func third(arguments []string) string {
	if len(arguments) > 3 {
		return arguments[3]
	}
	return ""
}

// fail prints an operator-facing message. Errors never carry the key or a DSN.
func fail(err error) {
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "ciphercheck:", err)
	os.Exit(exitFailure)
}
