package archive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
	sqlite3 "github.com/mutecomm/go-sqlcipher/v4"
)

// errMediaChanged retries a build whose media files moved while it ran.
var errMediaChanged = errors.New("media changed during backup")

// interruptedMessage explains a registry row that never finished.
const interruptedMessage = "備份未完成即中斷（例如服務重新啟動），請重新建立備份。"

// Produce failure messages, matching _produce.
const (
	messageNoSpace  = "磁碟空間不足，請清理後再建立備份。"
	messageFailed   = "備份失敗，請確認影片檔完整且磁碟空間足夠。"
	messageModified = "備份期間有影片檔被修改，請稍後再試。"
)

// startedWorker releases the worker slot once a background backup finishes.
type workerState struct {
	done chan struct{}
	busy bool
}

func (s *Service) settings(ctx context.Context) (Settings, error) {
	var payload string
	if err := s.Handle.QueryRowContext(ctx,
		"SELECT payload FROM admin_backup_settings WHERE id=1").Scan(&payload); err != nil {
		return Settings{}, err
	}
	return decodeSettings([]byte(payload))
}

// snapshot copies the live database into target through SQLite's online backup
// API, so readers keep working and the copy is transactionally consistent.
func (s *Service) snapshot(ctx context.Context, target string) error {
	destination, err := db.Open(ctx, target, s.Key, db.Options{})
	if err != nil {
		return err
	}
	defer destination.Close()
	// The backup source is a dedicated read-only connection: holding the app's
	// single serialized connection for the whole copy would stall every API
	// request until the copy finishes (審查 B2). A read-only handle cannot
	// write, so the single-writer check-and-write contract stays intact.
	reader, err := db.Open(ctx, s.Config.DatabasePath(), s.Key, db.Options{ReadOnly: true})
	if err != nil {
		return err
	}
	defer reader.Close()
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
	return source.Raw(func(sourceRaw any) error {
		sourceConn, ok := sourceRaw.(*sqlite3.SQLiteConn)
		if !ok {
			return errors.New("unexpected sqlite source connection")
		}
		return sink.Raw(func(sinkRaw any) error {
			sinkConn, ok := sinkRaw.(*sqlite3.SQLiteConn)
			if !ok {
				return errors.New("unexpected sqlite destination connection")
			}
			backup, err := sinkConn.Backup("main", sourceConn, "main")
			if err != nil {
				return err
			}
			if _, err := backup.Step(-1); err != nil {
				backup.Finish()
				return err
			}
			return backup.Finish()
		})
	})
}

func jsonQuote(value string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return strconvQuote(value)
	}
	return strings.TrimRight(buffer.String(), "\n")
}

// strconvQuote is the fallback for the impossible encode failure.
func strconvQuote(value string) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(raw)
}

// missingMediaMessage lists the referenced media files that are not on disk,
// quoting each name the way _write_archive does.
func missingMediaMessage(missing []string) string {
	details := make([]string, 0, 10)
	for _, ref := range missing[:min(len(missing), 10)] {
		name := jsonQuote("media/" + ref)
		if len([]rune(name)) > 160 {
			runes := []rune(name)
			name = string(runes[:157]) + "..."
		}
		details = append(details, name)
	}
	remaining := len(missing) - len(details)
	suffix := ""
	if remaining > 0 {
		suffix = fmt.Sprintf("; %d more omitted", remaining)
	}
	return fmt.Sprintf("Database references missing local media (%d missing): %s%s",
		len(missing), strings.Join(details, ", "), suffix)
}

// writeArchive packs the staged snapshot and media into an encrypted archive.
func (s *Service) writeArchive(ctx context.Context, path, snapshot, mediaRoot, mode string, limit int64) (Manifest, error) {
	schema, refs, err := CheckDB(ctx, snapshot, s.Key, nil)
	if err != nil {
		return Manifest{}, err
	}
	sources := []Source{{
		Name: "database.sqlite3",
		Size: mustSize(snapshot),
		Open: func() (io.ReadCloser, error) { return os.Open(filepath.Clean(snapshot)) },
	}}
	if mode == ModeLocal {
		files, err := MediaFiles(mediaRoot)
		if err != nil {
			return Manifest{}, err
		}
		for _, file := range files {
			if len(sources) >= MaxFiles {
				return Manifest{}, ErrTooManyFiles
			}
			media := file
			sources = append(sources, Source{
				Name: "media/" + media.Rel,
				Size: media.Size,
				Open: func() (io.ReadCloser, error) { return os.Open(filepath.Clean(media.Path)) },
			})
		}
		names := make(map[string]bool, len(sources))
		for _, source := range sources {
			names[source.Name] = true
		}
		var missing []string
		for _, ref := range refs {
			if _, err := SafeName(ref); err != nil {
				return Manifest{}, err
			}
			if !names["media/"+ref] {
				missing = append(missing, ref)
			}
		}
		if len(missing) > 0 {
			return Manifest{}, errors.New(missingMediaMessage(missing))
		}
	}
	return WriteArchive(path, s.Key, sources, AppVersion(), schema, mode, limit)
}

func mustSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// fileVersion is the (size, mtime) pair _media_changed compares.
type fileVersion struct {
	path  string
	size  int64
	mtime int64
}

func (s *Service) linkMedia(source, tree string) (map[string]fileVersion, bool, error) {
	files, err := MediaFiles(source)
	if err != nil {
		return nil, false, err
	}
	if err := os.Mkdir(tree, 0o700); err != nil {
		return nil, false, err
	}
	versions := make(map[string]fileVersion, len(files))
	for _, file := range files {
		target := filepath.Join(tree, filepath.FromSlash(file.Rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, false, err
		}
		if err := os.Link(file.Path, target); err != nil {
			if isUnsupportedLink(err) {
				// A filesystem without hard links needs the conservative barrier.
				return nil, false, nil
			}
			return nil, false, err
		}
		info, err := os.Stat(target)
		if err != nil {
			return nil, false, err
		}
		versions[target] = fileVersion{path: target, size: info.Size(), mtime: info.ModTime().UnixNano()}
	}
	return versions, true, nil
}

func isUnsupportedLink(err error) bool {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		err = linkErr.Err
	}
	switch {
	case errors.Is(err, syscall.EXDEV), errors.Is(err, syscall.EPERM),
		errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EMLINK):
		return true
	}
	// ENOTSUP has no portable errors.Is target, so match the errno text.
	return strings.Contains(strings.ToLower(err.Error()), "operation not supported")
}

func mediaChanged(versions map[string]fileVersion) bool {
	for _, expected := range versions {
		info, err := os.Stat(expected.path)
		if err != nil {
			return true
		}
		if info.Size() != expected.size || info.ModTime().UnixNano() != expected.mtime {
			return true
		}
	}
	return false
}

// Build produces one archive file and returns its size and digest.
func (s *Service) Build(ctx context.Context, id, mode string, limit int64) (int64, string, error) {
	root, err := s.Root()
	if err != nil {
		return 0, "", err
	}
	temporary, err := os.MkdirTemp(root, ".partial-")
	if err != nil {
		return 0, "", err
	}
	defer os.RemoveAll(temporary)
	if err := os.Chmod(temporary, 0o700); err != nil {
		return 0, "", err
	}
	snapshot := filepath.Join(temporary, "database.sqlite3")
	archive := filepath.Join(temporary, "archive.vdb")
	media := filepath.Join(temporary, "media")
	mediaRoot := filepath.Join(s.Config.DataDir, "media")
	var versions map[string]fileVersion
	packed := false
	if err := func() error {
		release, err := s.Activity.Exclusive(ctx, time.Duration(BarrierTimeout)*time.Second)
		if err != nil {
			return err
		}
		defer release()
		if err := s.snapshot(ctx, snapshot); err != nil {
			return err
		}
		if err := os.Chmod(snapshot, 0o600); err != nil {
			return err
		}
		if mode != ModeLocal {
			return nil
		}
		linked, ok, err := s.linkMedia(mediaRoot, media)
		if err != nil {
			return err
		}
		if !ok {
			// No hard links: pack while the barrier still holds.
			if _, err := s.writeArchive(ctx, archive, snapshot, mediaRoot, mode, limit); err != nil {
				return err
			}
			packed = true
			return nil
		}
		versions = linked
		return nil
	}(); err != nil {
		return 0, "", err
	}
	if !packed {
		if _, err := s.writeArchive(ctx, archive, snapshot, media, mode, limit); err != nil {
			if mediaChanged(versions) {
				return 0, "", errMediaChanged
			}
			return 0, "", err
		}
		if mediaChanged(versions) {
			return 0, "", errMediaChanged
		}
	}
	if err := os.Chmod(archive, 0o600); err != nil {
		return 0, "", err
	}
	digest, err := DigestFile(archive)
	if err != nil {
		return 0, "", err
	}
	info, err := os.Stat(archive)
	if err != nil {
		return 0, "", err
	}
	stream, err := os.OpenFile(archive, os.O_RDWR, 0o600)
	if err != nil {
		return 0, "", err
	}
	syncErr := stream.Sync()
	stream.Close()
	if syncErr != nil {
		return 0, "", syncErr
	}
	target, err := s.ArchivePath(id)
	if err != nil {
		return 0, "", err
	}
	if err := os.Rename(archive, target); err != nil {
		return 0, "", err
	}
	return info.Size(), digest, nil
}

// Produce builds, registers and retains one backup. When reraise is false the
// failure is recorded and swallowed, which is what the background worker needs.
func (s *Service) Produce(ctx context.Context, actor, id string, settings Settings, mode string, reraise bool) (*Backup, error) {
	size, digest, err := s.produceFile(ctx, id, settings, mode)
	if err != nil {
		return nil, s.produceFailed(ctx, actor, id, settings, err, reraise)
	}
	// Registry bookkeeping must survive a caller whose context died
	// mid-build; otherwise the finished archive leaves a running row.
	record := context.WithoutCancel(ctx)
	if _, err := s.Handle.ExecContext(record,
		"UPDATE admin_backups SET status='complete',finished_at=?,size_bytes=?,sha256=?,claim_until=0 WHERE id=?",
		s.timestamp(), size, digest, id); err != nil {
		return nil, s.produceFailed(ctx, actor, id, settings, err, reraise)
	}
	if err := admin.Audit(record, s.Handle, actor, "backup.complete", id, ""); err != nil {
		return nil, s.produceFailed(ctx, actor, id, settings, err, reraise)
	}
	if err := s.Retain(record, settings.RetainCount); err != nil {
		// Retention only prunes OLD backups: a pruning failure must not delete
		// or fail the finished one (審查 C2/#3) — record it and keep going.
		if s.ErrorID != nil {
			_, _ = s.ErrorID("backup", s.Redact(err.Error()), actor, "backup.retain")
		}
	}
	return s.Registered(record, id)
}

func (s *Service) produceFile(ctx context.Context, id string, settings Settings, mode string) (int64, string, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		size, digest, err := s.Build(ctx, id, mode, settings.MaxArchiveBytes)
		if err == nil {
			return size, digest, nil
		}
		lastErr = err
		if !errors.Is(err, errMediaChanged) {
			return 0, "", err
		}
		if attempt == 1 {
			return 0, "", admin.New(409, messageModified)
		}
	}
	return 0, "", lastErr
}

// produceFailed records why a build failed. It returns the error the caller
// must propagate: nil when reraise is false, since the row already explains it.
func (s *Service) produceFailed(ctx context.Context, actor, id string, settings Settings, failure error, reraise bool) error {
	archive, pathErr := s.ArchivePath(id)
	if pathErr == nil {
		os.Remove(archive)
	}
	var limitErr *admin.Error
	message := messageFailed
	switch {
	case errors.As(failure, &limitErr):
		message = limitErr.Message
	case errors.Is(failure, ErrLimit):
		message = LimitMessage(settings.MaxArchiveBytes)
	case errors.Is(failure, syscall.ENOSPC):
		message = messageNoSpace
	}
	recordable := reraise == false && !errors.As(failure, &limitErr) && !errors.Is(failure, ErrLimit)
	if recordable && s.ErrorID != nil {
		if errorID, err := s.ErrorID("backup", failure.Error(), actor, "backup.create"); err == nil {
			message += "（錯誤代碼：" + errorID + "）"
		}
	}
	// The failure record must land even when the build died because the
	// caller's context was cancelled; a stranded running row would later
	// surface as the misleading "interrupted" recovery message.
	record := context.WithoutCancel(ctx)
	if _, err := s.Handle.ExecContext(record,
		"UPDATE admin_backups SET status='failed',finished_at=?,error=?,claim_until=0 WHERE id=?",
		s.timestamp(), message, id); err != nil {
		return err
	}
	if err := admin.Audit(record, s.Handle, actor, "backup.failed", id, message); err != nil {
		return err
	}
	if !reraise {
		return nil
	}
	if errors.Is(failure, ErrLimit) {
		return admin.New(413, message)
	}
	return failure
}

// timestamp is the wall clock as a REAL column value.
func (s *Service) timestamp() float64 {
	return float64(s.Now().UnixNano()) / 1e9
}

// Recover reconciles the registry after a crash: nothing can still be running
// while the operations lock is held, so every running row is stale.
func (s *Service) Recover(ctx context.Context) error {
	if _, err := s.Handle.ExecContext(ctx,
		"UPDATE admin_backups SET status='failed',error=?,finished_at=?,claim_until=0 WHERE status='running'",
		interruptedMessage, s.timestamp()); err != nil {
		return err
	}
	failed, err := s.queryBackups(ctx, " WHERE status='failed'")
	if err != nil {
		return err
	}
	for _, row := range failed {
		archive, err := s.ArchivePath(row.ID)
		if err != nil {
			return err
		}
		os.Remove(archive)
	}
	s.ClearRestoreIntent()
	root, err := s.Root()
	if err != nil {
		return err
	}
	if free, release, err := s.Locks.Probe("upload"); err != nil {
		return err
	} else if free {
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), ".partial-upload-") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if info.Mode().IsRegular() {
				os.Remove(filepath.Join(root, entry.Name()))
			}
		}
		release()
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, ".partial-") || strings.HasPrefix(name, ".partial-upload-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(root, name)
		if info.IsDir() {
			os.RemoveAll(path)
		} else if info.Mode().IsRegular() {
			os.Remove(path)
		}
	}
	return nil
}

// Retain deletes archives past the retention window.
func (s *Service) Retain(ctx context.Context, count int) error {
	complete, err := s.queryBackups(ctx,
		" WHERE status IN ('complete','invalid') ORDER BY created_at DESC,id DESC")
	if err != nil {
		return err
	}
	failed, err := s.queryBackups(ctx, " WHERE status='failed' ORDER BY created_at DESC,id DESC")
	if err != nil {
		return err
	}
	victims := []Backup{}
	if len(complete) > count {
		victims = append(victims, complete[count:]...)
	}
	if len(failed) > 20 {
		victims = append(victims, failed[20:]...)
	}
	for _, row := range victims {
		archive, err := s.ArchivePath(row.ID)
		if err != nil {
			return err
		}
		os.Remove(archive)
		if _, err := s.Handle.ExecContext(ctx, "DELETE FROM admin_backups WHERE id=?", row.ID); err != nil {
			return err
		}
	}
	return nil
}

// Begin reserves a registry row before the expensive part starts. Any size or
// space problem becomes a failed row for a scheduled run and an error for an
// operator-requested one.
func (s *Service) Begin(ctx context.Context, actor string, scheduled bool) (string, Settings, string, bool, error) {
	if s.Downloading() {
		return "", Settings{}, "", false, admin.New(409, "正在下載備份，請完成後再試。")
	}
	settings, err := s.settings(ctx)
	if err != nil {
		return "", Settings{}, "", false, err
	}
	if err := s.Recover(ctx); err != nil {
		return "", Settings{}, "", false, err
	}
	var total int
	if err := s.Handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_backups").Scan(&total); err != nil {
		return "", Settings{}, "", false, err
	}
	if total >= RegistryLimit {
		return "", Settings{}, "", false, admin.New(409, "備份紀錄已達 100 筆上限，請先刪除舊的或失敗的備份。")
	}
	mode := ModeLocal
	if s.Mode != nil {
		mode = s.Mode()
	}
	var failure error
	if size, databaseBytes, ok := s.Estimate(ctx, mode); ok {
		switch {
		case size > settings.MaxArchiveBytes:
			failure = admin.New(413, fmt.Sprintf("預估備份大小 %s；%s",
				human(size), LimitMessage(settings.MaxArchiveBytes)))
		default:
			root, err := s.Root()
			if err != nil {
				return "", Settings{}, "", false, err
			}
			needed := size + databaseBytes + 16*Chunk
			if free, ok := diskFree(root); ok && free < needed {
				failure = admin.New(409, fmt.Sprintf(
					"磁碟空間不足，備份預估需要至少 %s 可用空間，請清理後再試。", human(needed)))
			}
		}
	}
	if failure != nil && !scheduled {
		return "", Settings{}, "", false, failure
	}
	id := newBackupID()
	now := s.timestamp()
	status := "running"
	message := ""
	finished := sql.NullFloat64{}
	claim := now + ClaimSeconds
	action := "backup.create"
	if failure != nil {
		status, message, action, claim = "failed", failure.Error(), "backup.failed", 0
		finished = sql.NullFloat64{Float64: now, Valid: true}
	}
	if _, err := s.Handle.ExecContext(ctx,
		"INSERT INTO admin_backups(id,status,created_at,finished_at,storage_mode,error,claim_until) VALUES(?,?,?,?,?,?,?)",
		id, status, now, finished, mode, message, claim); err != nil {
		return "", Settings{}, "", false, err
	}
	if err := admin.Audit(ctx, s.Handle, actor, action, id, message); err != nil {
		return "", Settings{}, "", false, err
	}
	return id, settings, mode, failure == nil, nil
}

func newBackupID() string { return store.NewUUID() }

// CreateBackup runs a backup synchronously under the operations lock.
func (s *Service) CreateBackup(ctx context.Context, actor string) (*Backup, error) {
	release, err := s.Locks.AcquireBlocking("operations")
	if err != nil {
		return nil, err
	}
	defer release()
	id, settings, mode, ready, err := s.Begin(ctx, actor, false)
	if err != nil {
		return nil, err
	}
	if !ready {
		return s.Registered(ctx, id)
	}
	return s.Produce(ctx, actor, id, settings, mode, true)
}

// StartBackup registers a backup immediately and finishes it in the background,
// returning as soon as the registry row exists.
func (s *Service) StartBackup(ctx context.Context, actor string) (*Backup, error) {
	s.workerMu.Lock()
	if s.workerBusy {
		s.workerMu.Unlock()
		return nil, admin.New(409, Busy)
	}
	s.workerBusy = true
	done := make(chan struct{})
	s.workerDone = done
	s.workerMu.Unlock()

	ready := make(chan struct{})
	var started *Backup
	var startErr error
	go func() {
		defer func() {
			close(done)
			s.workerMu.Lock()
			s.workerBusy = false
			s.workerMu.Unlock()
		}()
		// A panic here would kill the whole process; the stuck "running"
		// registry row is swept by Recover later (審查 B7).
		defer func() {
			if recovered := recover(); recovered != nil {
				detail := fmt.Sprintf("備份工作發生未預期錯誤：%v", recovered)
				if s.ErrorID != nil {
					_, _ = s.ErrorID("backup", s.Redact(detail), actor, "backup.create")
				}
			}
		}()
		// The build must outlive the request that started it: the caller's
		// context is cancelled the moment StartBackup answers 202, which
		// would strand the registry row as running for Recover to sweep.
		ctx = context.WithoutCancel(ctx)
		release, err := s.Locks.OperationsOrBusy()
		if err != nil {
			startErr = err
			close(ready)
			return
		}
		defer release()
		id, settings, mode, ok, err := s.Begin(ctx, actor, false)
		if err != nil {
			startErr = err
			close(ready)
			return
		}
		backup, err := s.Registered(ctx, id)
		if err != nil {
			startErr = err
			close(ready)
			return
		}
		started = backup
		close(ready)
		if !ok {
			return
		}
		if _, err := s.Produce(ctx, actor, id, settings, mode, false); err != nil {
			if s.ErrorID != nil {
				_, _ = s.ErrorID("backup", err.Error(), actor, "backup.create")
			}
		}
	}()
	<-ready
	if startErr != nil {
		return nil, startErr
	}
	return started, nil
}

// WaitForWorker blocks until the background worker has finished.
func (s *Service) WaitForWorker(ctx context.Context) error {
	s.workerMu.Lock()
	done := s.workerDone
	s.workerMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Validate re-checks a stored archive against the registry digest.
func (s *Service) Validate(ctx context.Context, actor, id string) (*Backup, error) {
	release, err := s.Locks.OperationsOrBusy()
	if err != nil {
		return nil, err
	}
	defer release()
	row, err := s.Registered(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.Status != "complete" && row.Status != "invalid" {
		return nil, admin.New(409, "Backup is not available")
	}
	status := "complete"
	ok := func() error {
		path, err := s.ArchivePath(id)
		if err != nil {
			return err
		}
		digest, err := DigestFile(path)
		if err != nil {
			return err
		}
		if digest != row.SHA256 {
			return errors.New("Archive checksum mismatch")
		}
		root, err := s.Root()
		if err != nil {
			return err
		}
		staging, err := os.MkdirTemp(root, ".partial-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		_, err = VerifyArchive(path, staging, VerifyOptions{
			Key:   s.Key,
			Limit: HardBytes,
			CheckDatabase: func(path string, schema int) ([]string, error) {
				_, refs, err := CheckDB(ctx, path, s.Key, &schema)
				return refs, err
			},
		})
		return err
	}()
	if ok != nil {
		status = "invalid"
	}
	if _, err := s.Handle.ExecContext(ctx,
		"UPDATE admin_backups SET status=? WHERE id=?", status, id); err != nil {
		return nil, err
	}
	if err := admin.Audit(ctx, s.Handle, actor, "backup.validate", id, status); err != nil {
		return nil, err
	}
	return s.Registered(ctx, id)
}

// OpenDownload validates one archive for streaming and counts it while the
// response is in flight, so no backup starts with an archive half-sent.
func (s *Service) OpenDownload(ctx context.Context, id string) (string, string, func(), error) {
	release, err := s.Locks.OperationsOrBusy()
	if err != nil {
		return "", "", nil, err
	}
	defer release()
	row, err := s.Registered(ctx, id)
	if err != nil {
		return "", "", nil, err
	}
	path, err := s.ArchivePath(id)
	if err != nil {
		return "", "", nil, err
	}
	info, statErr := os.Stat(path)
	if row.Status != "complete" || statErr != nil || !info.Mode().IsRegular() {
		return "", "", nil, admin.New(409, "Backup is not valid for download")
	}
	digest, err := DigestFile(path)
	if err != nil || digest != row.SHA256 {
		return "", "", nil, admin.New(409, "Backup is not valid for download")
	}
	s.downloads.Add(1)
	return path, "vidora-backup-" + row.ID + ".vdb", func() { s.downloads.Add(-1) }, nil
}

// Delete removes one archive and its registry row.
func (s *Service) Delete(ctx context.Context, actor, id string) error {
	release, err := s.Locks.Acquire("operations")
	if err != nil {
		return err
	}
	defer release()
	if s.Downloading() {
		return admin.New(409, "Download in progress")
	}
	row, err := s.Registered(ctx, id)
	if err != nil {
		return err
	}
	if row.Status == "running" {
		return admin.New(409, "Backup is in progress")
	}
	path, err := s.ArchivePath(id)
	if err != nil {
		return err
	}
	os.Remove(path)
	if _, err := s.Handle.ExecContext(ctx, "DELETE FROM admin_backups WHERE id=?", id); err != nil {
		return err
	}
	return admin.Audit(ctx, s.Handle, actor, "backup.delete", id, "")
}

// Upload stores an operator-supplied archive after verifying it. Only the
// "upload" lock is held while the stream is read; the operations lock is taken
// for two short phases so a slow client cannot block scheduled backups.
func (s *Service) Upload(ctx context.Context, actor string, stream io.Reader, length int64) (*Backup, error) {
	settings, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	maxBytes := settings.MaxArchiveBytes
	if maxBytes > HardBytes {
		maxBytes = HardBytes
	}
	tooLarge := admin.New(413, fmt.Sprintf("Backup exceeds maximum archive bytes (%d bytes)", maxBytes))
	if length > maxBytes {
		return nil, tooLarge
	}
	id := newBackupID()
	root, err := s.Root()
	if err != nil {
		return nil, err
	}
	temporary := filepath.Join(root, ".partial-upload-"+id+".vdb")
	final := ""
	registered := false
	defer func() {
		os.Remove(temporary)
		if !registered && final != "" {
			os.Remove(final)
		}
	}()
	releaseUpload, err := s.Locks.Acquire("upload")
	if err != nil {
		return nil, err
	}
	defer releaseUpload()

	phase := func(work func() error) error {
		release, err := s.Locks.Acquire("operations")
		if err != nil {
			return err
		}
		defer release()
		return work()
	}
	err = phase(func() error {
		if s.Downloading() {
			return admin.New(409, "Download in progress")
		}
		var total int
		if err := s.Handle.QueryRowContext(ctx, "SELECT COUNT(*) FROM admin_backups").Scan(&total); err != nil {
			return err
		}
		if total >= RegistryLimit {
			return admin.New(409, "Backup registry is full; remove old failed backups")
		}
		return s.Recover(ctx)
	})
	if err != nil {
		return nil, err
	}

	size, digest, err := s.copyUpload(stream, temporary, length, maxBytes)
	if err != nil {
		var target *admin.Error
		if errors.As(err, &target) {
			return nil, err
		}
		return nil, admin.New(400, "無效或已損毀的備份檔案: "+err.Error())
	}
	mode := ""
	staging, err := os.MkdirTemp(root, ".partial-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)
	result, verifyErr := VerifyArchive(temporary, staging, VerifyOptions{
		Key:   s.Key,
		Limit: maxBytes,
		CheckDatabase: func(path string, schema int) ([]string, error) {
			_, refs, err := CheckDB(ctx, path, s.Key, &schema)
			return refs, err
		},
	})
	if verifyErr != nil {
		return nil, admin.New(400, "無效或已損毀的備份檔案: "+verifyErr.Error())
	}
	mode = result.Manifest.StorageMode
	expected := ModeLocal
	if s.Mode != nil {
		expected = s.Mode()
	}
	if mode != expected {
		return nil, admin.New(400, "備份封存的儲存模式與目前部署設定不符；請先設定相符的儲存後端後再上傳。")
	}
	err = phase(func() error {
		path, err := s.ArchivePath(id)
		if err != nil {
			return err
		}
		final = path
		if err := os.Rename(temporary, path); err != nil {
			return err
		}
		now := s.timestamp()
		if _, err := s.Handle.ExecContext(ctx,
			"INSERT INTO admin_backups(id,status,created_at,finished_at,size_bytes,sha256,storage_mode,claim_until) "+
				"VALUES(?,'complete',?,?,?,?,?,0)",
			id, now, now, size, digest, mode); err != nil {
			return err
		}
		if err := admin.Audit(ctx, s.Handle, actor, "backup.upload", id,
			fmt.Sprintf("Uploaded verified backup archive (%d bytes)", size)); err != nil {
			return err
		}
		registered = true
		return s.Retain(ctx, settings.RetainCount)
	})
	if err != nil {
		var target *admin.Error
		if errors.As(err, &target) {
			return nil, err
		}
		return nil, admin.New(400, "無效或已損毀的備份檔案: "+err.Error())
	}
	return s.Registered(ctx, id)
}

// copyUpload streams the request body to disk, refusing to exceed the limit.
func (s *Service) copyUpload(stream io.Reader, path string, length, maxBytes int64) (int64, string, error) {
	target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", err
	}
	defer target.Close()
	hasher := sha256.New()
	buffer := make([]byte, Chunk)
	received := int64(0)
	for received < length {
		window := int64(Chunk)
		if remaining := length - received; remaining < window {
			window = remaining
		}
		count, readErr := stream.Read(buffer[:window])
		if count > 0 {
			hasher.Write(buffer[:count])
			if _, err := target.Write(buffer[:count]); err != nil {
				return 0, "", err
			}
			received += int64(count)
			if received > maxBytes {
				return 0, "", admin.New(413, fmt.Sprintf("Backup exceeds maximum archive bytes (%d bytes)", maxBytes))
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return 0, "", readErr
		}
		if count == 0 {
			break
		}
	}
	if received < length {
		return 0, "", admin.New(400, "Unexpected end of upload stream")
	}
	if err := target.Sync(); err != nil {
		return 0, "", err
	}
	return received, hex.EncodeToString(hasher.Sum(nil)), nil
}

// Tick runs the scheduled backup when its UTC slot has arrived.
func (s *Service) Tick(ctx context.Context) (*Backup, error) {
	release, err := s.Locks.Acquire("operations")
	if err != nil {
		var target *admin.Error
		if errors.As(err, &target) && target.Status == 409 {
			return nil, nil
		}
		return nil, err
	}
	defer release()
	if err := s.Recover(ctx); err != nil {
		return nil, err
	}
	now := s.Now().UTC()
	today := now.Format("2006-01-02")
	due, err := s.claimDay(ctx, now.Format("15:04"), today)
	if err != nil || !due {
		return nil, err
	}
	id, settings, mode, ready, err := s.Begin(ctx, "system", true)
	if err != nil {
		return nil, err
	}
	if ready {
		return s.Produce(ctx, "system", id, settings, mode, false)
	}
	if err := s.Retain(ctx, settings.RetainCount); err != nil {
		return nil, err
	}
	return s.Registered(ctx, id)
}

// claimDay durably marks today as claimed so a restart never retries the slot.
func (s *Service) claimDay(ctx context.Context, clock, today string) (bool, error) {
	transaction, err := s.Handle.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer transaction.Rollback()
	var payload, lastDay string
	if err := transaction.QueryRowContext(ctx,
		"SELECT payload,last_day FROM admin_backup_settings WHERE id=1").Scan(&payload, &lastDay); err != nil {
		return false, err
	}
	settings, err := decodeSettings([]byte(payload))
	if err != nil {
		return false, err
	}
	if !settings.Enabled || clock < settings.DailyUTC || lastDay == today {
		return false, nil
	}
	if _, err := transaction.ExecContext(ctx,
		"UPDATE admin_backup_settings SET last_day=? WHERE id=1", today); err != nil {
		return false, err
	}
	if err := transaction.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
