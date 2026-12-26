package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/logging"
)

// ytDlpTimeout bounds a single extraction. A playlist or a short clip finishes
// well inside it, and a run that does not is a failure worth reporting.
const ytDlpTimeout = 30 * time.Minute

// minimalEnv keeps the extractor environment minimal: the proxy is passed
// explicitly, so an inherited proxy variable would only mean requests that
// bypass the guard.
var ytDlpEnv = []string{"PATH", "LANG", "LC_ALL", "TMPDIR", "NO_COLOR"}

// minimalEnv returns only the variables the extractor needs, so an inherited
// proxy or extractor option cannot route a request around the guard.
func minimalEnv() []string {
	env := make([]string, 0, len(ytDlpEnv))
	for _, name := range ytDlpEnv {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// Fetcher runs yt-dlp with every request it makes routed through the guard.
//
// The subprocess resolves its own DNS, follows its own redirects and fetches
// manifests and fragments the caller never names, so it is given a forward
// proxy rather than a validated URL: a request either leaves through the proxy
// and reaches a public peer, or it fails.
type Fetcher struct {
	// Guard is the address policy. Nil means NewGuard().
	Guard *Guard
	// Binary is the yt-dlp executable. Empty means "yt-dlp" on PATH.
	Binary string
	// ProbeDimensions reads a local file when competing source variants did
	// not all report their dimensions.
	ProbeDimensions func(context.Context, string) (width, height int, err error)
	// Check stops work when a background caller cancels between transfers.
	Check func(context.Context) error
	// Logf receives operator-facing diagnostics (e.g. the extractor's stderr
	// tail when a run fails) for the process log. Failures are always errors,
	// so the sink needs no level. Nil keeps them unlogged; user-visible
	// messages never carry this text (download_test.go).
	Logf func(format string, args ...any)
}

func (fetcher *Fetcher) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if fetcher != nil && fetcher.Check != nil {
		return fetcher.Check(ctx)
	}
	return nil
}

func (fetcher *Fetcher) guard() *Guard {
	if fetcher == nil || fetcher.Guard == nil {
		return NewGuard()
	}
	return fetcher.Guard
}

func (fetcher *Fetcher) binary() string {
	if fetcher == nil || fetcher.Binary == "" {
		return "yt-dlp"
	}
	return fetcher.Binary
}

// ErrYouTubeVerification is a source-side challenge. Changing the requested
// resolution cannot resolve it. Do not forward extractor instructions or URLs.
var ErrYouTubeVerification = errors.New("YouTube 要求人機驗證，Vidora 暫時無法讀取影片。請稍後重試，或上傳你有權使用的影片檔。")

var youtubeVerification = regexp.MustCompile(`(?i)\[youtube(?::[a-z0-9_-]+)?\][^\r\n]*sign in to confirm you(?:['’]re| are) not a bot\b`)

// run starts yt-dlp behind a fresh proxy and returns its stdout.
func (fetcher *Fetcher) run(ctx context.Context, target, operation string, options ...string) ([]byte, error) {
	guard := fetcher.guard()
	proxy, err := NewProxy(guard)
	if err != nil {
		return nil, &ValidationError{Message: unreachableMessage}
	}
	defer proxy.Close()

	ctx, cancel := context.WithTimeout(ctx, ytDlpTimeout)
	defer cancel()

	args := []string{
		"--ignore-config",
		"--no-cache-dir",
		"--no-warnings",
		"--quiet",
		"--socket-timeout", "20",
		"--retries", "2",
		"--proxy", proxy.URL(),
	}
	args = append(args, options...)
	args = append(args, "--", target)

	command := exec.CommandContext(ctx, fetcher.binary(), args...)
	command.Env = minimalEnv()
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, ErrMissingYtDlp
		}
		if contextErr := ctx.Err(); contextErr != nil {
			err = errors.Join(contextErr, err)
		} else if youtubeVerification.Match(stderr.Bytes()) {
			fetcher.logFailure(operation, "YouTube verification required", err)
			return nil, ErrYouTubeVerification
		}
		fetcher.logFailure(operation, stderr.String(), err)
		return nil, &extractorError{operation: operation, stderr: stderr.String(), cause: err}
	}
	return stdout.Bytes(), nil
}

// Redact before taking the tail so truncation cannot separate a signed URL
// or a credential header from the prefix that identifies it.
var (
	extractorURL    = regexp.MustCompile(`(?i)https?://[^\s]+`)
	extractorHeader = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|cookie|set-cookie|x-api-key)\s*:[^\r\n]*`)
)

func extractorLogTail(stderr string) string {
	masked := extractorHeader.ReplaceAllString(stderr, "${1}: [已隱藏]")
	masked = extractorURL.ReplaceAllString(masked, "[已隱藏網址]")
	return logging.TailRunes(strings.TrimSpace(masked), logging.MaxTailRunes)
}

// logFailure sends the extractor's stderr tail to the process log so container
// logs (docker logs, Synology Container Manager) show why a download failed.
// The tail is operator-facing only: it never enters the user-visible message.
func (fetcher *Fetcher) logFailure(operation, stderr string, err error) {
	if fetcher == nil || fetcher.Logf == nil {
		return
	}
	fetcher.Logf("yt-dlp %s failed: %v; stderr tail: %s",
		operation, err, extractorLogTail(stderr))
}

// extractorError keeps raw stderr available for classification. Its public
// message and job detail contain only fixed text and numeric status codes.
type extractorError struct {
	operation string
	stderr    string
	cause     error
}

var extractorHTTPStatus = regexp.MustCompile(`(?i)\b(?:HTTP(?:\s+(?:error|status(?:\s+code)?))?|tunnel connection failed)[\s:]+([345][0-9]{2})\b`)

func (err *extractorError) Error() string {
	message := err.operation + "失敗"
	status := err.httpStatus()
	switch {
	case errors.Is(err.cause, context.DeadlineExceeded):
		return message + "：來源連線逾時。"
	case status != "":
		return message + "：HTTP " + status + "。"
	case err.formatUnavailable():
		return message + "：來源沒有可用的影片格式。"
	case err.mentions("ffmpeg is not installed", "ffmpeg not found"):
		return message + "：部署環境缺少 FFmpeg。"
	case err.mentions("timed out", "connection timeout", "read timeout"):
		return message + "：來源連線逾時。"
	case err.mentions("postprocessing:", "ffmpeg exited", "error merging"):
		return message + "：FFmpeg 合併或轉檔失敗。"
	}
	return message + "。"
}

func (err *extractorError) Detail() string {
	var exit *exec.ExitError
	if errors.As(err.cause, &exit) && exit.ExitCode() >= 0 {
		return "yt-dlp 結束碼：" + strconv.Itoa(exit.ExitCode())
	}
	return ""
}

func (err *extractorError) Unwrap() error {
	return err.cause
}

func (err *extractorError) httpStatus() string {
	if status := extractorHTTPStatus.FindStringSubmatch(err.stderr); status != nil {
		return status[1]
	}
	return ""
}

func (err *extractorError) formatUnavailable() bool {
	return err.mentions("requested format is not available", "no video formats found")
}

func formatUnavailable(err error) bool {
	var extractor *extractorError
	return errors.As(err, &extractor) && !errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded) && extractor.httpStatus() == "" && extractor.formatUnavailable()
}

// mentions reports whether the extractor explained the failure with phrase.
func (err *extractorError) mentions(phrases ...string) bool {
	lowered := strings.ToLower(err.stderr)
	for _, phrase := range phrases {
		if strings.Contains(lowered, strings.ToLower(phrase)) {
			return true
		}
	}
	return false
}

// metadata decodes a `--dump-single-json` result. yt-dlp writes NaN and
// Infinity for non-finite floats, which are not JSON tokens, so they are
// replaced before decoding.
func metadata(data []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(sanitizeJSON(data)))
	decoder.UseNumber()
	var info any
	if err := decoder.Decode(&info); err != nil {
		return nil, err
	}
	result, _ := info.(map[string]any)
	return result, nil
}

// sanitizeJSON rewrites the non-standard NaN and Infinity tokens yt-dlp emits
// into null, leaving string contents untouched.
func sanitizeJSON(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString := false
	escaped := false
	for index := 0; index < len(data); index++ {
		current := data[index]
		if inString {
			out = append(out, current)
			switch {
			case escaped:
				escaped = false
			case current == '\\':
				escaped = true
			case current == '"':
				inString = false
			}
			continue
		}
		if current == '"' {
			inString = true
			out = append(out, current)
			continue
		}
		if width, ok := nonFiniteToken(data[index:]); ok {
			out = append(out, "null"...)
			index += width - 1
			continue
		}
		out = append(out, current)
	}
	return out
}

// nonFiniteToken reports the width of a NaN or Infinity token at the start of
// data, which only counts when it starts a value rather than a word.
func nonFiniteToken(data []byte) (int, bool) {
	for _, token := range []string{"-Infinity", "Infinity", "NaN"} {
		if len(data) < len(token) || string(data[:len(token)]) != token {
			continue
		}
		if len(data) > len(token) {
			next := data[len(token)]
			if isWordByte(next) {
				continue
			}
		}
		return len(token), true
	}
	return 0, false
}

func isWordByte(value byte) bool {
	return value == '_' || value == '$' ||
		(value >= '0' && value <= '9') ||
		(value >= 'A' && value <= 'Z') ||
		(value >= 'a' && value <= 'z')
}

// Playlist reads every position of a YouTube playlist without media.
func (fetcher *Fetcher) Playlist(ctx context.Context, raw string) (*Playlist, error) {
	target, err := fetcher.guard().Follow(ctx, raw)
	if err != nil {
		return nil, err
	}
	output, err := fetcher.run(ctx, target, "查詢播放清單",
		"--flat-playlist", "--dump-single-json", "--skip-download",
	)
	if err != nil {
		if errors.Is(err, ErrMissingYtDlp) || errors.Is(err, ErrYouTubeVerification) {
			return nil, err
		}
		return nil, ErrNotPlaylist
	}
	info, err := metadata(output)
	if err != nil {
		return nil, ErrNotPlaylist
	}
	return BuildPlaylist(info)
}
