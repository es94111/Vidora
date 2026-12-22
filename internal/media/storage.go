// Package media holds the storage, streaming and derived-artifact layers of
// Vidora: where original media lives, how a byte range is served, how resumable
// uploads are assembled, and how ffmpeg-generated playback copies and
// storyboards are cached.
//
// Everything here mirrors vidora/storage.py, vidora/streaming.py,
// vidora/storyboards.py, vidora/uploads.py and the streaming half of
// vidora/server.py. The derived artifacts are always regenerable and never part
// of a backup, so a cache may be deleted at any time.
package media

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrInvalidKey is returned for a storage key that would escape the storage
// root, and for any key the backend refuses to resolve.
var ErrInvalidKey = errors.New("Invalid media key")

// Storage is the media backend. Only routes that already checked authorization
// may call these methods.
type Storage interface {
	// Save moves the source file into storage; the source no longer exists
	// afterwards.
	Save(key, sourcePath, contentType string) (string, error)
	// OpenRange opens a reader positioned at start and reports the object size.
	// end is ignored by backends that always return the whole object.
	OpenRange(key string, start, end int64) (io.ReadCloser, int64, error)
	Size(key string) (int64, error)
	DownloadTo(key, destination string) error
	Delete(key string) error
}

// Namer is implemented by backends that can identify themselves in a cache key.
type Namer interface {
	Namespace() string
}

// Presigner is implemented by backends that can mint a short-lived,
// self-authorizing GET URL for one object (S3 query-string signing), so an
// already-authorized client can fetch the bytes directly from the backend
// instead of through the server. Callers must only mint a URL after the
// route's own authorization checks passed, and must keep proxying through
// ServeObject when the backend is not a Presigner or minting fails.
type Presigner interface {
	PresignedGetURL(key string, ttl time.Duration) (string, error)
}

// Locator is implemented by backends whose objects are plain files on this
// machine, so a tool can seek inside one without copying it first.
type Locator interface {
	LocalPath(key string) (string, error)
}

// OriginReporter is implemented by Presigner backends that can name the
// origin presigned URLs point at, so player pages can preconnect to it.
type OriginReporter interface {
	StreamOrigin() string
}

// ListedObject is one object a Lister reports.
type ListedObject struct {
	Key      string
	Modified time.Time
}

// Lister is implemented by backends that can enumerate objects under a
// prefix (S3 ListObjectsV2). The playback orphan sweep uses it to find
// mirrored copies whose local file is already gone; a backend without it
// simply never runs that sweep.
type Lister interface {
	List(ctx context.Context, prefix string) ([]ListedObject, error)
}

// Uploader is implemented by backends that can receive a streamed object
// under a key without consuming a local file, unlike Save (which moves the
// source into storage). S3Storage.Upload is the implementation; callers
// that keep their source file — backups, and now mirrored playback
// copies — use this path.
type Uploader interface {
	Upload(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
}

// LocalStorage keeps originals as files under Root.
type LocalStorage struct {
	Root string
}

// NewLocalStorage creates the root directory if it does not exist yet.
func NewLocalStorage(root string) (*LocalStorage, error) {
	resolved, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(resolved, 0o755); err != nil {
		return nil, err
	}
	return &LocalStorage{Root: resolved}, nil
}

// Namespace identifies the backend in a derived-artifact cache key.
func (s *LocalStorage) Namespace() string {
	root, err := filepath.Abs(s.Root)
	if err != nil {
		root = s.Root
	}
	return "local:" + root
}

// LocalPath names the stored file itself, for tools that only need to read part
// of it. Callers must not write to it.
func (s *LocalStorage) LocalPath(key string) (string, error) { return s.resolve(key) }

func (s *LocalStorage) resolve(key string) (string, error) {
	candidate := filepath.Join(s.Root, filepath.FromSlash(key))
	resolved, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(s.Root)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", ErrInvalidKey
	}
	return resolved, nil
}

// Save moves the source file into storage.
func (s *LocalStorage) Save(key, sourcePath, contentType string) (string, error) {
	destination, err := s.resolve(key)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(sourcePath, destination); err != nil {
		return "", err
	}
	return key, nil
}

// OpenRange opens the object and seeks to start. It reports the object size.
func (s *LocalStorage) OpenRange(key string, start, end int64) (io.ReadCloser, int64, error) {
	path, err := s.resolve(key)
	if err != nil {
		return nil, 0, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// Size reports the object size.
func (s *LocalStorage) Size(key string) (int64, error) {
	path, err := s.resolve(key)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// DownloadTo copies the object to a local path.
func (s *LocalStorage) DownloadTo(key, destination string) error {
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	source, err := os.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.Create(destination)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

// Delete removes the object; a missing object is not an error.
func (s *LocalStorage) Delete(key string) error {
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// contentTypes pins the media types Python's mimetypes module reports for the
// extensions Vidora accepts. Go's mime package reads the host's mime.types, so
// relying on it would make the same filename resolve differently on macOS and
// Linux; uploads store this value, so it must be stable.
var contentTypes = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/x-m4v",
	".webm": "video/webm",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
	".mov":  "video/quicktime",
	".wmv":  "video/x-ms-wmv",
	".flv":  "video/x-flv",
	".mpg":  "video/mpeg",
	".mpeg": "video/mpeg",
	".ts":   "video/mp2t",
	".m2ts": "video/mp2t",
	".ogv":  "video/ogg",
	".3gp":  "video/3gpp",
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4a-latm",
	".aac":  "audio/x-aac",
	".ogg":  "audio/ogg",
	".oga":  "audio/ogg",
	".opus": "audio/ogg",
	".wav":  "audio/x-wav",
	".flac": "audio/x-flac",
	".wma":  "audio/x-ms-wma",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
	".svg":  "image/svg+xml",
	".vtt":  "text/vtt",
	".srt":  "application/x-subrip",
	// Python reports audio/aac for .ass because the extension is shared with
	// Apple audio; it is kept for byte-identical parity with the Python API.
	".ass":  "audio/aac",
	".txt":  "text/plain",
	".json": "application/json",
	".pdf":  "application/pdf",
	".zip":  "application/zip",
	".html": "text/html",
	".css":  "text/css",
	".js":   "text/javascript",
	// The Python compatibility fixture treats backup files as generic bytes.
	// Some system MIME databases register .bak as application/x-trash.
	".bak": "application/octet-stream",
}

// ContentTypeFor guesses a media type from a filename, matching Python's
// mimetypes.guess_type with the octet-stream fallback.
func ContentTypeFor(filename string) string {
	extension := strings.ToLower(filepath.Ext(filename))
	if known, ok := contentTypes[extension]; ok {
		return known
	}
	guessed := mime.TypeByExtension(extension)
	if guessed == "" {
		return "application/octet-stream"
	}
	// Go appends parameters (for example "; charset=utf-8") that Python only
	// adds for text types; media types must stay bare.
	if index := strings.IndexByte(guessed, ';'); index >= 0 {
		guessed = strings.TrimSpace(guessed[:index])
	}
	return guessed
}

// StorageConfig is the resolved storage selection.
type StorageConfig struct {
	Bucket string
	Region string
	// Override, when non-nil, wins over the environment-driven selection:
	// the database-configured MEGA S4 backend is built by its settings
	// service (its credentials are sealed in the database, not the
	// environment) and handed in ready-made.
	Override Storage
}

// BuildStorage selects the override when present, S3 when the bucket is
// set, local media otherwise.
func BuildStorage(dataDir string, conf StorageConfig) (Storage, error) {
	if conf.Override != nil {
		return conf.Override, nil
	}
	if bucket := strings.TrimSpace(conf.Bucket); bucket != "" {
		region := strings.TrimSpace(conf.Region)
		if region == "" {
			region = "us-east-1"
		}
		return NewS3Storage(bucket, region, "")
	}
	return NewLocalStorage(filepath.Join(dataDir, "media"))
}
