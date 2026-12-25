package media

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/es94111/vidora/internal/store"
)

// Resumable upload defaults, matching vidora/uploads.py.
const (
	DefaultChunkBytes  = 4 * 1024 * 1024
	MinChunkBytes      = 1024 * 1024
	MaxChunkBytes      = 64 * 1024 * 1024
	DefaultUploadTTL   = 24 * 60 * 60
	MaxUploadSessions  = 64
	MaxOwnerSessions   = 2
	MaxTotalBytes      = 16 * 1024 * 1024 * 1024
	DiskReserveBytes   = 256 * 1024 * 1024
	uploadReadBytes    = 1024 * 1024
	uploadIDAlphabet   = 24
	minUploadTTL       = 60
	maxUploadTTL       = 7 * 24 * 60 * 60
	uploadTempTemplate = "vidora-upload-*"
)

var uploadIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// UploadError is a request that cannot touch the session, with the HTTP status
// the route must return and the offset the client should resume from.
type UploadError struct {
	Status  int
	Message string
	Offset  int64
	HasOff  bool
}

func (e *UploadError) Error() string { return e.Message }

func uploadError(status int, message string) *UploadError {
	return &UploadError{Status: status, Message: message}
}

func uploadErrorAt(status int, message string, offset int64) *UploadError {
	return &UploadError{Status: status, Message: message, Offset: offset, HasOff: true}
}

// UploadSession is one resumable upload. The upload_sessions row (migration
// v48) is the cross-process source of truth and the temporary file holds the
// bytes; an advisory flock on that file serialises writers across processes, so
// one upload survives a process restart mid-transfer. On Windows the lock
// falls back to single-process semantics (see lock_windows.go).
type UploadSession struct {
	ID        string
	VideoID   string
	Owner     string
	Filename  string
	MediaType string
	Size      int64
	Path      string
	ChunkSize int64
	received  int64
	expiresAt time.Time
	finished  bool
	registry  *UploadRegistry
}

// Payload is the JSON body the upload routes return.
func (s *UploadSession) Payload(now time.Time) map[string]any {
	return map[string]any{
		"upload_id":  s.ID,
		"filename":   s.Filename,
		"size":       s.Size,
		"offset":     s.received,
		"chunk_size": s.ChunkSize,
		"expires_in": max(0, int64(s.expiresAt.Sub(now).Seconds())),
	}
}

// UploadRegistry owns resumable upload sessions. Sessions persist in the
// upload_sessions table so processes sharing the data directory can continue
// one another's uploads. The registry lock serialises create/replace inside
// this process; rows and file locks arbitrate across processes. Store must be
// wired before use.
type UploadRegistry struct {
	mu        sync.Mutex
	Store     *store.Store
	ChunkSize int64
	TTL       time.Duration
	Now       func() time.Time
}

// NewUploadRegistry builds a registry on the shared upload_sessions table from
// the configured chunk size and TTL, clamped to the same bounds Python applies.
func NewUploadRegistry(records *store.Store, chunkBytes, ttlSeconds int64) *UploadRegistry {
	return &UploadRegistry{
		Store:     records,
		ChunkSize: clamp(chunkBytes, MinChunkBytes, MaxChunkBytes, DefaultChunkBytes),
		TTL:       time.Duration(clamp(ttlSeconds, minUploadTTL, maxUploadTTL, DefaultUploadTTL)) * time.Second,
		Now:       time.Now,
	}
}

// NewRegistryFromEnv builds the registry from the resumable-upload limits, the
// way uploads.configured_chunk_size and uploads.configured_ttl read them.
func NewRegistryFromEnv(records *store.Store) *UploadRegistry {
	return NewUploadRegistry(
		records,
		EnvInt(os.Getenv("VIDORA_UPLOAD_CHUNK_BYTES"), DefaultChunkBytes, MinChunkBytes, MaxChunkBytes),
		EnvInt(os.Getenv("VIDORA_UPLOAD_SESSION_TTL_SECONDS"), DefaultUploadTTL, minUploadTTL, maxUploadTTL),
	)
}

func clamp(value, low, high, fallback int64) int64 {
	if value == 0 {
		return fallback
	}
	return max(low, min(high, value))
}

// NowTime exposes the registry clock so handlers render the same expiry the
// sessions were created with.
func (r *UploadRegistry) NowTime() time.Time { return r.now() }

func (r *UploadRegistry) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// uploadContext is the persistence context: upload operations arrive over HTTP
// without a caller-supplied context and every store call is a bounded local
// SQLite statement (busy_timeout 5s), so the background context is safe here.
func uploadContext() context.Context { return context.Background() }

func newUploadID() (string, error) {
	// 24 bytes base64url-encodes to the 32 characters Python's
	// secrets.token_urlsafe(24) produces.
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func validUploadID(id string) bool { return uploadIDPattern.MatchString(id) }

// lockSessionFile opens the session's temp file and takes the cross-process
// exclusive lock without blocking. ok=false with a nil error means another
// operation holds the file right now.
func lockSessionFile(path string) (file *os.File, ok bool, err error) {
	file, err = os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	locked, err := tryLock(file)
	if err != nil {
		file.Close()
		return nil, false, err
	}
	if !locked {
		file.Close()
		return nil, false, nil
	}
	return file, true, nil
}

func unlockSessionFile(file *os.File) {
	unlock(file)
	file.Close()
}

// lockProbe reports whether the file is free — nobody is appending, replacing
// or claiming it in this or any other process.
func lockProbe(path string) bool {
	file, ok, err := lockSessionFile(path)
	if err != nil || !ok {
		return false
	}
	unlockSessionFile(file)
	return true
}

func (r *UploadRegistry) sessionFromRow(row *store.UploadRecord) *UploadSession {
	session := &UploadSession{
		ID: row.ID, VideoID: row.VideoID, Owner: row.Owner,
		Filename: row.Filename, MediaType: row.MediaType, Size: row.Size,
		Path: row.Path, ChunkSize: row.ChunkSize,
		expiresAt: row.ExpiresAt, registry: r,
	}
	reconcile(session)
	return session
}

func (r *UploadRegistry) loadActive(id, videoID, owner string) *store.UploadRecord {
	if r.Store == nil {
		return nil
	}
	row, err := r.Store.GetUploadSession(uploadContext(), id, videoID, owner)
	if err != nil {
		return nil
	}
	return row
}

// reclaimExpired drops expired sessions and their files unless a writer holds
// the file right now, and reports how many were dropped.
func (r *UploadRegistry) reclaimExpired() int {
	if r.Store == nil {
		return 0
	}
	expired, err := r.Store.ListExpiredUploadSessions(uploadContext(), r.now())
	if err != nil {
		return 0
	}
	removed := 0
	for _, row := range expired {
		if !lockProbe(row.Path) {
			continue // a chunk is being written right now
		}
		deleted, err := r.Store.DeleteUploadSession(uploadContext(), row.ID)
		if err != nil || !deleted {
			continue
		}
		os.Remove(row.Path)
		removed++
	}
	return removed
}

// diskFreeFn is a seam so tests can model a full disk without filling one.
var diskFreeFn = diskFree

// HasUploadSpace checks the disk reserve before accepting projected writes.
// Where free space is unavailable, the configured byte limits still apply.
func HasUploadSpace(directory string, projected int64) bool {
	free, err := diskFreeFn(directory)
	return err != nil || (free >= DiskReserveBytes && projected <= free-DiskReserveBytes)
}

// Create starts a session, replacing any session for the same video and owner.
func (r *UploadRegistry) Create(videoID, owner, filename, mediaType string, size int64, directory string) (*UploadSession, error) {
	if size <= 0 {
		return nil, uploadError(400, "影片檔案是空的。")
	}
	if r.Store == nil {
		return nil, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	if err := os.MkdirAll(directory, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		// A missing directory is the only hard failure; everything else is
		// reported later by the temporary file creation.
		if info, statErr := os.Stat(directory); statErr != nil || !info.IsDir() {
			return nil, uploadError(507, "無法建立暫存檔，請稍後再試。")
		}
	}
	if size > MaxTotalBytes {
		return nil, uploadError(507, "上傳暫存空間已滿，請稍後再試。")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.reclaimExpired()
	ctx := uploadContext()
	rows, err := r.Store.ListActiveUploadSessions(ctx)
	if err != nil {
		return nil, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	var replaced []*store.UploadRecord
	var remaining []*store.UploadRecord
	for index := range rows {
		row := &rows[index]
		if row.VideoID == videoID && row.Owner == owner {
			replaced = append(replaced, row)
		} else {
			remaining = append(remaining, row)
		}
	}
	claimed := make([]*os.File, 0, len(replaced))
	defer func() {
		for _, file := range claimed {
			unlockSessionFile(file)
		}
	}()
	// Keep the locks through the checks so an append cannot start before
	// replacement.
	for _, row := range replaced {
		file, locked, lockErr := lockSessionFile(row.Path)
		if lockErr != nil || !locked {
			return nil, uploadError(409, "這部影片已有上傳正在進行，請稍後再試。")
		}
		claimed = append(claimed, file)
	}
	ownerCount := 0
	var declared, projected int64 = size, size
	for _, row := range remaining {
		if row.Owner == owner {
			ownerCount++
		}
		// The hard cap counts each declared size in full, while the disk
		// projection only reserves the bytes an outstanding session may still
		// write; append never re-checks free space.
		declared += row.Size
		received := int64(0)
		if info, statErr := os.Stat(row.Path); statErr == nil {
			received = info.Size()
		}
		projected += max(0, row.Size-received)
	}
	if ownerCount >= MaxOwnerSessions {
		return nil, uploadError(409, "已有其他上傳正在進行，請先完成或取消。")
	}
	if len(remaining) >= MaxUploadSessions {
		return nil, uploadError(503, "目前的上傳工作過多，請稍後再試。")
	}
	if declared > MaxTotalBytes {
		return nil, uploadError(507, "上傳暫存空間已滿，請稍後再試。")
	}
	if !HasUploadSpace(directory, projected) {
		return nil, uploadError(507, "伺服器暫存空間不足，請稍後再試。")
	}
	for _, row := range replaced {
		deleted, err := r.Store.DeleteActiveUploadSession(ctx, row.ID)
		if err == nil && deleted {
			os.Remove(row.Path)
		}
	}

	// Create the temp file and hold its lock across the row insert: a reclaim
	// in another process must never see a row-less file it would delete.
	target, err := os.CreateTemp(directory, uploadTempTemplate)
	if err != nil {
		return nil, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	path := target.Name()
	locked, err := tryLock(target)
	if err != nil || !locked {
		target.Close()
		os.Remove(path)
		return nil, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	id, err := newUploadID()
	if err != nil {
		unlock(target)
		target.Close()
		os.Remove(path)
		return nil, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	now := r.now()
	record := store.UploadRecord{
		ID: id, VideoID: videoID, Owner: owner, Filename: filename,
		MediaType: mediaType, Size: size, Path: path, ChunkSize: r.ChunkSize,
		CreatedAt: now, ExpiresAt: now.Add(r.TTL),
	}
	err = r.Store.InsertUploadSession(ctx, record)
	unlock(target)
	target.Close()
	if err != nil {
		os.Remove(path)
		return nil, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	return &UploadSession{
		ID: id, VideoID: videoID, Owner: owner, Filename: filename,
		MediaType: mediaType, Size: size, Path: path, ChunkSize: r.ChunkSize,
		expiresAt: record.ExpiresAt, registry: r,
	}, nil
}

func reconcile(session *UploadSession) {
	info, err := os.Stat(session.Path)
	if err != nil {
		session.received = 0
		return
	}
	session.received = info.Size()
}

// Get returns the active session for this video and owner.
func (r *UploadRegistry) Get(id, videoID, owner string) *UploadSession {
	if !validUploadID(id) {
		return nil
	}
	r.reclaimExpired()
	row := r.loadActive(id, videoID, owner)
	if row == nil || !row.ExpiresAt.After(r.now()) {
		return nil
	}
	return r.sessionFromRow(row)
}

// FinalizingAudioStatus is visible after Take, including when storage has
// already consumed the temporary file. The transfer is complete at this point.
func (r *UploadRegistry) FinalizingAudioStatus(id, videoID, owner string) (map[string]any, error) {
	if !validUploadID(id) || r.Store == nil {
		return nil, nil
	}
	now := r.now()
	row, err := r.Store.GetFinalizingAudioUpload(uploadContext(), id, videoID, owner, now)
	if err != nil || row == nil {
		return nil, err
	}
	session := &UploadSession{
		ID: row.ID, Filename: row.Filename, Size: row.Size, ChunkSize: row.ChunkSize,
		received: row.Size, expiresAt: row.ExpiresAt,
	}
	result := session.Payload(now)
	result["finalizing"] = true
	return result, nil
}

// FinishAudioUpload drops the claim after the media and optional processing
// job have reached a result. A crash leaves the row reclaimable by its TTL.
func (r *UploadRegistry) FinishAudioUpload(session *UploadSession) error {
	_, err := r.Store.DeleteUploadSession(uploadContext(), session.ID)
	return err
}

// Status reports the current offset, or nil once the session expired. The
// snapshot may race a concurrent cancel; the next mutating call fails closed.
func (s *UploadSession) Status(now time.Time) map[string]any {
	if s.finished || !s.expiresAt.After(now) {
		return nil
	}
	reconcile(s)
	return s.Payload(now)
}

// Append writes one chunk. The offset is authoritative: a caller that lost a
// chunk is told where to resume. The file lock serialises writers across
// processes, so chunks can continue on another instance mid-upload.
func (s *UploadSession) Append(offset, length int64, body io.Reader) (int64, error) {
	r := s.registry
	row := r.loadActive(s.ID, s.VideoID, s.Owner)
	if row == nil || !row.ExpiresAt.After(r.now()) {
		return 0, uploadError(404, "上傳工作已過期，請重新開始。")
	}
	file, locked, err := lockSessionFile(row.Path)
	if err != nil {
		return s.received, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	if !locked {
		// Another process is writing this session right now; the offset check
		// below would race its write, so answer with the resume point.
		reconcile(s)
		return s.received, uploadErrorAt(409, "上傳位置已變更，請從目前位置續傳。", s.received)
	}
	defer unlockSessionFile(file)
	reconcile(s)
	if offset != s.received {
		return s.received, uploadErrorAt(409, "上傳位置已變更，請從目前位置續傳。", s.received)
	}
	if length <= 0 {
		return s.received, uploadError(400, "上傳區塊是空的。")
	}
	if length > s.ChunkSize {
		return s.received, uploadErrorAt(413, "單一上傳區塊超過伺服器允許的大小。", s.received)
	}
	if s.received+length > s.Size {
		return s.received, uploadErrorAt(413, "上傳區塊超過檔案大小。", s.received)
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		return s.received, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	remaining := length
	var copyErr error
	for remaining > 0 {
		chunk := make([]byte, min(uploadReadBytes, remaining))
		read, err := body.Read(chunk)
		if read > 0 {
			if _, writeErr := file.Write(chunk[:read]); writeErr != nil {
				copyErr = writeErr
				break
			}
			remaining -= int64(read)
		}
		if err != nil {
			if err != io.EOF {
				copyErr = err
			}
			if remaining > 0 {
				copyErr = errors.New("上傳中斷。")
			}
			break
		}
	}
	// A dropped connection is resumable: remember exactly what reached disk.
	reconcile(s)
	s.expiresAt = r.now().Add(r.TTL)
	_ = r.Store.TouchUploadSession(uploadContext(), s.ID, s.expiresAt)
	if copyErr != nil {
		return s.received, uploadErrorAt(400, "上傳中斷。", s.received)
	}
	return s.received, nil
}

// Take claims a complete session for finalisation. The active→taken row
// transition is the cross-process claim: two instances racing on one session
// yield exactly one winner. The file stays for the caller to finalise.
func (r *UploadRegistry) Take(id, videoID, owner string) (*UploadSession, error) {
	if !validUploadID(id) {
		return nil, nil
	}
	r.reclaimExpired()
	row := r.loadActive(id, videoID, owner)
	if row == nil || !row.ExpiresAt.After(r.now()) {
		return nil, nil
	}
	file, locked, err := lockSessionFile(row.Path)
	if err != nil {
		return nil, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	if !locked {
		return nil, uploadError(409, "上傳仍在進行，請稍後再完成。")
	}
	defer unlockSessionFile(file)
	session := r.sessionFromRow(row)
	if session.received != session.Size {
		return nil, uploadErrorAt(409, "影片尚未上傳完整。", session.received)
	}
	// The claim extends the expiry: the finalisation that follows Take owns a
	// fresh TTL window, so cleanup can never reap the file mid-probe.
	claimed, err := r.Store.TakeUploadSession(uploadContext(), id, r.now().Add(r.TTL))
	if err != nil {
		return nil, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	if claimed == nil {
		return nil, nil // another instance claimed it first
	}
	session.finished = true
	return session, nil
}

// Cancel drops one session.
func (r *UploadRegistry) Cancel(id, videoID, owner string) (bool, error) {
	if !validUploadID(id) {
		return false, nil
	}
	row := r.loadActive(id, videoID, owner)
	if row == nil {
		return false, nil
	}
	file, locked, err := lockSessionFile(row.Path)
	if err != nil {
		return false, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	if !locked {
		return false, uploadError(409, "上傳仍在進行，請稍後再取消。")
	}
	defer unlockSessionFile(file)
	// The state guard keeps a concurrent Take alive: whoever claimed the
	// session owns its file through finalisation.
	deleted, err := r.Store.DeleteActiveUploadSession(uploadContext(), id)
	if err != nil {
		return false, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	if !deleted {
		return false, nil
	}
	os.Remove(row.Path)
	return true, nil
}

// CancelForVideo drops every active session for this video and owner.
func (r *UploadRegistry) CancelForVideo(videoID, owner string) int {
	if r.Store == nil {
		return 0
	}
	rows, err := r.Store.ListUploadSessions(uploadContext(), videoID, owner)
	if err != nil {
		return 0
	}
	removed := 0
	for _, row := range rows {
		cancelled, err := r.Cancel(row.ID, videoID, owner)
		if err == nil && cancelled {
			removed++
		}
	}
	return removed
}

// Reset drops every session; used by tests and process-level maintenance.
func (r *UploadRegistry) Reset() {
	if r.Store == nil {
		return
	}
	ctx := uploadContext()
	rows, err := r.Store.ListAllUploadSessions(ctx)
	if err != nil {
		return
	}
	for _, row := range rows {
		if deleted, err := r.Store.DeleteUploadSession(ctx, row.ID); err == nil && deleted {
			os.Remove(row.Path)
		}
	}
}

// Cleanup expires abandoned sessions and reports how many were dropped.
func (r *UploadRegistry) Cleanup() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reclaimExpired()
}

// ReclaimOrphans removes temporary files no live session owns: files without a
// row (a crash between file creation and insert) and files whose row expired.
// A file whose flock is held belongs to an in-flight operation in this or
// another process and stays. The startup caller is role-gated (cmd/vidora), so
// only the active instance runs this at boot.
func ReclaimOrphans(ctx context.Context, records *store.Store, directory string) int {
	matches, err := filepath.Glob(filepath.Join(directory, uploadTempTemplate))
	if err != nil || records == nil {
		return 0
	}
	removed := 0
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		row, err := records.FindUploadSessionByPath(ctx, path)
		if err != nil {
			continue
		}
		if row != nil && row.ExpiresAt.After(time.Now()) {
			continue // a session still owns this file
		}
		file, locked, err := lockSessionFile(path)
		if err != nil || !locked {
			continue // an operation is in flight (or the file vanished)
		}
		if row != nil {
			deleted, err := records.DeleteUploadSession(ctx, row.ID)
			if err != nil || !deleted {
				unlockSessionFile(file)
				continue
			}
		}
		if os.Remove(path) == nil {
			removed++
		}
		unlockSessionFile(file)
	}
	return removed
}

// SessionPath is the temporary file the finished session owns.
func (s *UploadSession) SessionPath() string { return s.Path }

// Finished reports whether the session was claimed by Take.
func (s *UploadSession) Finished() bool { return s.finished }

// Received reports the number of bytes on disk. It is only meaningful after
// Status, Append or Take has reconciled it.
func (s *UploadSession) Received() int64 { return s.received }

// EnvInt parses an environment override, clamped like uploads._env_int.
func EnvInt(raw string, fallback, low, high int64) int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return fallback
	}
	return max(low, min(high, value))
}
