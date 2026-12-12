package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/store"
)

const dumpFile = "vidora-postgresql.dump"
const manifestFile = "manifest.json"

type manifest struct {
	Version         int           `json:"version"`
	CapturedAt      time.Time     `json:"captured_at"`
	SchemaVersion   int           `json:"schema_version"`
	PostgresVersion int           `json:"postgres_version"`
	Source          string        `json:"source"`
	VidoraImage     string        `json:"vidora_image,omitempty"`
	DatabaseSHA256  string        `json:"database_sha256"`
	Objects         []mediaObject `json:"objects"`
}

type mediaObject struct {
	Key         string `json:"key"`
	Size        int64  `json:"bytes"`
	ETag        string `json:"etag"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
}

func (c config) backup(ctx context.Context, runTag string) (resticSnapshot, error) {
	source, err := c.sourceStorage()
	if err != nil {
		return resticSnapshot{}, err
	}
	stage, err := newStageDir(c.workDir, capturePrefix)
	if err != nil {
		return resticSnapshot{}, err
	}
	defer os.RemoveAll(stage)
	slog.Info("開始匯出 PostgreSQL 與媒體清單")
	snapshot, err := exportDatabase(ctx, stage)
	if err != nil {
		return resticSnapshot{}, err
	}
	result := manifest{
		Version: 1, CapturedAt: snapshot.At.UTC(), SchemaVersion: snapshot.SchemaVersion,
		PostgresVersion: snapshot.PostgresVersion, Source: source.Endpoint + "/" + source.Bucket,
		VidoraImage: os.Getenv("VIDORA_BACKUP_VIDORA_IMAGE"), Objects: []mediaObject{},
	}
	result.DatabaseSHA256, err = hashFile(ctx, filepath.Join(stage, dumpFile))
	if err != nil {
		return resticSnapshot{}, err
	}
	dataset := filepath.Join(c.workDir, ".vidora-restic-dataset")
	previous := cachedObjects(dataset, result.Source)
	slog.Info("開始讀取備份媒體", "required", len(snapshot.RequiredMediaKeys))
	result.Objects, err = stageMedia(ctx, source, stage, dataset, previous, snapshot, c.limitKiB*1024)
	if err != nil {
		return resticSnapshot{}, err
	}
	raw, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return resticSnapshot{}, err
	}
	if err := os.WriteFile(filepath.Join(stage, manifestFile), raw, 0o600); err != nil {
		return resticSnapshot{}, err
	}
	// The whole dataset is replaceable local cache. Hard links in stage keep
	// verified bytes alive while the previous directory is removed.
	if err := os.RemoveAll(dataset); err != nil {
		return resticSnapshot{}, err
	}
	if err := os.Rename(stage, dataset); err != nil {
		return resticSnapshot{}, err
	}
	if runTag == "" {
		runTag = "vidora-run-" + strings.TrimPrefix(filepath.Base(stage), capturePrefix)
	}
	slog.Info("開始上傳 Restic 加密快照", "objects", len(result.Objects))
	if _, err := c.restic(ctx, dataset, "backup", "--host", "vidora-restic", "--ignore-ctime", "--tag", pendingTag+","+runTag, "."); err != nil {
		return resticSnapshot{}, err
	}
	if _, err := c.restic(ctx, "", "check"); err != nil {
		return resticSnapshot{}, err
	}
	_, tagErr := c.restic(ctx, "", "tag", "--tag", pendingTag+","+runTag, "--remove", pendingTag, "--add", completeTag)
	complete, err := c.snapshots(ctx, completeTag+","+runTag)
	if err != nil {
		return resticSnapshot{}, errors.Join(tagErr, err)
	}
	if len(complete) != 1 || !fullDigest(complete[0].ID) {
		return resticSnapshot{}, errors.Join(tagErr, errors.New("找不到本次已完成的 Restic 快照"))
	}
	if tagErr != nil {
		slog.Warn("已確認新快照完成，Restic 整理標籤時回報錯誤", "error", tagErr)
	}
	slog.Info("完成 Vidora 備份", "snapshot", complete[0].ID, "objects", len(result.Objects), "captured_at", result.CapturedAt)
	if err := c.applyRetention(ctx); err != nil {
		// The new snapshot is verified; retention retries on the next run.
		slog.Error("Restic 保留政策清理失敗，下次備份再試", "error", err)
	} else {
		slog.Info("Restic 保留政策清理完成", "keep_daily", retentionKeepDaily,
			"keep_weekly", retentionKeepWeekly, "keep_monthly", retentionKeepMonthly)
	}
	return complete[0], nil
}

func exportDatabase(ctx context.Context, stage string) (store.BackupSnapshot, error) {
	dsn, env, err := postgresConfig()
	if err != nil {
		return store.BackupSnapshot{}, err
	}
	handle, err := db.OpenPostgres(ctx, dsn)
	if err != nil {
		return store.BackupSnapshot{}, err
	}
	defer handle.Close()
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "PG") {
			env = append(env, entry)
		}
	}
	var captured store.BackupSnapshot
	dump := filepath.Join(stage, dumpFile)
	err = store.New(handle).ExportBackupSnapshot(ctx, func(snapshot store.BackupSnapshot) error {
		captured = snapshot
		_, err := runCommand(ctx, "", env, "pg_dump", "--no-password", "--schema=public", "--no-owner",
			"--no-privileges", "--format=custom", "--lock-wait-timeout=5s", "--snapshot="+snapshot.ID, "--file="+dump)
		return err
	})
	if err != nil {
		return store.BackupSnapshot{}, fmt.Errorf("無法取得一致的 PostgreSQL 備份：%w", err)
	}
	if err := os.Chmod(dump, 0o600); err != nil {
		return store.BackupSnapshot{}, err
	}
	_, err = runCommand(ctx, "", os.Environ(), "pg_restore", "--list", dump)
	return captured, err
}

func cachedObjects(dataset, source string) map[string]mediaObject {
	previous, err := readManifest(dataset)
	if err != nil || previous.Source != source {
		return nil
	}
	objects := make(map[string]mediaObject, len(previous.Objects))
	for _, object := range previous.Objects {
		objects[object.Key] = object
	}
	return objects
}

func stageMedia(ctx context.Context, source *media.S3Storage, stage, dataset string, previous map[string]mediaObject, snapshot store.BackupSnapshot, rate int64) ([]mediaObject, error) {
	keys := make(map[string]bool, len(snapshot.RequiredMediaKeys)+len(snapshot.OptionalMediaKeys))
	for _, key := range snapshot.OptionalMediaKeys {
		keys[key] = false
	}
	for _, key := range snapshot.RequiredMediaKeys {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	slices.Sort(ordered)
	objects := make([]mediaObject, 0, len(ordered))
	pacer := downloadPacer{bytesPerSecond: rate}
	for _, key := range ordered {
		if !validObjectKey(key) {
			return nil, errors.New("資料庫含有無法備份的媒體物件鍵")
		}
		info, err := source.StatObject(ctx, key)
		if errors.Is(err, fs.ErrNotExist) && !keys[key] {
			continue // A dispatched attempt need not have uploaded its files yet.
		}
		if err != nil {
			return nil, fmt.Errorf("無法讀取媒體 %q：%w", key, err)
		}
		relative := filepath.Join("media", filepath.FromSlash(key))
		target := filepath.Join(stage, relative)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, err
		}
		digest, err := stageObject(ctx, source, target, filepath.Join(dataset, relative), previous[key], key, info, &pacer)
		if err != nil {
			return nil, fmt.Errorf("無法保存媒體 %q：%w", key, err)
		}
		if expected, ok := snapshot.ReadyReadingMedia[key]; ok && (expected.Size != info.Size || expected.SHA256 != digest) {
			return nil, fmt.Errorf("已保存的朗讀 %q 與資料庫校驗資料不符", key)
		}
		objects = append(objects, mediaObject{Key: key, Size: info.Size, ETag: info.ETag, ContentType: info.ContentType, SHA256: digest})
	}
	return completeReadingMedia(stage, keys, snapshot.OptionalMediaKeys, objects)
}

func stageObject(ctx context.Context, source *media.S3Storage, target, cached string, previous mediaObject, key string, info media.S3ObjectInfo, pace *downloadPacer) (string, error) {
	if previous.Key == key && previous.ETag == info.ETag && previous.Size == info.Size {
		digest, err := hashFile(ctx, cached)
		if err == nil && digest == previous.SHA256 {
			if err := os.Link(cached, target); err != nil {
				return "", err
			}
			return digest, nil
		}
	}
	return downloadObject(ctx, source, key, info, target, pace, 30*time.Second)
}

var errObjectStalled = errors.New("S3 媒體下載逾時，來源停止傳送資料")

func downloadObject(ctx context.Context, source *media.S3Storage, key string, info media.S3ObjectInfo, target string, pace *downloadPacer, stallTimeout time.Duration) (string, error) {
	request, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// OpenObject may read the error body after receiving non-successful headers.
	opening := time.AfterFunc(stallTimeout, func() { cancel(errObjectStalled) })
	body, err := source.OpenObject(request, key, info)
	opening.Stop()
	if err != nil {
		if errors.Is(context.Cause(request), errObjectStalled) {
			return "", errObjectStalled
		}
		return "", err
	}
	defer body.Close()
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	reader := &pacedReader{ctx: ctx, reader: stallReader{body, stallTimeout, cancel}, pace: pace}
	size, copyErr := io.Copy(io.MultiWriter(file, digest), reader)
	if errors.Is(context.Cause(request), errObjectStalled) {
		copyErr = errObjectStalled
	}
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return "", err
	}
	if size != info.Size {
		return "", errors.New("下載長度與 S3 物件資訊不符")
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

type stallReader struct {
	body    io.Reader
	timeout time.Duration
	cancel  context.CancelCauseFunc
}

func (r stallReader) Read(buffer []byte) (int, error) {
	timer := time.AfterFunc(r.timeout, func() { r.cancel(errObjectStalled) })
	defer timer.Stop()
	return r.body.Read(buffer)
}

type downloadPacer struct {
	bytesPerSecond int64
	nextRead       time.Time
}

type pacedReader struct {
	ctx    context.Context
	reader io.Reader
	pace   *downloadPacer
}

func (r *pacedReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.pace == nil || r.pace.bytesPerSecond <= 0 {
		return r.reader.Read(buffer)
	}
	if wait := time.Until(r.pace.nextRead); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		case <-timer.C:
		}
	}
	started := time.Now()
	n, err := r.reader.Read(buffer)
	r.pace.nextRead = started.Add(time.Duration(n) * time.Second / time.Duration(r.pace.bytesPerSecond))
	return n, err
}

func validObjectKey(key string) bool {
	return key != "." && fs.ValidPath(key) && !strings.ContainsAny(key, "\\\x00")
}

func hashFile(ctx context.Context, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("備份資料含有非一般檔案")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, &pacedReader{ctx: ctx, reader: file}); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
