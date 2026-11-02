package db

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Errors the offline migration path reports. Messages match
// vidora/encrypt_storage.py so operators and release notes stay aligned.
var (
	// ErrNotPlaintext reports a source that is not an unencrypted SQLite file.
	ErrNotPlaintext = errors.New("Expected an existing plaintext SQLite database")
	// ErrLegacyIntegrity reports a plaintext database that failed quick_check.
	ErrLegacyIntegrity = errors.New("Legacy database integrity failure")
)

// OpenLegacy opens a plaintext SQLite database read-write.
//
// It exists only for the offline migration path: reading a pre-v1.46.0
// database and staging a legacy archive's member so it can be exported. The
// server never calls it, and Open continues to refuse plaintext files.
func OpenLegacy(ctx context.Context, path string) (*sql.DB, error) {
	register()
	handle, err := sql.Open(driverName, path)
	if err != nil {
		return nil, ErrUnavailable
	}
	handle.SetMaxOpenConns(1)
	if err := handle.PingContext(ctx); err != nil {
		handle.Close()
		return nil, ErrUnavailable
	}
	return handle, nil
}

// ConvertPlaintext rewrites a legacy plaintext SQLite database as a new
// SQLCipher database at target and verifies the result with key.
//
// The source is opened read-only and is never modified. The target must not
// already exist, and it is removed when the export or the verification fails,
// so a half-written file can never be mistaken for a converted database.
func ConvertPlaintext(ctx context.Context, source, target string, key []byte) error {
	if len(key) != KeyLength {
		return errors.New("raw SQLCipher key must be exactly 32 bytes")
	}
	if err := plaintextSource(source); err != nil {
		return err
	}
	// Creating the target up front with O_EXCL is what Python did: SQLCipher
	// would otherwise happily write through an existing file or a symlink.
	created, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.New("Destination must not exist and its parent must exist")
	}
	created.Close()
	if err := exportPages(ctx, source, target, key); err != nil {
		os.Remove(target)
		return err
	}
	if err := os.Chmod(target, 0o600); err != nil {
		os.Remove(target)
		return ErrUnavailable
	}
	handle, err := Open(ctx, target, key, Options{ReadOnly: true})
	if err != nil {
		os.Remove(target)
		return err
	}
	handle.Close()
	return nil
}

// plaintextSource refuses symlinks, non-regular files and anything that is not
// an unencrypted SQLite database, so an already-encrypted file is never
// "converted" a second time.
func plaintextSource(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return ErrUnavailable
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("Source must be a regular local file")
	}
	file, err := os.Open(path)
	if err != nil {
		return ErrUnavailable
	}
	defer file.Close()
	header := make([]byte, len(plaintextHeader))
	if _, err := io.ReadFull(file, header); err != nil || string(header) != plaintextHeader {
		return ErrNotPlaintext
	}
	return nil
}

// exportPages copies the source into the encrypted target through SQLCipher's
// documented sqlcipher_export path. Copying pages verbatim keeps indexes,
// triggers and virtual tables identical to the source.
func exportPages(ctx context.Context, source, target string, key []byte) error {
	register()
	// mode=ro makes the read-only intent a filesystem property rather than a
	// pragma the export path could relax. The URI form is required because the
	// driver hands "file:" DSNs to SQLite untouched.
	query := url.Values{}
	query.Set("mode", "ro")
	query.Set("_busy_timeout", "5000")
	uri := (&url.URL{Scheme: "file", Path: source}).String() + "?" + query.Encode()
	handle, err := sql.Open(driverName, uri)
	if err != nil {
		return ErrUnavailable
	}
	defer handle.Close()
	connection, err := handle.Conn(ctx)
	if err != nil {
		return ErrUnavailable
	}
	defer connection.Close()

	var quick string
	if err := connection.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&quick); err != nil {
		return ErrUnavailable
	}
	if quick != "ok" {
		return ErrLegacyIntegrity
	}
	var version int
	if err := connection.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return ErrUnavailable
	}
	// The key is inlined rather than bound: SQLCipher parses the KEY clause of
	// ATTACH itself, before ordinary parameters exist. Hex is a fixed alphabet.
	// The raw key must stay a quoted string; written bare, x'..' is a SQLite
	// blob literal and SQLCipher would derive a passphrase key from its bytes.
	if _, err := connection.ExecContext(ctx,
		`ATTACH DATABASE `+quoteLiteral(target)+` AS encrypted KEY "x'`+hex.EncodeToString(key)+`'"`); err != nil {
		return ErrUnavailable
	}
	defer connection.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE encrypted")
	var exported any
	if err := connection.QueryRowContext(ctx, "SELECT sqlcipher_export('encrypted')").Scan(&exported); err != nil {
		return ErrUnavailable
	}
	// sqlcipher_export copies pages but not the plaintext user_version, so the
	// application's schema version has to be restated on the attached database.
	if _, err := connection.ExecContext(ctx,
		"PRAGMA encrypted.user_version = "+strconv.Itoa(version)); err != nil {
		return ErrUnavailable
	}
	return nil
}

// quoteLiteral renders s as a SQLite string literal.
func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
