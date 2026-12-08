package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const capturePrefix = ".vidora-restic-capture-"
const restorePrefix = ".vidora-restic-restore-"

var errWorkDirBusy = errors.New("已有備份或維護工作正在執行")

func lockWorkDir(root string) (func(), error) {
	return lockFile(filepath.Join(root, ".lock"))
}

// The caller holds the workspace lock. Only this tool's temporary directories
// from a previous interrupted run are eligible for removal.
func newStageDir(root, prefix string) (string, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("備份暫存的上層路徑必須是實體目錄")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		suffix, matches := strings.CutPrefix(entry.Name(), prefix)
		if !matches || !entry.IsDir() {
			continue
		}
		if _, err := strconv.ParseUint(suffix, 10, 32); err != nil {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
			return "", err
		}
	}
	return os.MkdirTemp(root, prefix)
}
