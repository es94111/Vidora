package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func readManifest(dir string) (manifest, error) {
	var result manifest
	raw, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.Version != 1 || !fullDigest(result.DatabaseSHA256) {
		return result, errors.New("備份清單格式錯誤或版本不相容")
	}
	seen := make(map[string]bool, len(result.Objects))
	for _, object := range result.Objects {
		if !validObjectKey(object.Key) || seen[object.Key] || object.Size < 0 || !fullDigest(object.SHA256) {
			return result, errors.New("備份清單含有無效或重複的媒體紀錄")
		}
		seen[object.Key] = true
	}
	return result, nil
}

func (c config) restore(ctx context.Context, id string) error {
	if !fullDigest(id) {
		return errors.New("請從 vidora-restic snapshots 選擇完整的快照 ID")
	}
	snapshots, err := c.snapshots(ctx, completeTag)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(snapshots, func(s resticSnapshot) bool { return s.ID == id }) {
		return errors.New("快照不在已完成的備份清單中")
	}
	root := filepath.Join(c.workDir, "restores")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	target := filepath.Join(root, id)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return errors.New("快照的還原目錄已存在或無法存取")
	}
	stage, err := newStageDir(root, restorePrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if _, err := c.restic(ctx, "", "restore", id, "--target", stage, "--verify"); err != nil {
		return err
	}
	bundle, err := verifyBundle(ctx, stage)
	if err != nil {
		return err
	}
	toc, err := runCommand(ctx, "", os.Environ(), "pg_restore", "--list", filepath.Join(stage, dumpFile))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "restore.list"), restoreList(toc), 0o600); err != nil {
		return err
	}
	if err := os.Rename(stage, target); err != nil {
		return err
	}
	slog.Info("快照已還原到隔離工作目錄", "snapshot", id, "objects", len(bundle.Objects), "path", target)
	return nil
}

// A new PostgreSQL database already contains public. The archive includes a
// CREATE SCHEMA entry because it was deliberately scoped to that schema.
func restoreList(toc []byte) []byte {
	var result bytes.Buffer
	for line := range bytes.Lines(toc) {
		fields := strings.Fields(string(line))
		if len(fields) >= 6 && slices.Equal(fields[3:6], []string{"SCHEMA", "-", "public"}) {
			result.WriteByte(';')
		}
		result.Write(line)
	}
	return result.Bytes()
}

func verifyBundle(ctx context.Context, dir string) (manifest, error) {
	bundle, err := readManifest(dir)
	if err != nil {
		return manifest{}, err
	}
	digest, err := hashFile(ctx, filepath.Join(dir, dumpFile))
	if err != nil {
		return manifest{}, err
	}
	if digest != bundle.DatabaseSHA256 {
		return manifest{}, errors.New("PostgreSQL 備份 SHA-256 核對失敗")
	}
	for _, object := range bundle.Objects {
		path := filepath.Join(dir, "media", filepath.FromSlash(object.Key))
		info, err := os.Lstat(path)
		if err != nil {
			return manifest{}, err
		}
		if info.Size() != object.Size {
			return manifest{}, fmt.Errorf("還原媒體 %q 長度核對失敗", object.Key)
		}
		digest, err := hashFile(ctx, path)
		if err != nil {
			return manifest{}, err
		}
		if digest != object.SHA256 {
			return manifest{}, fmt.Errorf("還原媒體 %q SHA-256 核對失敗", object.Key)
		}
	}
	return bundle, nil
}
