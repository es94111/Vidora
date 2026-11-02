// Package legacy converts storage written before v1.46.0 into the encrypted
// formats the Go server reads.
//
// It replaces vidora/encrypt_storage.py. Conversion is offline and one-way:
// the source file is never modified, only a new encrypted file is created, and
// the caller is told the plaintext original still exists.
package legacy

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/es94111/vidora/internal/db"
)

const (
	// MaxLegacyDatabase bounds a database extracted from a legacy ZIP so a
	// hostile archive cannot fill the staging disk.
	MaxLegacyDatabase = int64(512) * 1024 * 1024

	// SourceWarning is part of the CLI result: an operator who converts a
	// database still owns the plaintext original and every copy of it.
	SourceWarning = "Original sources remain PLAINTEXT. Isolate them and matching WAL/SHM/old backups; " +
		"clean up only after verified cutover and restore. Software cannot guarantee " +
		"erasing historic disk/snapshot blocks."
)

// Errors reported by the conversion path. Messages match encrypt_storage.py.
var (
	ErrSource          = errors.New("Source must be a regular local file")
	ErrDestination     = errors.New("Destination must not exist and its parent must exist")
	ErrDuplicate       = errors.New("Duplicate or excessive archive members")
	ErrUnsupported     = errors.New("Unsupported legacy archive member")
	ErrManifestSize    = errors.New("Oversized manifest")
	ErrInvalidManifest = errors.New("Invalid legacy manifest")
	ErrMembers         = errors.New("Invalid legacy manifest members")
	ErrFileSize        = errors.New("Invalid legacy file size")
	ErrTotal           = errors.New("Legacy archive size limit exceeded")
	ErrChecksum        = errors.New("Legacy archive checksum mismatch")
	ErrDatabaseLimit   = errors.New("Legacy ZIP database exceeds the 512 MiB import limit; convert a stopped original database instead")
)

// Result is the JSON document the CLI prints on success.
type Result struct {
	Encrypted       string `json:"encrypted"`
	SourcePreserved bool   `json:"source_preserved"`
	Warning         string `json:"warning"`
}

// ConvertDatabase rewrites a plaintext SQLite database as a SQLCipher database.
func ConvertDatabase(ctx context.Context, source, destination string, key []byte) (Result, error) {
	sourcePath, destinationPath, err := endpoints(source, destination)
	if err != nil {
		return Result{}, err
	}
	stage, err := staging(destinationPath)
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(stage)
	staged := filepath.Join(stage, "database.sqlite3")
	if err := db.ConvertPlaintext(ctx, sourcePath, staged, key); err != nil {
		return Result{}, err
	}
	if err := publish(staged, destinationPath); err != nil {
		return Result{}, err
	}
	return Result{Encrypted: destinationPath, SourcePreserved: true, Warning: SourceWarning}, nil
}

// endpoints resolves both paths and applies the refusal rules the Python tool
// documented: regular file in, brand new file out, parent directory required.
func endpoints(source, destination string) (string, string, error) {
	absoluteSource, err := filepath.Abs(source)
	if err != nil {
		return "", "", ErrSource
	}
	info, err := os.Lstat(absoluteSource)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", "", ErrSource
	}
	absoluteDestination, err := filepath.Abs(destination)
	if err != nil {
		return "", "", ErrDestination
	}
	if _, err := os.Lstat(absoluteDestination); err == nil || !errors.Is(err, os.ErrNotExist) {
		return "", "", ErrDestination
	}
	parent := filepath.Dir(absoluteDestination)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return "", "", ErrDestination
	}
	return absoluteSource, absoluteDestination, nil
}

// staging creates the conversion workspace next to the destination, so the
// final publish is a same-filesystem hard link. MkdirTemp uses mode 0700.
func staging(destination string) (string, error) {
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".encrypt-stage-")
	if err != nil {
		return "", ErrDestination
	}
	return stage, nil
}

// publish links the staged file into place and flushes it. Unlike a rename,
// os.Link atomically refuses a destination that appeared while we were busy,
// which is why the existing-destination check cannot be raced.
func publish(staged, destination string) error {
	file, err := os.OpenFile(staged, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	syncErr := file.Sync()
	file.Close()
	if syncErr != nil {
		return syncErr
	}
	if err := os.Link(staged, destination); err != nil {
		return ErrDestination
	}
	// Directory fsync is not supported everywhere; the file itself is synced.
	if directory, err := os.Open(filepath.Dir(destination)); err == nil {
		directory.Sync()
		directory.Close()
	}
	return nil
}
