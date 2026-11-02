package media

import (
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

// UploadSession is one resumable upload.
type UploadSession struct {
	ID         string
	VideoID    string
	Owner      string
	Filename   string
	MediaType  string
	Size       int64
	Path       string
	ChunkSize  int64
	received   int64
	createdAt  time.Time
	expiresAt  time.Time
	closed     bool
	lock       sync.Mutex
	registry   *UploadRegistry
	finished   bool
	registered bool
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

// UploadRegistry owns the in-process upload sessions. Vidora runs as one
// process against SQLite, so a restart makes clients start over.
type UploadRegistry struct {
	mu        sync.Mutex
	sessions  map[string]*UploadSession
	ChunkSize int64
	TTL       time.Duration
	Now       func() time.Time
}

// NewUploadRegistry builds a registry from the configured chunk size and TTL,
// clamped to the same bounds Python applies.
func NewUploadRegistry(chunkBytes, ttlSeconds int64) *UploadRegistry {
	return &UploadRegistry{
		sessions:  map[string]*UploadSession{},
		ChunkSize: clamp(chunkBytes, MinChunkBytes, MaxChunkBytes, DefaultChunkBytes),
		TTL:       time.Duration(clamp(ttlSeconds, minUploadTTL, maxUploadTTL, DefaultUploadTTL)) * time.Second,
		Now:       time.Now,
	}
}

// NewRegistryFromEnv builds the registry from the resumable-upload limits, the
// way uploads.configured_chunk_size and uploads.configured_ttl read them.
func NewRegistryFromEnv() *UploadRegistry {
	return NewUploadRegistry(
		EnvInt(os.Getenv("VIDORA_UPLOAD_CHUNK_BYTES"), DefaultChunkBytes, MinChunkBytes, MaxChunkBytes),
		EnvInt(os.Getenv("VIDORA_UPLOAD_SESSION_TTL_SECONDS"), DefaultUploadTTL, minUploadTTL, maxUploadTTL),
	)
}

func clamp(value, low, high, fallback int64) int64 {
	if value == 0 {
		value = fallback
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

func (r *UploadRegistry) unlink(session *UploadSession) {
	os.Remove(session.Path)
}

func (r *UploadRegistry) dropLocked(session *UploadSession) {
	session.closed = true
	delete(r.sessions, session.ID)
	r.unlink(session)
}

func (r *UploadRegistry) cleanupLocked() {
	now := r.now()
	for _, session := range r.sessions {
		if session.expiresAt.After(now) {
			continue
		}
		// Never wait for a session that is currently appending a chunk.
		if !session.lock.TryLock() {
			continue
		}
		if !session.expiresAt.After(now) {
			r.dropLocked(session)
		}
		session.lock.Unlock()
	}
}

// diskFreeFn is a seam so tests can model a full disk without filling one.
var diskFreeFn = diskFree

func (r *UploadRegistry) freeBytes(directory string) (int64, bool) {
	info, err := diskFreeFn(directory)
	if err != nil {
		return 0, false
	}
	return info, true
}

// Create starts a session, replacing any session for the same video and owner.
func (r *UploadRegistry) Create(videoID, owner, filename, mediaType string, size int64, directory string) (*UploadSession, error) {
	if size <= 0 {
		return nil, uploadError(400, "影片檔案是空的。")
	}
	if err := os.MkdirAll(directory, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		// A missing directory is the only hard failure; everything else is
		// reported later by the temporary file creation.
		if info, statErr := os.Stat(directory); statErr != nil || !info.IsDir() {
			return nil, uploadError(507, "無法建立暫存檔，請稍後再試。")
		}
	}
	free, hasFree := r.freeBytes(directory)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanupLocked()
	var replaced []*UploadSession
	for _, session := range r.sessions {
		if session.VideoID == videoID && session.Owner == owner {
			replaced = append(replaced, session)
		}
	}
	claimed := make([]*UploadSession, 0, len(replaced))
	defer func() {
		for _, session := range claimed {
			session.lock.Unlock()
		}
	}()
	// Keep the locks through the checks so an append cannot start before
	// replacement.
	for _, existing := range replaced {
		if !existing.lock.TryLock() {
			return nil, uploadError(409, "這部影片已有上傳正在進行，請稍後再試。")
		}
		claimed = append(claimed, existing)
	}
	inReplaced := func(candidate *UploadSession) bool {
		for _, existing := range replaced {
			if existing == candidate {
				return true
			}
		}
		return false
	}
	var remaining []*UploadSession
	for _, session := range r.sessions {
		if !inReplaced(session) {
			remaining = append(remaining, session)
		}
	}
	ownerCount := 0
	var declared, projected int64 = size, size
	for _, session := range remaining {
		if session.Owner == owner {
			ownerCount++
		}
		// The hard cap counts each declared size in full, while the disk
		// projection only reserves the bytes an outstanding session may still
		// write; append never re-checks free space.
		declared += session.Size
		projected += max(0, session.Size-session.received)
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
	if hasFree && projected+DiskReserveBytes > free {
		return nil, uploadError(507, "伺服器暫存空間不足，請稍後再試。")
	}
	for _, existing := range replaced {
		r.dropLocked(existing)
	}
	target, err := os.CreateTemp(directory, uploadTempTemplate)
	if err != nil {
		return nil, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	path := target.Name()
	target.Close()
	id, err := newUploadID()
	if err != nil {
		os.Remove(path)
		return nil, uploadError(500, "無法建立上傳工作，請稍後再試。")
	}
	now := r.now()
	session := &UploadSession{
		ID: id, VideoID: videoID, Owner: owner, Filename: filename,
		MediaType: mediaType, Size: size, Path: path, ChunkSize: r.ChunkSize,
		createdAt: now, expiresAt: now.Add(r.TTL), registry: r,
	}
	r.sessions[session.ID] = session
	return session, nil
}

// Get returns the session for this video and owner.
func (r *UploadRegistry) Get(id, videoID, owner string) *UploadSession {
	if !validUploadID(id) {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanupLocked()
	session := r.sessions[id]
	if session == nil || session.VideoID != videoID || session.Owner != owner {
		return nil
	}
	return session
}

func reconcile(session *UploadSession) {
	info, err := os.Stat(session.Path)
	if err != nil {
		session.received = 0
		return
	}
	session.received = info.Size()
}

// Status reports the current offset, or nil once the session expired.
func (s *UploadSession) Status(now time.Time) map[string]any {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.closed || !s.expiresAt.After(now) {
		return nil
	}
	reconcile(s)
	return s.Payload(now)
}

// Append writes one chunk. The offset is authoritative: a caller that lost a
// chunk is told where to resume.
func (s *UploadSession) Append(offset, length int64, body io.Reader) (int64, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	now := s.registry.now()
	if s.closed || !s.expiresAt.After(now) {
		return 0, uploadError(404, "上傳工作已過期，請重新開始。")
	}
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
	target, err := os.OpenFile(s.Path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return s.received, uploadError(507, "無法建立暫存檔，請稍後再試。")
	}
	remaining := length
	var copyErr error
	for remaining > 0 {
		chunk := make([]byte, min(uploadReadBytes, remaining))
		read, err := body.Read(chunk)
		if read > 0 {
			if _, writeErr := target.Write(chunk[:read]); writeErr != nil {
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
	target.Close()
	// A dropped connection is resumable: remember exactly what reached disk.
	reconcile(s)
	s.expiresAt = s.registry.now().Add(s.registry.TTL)
	if copyErr != nil {
		return s.received, uploadErrorAt(400, "上傳中斷。", s.received)
	}
	return s.received, nil
}

// Take claims a complete session for finalisation.
func (r *UploadRegistry) Take(id, videoID, owner string) (*UploadSession, error) {
	if !validUploadID(id) {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanupLocked()
	session := r.sessions[id]
	if session == nil || session.VideoID != videoID || session.Owner != owner {
		return nil, nil
	}
	if !session.lock.TryLock() {
		return nil, uploadError(409, "上傳仍在進行，請稍後再完成。")
	}
	defer session.lock.Unlock()
	now := r.now()
	if session.closed || !session.expiresAt.After(now) {
		return nil, nil
	}
	reconcile(session)
	if session.received != session.Size {
		return nil, uploadErrorAt(409, "影片尚未上傳完整。", session.received)
	}
	session.closed = true
	session.finished = true
	delete(r.sessions, session.ID)
	return session, nil
}

// Cancel drops one session.
func (r *UploadRegistry) Cancel(id, videoID, owner string) (bool, error) {
	if !validUploadID(id) {
		return false, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	session := r.sessions[id]
	if session == nil || session.VideoID != videoID || session.Owner != owner {
		return false, nil
	}
	if !session.lock.TryLock() {
		return false, uploadError(409, "上傳仍在進行，請稍後再取消。")
	}
	defer session.lock.Unlock()
	if session.closed {
		return false, nil
	}
	r.dropLocked(session)
	return true, nil
}

// CancelForVideo drops every session for this video and owner.
func (r *UploadRegistry) CancelForVideo(videoID, owner string) int {
	r.mu.Lock()
	var candidates []string
	for _, session := range r.sessions {
		if session.VideoID == videoID && session.Owner == owner {
			candidates = append(candidates, session.ID)
		}
	}
	r.mu.Unlock()
	removed := 0
	for _, id := range candidates {
		cancelled, err := r.Cancel(id, videoID, owner)
		if err == nil && cancelled {
			removed++
		}
	}
	return removed
}

// Reset drops every session; used by tests and process-level maintenance.
func (r *UploadRegistry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, session := range r.sessions {
		session.closed = true
		r.unlink(session)
	}
	r.sessions = map[string]*UploadSession{}
}

// Cleanup expires abandoned sessions and reports how many were dropped.
func (r *UploadRegistry) Cleanup() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := len(r.sessions)
	r.cleanupLocked()
	return before - len(r.sessions)
}

// CleanupOrphans removes temporary files left by a previous process.
func CleanupOrphans(directory string) int {
	matches, err := filepath.Glob(filepath.Join(directory, uploadTempTemplate))
	if err != nil {
		return 0
	}
	removed := 0
	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		if os.Remove(path) == nil {
			removed++
		}
	}
	return removed
}

// SessionPath is the temporary file the finished session owns.
func (s *UploadSession) SessionPath() string { return s.Path }

// Finished reports whether the session was claimed by Take.
func (s *UploadSession) Finished() bool { return s.finished }

// Received reports the number of bytes on disk. It is only meaningful while
// the caller owns the session lock, which Take and Append both guarantee.
func (s *UploadSession) Received() int64 { return s.received }

// EnvInt parses an environment override, clamped like uploads._env_int.
func EnvInt(raw string, fallback, low, high int64) int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		value = fallback
	}
	return max(low, min(high, value))
}
