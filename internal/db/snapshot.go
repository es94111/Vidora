package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	sqlite3 "github.com/mutecomm/go-sqlcipher/v4"
)

// Snapshot uses SQLite's online backup API to take an encrypted copy including
// committed WAL data. The source is held at one read snapshot while the pages
// are copied. Publish the validated copy atomically without replacing a file.
func Snapshot(ctx context.Context, sourcePath, targetPath string, key []byte) error {
	if _, err := os.Lstat(targetPath); !errors.Is(err, os.ErrNotExist) {
		return errors.New("snapshot target must not exist")
	}
	root, err := os.MkdirTemp(filepath.Dir(targetPath), ".vidora-sqlcipher-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	copyPath := filepath.Join(root, "snapshot.sqlite3")
	if err := copyDatabase(ctx, sourcePath, copyPath, key); err != nil {
		return err
	}
	check, err := Open(ctx, copyPath, key, Options{ReadOnly: true})
	if err != nil {
		return err
	}
	if err := check.Close(); err != nil {
		return err
	}
	return os.Link(copyPath, targetPath)
}

func copyDatabase(ctx context.Context, sourcePath, copyPath string, key []byte) error {
	reader, err := Open(ctx, sourcePath, key, Options{ReadOnly: true})
	if err != nil {
		return err
	}
	defer reader.Close()
	destination, err := Open(ctx, copyPath, key, Options{})
	if err != nil {
		return err
	}
	defer destination.Close()
	source, err := reader.Conn(ctx)
	if err != nil {
		return err
	}
	defer source.Close()
	sink, err := destination.Conn(ctx)
	if err != nil {
		return err
	}
	defer sink.Close()

	read, err := source.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer read.Rollback()
	var marker int
	if err := read.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&marker); err != nil {
		return err
	}
	if err := source.Raw(func(src any) error {
		return sink.Raw(func(dst any) error {
			return copyPages(ctx, src.(*sqlite3.SQLiteConn), dst.(*sqlite3.SQLiteConn))
		})
	}); err != nil {
		return err
	}
	// A snapshot must open in a read-only mount without WAL/SHM sidecars.
	var mode string
	if err := sink.QueryRowContext(ctx, "PRAGMA journal_mode = DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return errors.New("could not produce a standalone SQLite snapshot")
	}
	return nil
}

func copyPages(ctx context.Context, source, destination *sqlite3.SQLiteConn) error {
	backup, err := destination.Backup("main", source, "main")
	if err != nil {
		return err
	}
	previous := -1
	for {
		if err := ctx.Err(); err != nil {
			_ = backup.Finish()
			return err
		}
		done, err := backup.Step(4096)
		if err != nil {
			_ = backup.Finish()
			return err
		}
		if done {
			return backup.Finish()
		}
		remaining := backup.Remaining()
		if remaining == previous {
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Millisecond):
			}
		}
		previous = remaining
	}
}
