package megas4

// Migration of pre-existing local videos into the MEGA S4 bucket.
//
// Local and S3 storage share one key space: a video's objects live under
// media_assets.storage_key (and videos.media_key) no matter which backend
// holds them. Moving a video therefore needs no record changes at all —
// upload the local file (<media root>/<key>) to the bucket under the
// same key, verify the stored size, and only then delete the local copy.
// A run is resumable by construction: keys whose bucket copy already
// matches are recognised on the next run, counted as skipped, and their
// local copy is removed then.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/store"
)

// ErrMigrateRunning reports a StartMigrate call while another migration
// is still in flight; the admin route maps it to a 409.
var ErrMigrateRunning = errors.New("megas4: a migration is already running")

// migrateFailedKeySample caps how many failed keys the status keeps for
// display; the failed count itself is exact.
const migrateFailedKeySample = 10

// migrateState is one migration run's bookkeeping, mirrored into the
// settings payload so the panel can poll it across requests (and so a
// restart leaves a visible, interrupted run behind instead of a phantom
// "running" one).
type migrateState struct {
	Status     string
	Total      int
	Done       int
	Skipped    int
	Missing    int
	Failed     int
	Bytes      int64
	StartedAt  string
	FinishedAt string
	Error      string
	FailedKeys []string
}

func (state migrateState) apply(st *settings) {
	st.MigrateStatus = state.Status
	st.MigrateTotal = state.Total
	st.MigrateDone = state.Done
	st.MigrateSkipped = state.Skipped
	st.MigrateMissing = state.Missing
	st.MigrateFailed = state.Failed
	st.MigrateBytes = state.Bytes
	st.MigrateStartedAt = state.StartedAt
	st.MigrateFinishedAt = state.FinishedAt
	st.MigrateError = state.Error
	st.MigrateFailedKeys = state.FailedKeys
}

func migrateStateOf(stored settings) migrateState {
	return migrateState{
		Status:     stored.MigrateStatus,
		Total:      stored.MigrateTotal,
		Done:       stored.MigrateDone,
		Skipped:    stored.MigrateSkipped,
		Missing:    stored.MigrateMissing,
		Failed:     stored.MigrateFailed,
		Bytes:      stored.MigrateBytes,
		StartedAt:  stored.MigrateStartedAt,
		FinishedAt: stored.MigrateFinishedAt,
		Error:      stored.MigrateError,
		FailedKeys: stored.MigrateFailedKeys,
	}
}

const (
	migrationRunning     = "running"
	migrationInterrupted = "interrupted"
)

func (s *Service) migrationActivity() (running bool, exits uint64) {
	s.migrateMu.Lock()
	defer s.migrateMu.Unlock()
	return s.migrateRunning, s.migrateExits
}

// A worker writes the terminal row before exiting. If this poll observed
// a running row while that worker exited, return the snapshot as read.
// The next poll sees the terminal row. An unchanged exit count with no
// worker means the running row was left behind by a previous process.
func (s *Service) migrationForPoll(stored settings, exitsBeforeQuery uint64) migrateState {
	state := migrateStateOf(stored)
	if state.Status == migrationRunning {
		active, exits := s.migrationActivity()
		if !active && exits == exitsBeforeQuery {
			state.Status = migrationInterrupted
		}
	}
	return state
}

func (s *Service) migrationExited() {
	s.migrateMu.Lock()
	defer s.migrateMu.Unlock()
	s.migrateExits++
	s.migrateRunning = false
}

// StartMigrate validates the preconditions and launches one background
// migration run, returning the status with the run marked running. Only
// one run may be in flight at a time.
func (s *Service) StartMigrate(ctx context.Context) (Status, error) {
	s.migrateMu.Lock()
	if s.migrateRunning {
		s.migrateMu.Unlock()
		return Status{}, ErrMigrateRunning
	}
	s.migrateRunning = true
	s.migrateMu.Unlock()

	fail := func(err error) (Status, error) {
		s.migrateMu.Lock()
		s.migrateRunning = false
		s.migrateMu.Unlock()
		return Status{}, err
	}

	stored, err := s.readSettings(ctx)
	if err != nil {
		return fail(err)
	}
	if !stored.Enabled {
		return fail(invalid("搬移前請先啟用 MEGA S4 作為影片儲存後端。"))
	}
	if !s.BackendActive {
		// The migration deletes each verified local file. If this
		// process still serves playback from the local backend (the
		// settings were saved but the service not yet restarted), a
		// migrated video would be unplayable until the restart lands.
		// Refuse outright: migration is only safe once this process
		// itself reads from the bucket.
		return fail(invalid("MEGA S4 尚未成為目前啟用中的儲存後端：請先儲存設定並重啟服務，確認新上傳影片已寫入 MEGA S4 後再執行搬移。"))
	}
	if s.bootDestination == "" || s.bootDestination != stored.destinationID() {
		// BackendActive only proves this process booted with SOME
		// MEGA S4 destination. The migration builds its client from
		// the stored row, so if the endpoint, bucket or access key
		// was edited after startup (and saved without a restart), the
		// run would upload to the new bucket and delete the verified
		// local files while this process keeps playing and uploading
		// through the boot bucket — the objects would land in the
		// wrong place and the running backend would never see them.
		// Refuse until a restart makes the stored destination the
		// running one. A secret-only rotation keeps the destination
		// (see destinationID) and stays allowed.
		return fail(invalid("MEGA S4 的 endpoint、bucket 或 Access Key 已在啟動後變更，請先重啟服務使目前設定生效後再執行搬移。"))
	}
	if complete, missing := stored.complete(); !complete {
		return fail(invalid("MEGA S4 設定不完整，缺少 %s，請先補齊並儲存。", missing))
	}
	root := strings.TrimSpace(s.MediaRoot)
	if root == "" {
		return fail(errors.New("megas4: media root is not configured"))
	}
	info, err := os.Stat(root)
	if err != nil {
		return fail(invalid("本機媒體目錄不存在（%s），無法搬移。", root))
	}
	if !info.IsDir() {
		return fail(invalid("本機媒體路徑不是目錄（%s），無法搬移。", root))
	}
	storage, err := s.storageFrom(stored)
	if err != nil {
		return fail(err)
	}
	state := migrateState{Status: migrationRunning, StartedAt: s.now().Format(time.RFC3339)}
	if err := s.updateSettings(ctx, func(st *settings) error {
		state.apply(st)
		return nil
	}); err != nil {
		return fail(err)
	}
	go s.runMigrate(storage, root)
	return s.Get(ctx)
}

// runMigrate is the background worker. It owns the migrateRunning flag
// and always lands the final state on the settings row before clearing
// it. Polls already in progress can still have read the running row.
func (s *Service) runMigrate(storage *media.S3Storage, root string) {
	ctx := context.Background()
	defer s.migrationExited()
	finish := func(state migrateState) {
		state.FinishedAt = s.now().Format(time.RFC3339)
		_ = s.updateSettings(ctx, func(st *settings) error {
			state.apply(st)
			return nil
		})
	}

	stored, err := s.readSettings(ctx)
	if err != nil {
		finish(migrateState{Status: "failed", Error: err.Error()})
		return
	}
	state := migrateStateOf(stored)
	keys, err := s.listMediaKeys(ctx)
	if err != nil {
		state.Status = "failed"
		state.Error = err.Error()
		finish(state)
		return
	}
	moreKeys, err := store.New(s.Handle).ReadingSpeechMediaKeys(ctx, true)
	if err != nil {
		state.Status = "failed"
		state.Error = err.Error()
		finish(state)
		return
	}
	// Only materialized local files are candidates. A dispatched attempt
	// may have no audio or receipt, and the active bucket can already hold it.
	for _, key := range moreKeys {
		if path, err := localMediaPath(root, key); err == nil {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				keys = append(keys, key)
			}
		}
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	state.Total = len(keys)
	_ = s.updateSettings(ctx, func(st *settings) error {
		state.apply(st)
		return nil
	})
	for _, key := range keys {
		s.migrateOne(ctx, storage, root, key, &state)
		_ = s.updateSettings(ctx, func(st *settings) error {
			state.apply(st)
			return nil
		})
	}
	switch {
	case state.Failed == 0:
		state.Status = "completed"
	case state.Done > 0:
		state.Status = "partial"
	default:
		state.Status = "failed"
	}
	finish(state)
}

// listMediaKeys enumerates every live object key: the assets table is
// the authority for derived files, videos.media_key covers the primary
// originals. UNION keeps each key once.
func (s *Service) listMediaKeys(ctx context.Context) ([]string, error) {
	rows, err := s.Handle.QueryContext(ctx, `
		SELECT storage_key FROM (
			SELECT DISTINCT storage_key AS storage_key FROM media_assets WHERE retired_at IS NULL
			UNION
			SELECT media_key AS storage_key FROM videos
			WHERE media_key IS NOT NULL AND media_key <> ''
			UNION
			SELECT image_key AS storage_key FROM audio_background_images
			UNION
			SELECT thumbnail_key AS storage_key FROM audio_background_images
		) ORDER BY storage_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if strings.TrimSpace(key) != "" {
			keys = append(keys, key)
		}
	}
	return keys, rows.Err()
}

// migrateOne moves a single key. Outcomes land on the shared counters:
//   - local file gone (or the key escapes the root): Missing.
//   - bucket already holds the same size: Skipped, local copy removed.
//   - uploaded and size-verified: Done, local copy removed.
//   - anything else: Failed, local copy kept, key sampled.
func (s *Service) migrateOne(ctx context.Context, storage *media.S3Storage, root, key string, state *migrateState) {
	fail := func(err error) {
		state.Failed++
		state.Error = err.Error()
		if len(state.FailedKeys) < migrateFailedKeySample {
			state.FailedKeys = append(state.FailedKeys, key)
		}
	}
	path, err := localMediaPath(root, key)
	if err != nil {
		state.Missing++
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			state.Missing++
			return
		}
		fail(err)
		return
	}
	if !info.Mode().IsRegular() {
		state.Missing++
		return
	}
	localSize := info.Size()
	isSavedSpeech := strings.HasPrefix(key, store.ReadingSpeechMediaDir)
	if remoteSize, err := storage.Size(key); err == nil && remoteSize == localSize &&
		(!isSavedSpeech || sameReadingSpeechObject(ctx, storage, key, path, localSize)) {
		state.Skipped++
		state.Done++
		state.Bytes += localSize
		removeLocalCopy(root, path)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		fail(err)
		return
	}
	uploadErr := storage.Upload(ctx, key, file, localSize, media.ContentTypeFor(key))
	_ = file.Close()
	if uploadErr != nil {
		fail(uploadErr)
		return
	}
	remoteSize, err := storage.Size(key)
	if err != nil {
		fail(err)
		return
	}
	if remoteSize != localSize {
		fail(fmt.Errorf("上傳後大小不一致（本機 %d、bucket %d）", localSize, remoteSize))
		return
	}
	if isSavedSpeech && !sameReadingSpeechObject(ctx, storage, key, path, localSize) {
		fail(errors.New("朗讀音檔搬移後的校驗值不一致"))
		return
	}
	state.Done++
	state.Bytes += localSize
	removeLocalCopy(root, path)
}

func sameReadingSpeechObject(ctx context.Context, storage *media.S3Storage, key, path string, size int64) bool {
	read, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	remote, err := media.OpenObject(read, storage, key)
	if err != nil {
		return false
	}
	defer remote.Close()
	local, err := os.Open(path)
	if err != nil {
		return false
	}
	defer local.Close()
	localHash, remoteHash := sha256.New(), sha256.New()
	localSize, localErr := io.Copy(localHash, io.LimitReader(local, size+1))
	remoteSize, remoteErr := io.Copy(remoteHash, io.LimitReader(remote, size+1))
	return localErr == nil && remoteErr == nil && localSize == size && remoteSize == size &&
		bytes.Equal(localHash.Sum(nil), remoteHash.Sum(nil))
}

// localMediaPath resolves key under root, refusing anything that would
// escape it (same rule as media.LocalStorage).
func localMediaPath(root, key string) (string, error) {
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.Abs(filepath.Join(absoluteRoot, filepath.FromSlash(key)))
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(absoluteRoot, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", media.ErrInvalidKey
	}
	return resolved, nil
}

// removeLocalCopy deletes the migrated file and prunes parent
// directories that became empty, stopping at the media root. Failures
// are ignored: a leftover empty directory is harmless, and a failed
// delete simply leaves a copy the next run recognises as migrated.
func removeLocalCopy(root, path string) {
	if err := os.Remove(path); err != nil {
		return
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	for dir != absoluteRoot {
		if err := os.Remove(dir); err != nil {
			return
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}
		dir = parent
	}
}
