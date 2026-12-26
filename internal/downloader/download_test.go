package downloader_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/downloader"
)

// fakeScript writes a stand-in yt-dlp that records how it was called and creates
// the media file a real download would have left behind.
//
// It finds its own directory from $0 because the fetcher deliberately passes a
// minimal environment, which is exactly what the env assertions then check.
func fakeScript(t *testing.T, metadata string, media map[string]int) *fakeExtractor {
	t.Helper()
	directory := t.TempDir()
	script := filepath.Join(directory, "yt-dlp")
	if err := os.WriteFile(filepath.Join(directory, "metadata.json"), []byte(metadata), 0o644); err != nil {
		t.Fatalf("write metadata: %v", err)
	}
	body := `#!/bin/sh
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
COUNT=$(cat "$HERE/count" 2>/dev/null || echo 0)
COUNT=$((COUNT + 1))
echo "$COUNT" > "$HERE/count"
for arg in "$@"; do printf '%s\n' "$arg"; done > "$HERE/args-$COUNT.txt"
env | sort > "$HERE/env-$COUNT.txt"
case " $* " in
  *" --dump-single-json "*)
    cat "$HERE/metadata.json"
    ;;
  *)
    OUT=""
    PREV=""
    for arg in "$@"; do
      if [ "$PREV" = "--output" ]; then OUT="$arg"; fi
      PREV="$arg"
    done
    mkdir -p "$(dirname "$OUT")"
    DIR=$(dirname "$OUT")
` + mediaLines(media) + `    ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return &fakeExtractor{directory: directory, script: script}
}

func mediaLines(media map[string]int) string {
	lines := ""
	for name, size := range media {
		lines += "    head -c " + itoa(size) + ` /dev/zero | tr '\0' 'x' > "$DIR/` + name + `"` + "\n"
	}
	if lines == "" {
		return "    :\n"
	}
	return lines
}

type fakeExtractor struct {
	directory string
	script    string
}

func (fake *fakeExtractor) count(t *testing.T) int {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(fake.directory, "count"))
	if err != nil {
		return 0
	}
	return int(body[0] - '0')
}

func (fake *fakeExtractor) args(t *testing.T, invocation int) []string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(fake.directory, "args-"+itoa(invocation)+".txt"))
	if err != nil {
		t.Fatalf("read args %d: %v", invocation, err)
	}
	return strings.Split(strings.TrimRight(string(body), "\n"), "\n")
}

func (fake *fakeExtractor) env(t *testing.T, invocation int) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(fake.directory, "env-"+itoa(invocation)+".txt"))
	if err != nil {
		t.Fatalf("read env %d: %v", invocation, err)
	}
	return string(body)
}

// origin is a public-looking target the guard is told to allow, standing in for
// YouTube while the extractor itself is faked.
func origin(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(writer, "probe")
	}))
	t.Cleanup(server.Close)
	return server.URL + "/playlist?list=PL1234567890"
}

func allowLoopback() *downloader.Guard {
	return &downloader.Guard{Public: allowAll}
}

// TestPlaylistRunsExtractorBehindProxy checks the request path a real import
// takes: the extractor is pointed at a loopback proxy and given nothing else.
func TestPlaylistRunsExtractorBehindProxy(t *testing.T) {
	output := `{"title":"清單","playlist_count":2,"entries":[
	  {"id":"abcdefghijk","title":"一","duration":10},
	  {"id":"bcdefghijkl","title":"二","availability":"private"}]}`
	fake := fakeScript(t, output, nil)
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}

	playlist, err := fetcher.Playlist(context.Background(), origin(t))
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if len(playlist.Entries) != 1 || len(playlist.Skipped) != 1 {
		t.Fatalf("want one importable and one skipped, got %+v", playlist)
	}
	if *playlist.Entries[0].DurationMS != 10_000 {
		t.Fatalf("want 10s, got %d", *playlist.Entries[0].DurationMS)
	}

	args := fake.args(t, 1)
	for _, want := range []string{"--ignore-config", "--no-cache-dir", "--flat-playlist", "--dump-single-json", "--skip-download"} {
		if !contains(args, want) {
			t.Fatalf("missing %s in %v", want, args)
		}
	}
	proxyValue := valueOf(args, "--proxy")
	if !strings.HasPrefix(proxyValue, "http://127.0.0.1:") {
		t.Fatalf("want a loopback proxy, got %q", proxyValue)
	}
	if env := fake.env(t, 1); strings.Contains(strings.ToLower(env), "proxy=") {
		t.Fatalf("an inherited proxy variable reached the extractor:\n%s", env)
	}
}

// TestPlaylistWithoutExtractor reports the message the settings page shows.
func TestPlaylistWithoutExtractor(t *testing.T) {
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: filepath.Join(t.TempDir(), "absent")}
	_, err := fetcher.Playlist(context.Background(), origin(t))
	if !errors.Is(err, downloader.ErrMissingYtDlp) {
		t.Fatalf("want ErrMissingYtDlp, got %v", err)
	}
}

// TestPlaylistRejectsExtractorFailure treats an unusable extraction as a non
// playlist rather than leaking the extractor's stderr to the user.
func TestPlaylistRejectsExtractorFailure(t *testing.T) {
	fake := fakeScript(t, `{"title":"沒有項目"}`, nil)
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	_, err := fetcher.Playlist(context.Background(), origin(t))
	if !errors.Is(err, downloader.ErrNotPlaylist) {
		t.Fatalf("want ErrNotPlaylist, got %v", err)
	}
}

// TestPlaylistSurvivesNonFiniteJSON is why the sanitiser exists: yt-dlp writes
// NaN, which encoding/json rejects.
func TestPlaylistSurvivesNonFiniteJSON(t *testing.T) {
	fake := fakeScript(t, `{"title":"NaN","entries":[{"id":"abcdefghijk","title":"一","duration":NaN}]}`, nil)
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	playlist, err := fetcher.Playlist(context.Background(), origin(t))
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if playlist.Entries[0].DurationMS != nil {
		t.Fatalf("want an unknown duration, got %d", *playlist.Entries[0].DurationMS)
	}
}

// TestDownloadRefusesOversizeBeforeFetching checks the metadata pass stops the
// download, so an oversized video never starts.
func TestDownloadRefusesOversizeBeforeFetching(t *testing.T) {
	fake := fakeScript(t, `{"title":"大檔案","duration":10,"filesize":5000}`, map[string]int{"video.mp4": 32})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	_, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1000, 0)
	var limit *downloader.SizeLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("want SizeLimitError, got %v", err)
	}
	if fake.count(t) != 1 {
		t.Fatalf("the download should not start, extractor ran %d times", fake.count(t))
	}
}

// TestDownloadRefusesLongDuration checks the duration limit is applied from the
// same metadata pass.
func TestDownloadRefusesLongDuration(t *testing.T) {
	fake := fakeScript(t, `{"title":"長片","duration":601,"filesize":10}`, map[string]int{"video.mp4": 32})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	_, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1<<20, 600_000)
	var limit *downloader.DurationLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("want DurationLimitError, got %v", err)
	}
	if fake.count(t) != 1 {
		t.Fatalf("the download should not start, extractor ran %d times", fake.count(t))
	}
}

func TestDownloadAcceptsLongDurationWithoutCap(t *testing.T) {
	fake := fakeScript(t, `{"title":"長片","duration":691201,"filesize":32}`, map[string]int{"video.mp4": 32})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	result, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1<<20, 0)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.DurationMS != 691201*1000 {
		t.Fatalf("duration = %dms, want >7 days", result.DurationMS)
	}
	if fake.count(t) != 2 {
		t.Fatalf("extractor ran %d times, want metadata and download", fake.count(t))
	}
}

// TestDownloadStoresLargestVideo checks the resulting file and the caps passed
// to the download pass.
func TestDownloadStoresLargestVideo(t *testing.T) {
	fake := fakeScript(t, `{"title":"  一支  影片 ","duration":12.5}`, map[string]int{
		"small.webm": 4, "video.mp4": 64, "video.mp4.part": 4096,
	})
	directory := t.TempDir()
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	result, err := fetcher.Download(context.Background(), origin(t), directory, 1000, 600_000)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.Title != "一支 影片" {
		t.Fatalf("want a collapsed title, got %q", result.Title)
	}
	if result.DurationMS != 12_500 {
		t.Fatalf("want 12500ms, got %d", result.DurationMS)
	}
	if filepath.Base(result.Path) != "video.mp4" {
		t.Fatalf("want the biggest video file, got %q", result.Path)
	}
	if value := valueOf(fake.args(t, 2), "--max-filesize"); value != "1000" {
		t.Fatalf("want --max-filesize 1000, got %q", value)
	}
}

// TestDownloadPrefersAnMP4BothPasses checks the metadata pass and the download
// ask for the same H.264/AAC-first selection merged into an MP4, so the size
// limit is applied to the file that is actually fetched.
func TestDownloadPrefersAnMP4BothPasses(t *testing.T) {
	fake := fakeScript(t, `{"title":"影片","duration":3}`, map[string]int{"video.mp4": 16})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	if _, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1000, 0); err != nil {
		t.Fatalf("Download: %v", err)
	}
	for invocation := 1; invocation <= 2; invocation++ {
		args := fake.args(t, invocation)
		for option, want := range map[string]string{
			"--format":              "bv*+ba/b/bv*",
			"--format-sort":         "vcodec:h264,res:1080,acodec:aac",
			"--merge-output-format": "mp4/mkv",
		} {
			if got := valueOf(args, option); got != want {
				t.Fatalf("invocation %d: %s = %q, want %q (args %v)", invocation, option, got, want, args)
			}
		}
	}
	if !contains(fake.args(t, 1), "--skip-download") {
		t.Fatalf("the first pass must only read metadata")
	}
}

func TestDownloadAtResolutionAppliesQualityToBothPasses(t *testing.T) {
	for _, tc := range []struct {
		resolution downloader.DownloadResolution
		metadata   string
		sort       string
	}{
		{downloader.HighestResolution, `{"width":3840,"height":2160}`, "res"},
		{"2160p", `{"width":3840,"height":2160}`, "res:2160"},
		{"1440p", `{"width":2560,"height":1440}`, "res:1440"},
		{"1080p", `{"width":1920,"height":1080}`, "res:1080"},
		{"720p", `{"width":720,"height":1280}`, "res:720"},
		{"480p", `{"title":"影片"}`, "res:480"},
		{"360p", `{"width":640,"height":360}`, "res:360"},
	} {
		t.Run(string(tc.resolution), func(t *testing.T) {
			fake := fakeScript(t, tc.metadata, map[string]int{"video.mp4": 16})
			fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
			if _, err := fetcher.DownloadAtResolution(context.Background(), origin(t), t.TempDir(), 1000, 0, tc.resolution); err != nil {
				t.Fatal(err)
			}
			for pass := 1; pass <= 2; pass++ {
				args := fake.args(t, pass)
				if got := valueOf(args, "--format-sort"); got != tc.sort+",vcodec:h264,acodec:aac" ||
					!contains(args, "--format-sort-force") || valueOf(args, "--format") != "bv*+ba/bv*" {
					t.Fatalf("pass %d did not prioritize the chosen resolution: %v", pass, args)
				}
			}
		})
	}
}

func TestSourceResolutionsUsesConfirmedVideoDimensions(t *testing.T) {
	for _, test := range []struct {
		name, metadata string
		want           []int
	}{
		{"formats", `{"formats":[
			{"format_id":"small","width":1138,"height":640,"vcodec":"vp9"},
			{"format_id":"high","width":1920,"height":1080,"vcodec":"avc1"},
			{"format_id":"vertical","width":720,"height":1280,"vcodec":"avc1"},
			{"format_id":"alternative","width":1280,"height":720,"vcodec":"vp9"},
			{"format_id":"audio","width":200,"height":200,"vcodec":"none","acodec":"mp4a"},
			{"format_id":"storyboard","ext":"mhtml","width":160,"height":90},
			{"format_id":"drm","width":3840,"height":2160,"has_drm":true},
			{"format_id":"unknown","width":1920,"vcodec":"avc1"}
		]}`, []int{1080, 720, 640}},
		{"single file", `{"width":640,"height":1138}`, []int{640}},
		{"unknown", `{"title":"影片","width":1920}`, []int{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := fakeScript(t, test.metadata, nil)
			fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
			got, err := fetcher.SourceResolutions(context.Background(), origin(t))
			if err != nil || got == nil || !slices.Equal(got, test.want) {
				t.Fatalf("SourceResolutions: %v, %v; want %v", got, err, test.want)
			}
			if fake.count(t) != 1 || !contains(fake.args(t, 1), "--skip-download") ||
				!contains(fake.args(t, 1), "--no-playlist") || !contains(fake.args(t, 1), "--proxy") {
				t.Fatal("preview should run only a guarded metadata lookup")
			}
		})
	}
}

func TestDownloadAtShortEdgeUsesTheExactFormat(t *testing.T) {
	metadata := `{"width":720,"height":1280,"format_id":"vertical","formats":[
		{"format_id":"small","width":1138,"height":640,"vcodec":"vp9","acodec":"opus"},
		{"format_id":"vertical","width":720,"height":1280,"vcodec":"avc1","acodec":"none"},
		{"format_id":"audio","vcodec":"none","acodec":"mp4a"}
	]}`
	fake := fakeScript(t, metadata, map[string]int{"video.mp4": 16})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	target := origin(t)
	if _, err := fetcher.DownloadAtShortEdge(context.Background(), target, t.TempDir(), 1000, 0, 720); err != nil {
		t.Fatal(err)
	}
	for _, pass := range []int{2, 3} {
		if got := valueOf(fake.args(t, pass), "--format"); got != `bv*[format_id="vertical"]+ba` {
			t.Fatalf("pass %d selected %q instead of the exact format and its audio", pass, got)
		}
	}
	_, err := fetcher.DownloadAtShortEdge(context.Background(), target, t.TempDir(), 1000, 0, 700)
	if err == nil || err.Error() != downloader.ExactResolutionUnavailableMessage || fake.count(t) != 4 {
		t.Fatalf("missing 700p should stop after reading metadata, got %v after %d invocations", err, fake.count(t))
	}
}

func TestDownloadAtShortEdgeWithIncompleteAudioMetadata(t *testing.T) {
	for _, tt := range []struct {
		name, audio, suffix string
	}{
		{"omitted codec", `,{"format_id":"audio","vcodec":"none"}`, "+ba"},
		{"null codec", `,{"format_id":"audio","vcodec":"none","acodec":null}`, "+ba"},
		{"no audio", "", ""},
		{"explicitly silent", `,{"format_id":"empty","vcodec":"none","acodec":"none"}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, edge := range []int{270, 360, 720} {
				t.Run(strconv.Itoa(edge), func(t *testing.T) {
					size := `"width":1280,"height":` + strconv.Itoa(edge)
					metadata := `{` + size + `,"formats":[{"format_id":"stream","vcodec":"avc1","acodec":"none",` + size + `}` + tt.audio + `]}`
					fake := fakeScript(t, metadata, map[string]int{"video.mp4": 16})
					fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
					if _, err := fetcher.DownloadAtShortEdge(t.Context(), origin(t), t.TempDir(), 1000, 0, edge); err != nil {
						t.Fatal(err)
					}
					for _, pass := range []int{2, 3} {
						if got, want := valueOf(fake.args(t, pass), "--format"), `bv*[format_id="stream"]`+tt.suffix; got != want {
							t.Fatalf("pass %d selected %q, want %q", pass, got, want)
						}
					}
				})
			}
		})
	}
}

func TestDownloadAtShortEdgeTriesAnotherFormatAtTheSameResolution(t *testing.T) {
	const metadata = `{"width":1280,"height":720,"formats":[
		{"format_id":"alternate","width":1280,"height":720,"vcodec":"avc1","acodec":"mp4a"},
		{"format_id":"preferred","width":1280,"height":720,"vcodec":"vp9","acodec":"opus"},
		{"format_id":"lower","width":640,"height":360,"vcodec":"avc1","acodec":"mp4a"}
	]}`
	for _, tt := range []struct {
		name, diagnosis string
		failAt, calls   int
	}{
		{"format lookup", "Requested format is not available", 2, 4},
		{"format transfer", "Requested format is not available", 3, 5},
		{"network failure", "HTTP Error 403: Forbidden", 3, 3},
		{"blocked format lookup", "HTTP Error 403: Forbidden; no video formats found", 2, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakeScript(t, metadata, map[string]int{"video.mp4": 16})
			script, err := os.ReadFile(fake.script)
			if err != nil {
				t.Fatal(err)
			}
			reject := "if [ \"$COUNT\" = " + strconv.Itoa(tt.failAt) + " ]; then echo '" + tt.diagnosis + "' >&2; exit 1; fi\n"
			body := strings.Replace(string(script), `case " $* " in`, reject+`case " $* " in`, 1)
			if err := os.WriteFile(fake.script, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
			_, err = fetcher.DownloadAtShortEdge(t.Context(), origin(t), t.TempDir(), 1000, 0, 720)
			if fake.count(t) != tt.calls {
				t.Fatalf("calls = %d, want %d (%v)", fake.count(t), tt.calls, err)
			}
			if tt.calls == tt.failAt {
				if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
					t.Fatalf("want HTTP 403, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, pass := range []int{tt.calls - 1, tt.calls} {
				if got := valueOf(fake.args(t, pass), "--format"); got != `bv*[format_id="alternate"]` {
					t.Fatalf("pass %d used %q, want same-resolution alternate", pass, got)
				}
			}
		})
	}
}

func TestDownloadAtResolutionRejectsAboveCapWithoutDownloading(t *testing.T) {
	fake := fakeScript(t, `{"width":1080,"height":1920}`, map[string]int{"video.mp4": 16})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	_, err := fetcher.DownloadAtResolution(context.Background(), origin(t), t.TempDir(), 1000, 0, "720p")
	if err == nil || err.Error() != downloader.ResolutionUnavailableMessage {
		t.Fatalf("expected unavailable resolution error, got %v", err)
	}
	if fake.count(t) != 1 {
		t.Fatal("a known version above the cap must be rejected before transferring media")
	}
}

func TestDownloadProbesAnIncompleteFormatThatCanBeatKnownResolution(t *testing.T) {
	fake := fakeScript(t, `{
		"title":"影片","width":854,"height":480,"format_id":"known",
		"formats":[
			{"format_id":"known","width":854,"height":480,"vcodec":"avc1","acodec":"mp4a"},
			{"format_id":"unknown","width":1280,"vcodec":"avc1","acodec":"mp4a"}
		]}`, map[string]int{"video.mp4": 16})
	fetcher := &downloader.Fetcher{
		Guard: allowLoopback(), Binary: fake.script,
		ProbeDimensions: func(_ context.Context, _ string) (int, int, error) {
			if selection := valueOf(fake.args(t, fake.count(t)), "--format"); selection == `bv*[format_id="unknown"]` {
				return 1280, 720, nil
			}
			return 854, 480, nil
		},
	}
	result, err := fetcher.DownloadAtResolution(context.Background(), origin(t), t.TempDir(), 1000, 0, "720p")
	if err != nil {
		t.Fatal(err)
	}
	if got := valueOf(fake.args(t, fake.count(t)), "--format"); got != `bv*[format_id="unknown"]` || result == nil {
		t.Fatalf("the probed 720p variant should win over the known 480p variant: %s", got)
	}
}

func TestDownloadUsesMuxedAudioWhenHighestVideoHasNoAudio(t *testing.T) {
	fake := fakeScript(t, `{
		"title":"影片","format_id":"137","width":1920,"height":1080,"acodec":"none",
		"formats":[
			{"format_id":"22","width":1280,"height":720,"vcodec":"avc1","acodec":"mp4a"},
			{"format_id":"137","width":1920,"height":1080,"vcodec":"avc1","acodec":"none"}
		]}`, map[string]int{"video.mkv": 16})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	if _, err := fetcher.DownloadAtResolution(context.Background(), origin(t), t.TempDir(), 1000, 0, downloader.HighestResolution); err != nil {
		t.Fatal(err)
	}
	for pass := 2; pass <= 3; pass++ {
		args := fake.args(t, pass)
		if valueOf(args, "--format") != `bv*[format_id="137"]+b` ||
			!contains(args, "--video-multistreams") ||
			valueOf(args, "--compat-options") != "no-direct-merge" ||
			valueOf(args, "--postprocessor-args") != "Merger+ffmpeg_o:-map -1:v:0" {
			t.Fatalf("pass %d does not combine highest video with source audio: %v", pass, args)
		}
	}
}

func TestDownloadPrefersKnownResolutionOverIncompleteTie(t *testing.T) {
	fake := fakeScript(t, `{
		"title":"影片","format_id":"partial","width":720,
		"formats":[
			{"format_id":"known","width":1280,"height":720,"vcodec":"vp9","acodec":"opus"},
			{"format_id":"partial","width":720,"vcodec":"avc1","acodec":"mp4a"}
		]}`, map[string]int{"video.mp4": 16})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	if _, err := fetcher.DownloadAtResolution(context.Background(), origin(t), t.TempDir(), 1000, 0, "720p"); err != nil {
		t.Fatal(err)
	}
	if got := valueOf(fake.args(t, fake.count(t)), "--format"); got != `bv*[format_id="known"]` {
		t.Fatalf("known 720p should beat a short edge of at most 720p, got %q", got)
	}
}

func TestDownloadStopsProbingWhenBackgroundJobIsCancelled(t *testing.T) {
	fake := fakeScript(t, `{"title":"影片","formats":[
		{"format_id":"known","width":640,"height":360,"vcodec":"avc1","acodec":"mp4a"},
		{"format_id":"partial","width":1280,"vcodec":"avc1","acodec":"mp4a"}
	]}`, map[string]int{"video.mp4": 16})
	cancelled := errors.New("cancelled by job")
	fetcher := &downloader.Fetcher{
		Guard: allowLoopback(), Binary: fake.script,
		Check: func(context.Context) error {
			if fake.count(t) >= 3 {
				return cancelled
			}
			return nil
		},
		ProbeDimensions: func(context.Context, string) (int, int, error) {
			t.Fatal("cancelled job must stop before probing or downloading another format")
			return 0, 0, nil
		},
	}
	_, err := fetcher.DownloadAtResolution(context.Background(), origin(t), t.TempDir(), 1000, 0, "720p")
	if !errors.Is(err, cancelled) || fake.count(t) != 3 {
		t.Fatalf("download continued after cancellation: %v, calls=%d", err, fake.count(t))
	}
}

// TestDownloadFallsBackToGenericTitle matches the Python default title.
func TestDownloadFallsBackToGenericTitle(t *testing.T) {
	fake := fakeScript(t, `{"duration":1}`, map[string]int{"video.mp4": 8})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	result, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1000, 0)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if result.Title != "網路影片" {
		t.Fatalf("want 網路影片, got %q", result.Title)
	}
}

// TestDownloadChecksSizeOnDisk catches a download that reported a small size and
// wrote a large file.
func TestDownloadChecksSizeOnDisk(t *testing.T) {
	fake := fakeScript(t, `{"title":"謊報","duration":1,"filesize":1}`, map[string]int{"video.mp4": 64})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	_, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 10, 0)
	var limit *downloader.SizeLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("want SizeLimitError, got %v", err)
	}
}

// TestDownloadWithoutPlayableFile reports the message for an audio-only result.
func TestDownloadWithoutPlayableFile(t *testing.T) {
	fake := fakeScript(t, `{"title":"音訊","duration":1}`, map[string]int{"audio.m4a": 64})
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: fake.script}
	_, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1000, 0)
	if !errors.Is(err, downloader.ErrNoPlayableFile) {
		t.Fatalf("want ErrNoPlayableFile, got %v", err)
	}
}

// TestDownloadWithoutExtractor reports the same message the playlist path does.
func TestDownloadWithoutExtractor(t *testing.T) {
	fetcher := &downloader.Fetcher{Guard: allowLoopback(), Binary: filepath.Join(t.TempDir(), "absent")}
	_, err := fetcher.Download(context.Background(), origin(t), t.TempDir(), 1000, 0)
	if !errors.Is(err, downloader.ErrMissingYtDlp) {
		t.Fatalf("want ErrMissingYtDlp, got %v", err)
	}
}

// TestDownloadRefusesBlockedTarget checks the guard runs before the extractor
// does, so a private URL never reaches it.
func TestDownloadRefusesBlockedTarget(t *testing.T) {
	fake := fakeScript(t, `{"title":"不該執行"}`, nil)
	fetcher := &downloader.Fetcher{Guard: downloader.NewGuard(), Binary: fake.script}
	_, err := fetcher.Download(context.Background(), "http://169.254.169.254/latest/meta-data/", t.TempDir(), 1000, 0)
	if !downloader.IsBlocked(err) {
		t.Fatalf("want a blocked error, got %v", err)
	}
	if fake.count(t) != 0 {
		t.Fatalf("the extractor ran %d times", fake.count(t))
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// valueOf returns the argument after flag.
func valueOf(values []string, flag string) string {
	for index, value := range values {
		if value == flag && index+1 < len(values) {
			return values[index+1]
		}
	}
	return ""
}

func TestYouTubeVerificationMessage(t *testing.T) {
	for _, tt := range []struct {
		message      string
		verification bool
	}{
		{"ERROR: [youtube] id: Sign in to confirm you’re not a bot.", true},
		{"ERROR: [youtube] id: Sign in to confirm you're not a bot.", true},
		{"ERROR: [youtube:tab] Sign in to confirm you are not a bot", true},
		{"ERROR: [youtube] Sign in to confirm your age.", false},
		{"ERROR: [youtube] Private video. Sign in", false},
		{"ERROR: [other] Sign in to confirm you are not a bot", false},
	} {
		f := &downloader.Fetcher{Guard: allowLoopback(), Binary: failingScript(t, tt.message)}
		_, err := f.SourceResolutions(t.Context(), origin(t))
		if err == nil || errors.Is(err, downloader.ErrYouTubeVerification) != tt.verification {
			t.Errorf("lookup %q: %v", tt.message, err)
		}
		_, err = f.Playlist(t.Context(), origin(t))
		if err == nil || errors.Is(err, downloader.ErrYouTubeVerification) != tt.verification {
			t.Errorf("playlist %q: %v", tt.message, err)
		}
	}
}
