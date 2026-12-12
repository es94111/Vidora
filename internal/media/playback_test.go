package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// mp4Payload is what the fake encoder writes: an ISO BMFF "ftyp" header in
// printf octal escapes, and mp4Header is the same bytes as Go reads them.
const (
	mp4Payload = "\\000\\000\\000\\030ftypisom"
	mp4Header  = "\x00\x00\x00\x18ftypisom"
)

// fakeEncoder writes a fixed prefix to its last argument, which is how the real
// ffmpeg is invoked: the output path always comes last.
func fakeEncoder(t *testing.T, directory, name string, payload string, exitCode int) string {
	t.Helper()
	path := filepath.Join(directory, name)
	script := "#!/bin/sh\nfor last; do :; done\nprintf '" + payload + "' > \"$last\"\nexit " + itoa(int64(exitCode)) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake encoder: %v", err)
	}
	return path
}

// scriptedEncoder is a fake ffmpeg that appends its arguments to a log, runs
// body, and writes an MP4 header to its last argument when body did not exit.
func scriptedEncoder(t *testing.T, body string) (binary, logPath string) {
	t.Helper()
	directory := t.TempDir()
	logPath = filepath.Join(directory, "calls.log")
	binary = filepath.Join(directory, "ffmpeg")
	script := "#!/bin/sh\nfor last; do :; done\necho \"$*\" >> '" + logPath + "'\n" + body +
		"\nprintf '" + mp4Payload + "' > \"$last\"\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake encoder: %v", err)
	}
	return binary, logPath
}

// encoderCalls returns one line per fake encoder run.
func encoderCalls(t *testing.T, logPath string) []string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read encoder log: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// stubProbe makes the cache see every original as info, or fail with err.
func stubProbe(cache *PlaybackCache, info SourceInfo, err error) {
	cache.SetProbe(func(context.Context, string) (SourceInfo, error) { return info, err })
}

func seedObject(t *testing.T, storage Storage, key string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source.bin")
	writeFile(t, source, "original-bytes")
	if _, err := storage.Save(key, source, "video/mp4"); err != nil {
		t.Fatalf("seed %s: %v", key, err)
	}
}

func waitForState(t *testing.T, describe func() DerivedStatus) DerivedStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status := describe()
		if status.State != StatePreparing && status.State != StateBusy {
			return status
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("artifact never settled")
	return DerivedStatus{}
}

func TestDerivedIDIsStableAndScoped(t *testing.T) {
	base := derivedID(PlaybackProfile, "local:/media", "video-1/a.mp4", 3)
	if base != derivedID(PlaybackProfile, "local:/media", "video-1/a.mp4", 3) {
		t.Fatalf("derivedID is not deterministic")
	}
	if len(base) != 64 {
		t.Fatalf("derivedID length = %d", len(base))
	}
	variants := []string{
		derivedID(StoryboardProfile, "local:/media", "video-1/a.mp4", 3),
		derivedID(PlaybackProfile, "local:/other", "video-1/a.mp4", 3),
		derivedID(PlaybackProfile, "local:/media", "video-1/b.mp4", 3),
		derivedID(PlaybackProfile, "local:/media", "video-1/a.mp4", 4),
	}
	for _, variant := range variants {
		if variant == base {
			t.Fatalf("derivedID ignored part of its input")
		}
	}
}

func TestPlaybackDescribeStates(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	root := t.TempDir()
	cache := NewPlaybackCache(storage, root)
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0), nil
	})
	stubProbe(cache, SourceInfo{}, errors.New("no ffprobe"))

	status := cache.Describe("video-1/a.mp4", 1, false)
	if status.State != StateIdle || status.MimeType != PlaybackMimeType {
		t.Fatalf("status = %+v", status)
	}

	status = cache.Describe("video-1/a.mp4", 1, true)
	if status.State != StatePreparing {
		t.Fatalf("prepare status = %+v", status)
	}
	// A second prepare while the first runs must not queue a second encode.
	if again := cache.Describe("video-1/a.mp4", 1, true); again.State != StatePreparing {
		t.Fatalf("second prepare = %+v", again)
	}

	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v", settled)
	}
	path := filepath.Join(root, settled.SourceID+PlaybackExtension)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("artifact missing: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != mp4Header {
		t.Fatalf("artifact content = %q, %v", content, err)
	}
}

func TestPlaybackFailureKeepsTheErrorForFiveMinutes(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", "garbage", 1), nil
	})
	stubProbe(cache, SourceInfo{}, errors.New("no ffprobe"))
	clock := time.Unix(1_700_000_000, 0)
	cache.now = func() time.Time { return clock }

	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StatePreparing {
		t.Fatalf("status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, false)
	})
	if settled.State != StateFailed {
		t.Fatalf("settled = %+v", settled)
	}
	if _, err := cache.Ensure("video-1/a.mp4", 1); err == nil {
		t.Fatalf("Ensure should fail after a failed encode")
	}
	// Inside the retry window the state stays failed.
	if status := cache.Describe("video-1/a.mp4", 1, true); status.State != StateFailed {
		t.Fatalf("retry window status = %+v", status)
	}
}

// A pending encode that fails must not leave Ensure spinning on a frozen
// injectable clock; the wait has to notice the recorded failure.
func TestEnsureDoesNotHangWhenThePendingEncodeFails(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) { return "/usr/bin/true", nil })
	clock := time.Unix(1_700_000_000, 0)
	cache.now = func() time.Time { return clock }

	sourceID := derivedID(PlaybackProfile, namespaceOf(cache.originals), "video-1/a.mp4", 1)
	cache.state.mu.Lock()
	cache.state.pending[sourceID] = true
	cache.state.recordFailureLocked(sourceID, "encoding_failed", clock)
	cache.state.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := cache.Ensure("video-1/a.mp4", 1)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("Ensure should report the failed encode")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("Ensure hung waiting for a failed encode")
	}
}

func TestPlaybackReportsMissingEncoder(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) { return "", os.ErrNotExist })

	status := cache.Describe("video-1/a.mp4", 1, true)
	if status.State != StateIdle || status.Error != "伺服器缺少影片轉檔工具。" {
		t.Fatalf("status = %+v", status)
	}
	if _, err := cache.Ensure("video-1/a.mp4", 1); err == nil {
		t.Fatalf("Ensure should report the missing encoder")
	}
}

func TestPlaybackEnsureProducesArtifact(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", mp4Payload, 0), nil
	})
	stubProbe(cache, SourceInfo{}, errors.New("no ffprobe"))
	path, err := cache.Ensure("video-1/a.mp4", 7)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := ValidateMP4(path); err != nil {
		t.Fatalf("validate: %v", err)
	}
	// A second Ensure reuses the artifact instead of re-encoding.
	if again, err := cache.Ensure("video-1/a.mp4", 7); err != nil || again != path {
		t.Fatalf("second ensure = %q, %v", again, err)
	}
}

func TestValidateMP4RejectsNonMP4(t *testing.T) {
	directory := t.TempDir()
	good := filepath.Join(directory, "good.mp4")
	writeFile(t, good, mp4Header+"....")
	if err := ValidateMP4(good); err != nil {
		t.Fatalf("good = %v", err)
	}
	for name, content := range map[string]string{
		"empty.mp4":  "",
		"short.mp4":  "\x00\x00\x00\x18ft",
		"webm.mp4":   "\x1aE\xdf\xa3....webm",
		"wrong.mp4":  "not an mp4 at all",
		"moved.mp4":  "\x00\x00\x00\x18xxxxftyp",
		"header.mp4": "ftypisom",
	} {
		path := filepath.Join(directory, name)
		writeFile(t, path, content)
		if err := ValidateMP4(path); err == nil {
			t.Errorf("%s should not validate", name)
		}
	}
	if err := ValidateMP4(filepath.Join(directory, "missing.mp4")); err == nil {
		t.Fatalf("missing file should not validate")
	}
}

// ageFile backdates a file's modification time.
func ageFile(t *testing.T, path string, age time.Duration) {
	t.Helper()
	old := time.Now().Add(-age)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

// TestPlaybackRemoveOrphansKeepsCurrentPendingAndYoungCopies replaces the old
// age/byte pruning: a copy stays while its source is current, and only an
// orphan that is old enough and not being written goes.
func TestPlaybackRemoveOrphansKeepsCurrentPendingAndYoungCopies(t *testing.T) {
	storage, _ := newTestStorage(t)
	root := t.TempDir()
	cache := NewPlaybackCache(storage, root)
	defer cache.Close()
	current := strings.Repeat("a", 64)
	orphan := strings.Repeat("b", 64)
	young := strings.Repeat("c", 64)
	busy := strings.Repeat("d", 64)
	for _, name := range []string{current, orphan, young, busy} {
		writeFile(t, filepath.Join(root, name+PlaybackExtension), mp4Header)
	}
	for _, name := range []string{current, orphan, busy} {
		ageFile(t, filepath.Join(root, name+PlaybackExtension), 30*24*time.Hour)
	}
	cache.state.mu.Lock()
	cache.state.pending[busy] = true
	cache.state.mu.Unlock()

	if removed, _ := cache.RemoveOrphans(map[string]bool{current: true}, time.Hour); removed != 1 {
		t.Fatalf("removed = %d, want only the orphan", removed)
	}
	if _, err := os.Stat(filepath.Join(root, orphan+PlaybackExtension)); !os.IsNotExist(err) {
		t.Fatalf("orphan survived: %v", err)
	}
	for _, name := range []string{current, young, busy} {
		if _, err := os.Stat(filepath.Join(root, name+PlaybackExtension)); err != nil {
			t.Fatalf("%s was removed: %v", name[:1], err)
		}
	}
}

func TestPlaybackRemoveLegacyDropsWebMCopies(t *testing.T) {
	storage, _ := newTestStorage(t)
	root := t.TempDir()
	cache := NewPlaybackCache(storage, root)
	defer cache.Close()
	legacy := filepath.Join(root, strings.Repeat("e", 64)+".webm")
	kept := filepath.Join(root, strings.Repeat("f", 64)+PlaybackExtension)
	writeFile(t, legacy, "\x1aE\xdf\xa3webm")
	writeFile(t, kept, mp4Header)
	if removed := cache.RemoveLegacy(); removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy WebM survived: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("MP4 copy was removed: %v", err)
	}
}

func TestPlanPlaybackCopiesWhatMP4Holds(t *testing.T) {
	cases := []struct {
		name string
		info SourceInfo
		want playbackPlan
	}{
		{"H.264 MKV with AAC", SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "aac", Height: 1080}, playbackPlan{copyVideo: true, copyAudio: true}},
		{"4K H.264 keeps its resolution", SourceInfo{VideoCodec: "h264", PixFmt: "yuvj420p", AudioCodec: "aac", Height: 2160}, playbackPlan{copyVideo: true, copyAudio: true}},
		{"H.264 with Opus", SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "opus"}, playbackPlan{copyVideo: true}},
		{"H.264 without audio", SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p"}, playbackPlan{copyVideo: true}},
		{"10-bit H.264", SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p10le", AudioCodec: "aac"}, playbackPlan{copyAudio: true}},
		{"VP9 WebM", SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus"}, playbackPlan{}},
		{"AV1", SourceInfo{VideoCodec: "av1", PixFmt: "yuv420p", AudioCodec: "opus"}, playbackPlan{}},
		{"HEVC MOV with AC-3", SourceInfo{VideoCodec: "hevc", PixFmt: "yuv420p", AudioCodec: "ac3"}, playbackPlan{}},
	}
	for _, testCase := range cases {
		if got := planPlayback(testCase.info, true); got != testCase.want {
			t.Errorf("%s: plan = %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
	h264 := SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "aac"}
	if got := planPlayback(h264, false); got != (playbackPlan{}) {
		t.Errorf("an unreadable source must be fully encoded, got %+v", got)
	}
}

// TestPlaybackArgs pins the two recipes: a remux copies streams, an encode
// uses x264 veryfast capped at 1080p; both write a faststart MP4 last.
func TestPlaybackArgs(t *testing.T) {
	has := func(args []string, sequence ...string) bool {
		for index := 0; index+len(sequence) <= len(args); index++ {
			if reflect.DeepEqual(args[index:index+len(sequence)], sequence) {
				return true
			}
		}
		return false
	}
	remux := playbackArgs("in", "out.mp4", playbackPlan{copyVideo: true, copyAudio: true}, false)
	encode := playbackArgs("in", "out.mp4", playbackPlan{}, true)
	for name, args := range map[string][]string{"remux": remux, "encode": encode} {
		if args[len(args)-1] != "out.mp4" {
			t.Errorf("%s: the output path must come last: %v", name, args)
		}
		for _, sequence := range [][]string{
			{"-map", "0:V:0", "-map", "0:a:0?", "-sn", "-dn"},
			{"-movflags", "+faststart"},
			{"-progress", "pipe:1", "-nostats"},
			{"-f", "mp4"},
			{"-protocol_whitelist", "file,pipe"},
		} {
			if !has(args, sequence...) {
				t.Errorf("%s: missing %v in %v", name, sequence, args)
			}
		}
	}
	if !has(remux, "-c:v", "copy", "-tag:v", "avc1") || !has(remux, "-c:a", "copy") || has(remux, "-threads") {
		t.Errorf("remux args = %v", remux)
	}
	if !has(encode, "-c:v", "libx264", "-preset", "veryfast", "-crf", "23") || !has(encode, "-vf", playbackScale) ||
		!has(encode, "-c:a", "aac", "-b:a", "160k", "-ac", "2") || !has(encode, "-threads", "2") {
		t.Errorf("encode args = %v", encode)
	}
	if !strings.Contains(playbackScale, "min(1080,ih)") || !strings.Contains(playbackScale, "min(1080,iw)") {
		t.Errorf("scale = %q, want the shorter side capped at 1080", playbackScale)
	}
}

func TestEncodeProgress(t *testing.T) {
	cases := []struct {
		line     string
		duration float64
		want     int
		ok       bool
	}{
		{"out_time_us=30000000", 60, 50, true},
		{"out_time_ms=15000000", 60, 25, true},
		{"out_time_us=90000000", 60, 99, true},
		{"out_time_us=N/A", 60, 0, false},
		{"out_time_us=30000000", 0, 0, false},
		{"frame=12", 60, 0, false},
		{"progress=end", 60, 0, false},
	}
	for _, testCase := range cases {
		got, ok := encodeProgress(testCase.line, testCase.duration)
		if got != testCase.want || ok != testCase.ok {
			t.Errorf("encodeProgress(%q, %v) = %d, %v", testCase.line, testCase.duration, got, ok)
		}
	}
}

func TestSourceInfoReport(t *testing.T) {
	report := []byte(`{"streams":[` +
		`{"codec_type":"video","codec_name":"mjpeg","pix_fmt":"yuvj420p","width":300,"height":300,"disposition":{"attached_pic":1}},` +
		`{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p","width":1920,"height":1080,"disposition":{"attached_pic":0}},` +
		`{"codec_type":"audio","codec_name":"opus","disposition":{"attached_pic":0}},` +
		`{"codec_type":"audio","codec_name":"aac","disposition":{"attached_pic":0}}],` +
		`"format":{"format_name":"matroska,webm","duration":"61.500000"}}`)
	info, err := sourceInfoReport(report)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	want := SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "opus", Width: 1920, Height: 1080, Duration: 61.5}
	if info != want {
		t.Fatalf("info = %+v, want %+v", info, want)
	}
	direct, err := sourceInfoReport(probeJSON("isom", h264Stream, aacStream))
	if err != nil || !direct.Direct {
		t.Fatalf("an H.264/AAC MP4 must be reported as direct: %+v, %v", direct, err)
	}
	if _, err := sourceInfoReport([]byte(`{"streams":[` + aacStream + `],"format":{}}`)); err == nil {
		t.Fatalf("a source without video must be reported as unreadable")
	}
}

// TestPlaybackFallsBackToAFullEncode retries a failed remux as an encode.
func TestPlaybackFallsBackToAFullEncode(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mkv")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	binary, calls := scriptedEncoder(t, `case "$*" in *"-c:v copy"*) exit 1;; esac`)
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "aac", Duration: 10}, nil)

	path, err := cache.Ensure("video-1/a.mkv", 1)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := ValidateMP4(path); err != nil {
		t.Fatalf("validate: %v", err)
	}
	runs := encoderCalls(t, calls)
	if len(runs) != 2 || !strings.Contains(runs[0], "-c:v copy") || !strings.Contains(runs[1], "-c:v libx264") {
		t.Fatalf("runs = %q, want a remux then a full encode", runs)
	}
}

// TestPlaybackReportsEncodeProgress surfaces ffmpeg's -progress output on the
// preparing status.
func TestPlaybackReportsEncodeProgress(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.webm")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	gate := filepath.Join(t.TempDir(), "finish")
	binary, _ := scriptedEncoder(t, "echo out_time_us=30000000\nwhile [ ! -f '"+gate+"' ]; do sleep 0.02; done")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p", AudioCodec: "opus", Duration: 60}, nil)

	if status := cache.Describe("video-1/a.webm", 1, true); status.State != StatePreparing {
		t.Fatalf("prepare status = %+v", status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status := cache.Describe("video-1/a.webm", 1, false)
		if status.State == StatePreparing && status.Progress == 50 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("progress never reached 50%%: %+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	writeFile(t, gate, "")
	settled := waitForState(t, func() DerivedStatus { return cache.Describe("video-1/a.webm", 1, false) })
	if settled.State != StateReady || settled.Progress != 0 {
		t.Fatalf("settled = %+v", settled)
	}
}

// TestPlaybackMarksAnUnprobedMP4AsDirect skips the copy of an original that
// already plays as it is, once the record was marked.
func TestPlaybackMarksAnUnprobedMP4AsDirect(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	seedObject(t, storage, "video-1/b.mkv")
	seedObject(t, storage, "video-1/c.mp4")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	binary, calls := scriptedEncoder(t, "")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "h264", PixFmt: "yuv420p", AudioCodec: "aac", Direct: true}, nil)
	marked := []string{}
	cache.OnDirectSource = func(key string) (bool, error) {
		marked = append(marked, key)
		return key != "video-1/c.mp4", nil
	}

	if _, err := cache.Ensure("video-1/a.mp4", 1); err == nil {
		t.Fatalf("a directly playable original must get no copy")
	}
	if status := cache.Describe("video-1/a.mp4", 1, false); status.State != StateIdle {
		t.Fatalf("direct status = %+v, want idle", status)
	}
	if runs := encoderCalls(t, calls); len(runs) != 0 {
		t.Fatalf("the encoder ran for a direct original: %q", runs)
	}
	// An MKV is never direct, and a key no video points at still gets a copy.
	for _, key := range []string{"video-1/b.mkv", "video-1/c.mp4"} {
		if _, err := cache.Ensure(key, 1); err != nil {
			t.Fatalf("ensure %s: %v", key, err)
		}
	}
	if strings.Join(marked, ",") != "video-1/a.mp4,video-1/c.mp4" {
		t.Fatalf("marked = %v", marked)
	}
	if runs := encoderCalls(t, calls); len(runs) != 2 {
		t.Fatalf("runs = %q, want one per copied original", runs)
	}
}

func TestPlaybackStartBackgroundOnlyWhenIdle(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.webm")
	seedObject(t, storage, "video-1/b.webm")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	gate := filepath.Join(t.TempDir(), "finish")
	binary, calls := scriptedEncoder(t, "while [ ! -f '"+gate+"' ]; do sleep 0.02; done")
	cache.SetFFmpeg(func() (string, error) { return binary, nil })
	stubProbe(cache, SourceInfo{VideoCodec: "vp9", PixFmt: "yuv420p"}, nil)

	if !cache.StartBackground("video-1/a.webm", 1) {
		t.Fatalf("an idle cache must start a background encode")
	}
	if !cache.Busy() {
		t.Fatalf("a running encode must keep the cache busy")
	}
	if cache.StartBackground("video-1/b.webm", 1) {
		t.Fatalf("a second background encode must wait for the first")
	}
	writeFile(t, gate, "")
	if settled := waitForState(t, func() DerivedStatus { return cache.Describe("video-1/a.webm", 1, false) }); settled.State != StateReady {
		t.Fatalf("settled = %+v", settled)
	}
	if cache.StartBackground("video-1/a.webm", 1) {
		t.Fatalf("a ready copy must not be encoded again")
	}
	runs := encoderCalls(t, calls)
	if len(runs) != 1 || !strings.Contains(runs[0], "-threads 2") {
		t.Fatalf("runs = %q, want one encode on two threads", runs)
	}
}

// TestPlaybackEncodesRealFiles runs the real tools when they are installed: an
// H.264 MKV and a VP9 WebM both become faststart H.264/AAC MP4 copies.
func TestPlaybackEncodesRealFiles(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	storage, _ := newTestStorage(t)
	directory := t.TempDir()
	encode := func(name string, codec ...string) {
		path := filepath.Join(directory, name)
		args := []string{"-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=size=64x48:rate=5:duration=1",
			"-f", "lavfi", "-i", "sine=duration=1"}
		args = append(args, codec...)
		args = append(args, "-shortest", path)
		if output, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
			t.Skipf("ffmpeg cannot encode %s: %v\n%s", name, err, output)
		}
		if _, err := storage.Save("video-1/"+name, path, "video/x-matroska"); err != nil {
			t.Fatalf("save %s: %v", name, err)
		}
	}
	encode("h264.mkv", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac")
	encode("vp9.webm", "-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-c:a", "libopus")
	cache := NewPlaybackCache(storage, t.TempDir())
	defer cache.Close()
	for _, name := range []string{"h264.mkv", "vp9.webm"} {
		path, err := cache.Ensure("video-1/"+name, 1)
		if err != nil {
			t.Fatalf("ensure %s: %v", name, err)
		}
		info, err := ProbeSource(context.Background(), path)
		if err != nil {
			t.Fatalf("probe %s copy: %v", name, err)
		}
		if !info.Direct || info.VideoCodec != "h264" || info.AudioCodec != "aac" || info.Width != 64 || info.Height != 48 {
			t.Fatalf("%s copy = %+v, want a directly playable H.264/AAC MP4", name, info)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s copy: %v", name, err)
		}
		moov, mdat := strings.Index(string(content), "moov"), strings.Index(string(content), "mdat")
		if moov < 0 || mdat < 0 || moov > mdat {
			t.Fatalf("%s copy is not faststart: moov at %d, mdat at %d", name, moov, mdat)
		}
	}
}

func TestPlaybackTimeoutScalesWithDuration(t *testing.T) {
	if got := PlaybackTimeout(0); got != 30*time.Minute {
		t.Fatalf("PlaybackTimeout(0) = %s", got)
	}
	if got := PlaybackTimeout(100); got != 30*time.Minute {
		t.Fatalf("PlaybackTimeout(100) = %s", got)
	}
	if got := PlaybackTimeout(3600); got != 4*time.Hour {
		t.Fatalf("PlaybackTimeout(3600) = %s", got)
	}
}

func TestStoryboardDescribeStates(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	root := t.TempDir()
	cache := NewStoryboardCache(storage, root)
	defer cache.Close()
	cache.SetFFmpeg(func() (string, error) {
		return fakeEncoder(t, t.TempDir(), "ffmpeg", "\\377\\330jpeg", 0), nil
	})

	if status := cache.Describe("video-1/a.mp4", 1, 0, true); status.State != StateUnsupported {
		t.Fatalf("zero duration status = %+v", status)
	}
	if status := cache.Describe("video-1/a.mp4", 1, 60, false); status.State != StateIdle {
		t.Fatalf("idle status = %+v", status)
	}
	if status := cache.Describe("video-1/a.mp4", 1, 60, true); status.State != StateBusy {
		t.Fatalf("prepare status = %+v", status)
	}
	settled := waitForState(t, func() DerivedStatus {
		return cache.Describe("video-1/a.mp4", 1, 60, false)
	})
	if settled.State != StateReady {
		t.Fatalf("settled = %+v", settled)
	}
	content, err := os.ReadFile(filepath.Join(root, settled.SourceID+StoryboardExtension))
	if err != nil || string(content) != "\xff\xd8jpeg" {
		t.Fatalf("sprite = %q, %v", content, err)
	}
}

func TestStoryboardEnsureRejectsUnknownDuration(t *testing.T) {
	storage, _ := newTestStorage(t)
	seedObject(t, storage, "video-1/a.mp4")
	cache := NewStoryboardCache(storage, t.TempDir())
	defer cache.Close()
	if _, err := cache.Ensure("video-1/a.mp4", 1, 0); err == nil {
		t.Fatalf("Ensure with no duration should fail")
	}
}

func TestValidateJPEG(t *testing.T) {
	directory := t.TempDir()
	good := filepath.Join(directory, "good.jpg")
	writeFile(t, good, "\xff\xd8rest")
	if err := ValidateJPEG(good); err != nil {
		t.Fatalf("good = %v", err)
	}
	bad := filepath.Join(directory, "bad.jpg")
	writeFile(t, bad, "\x89P")
	if err := ValidateJPEG(bad); err == nil {
		t.Fatalf("PNG header should not validate as JPEG")
	}
}

func TestStoryboardTimeoutFloor(t *testing.T) {
	if got := StoryboardTimeout(10); got != 10*time.Minute {
		t.Fatalf("StoryboardTimeout(10) = %s", got)
	}
	if got := StoryboardTimeout(600); got != 40*time.Minute {
		t.Fatalf("StoryboardTimeout(600) = %s", got)
	}
}

func TestFormatFloat(t *testing.T) {
	cases := map[float64]string{
		1:       "1",
		0.5:     "0.5",
		1.0 / 3: "0.333333",
		0:       "0",
		2.25:    "2.25",
	}
	for value, want := range cases {
		if got := formatFloat(value); got != want {
			t.Errorf("formatFloat(%v) = %q, want %q", value, got, want)
		}
	}
}
