// Package db opens SQLCipher-encrypted databases for the Go server.
//
// It mirrors vidora/database.py: a raw 256-bit key is mandatory, the cipher is
// verified before any row is read, and failures never expose key material,
// SQL text or row data. Stock SQLite builds are rejected rather than silently
// falling back to plaintext.
package db

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	sqlite3 "github.com/mutecomm/go-sqlcipher/v4"
)

// ErrUnavailable matches vidora.database.StorageEncryptionError without detail.
var ErrUnavailable = errors.New("encrypted database unavailable: wrong key, damaged file, missing path or inaccessible storage")

// ErrPlaintext mirrors the Python refusal of a legacy plaintext database.
var ErrPlaintext = errors.New("legacy plaintext database refused; convert it explicitly before starting Vidora")

// ErrEmpty mirrors the Python refusal of a zero-length database file.
var ErrEmpty = errors.New("existing empty database refused; recover it explicitly before starting Vidora")

const plaintextHeader = "SQLite format 3\x00"

// KeyLength is the raw SQLCipher key size required by the application.
const KeyLength = 32

// Options controls how a connection is opened.
type Options struct {
	// ReadOnly keeps the connection usable for reads only.
	ReadOnly bool
}

// KeyBytes validates VIDORA_DATABASE_KEY (exactly 64 hex characters).
func KeyBytes(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) != KeyLength*2 {
		return nil, errors.New("VIDORA_DATABASE_KEY must contain exactly 64 hexadecimal characters")
	}
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != KeyLength {
		return nil, errors.New("VIDORA_DATABASE_KEY must contain exactly 64 hexadecimal characters")
	}
	return key, nil
}

const driverName = "vidora-sqlcipher"

var registerOnce sync.Once

// register installs the SQLCipher driver with per-connection session pragmas.
// The key itself is supplied per connection through the DSN, so pooled
// connections never inherit another connection's key.
func register() {
	registerOnce.Do(func() {
		driver := &sqlite3.SQLiteDriver{
			ConnectHook: func(conn *sqlite3.SQLiteConn) error {
				for _, pragma := range []string{
					"PRAGMA cipher_memory_security = ON",
					"PRAGMA temp_store = MEMORY",
					"PRAGMA foreign_keys = ON",
					// Wait out a concurrent writer (the archive tool opens the
					// same file) instead of failing a statement immediately.
					"PRAGMA busy_timeout = 5000",
					// 8 MiB of page cache keeps hot transcript and cue pages
					// out of the per-query cipher round trips.
					"PRAGMA cache_size = -8000",
				} {
					if _, err := conn.Exec(pragma, nil); err != nil {
						return err
					}
				}
				return nil
			},
		}
		sql.Register(driverName, driver)
	})
}

// Open connects to an encrypted database and verifies it before returning.
//
// Verification is fail-closed: a plaintext file, a wrong key, a missing
// SQLCipher build or a damaged page fails here instead of returning a handle
// that would later read garbage.
func Open(ctx context.Context, path string, key []byte, options Options) (*sql.DB, error) {
	if len(key) != KeyLength {
		return nil, errors.New("raw SQLCipher key must be exactly 32 bytes")
	}
	if err := preflight(path, options.ReadOnly); err != nil {
		return nil, err
	}
	register()

	// SQLCipher ignores PRAGMA key once a statement has touched the schema, so
	// the key is applied by the driver while the connection opens. The DSN is
	// never logged or wrapped into an error.
	params := url.Values{}
	params.Set("_pragma_key", `x'`+hex.EncodeToString(key)+`'`)
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, ErrUnavailable
	}
	if options.ReadOnly {
		params.Set("mode", "ro")
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(absolutePath), RawQuery: params.Encode()}
	handle, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return nil, ErrUnavailable
	}
	handle.SetMaxOpenConns(1)
	if err := handle.PingContext(ctx); err != nil {
		handle.Close()
		return nil, ErrUnavailable
	}
	// Reading the schema mirrors Python's first statement: a wrong key fails
	// here instead of at the first business query.
	var objects int
	if err := handle.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&objects); err != nil {
		handle.Close()
		return nil, ErrUnavailable
	}
	// WAL keeps writers from blocking readers and collapses the per-commit
	// fsync of the rollback journal into an append. The mode persists in the
	// file, so later read-only connections inherit it. Two cases skip the
	// switch: read-only opens (switching needs write access), and databases
	// without content — a connection that never wrote must leave a
	// zero-length file so the next open can refuse it. A failure here
	// degrades to the slower defaults instead of refusing to start.
	if !options.ReadOnly && objects > 0 {
		if _, err := handle.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err == nil {
			_, _ = handle.ExecContext(ctx, "PRAGMA synchronous = NORMAL")
		}
	}
	if options.ReadOnly {
		if _, err := handle.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
			handle.Close()
			return nil, ErrUnavailable
		}
	}
	if err := Verify(ctx, handle); err != nil {
		handle.Close()
		return nil, err
	}
	return handle, nil
}

// preflight refuses symlinks, plaintext headers and empty files before
// SQLCipher gets a chance to read them as garbage.
func preflight(path string, readonly bool) error {
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("database path must not be a symlink")
		}
		if !info.Mode().IsRegular() {
			return ErrUnavailable
		}
		header := make([]byte, len(plaintextHeader))
		file, openErr := os.Open(path)
		if openErr != nil {
			return ErrUnavailable
		}
		read, _ := io.ReadFull(file, header)
		file.Close()
		if read == 0 {
			return ErrEmpty
		}
		if string(header[:read]) == plaintextHeader {
			return ErrPlaintext
		}
		return nil
	}
	if readonly {
		return ErrUnavailable
	}
	file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if createErr != nil {
		return ErrUnavailable
	}
	file.Close()
	return nil
}

// Verify runs the integrity checks the Python service performs on every open.
func Verify(ctx context.Context, handle *sql.DB) error {
	var version string
	if err := handle.QueryRowContext(ctx, "PRAGMA cipher_version").Scan(&version); err != nil || !strings.HasPrefix(strings.TrimSpace(version), "4.") {
		return errors.New("SQLCipher 4 is required; this build reports no usable cipher_version")
	}
	var quick string
	if err := handle.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&quick); err != nil {
		return ErrUnavailable
	}
	if quick != "ok" {
		return errors.New("encrypted database failed quick_check")
	}
	rows, err := handle.QueryContext(ctx, "PRAGMA cipher_integrity_check")
	if err != nil {
		return ErrUnavailable
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("encrypted database failed cipher_integrity_check")
	}
	return rows.Err()
}

// CipherVersion reports the SQLCipher version compiled into the binary.
func CipherVersion(ctx context.Context, handle *sql.DB) (string, error) {
	var version string
	if err := handle.QueryRowContext(ctx, "PRAGMA cipher_version").Scan(&version); err != nil {
		return "", ErrUnavailable
	}
	return version, nil
}

// JournalMode reads the current journal mode without changing it.
func JournalMode(ctx context.Context, handle *sql.DB) (string, error) {
	var mode string
	if err := handle.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return "", err
	}
	return mode, nil
}
