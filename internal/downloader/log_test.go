package downloader_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/downloader"
)

// captureLog returns a Logf that records formatted lines for assertions.
func captureLog(logged *[]string) func(string, ...any) {
	return func(format string, args ...any) {
		*logged = append(*logged, fmt.Sprintf(format, args...))
	}
}

// failingScript writes a stand-in yt-dlp that prints stderr and exits nonzero.
func failingScript(t *testing.T, stderr string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "yt-dlp")
	body := "#!/bin/sh\ncat >&2 <<'EOF'\n" + stderr + "\nEOF\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write failing script: %v", err)
	}
	return script
}

// TestFetcherLogsStderrTailOnFailure is the container-log contract: when the
// extractor fails, its stderr tail reaches the operator log so docker logs
// shows why the download failed.
func TestFetcherLogsStderrTailOnFailure(t *testing.T) {
	logged := []string{}
	fetcher := &downloader.Fetcher{
		Guard:  allowLoopback(),
		Binary: failingScript(t, "ERROR: Sign in to confirm you are not a bot"),
		Logf:   captureLog(&logged),
	}
	if _, err := fetcher.Playlist(context.Background(), origin(t)); err == nil {
		t.Fatalf("Playlist should fail when the extractor exits nonzero")
	}
	if len(logged) != 1 {
		t.Fatalf("want one failure log, got %v", logged)
	}
	if !strings.Contains(logged[0], "Sign in to confirm") {
		t.Fatalf("log misses the stderr tail: %q", logged[0])
	}
	// The user-visible error stays fixed text: the extractor's stderr is
	// operator-facing only (download_test.go keeps this contract).
	if _, err := fetcher.Playlist(context.Background(), origin(t)); err != nil {
		if strings.Contains(err.Error(), "Sign in to confirm") {
			t.Fatalf("extractor stderr leaked into the user-visible message: %v", err)
		}
	}
}

// TestFetcherLogfTailIsBounded keeps a chatty extractor out of the log: only
// the last 500 characters survive.
func TestFetcherLogfTailIsBounded(t *testing.T) {
	logged := []string{}
	fetcher := &downloader.Fetcher{
		Guard:  allowLoopback(),
		Binary: failingScript(t, strings.Repeat("x", 2000)+"FINAL"),
		Logf:   captureLog(&logged),
	}
	if _, err := fetcher.Playlist(context.Background(), origin(t)); err == nil {
		t.Fatalf("Playlist should fail when the extractor exits nonzero")
	}
	if len(logged) != 1 {
		t.Fatalf("want one failure log, got %v", logged)
	}
	if !strings.HasSuffix(strings.TrimSpace(logged[0]), "FINAL") {
		t.Fatalf("log should end with the output tail: %q", logged[0])
	}
	if strings.Contains(logged[0], strings.Repeat("x", 600)) {
		t.Fatalf("log kept more than the tail: %q", logged[0])
	}
}

// TestFetcherWithoutLogfStaysQuiet keeps the sink optional: a fetcher with no
// Logf simply does not log.
func TestFetcherWithoutLogfStaysQuiet(t *testing.T) {
	fetcher := &downloader.Fetcher{
		Guard:  allowLoopback(),
		Binary: failingScript(t, "ERROR: boom"),
	}
	if _, err := fetcher.Playlist(context.Background(), origin(t)); err == nil {
		t.Fatalf("Playlist should fail when the extractor exits nonzero")
	}
}
