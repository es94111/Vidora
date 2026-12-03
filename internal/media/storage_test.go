package media

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func newTestStorage(t *testing.T) (*LocalStorage, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "media")
	storage, err := NewLocalStorage(root)
	if err != nil {
		t.Fatalf("new local storage: %v", err)
	}
	return storage, root
}

func TestLocalStorageSaveMovesSource(t *testing.T) {
	storage, root := newTestStorage(t)
	source := filepath.Join(t.TempDir(), "clip.webm")
	writeFile(t, source, "0123456789")

	key, err := storage.Save("video-1/abc.webm", source, "video/webm")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if key != "video-1/abc.webm" {
		t.Fatalf("key = %q", key)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source should have been moved away: %v", err)
	}
	stored := filepath.Join(root, "video-1", "abc.webm")
	content, err := os.ReadFile(stored)
	if err != nil {
		t.Fatalf("read stored object: %v", err)
	}
	if string(content) != "0123456789" {
		t.Fatalf("content = %q", content)
	}
	size, err := storage.Size("video-1/abc.webm")
	if err != nil || size != 10 {
		t.Fatalf("size = %d, %v", size, err)
	}
}

func TestLocalStorageRejectsEscapingKeys(t *testing.T) {
	storage, _ := newTestStorage(t)
	for _, key := range []string{"../escaped.webm", "a/../../escaped.webm", "/etc/passwd"} {
		if _, err := storage.Size(key); !errors.Is(err, ErrInvalidKey) && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("key %q returned %v", key, err)
		}
	}
	// The joined absolute path is clamped back under the root, so only the
	// traversal forms are rejectable and they must name a path outside it.
	if _, err := storage.Save("../escape.webm", mustTempFile(t), "video/webm"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("save traversal err = %v", err)
	}
}

func mustTempFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.bin")
	writeFile(t, path, "x")
	return path
}

func TestLocalStorageOpenRangeSeeks(t *testing.T) {
	storage, _ := newTestStorage(t)
	source := filepath.Join(t.TempDir(), "clip.webm")
	writeFile(t, source, "abcdefghij")
	if _, err := storage.Save("clip.webm", source, "video/webm"); err != nil {
		t.Fatalf("save: %v", err)
	}
	reader, size, err := storage.OpenRange("clip.webm", 3, 5)
	if err != nil {
		t.Fatalf("open range: %v", err)
	}
	defer reader.Close()
	if size != 10 {
		t.Fatalf("size = %d", size)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(body) != "defghij" {
		t.Fatalf("body = %q", body)
	}
}

func TestLocalStorageDeleteIsIdempotent(t *testing.T) {
	storage, _ := newTestStorage(t)
	if err := storage.Delete("missing.webm"); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
	source := filepath.Join(t.TempDir(), "clip.webm")
	writeFile(t, source, "x")
	if _, err := storage.Save("clip.webm", source, "video/webm"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := storage.Delete("clip.webm"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := storage.Size("clip.webm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("size after delete = %v", err)
	}
}

func TestLocalStorageDownloadTo(t *testing.T) {
	storage, _ := newTestStorage(t)
	source := filepath.Join(t.TempDir(), "clip.webm")
	writeFile(t, source, "payload")
	if _, err := storage.Save("clip.webm", source, "video/webm"); err != nil {
		t.Fatalf("save: %v", err)
	}
	destination := filepath.Join(t.TempDir(), "copy.webm")
	if err := storage.DownloadTo("clip.webm", destination); err != nil {
		t.Fatalf("download: %v", err)
	}
	content, err := os.ReadFile(destination)
	if err != nil || string(content) != "payload" {
		t.Fatalf("content = %q, %v", content, err)
	}
}

func TestContentTypeForMatchesPython(t *testing.T) {
	cases := map[string]string{
		"movie.webm":    "video/webm",
		"movie.mp4":     "video/mp4",
		"movie.MKV":     "video/x-matroska",
		"clip.m4a":      "audio/mp4a-latm",
		"subtitles.ass": "audio/aac",
		"sprite.jpg":    "image/jpeg",
		"unknown.zzz":   "application/octet-stream",
		"noextension":   "application/octet-stream",
		"notes.srt":     "application/x-subrip",
		"page.html":     "text/html",
	}
	for name, want := range cases {
		if got := ContentTypeFor(name); got != want {
			t.Errorf("ContentTypeFor(%q) = %q, want %q", name, got, want)
		}
	}
	if got := ContentTypeFor("page.html"); strings.Contains(got, ";") {
		t.Errorf("content type should be bare, got %q", got)
	}
}

func TestBuildStorageSelectsLocalByDefault(t *testing.T) {
	directory := t.TempDir()
	storage, err := BuildStorage(directory, StorageConfig{})
	if err != nil {
		t.Fatalf("build storage: %v", err)
	}
	local, ok := storage.(*LocalStorage)
	if !ok {
		t.Fatalf("storage = %T, want *LocalStorage", storage)
	}
	if want := filepath.Join(directory, "media"); local.Root != want {
		t.Fatalf("root = %q, want %q", local.Root, want)
	}
}

func TestBuildStorageSelectsS3WhenBucketSet(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAIOSFODNN7EXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	storage, err := BuildStorage(t.TempDir(), StorageConfig{Bucket: "bucket", Region: "ap-northeast-1"})
	if err != nil {
		t.Fatalf("build storage: %v", err)
	}
	remote, ok := storage.(*S3Storage)
	if !ok {
		t.Fatalf("storage = %T, want *S3Storage", storage)
	}
	if remote.Bucket != "bucket" || remote.Region != "ap-northeast-1" {
		t.Fatalf("bucket/region = %q/%q", remote.Bucket, remote.Region)
	}
	if remote.Namespace() != "s3:bucket" {
		t.Fatalf("namespace = %q", remote.Namespace())
	}
}

func TestBuildStoragePrefersOverride(t *testing.T) {
	override, err := NewLocalStorage(filepath.Join(t.TempDir(), "elsewhere"))
	if err != nil {
		t.Fatalf("build override: %v", err)
	}
	storage, err := BuildStorage(t.TempDir(), StorageConfig{Bucket: "bucket", Override: override})
	if err != nil {
		t.Fatalf("build storage: %v", err)
	}
	if storage != Storage(override) {
		t.Fatalf("storage = %T, want the override to win over the env bucket", storage)
	}
}
