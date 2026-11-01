package archive

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Archive limits and manifest values, matching backups.py.
const (
	// MaxFiles bounds archive members.
	MaxFiles = 100000
	// HardBytes is the ceiling an operator cannot raise.
	HardBytes = int64(100) * 1024 * 1024 * 1024
	// ManifestFormat is the only manifest version written or accepted.
	ManifestFormat = 2
	// DatabaseEncryption is the manifest's database encryption marker.
	DatabaseEncryption = "sqlcipher4"
	// SecretsNotice is stored in every manifest.
	SecretsNotice = "External database key/environment/session secrets required separately"
)

// Storage modes.
const (
	ModeLocal = "local"
	ModeS3    = "s3"
)

// Errors raised by packing and verification.
var (
	ErrUnsafeName   = errors.New("Unsafe archive member")
	ErrLimit        = errors.New("Archive exceeds configured size limit")
	ErrSizeLimit    = errors.New("Archive size limit exceeded")
	ErrTooManyFiles = errors.New("Too many archive files")
	ErrCollision    = errors.New("Colliding or excessive archive names")
	ErrChanged      = errors.New("Archive source changed size")
	ErrInvalid      = errors.New("Invalid manifest or archive checksum mismatch")
	ErrMember       = errors.New("Unexpected archive member")
	ErrUnsupported  = errors.New("Unsupported archive member")
	ErrDuplicate    = errors.New("Duplicate or excessive archive members")
	ErrManifestSize = errors.New("Invalid manifest size")
	ErrMissingMedia = errors.New("Missing media reference")
	ErrBadSchema    = errors.New("Unsupported database schema")
)

// zeroTime keeps archive headers reproducible: gzip and tar store it verbatim.
var zeroTime = time.Unix(0, 0).UTC()

// FileEntry is one manifest record.
type FileEntry struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest is manifest.json. Field order and names match backups.py.
type Manifest struct {
	Format             int                  `json:"format"`
	DatabaseEncryption string               `json:"database_encryption"`
	AppVersion         string               `json:"app_version"`
	SchemaVersion      int                  `json:"schema_version"`
	StorageMode        string               `json:"storage_mode"`
	Secrets            string               `json:"secrets"`
	Files              map[string]FileEntry `json:"files"`
}

// Source is one member to pack: its archive name, declared size and a factory
// that reopens the bytes, so a changed file is detected after the fact.
type Source struct {
	Name string
	Size int64
	Open func() (io.ReadCloser, error)
}

// SafeName rejects names that could escape the staging directory or alias a
// Windows device. It returns the cleaned slash-separated path.
func SafeName(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return "", ErrUnsafeName
	}
	parts := strings.Split(name, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", ErrUnsafeName
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "", ErrUnsafeName
		}
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		if isDeviceName(base) {
			return "", ErrUnsafeName
		}
	}
	return strings.Join(parts, "/"), nil
}

func isDeviceName(base string) bool {
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) == 4 {
		if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
			return base[3] >= '1' && base[3] <= '9'
		}
	}
	return false
}

func human(value int64) string {
	unit, suffix := int64(1024*1024), "MiB"
	if value >= 1024*1024*1024 {
		unit, suffix = 1024*1024*1024, "GiB"
	}
	return fmt.Sprintf("%.2f %s", float64(value)/float64(unit), suffix)
}

// digestReader hashes everything the tar writer consumes.
type digestReader struct {
	reader io.Reader
	digest io.Writer
}

func (r *digestReader) Read(p []byte) (int, error) {
	count, err := r.reader.Read(p)
	if count > 0 {
		r.digest.Write(p[:count])
	}
	return count, err
}

// WriteArchive packs sources into an encrypted archive at path.
//
// The manifest is built while packing: each member's size and checksum come from
// the bytes actually written, so verify_archive can detect a swapped file.
func WriteArchive(path string, key []byte, sources []Source, appVersion string, schema int, mode string, limit int64) (Manifest, error) {
	writer, err := CreateFile(path, key)
	if err != nil {
		return Manifest{}, err
	}
	manifest, err := packInto(writer, sources, appVersion, schema, mode, limit)
	if err != nil {
		writer.Abort()
		return Manifest{}, err
	}
	if err := writer.Commit(); err != nil {
		return Manifest{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Manifest{}, err
	}
	if info.Size() > limit {
		os.Remove(path)
		return Manifest{}, ErrLimit
	}
	return manifest, nil
}

func packInto(output io.Writer, sources []Source, appVersion string, schema int, mode string, limit int64) (Manifest, error) {
	compressed, err := gzip.NewWriterLevel(output, gzip.BestSpeed)
	if err != nil {
		return Manifest{}, err
	}
	// mtime=0 and no name keeps the header reproducible.
	compressed.ModTime = zeroTime
	tarball := tar.NewWriter(compressed)
	entries := make(map[string]FileEntry, len(sources))
	seen := make(map[string]bool, len(sources))
	total := int64(0)
	for _, source := range sources {
		name, err := SafeName(source.Name)
		if err != nil {
			return Manifest{}, err
		}
		key := strings.ToLower(name)
		if seen[key] || len(seen) >= MaxFiles {
			return Manifest{}, ErrCollision
		}
		seen[key] = true
		total += source.Size
		if total > limit {
			return Manifest{}, ErrLimit
		}
		header := &tar.Header{Name: name, Size: source.Size, Mode: 0o600, Format: tar.FormatGNU, ModTime: zeroTime}
		if err := tarball.WriteHeader(header); err != nil {
			return Manifest{}, err
		}
		stream, err := source.Open()
		if err != nil {
			return Manifest{}, err
		}
		digest := sha256.New()
		written, copyErr := io.Copy(tarball, &digestReader{reader: stream, digest: digest})
		var extra [1]byte
		count, _ := io.ReadFull(stream, extra[:])
		stream.Close()
		if copyErr != nil {
			return Manifest{}, copyErr
		}
		if written != source.Size || count != 0 {
			return Manifest{}, ErrChanged
		}
		entries[name] = FileEntry{Size: source.Size, SHA256: hex.EncodeToString(digest.Sum(nil))}
	}
	manifest := Manifest{
		Format:             ManifestFormat,
		DatabaseEncryption: DatabaseEncryption,
		AppVersion:         appVersion,
		SchemaVersion:      schema,
		StorageMode:        mode,
		Secrets:            SecretsNotice,
		Files:              entries,
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return Manifest{}, err
	}
	if err := tarball.WriteHeader(&tar.Header{Name: "manifest.json", Size: int64(len(body)), Mode: 0o600, Format: tar.FormatGNU, ModTime: zeroTime}); err != nil {
		return Manifest{}, err
	}
	if _, err := tarball.Write(body); err != nil {
		return Manifest{}, err
	}
	if err := tarball.Close(); err != nil {
		return Manifest{}, err
	}
	return manifest, compressed.Close()
}

// VerifyOptions carries the knobs verify_archive takes.
type VerifyOptions struct {
	// Key is the 32-byte database key.
	Key []byte
	// Limit bounds both the encrypted file and the expanded members.
	Limit int64
	// CheckDatabase validates the extracted SQLCipher database and returns the
	// media keys it references. Nil skips the check, which the format tests use.
	CheckDatabase func(path string, schema int) ([]string, error)
}

// VerifyResult is the outcome of VerifyArchive.
type VerifyResult struct {
	Manifest Manifest
	// References are the media keys the archived database points at.
	References []string
}

// VerifyArchive authenticates the archive, streams only allowlisted regular
// files into destination, and checks every manifest entry against the bytes on
// disk. Nothing is written before the ciphertext is fully authenticated.
func VerifyArchive(path string, destination string, options VerifyOptions) (VerifyResult, error) {
	reader, err := Open(path, options.Key, options.Limit)
	if err != nil {
		return VerifyResult{}, err
	}
	defer reader.Close()
	compressed, err := gzip.NewReader(reader)
	if err != nil {
		return VerifyResult{}, ErrInvalid
	}
	tarball := tar.NewReader(compressed)
	actual := make(map[string]FileEntry)
	seen := make(map[string]bool)
	total := int64(0)
	var manifest Manifest
	haveManifest := false
	for {
		header, err := tarball.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return VerifyResult{}, ErrInvalid
		}
		name, err := SafeName(header.Name)
		if err != nil {
			return VerifyResult{}, err
		}
		if !isRegular(header) || len(header.PAXRecords) > 0 || header.Size < 0 {
			return VerifyResult{}, ErrUnsupported
		}
		key := strings.ToLower(name)
		if seen[key] || len(seen) >= MaxFiles+1 {
			return VerifyResult{}, ErrDuplicate
		}
		seen[key] = true
		if name == "manifest.json" {
			if header.Size > 16*Chunk || haveManifest {
				return VerifyResult{}, ErrManifestSize
			}
			body, err := io.ReadAll(io.LimitReader(tarball, header.Size))
			if err != nil || int64(len(body)) != header.Size {
				return VerifyResult{}, ErrInvalid
			}
			if err := json.Unmarshal(body, &manifest); err != nil {
				return VerifyResult{}, ErrInvalid
			}
			haveManifest = true
			continue
		}
		if name != "database.sqlite3" && !(strings.HasPrefix(name, "media/") && strings.Count(name, "/") >= 1) {
			return VerifyResult{}, ErrMember
		}
		total += header.Size
		if total > options.Limit {
			return VerifyResult{}, ErrSizeLimit
		}
		target := filepath.Join(destination, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return VerifyResult{}, err
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return VerifyResult{}, err
		}
		if err := output.Chmod(0o600); err != nil {
			output.Close()
			return VerifyResult{}, err
		}
		digest := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(output, digest), io.LimitReader(tarball, header.Size))
		output.Close()
		if copyErr != nil {
			return VerifyResult{}, copyErr
		}
		if written != header.Size {
			return VerifyResult{}, ErrInvalid
		}
		actual[name] = FileEntry{Size: written, SHA256: hex.EncodeToString(digest.Sum(nil))}
	}
	if !haveManifest || manifest.Format != ManifestFormat || manifest.DatabaseEncryption != DatabaseEncryption ||
		manifest.StorageMode != ModeLocal && manifest.StorageMode != ModeS3 ||
		!sameFiles(manifest.Files, actual) {
		return VerifyResult{}, ErrInvalid
	}
	if _, ok := actual["database.sqlite3"]; !ok {
		return VerifyResult{}, ErrInvalid
	}
	if manifest.StorageMode == ModeS3 && len(actual) != 1 {
		return VerifyResult{}, ErrInvalid
	}
	var references []string
	if options.CheckDatabase != nil {
		references, err = options.CheckDatabase(filepath.Join(destination, "database.sqlite3"), manifest.SchemaVersion)
		if err != nil {
			return VerifyResult{}, err
		}
	}
	if manifest.StorageMode == ModeLocal {
		for _, reference := range references {
			if _, err := SafeName(reference); err != nil {
				return VerifyResult{}, err
			}
			if _, ok := actual["media/"+reference]; !ok {
				return VerifyResult{}, ErrMissingMedia
			}
		}
	}
	sort.Strings(references)
	return VerifyResult{Manifest: manifest, References: references}, nil
}

func isRegular(header *tar.Header) bool {
	return header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA
}

func sameFiles(want, got map[string]FileEntry) bool {
	if len(want) != len(got) {
		return false
	}
	for name, entry := range want {
		other, ok := got[name]
		if !ok || other.Size != entry.Size || other.SHA256 != entry.SHA256 {
			return false
		}
	}
	return true
}

// DigestFile is the sha256 of a whole file, as _digest computes it.
func DigestFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// LimitMessage is the operator-facing message for a too-large backup.
func LimitMessage(limit int64) string {
	return "備份超過設定上限 " + human(limit) + "。請至「備份設定」調高上限（最高 100 GiB），或先刪除不需要的影片。"
}
