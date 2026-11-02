package legacy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/db"
)

const (
	manifestName = "manifest.json"
	databaseName = "database.sqlite3"
	mediaPrefix  = "media/"
)

// manifestLimit bounds manifest.json before it is parsed. It is the same
// 16-chunk ceiling backups.py used.
const manifestLimit = 16 * archive.Chunk

// legacyEntry is one `files` record of a format-1 manifest.
type legacyEntry struct {
	size   int64
	sha256 string
}

// legacyManifest is the subset of a format-1 manifest that conversion needs.
type legacyManifest struct {
	schemaVersion int
	storageMode   string
	files         map[string]legacyEntry
}

// ConvertArchive repacks a legacy format-1 ZIP into the encrypted format-2
// archive the server verifies, converting its plaintext database on the way.
//
// The ZIP is treated as hostile: member names, counts, declared sizes and
// checksums are all validated before a single byte reaches the staging area.
func ConvertArchive(ctx context.Context, source, destination string, key []byte, appVersion string) (Result, error) {
	sourcePath, destinationPath, err := endpoints(source, destination)
	if err != nil {
		return Result{}, err
	}
	reader, err := zip.OpenReader(sourcePath)
	if err != nil {
		return Result{}, archive.ErrInvalid
	}
	defer reader.Close()
	members, manifest, err := inspectArchive(reader.File)
	if err != nil {
		return Result{}, err
	}
	stage, err := staging(destinationPath)
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(stage)

	staged := filepath.Join(stage, databaseName)
	if err := extractDatabase(members[databaseName], staged); err != nil {
		return Result{}, err
	}
	encrypted := filepath.Join(stage, "database.encrypted")
	if err := db.ConvertPlaintext(ctx, staged, encrypted, key); err != nil {
		return Result{}, err
	}
	// Converting first and then checking means the schema version and the media
	// references are read from the database the archive will actually carry.
	schema, references, err := archive.CheckDB(ctx, encrypted, key, &manifest.schemaVersion)
	if err != nil {
		return Result{}, err
	}
	if manifest.storageMode == archive.ModeLocal {
		for _, reference := range references {
			if _, err := archive.SafeName(reference); err != nil {
				return Result{}, archive.ErrUnsafeName
			}
			if _, present := manifest.files[mediaPrefix+reference]; !present {
				return Result{}, archive.ErrMissingMedia
			}
		}
	}
	info, err := os.Stat(encrypted)
	if err != nil {
		return Result{}, err
	}
	sources := make([]archive.Source, 0, len(manifest.files))
	sources = append(sources, archive.Source{
		Name: databaseName,
		Size: info.Size(),
		Open: func() (io.ReadCloser, error) { return os.Open(encrypted) },
	})
	for _, name := range mediaNames(manifest.files) {
		member, size := members[name], manifest.files[name].size
		sources = append(sources, archive.Source{
			Name: name,
			Size: size,
			Open: func() (io.ReadCloser, error) { return member.Open() },
		})
	}
	target := filepath.Join(stage, "archive.vdb")
	if _, err := archive.WriteArchive(target, key, sources, appVersion, schema, manifest.storageMode, archive.HardBytes); err != nil {
		return Result{}, err
	}
	if err := publish(target, destinationPath); err != nil {
		return Result{}, err
	}
	return Result{Encrypted: destinationPath, SourcePreserved: true, Warning: SourceWarning}, nil
}

// inspectArchive validates the member list and the manifest of a format-1 ZIP.
func inspectArchive(files []*zip.File) (map[string]*zip.File, legacyManifest, error) {
	if len(files) > archive.MaxFiles+1 {
		return nil, legacyManifest{}, ErrDuplicate
	}
	members := make(map[string]*zip.File, len(files))
	folded := make(map[string]bool, len(files))
	for _, member := range files {
		// Case-insensitive collisions would let a case-folding filesystem
		// overwrite one media file with another during staging.
		lower := strings.ToLower(member.Name)
		if folded[lower] {
			return nil, legacyManifest{}, ErrDuplicate
		}
		folded[lower] = true
		if _, err := archive.SafeName(member.Name); err != nil {
			return nil, legacyManifest{}, archive.ErrUnsafeName
		}
		info := member.FileInfo()
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || member.Flags&1 != 0 {
			return nil, legacyManifest{}, ErrUnsupported
		}
		members[member.Name] = member
	}
	manifestMember, present := members[manifestName]
	if !present {
		return nil, legacyManifest{}, ErrMembers
	}
	if manifestMember.UncompressedSize64 > manifestLimit {
		return nil, legacyManifest{}, ErrManifestSize
	}
	body, err := readMember(manifestMember, manifestLimit)
	if err != nil {
		return nil, legacyManifest{}, ErrManifestSize
	}
	manifest, err := decodeManifest(body)
	if err != nil {
		return nil, legacyManifest{}, err
	}
	return members, manifest, checkMembers(members, manifest)
}

// decodeManifest parses a format-1 manifest without coercing types: a size of
// "1.0" or a numeric schema version is a hostile archive, not a small one.
func decodeManifest(body []byte) (legacyManifest, error) {
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return legacyManifest{}, ErrInvalidManifest
	}
	top, ok := decoded.(map[string]any)
	if !ok {
		return legacyManifest{}, ErrInvalidManifest
	}
	if !isInteger(top["format"], 1) {
		return legacyManifest{}, ErrInvalidManifest
	}
	schemaNumber, ok := top["schema_version"].(json.Number)
	if !ok {
		return legacyManifest{}, ErrInvalidManifest
	}
	schemaVersion, err := schemaNumber.Int64()
	if err != nil {
		return legacyManifest{}, ErrInvalidManifest
	}
	mode, ok := top["storage_mode"].(string)
	if !ok || (mode != archive.ModeLocal && mode != archive.ModeS3) {
		return legacyManifest{}, ErrInvalidManifest
	}
	declared, ok := top["files"].(map[string]any)
	if !ok {
		return legacyManifest{}, ErrInvalidManifest
	}
	files := make(map[string]legacyEntry, len(declared))
	for name, value := range declared {
		if name == manifestName {
			return legacyManifest{}, ErrMembers
		}
		record, ok := value.(map[string]any)
		if !ok {
			return legacyManifest{}, ErrFileSize
		}
		size, ok := record["size"].(json.Number)
		if !ok {
			return legacyManifest{}, ErrFileSize
		}
		bytes, err := size.Int64()
		if err != nil || bytes < 0 {
			return legacyManifest{}, ErrFileSize
		}
		digest, ok := record["sha256"].(string)
		if !ok {
			return legacyManifest{}, ErrChecksum
		}
		files[name] = legacyEntry{size: bytes, sha256: digest}
	}
	return legacyManifest{schemaVersion: int(schemaVersion), storageMode: mode, files: files}, nil
}

// isInteger reports whether value is the JSON number want, with no fraction.
func isInteger(value any, want int64) bool {
	number, ok := value.(json.Number)
	if !ok {
		return false
	}
	got, err := number.Int64()
	return err == nil && got == want
}

// checkMembers proves the manifest describes exactly the members present, then
// verifies every declared size and checksum.
func checkMembers(members map[string]*zip.File, manifest legacyManifest) error {
	if _, present := manifest.files[databaseName]; !present {
		return ErrMembers
	}
	if len(manifest.files)+1 != len(members) {
		return ErrMembers
	}
	total := int64(0)
	for name, entry := range manifest.files {
		member, present := members[name]
		if !present {
			return ErrMembers
		}
		if _, err := archive.SafeName(name); err != nil {
			return ErrUnsupported
		}
		if name != databaseName {
			// Only local-mode archives carry media, and only under media/.
			if manifest.storageMode != archive.ModeLocal || !strings.HasPrefix(name, mediaPrefix) {
				return ErrUnsupported
			}
		}
		if uint64(entry.size) != member.UncompressedSize64 {
			return ErrFileSize
		}
		total += entry.size
		if total > archive.HardBytes {
			return ErrTotal
		}
		digest, err := digestMember(member)
		if err != nil {
			return ErrChecksum
		}
		if digest != entry.sha256 {
			return ErrChecksum
		}
	}
	if manifest.files[databaseName].size > MaxLegacyDatabase {
		return ErrDatabaseLimit
	}
	return nil
}

// mediaNames lists the non-database members in a stable order so the repacked
// archive is reproducible.
func mediaNames(files map[string]legacyEntry) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		if name != databaseName {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// extractDatabase stages the archive's database member with owner-only
// permissions, so the plaintext never becomes world-readable on the way in.
func extractDatabase(member *zip.File, path string) error {
	stream, err := member.Open()
	if err != nil {
		return archive.ErrInvalid
	}
	defer stream.Close()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return ErrDestination
	}
	written, copyErr := io.Copy(file, io.LimitReader(stream, MaxLegacyDatabase+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		return archive.ErrInvalid
	}
	if written > MaxLegacyDatabase {
		return ErrDatabaseLimit
	}
	return nil
}

func digestMember(member *zip.File) (string, error) {
	stream, err := member.Open()
	if err != nil {
		return "", err
	}
	defer stream.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, stream); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// readMember reads at most limit bytes and refuses anything larger, so a
// member that lies about its size cannot exhaust memory.
func readMember(member *zip.File, limit int64) ([]byte, error) {
	stream, err := member.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	body, err := io.ReadAll(io.LimitReader(stream, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, ErrManifestSize
	}
	return body, nil
}
