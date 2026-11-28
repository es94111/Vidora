// Package updateauth handles the credential shared by Vidora and its updater.
package updateauth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const (
	TokenEnv = "VIDORA_UPDATER_TOKEN"
	FileEnv  = "VIDORA_UPDATER_TOKEN_FILE"
)

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)

var errInvalidTokenFile = errors.New("invalid updater token file")

func ValidToken(token string) bool {
	return tokenPattern.MatchString(token)
}

// ReadToken reads a bounded regular file from the shared credential volume.
func ReadToken(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errInvalidTokenFile
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	const maxSize = 257 // 256 token characters and an optional final newline.
	if !info.Mode().IsRegular() || info.Size() > maxSize {
		return "", errInvalidTokenFile
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return "", err
	}
	token := strings.TrimSuffix(string(raw), "\n")
	if !ValidToken(token) {
		return "", errInvalidTokenFile
	}
	return token, nil
}

// EnsureToken publishes a new credential only if none exists. The default
// Compose setup gives only Vidora and its updater access to this volume.
func EnsureToken(path string) (string, error) {
	token, err := ReadToken(path)
	if !errors.Is(err, os.ErrNotExist) {
		return token, err
	}

	var randomBytes [32]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return "", err
	}
	token = hex.EncodeToString(randomBytes[:])
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer directory.Close()
	file, err := os.CreateTemp(filepath.Dir(path), ".token-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	if _, err := file.WriteString(token); err != nil {
		return "", err
	}
	// The web service reads as a non-root user from its read-only mount.
	if err := file.Chmod(0o644); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	// Linking a complete file prevents readers seeing a partial write, and
	// concurrent initialization from replacing a credential already in use.
	if err := os.Link(file.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ReadToken(path)
		}
		return "", err
	}
	if err := directory.Sync(); err != nil {
		return "", err
	}
	return token, nil
}
