package web

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
)

// playbackOf decodes the "playback" block of a response.
func playbackOf(t *testing.T, body []byte) map[string]any {
	t.Helper()
	payload := map[string]any{}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	playback, ok := payload["playback"].(map[string]any)
	if !ok {
		t.Fatalf("payload has no playback block: %s", body)
	}
	return playback
}

// copyState reports the cache state of a video's MP4 copy without asking for
// one: "idle" means no encode was ever started for it.
func (f *shareServer) copyState(videoID string) string {
	f.t.Helper()
	video, err := f.store.GetVideo(context.Background(), videoID, nil)
	if err != nil {
		f.t.Fatalf("get video: %v", err)
	}
	return f.server.playback.Describe(textOf(video["media_key"]), sourceVersion(video), false).State
}

// TestDirectlyPlayableMediaSkipsTheCopy covers the owner and guest playback
// payloads of an H.264/AAC MP4: the "copy" is the original itself, ready at
// once, and no encode is started — while any other file keeps the on-demand
// MP4 copy path.
func TestDirectlyPlayableMediaSkipsTheCopy(t *testing.T) {
	fixture := newShareServer(t)
	fixture.server.playback.SetFFmpeg(func() (string, error) { return "/bin/false", nil })
	ctx := context.Background()
	cookies := fixture.cookie()

	// The copy cache keys on the stored file, so the direct video gets its own
	// key rather than the one every other seeded video shares.
	direct := fixture.seedVideo()
	directKey := shareTestOwner + "/direct.mp4"
	if _, _, err := fixture.store.ReplaceMedia(ctx, direct, "direct.mp4", directKey, "video/mp4"); err != nil {
		t.Fatalf("replace media: %v", err)
	}
	if err := fixture.store.SetMediaWebPlayable(ctx, direct, directKey, true); err != nil {
		t.Fatalf("mark playable: %v", err)
	}
	owned := fixture.do(http.MethodGet, "/api/videos/"+direct+"/playback", "", cookies)
	if owned.Code != http.StatusOK {
		t.Fatalf("playback status = %d, body %s", owned.Code, owned.Body.String())
	}
	playback := playbackOf(t, owned.Body.Bytes())
	original, _ := playback["original_url"].(string)
	if !strings.HasPrefix(original, "/media/"+direct+"?v=") {
		t.Fatalf("original_url = %q", original)
	}
	if playback["direct"] != true || playback["state"] != "ready" || playback["webm_url"] != original ||
		playback["mime_type"] != "video/mp4" || playback["retry_after"] != float64(0) {
		t.Fatalf("direct playback payload = %v", playback)
	}
	if source, _ := playback["source_id"].(string); !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(source) {
		t.Fatalf("source_id = %q, want the playback source id", source)
	}
	if state := fixture.copyState(direct); state != media.StateIdle {
		t.Fatalf("copy cache state = %q, want idle: a directly playable file must never be encoded", state)
	}

	detail := fixture.do(http.MethodGet, "/api/videos/"+direct, "", cookies)
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", detail.Code, detail.Body.String())
	}
	if !strings.Contains(detail.Body.String(), `"media_web_playable":true`) {
		t.Fatalf("video detail must report media_web_playable as a boolean: %s", detail.Body.String())
	}

	// An MP3 that an earlier release marked as playable gets its copy all the same.
	lecture := fixture.seedVideo()
	lectureKey := shareTestOwner + "/lecture.mp3"
	if _, _, err := fixture.store.ReplaceMedia(ctx, lecture, "lecture.mp3", lectureKey, "audio/mpeg"); err != nil {
		t.Fatalf("replace media: %v", err)
	}
	if err := fixture.store.SetMediaWebPlayable(ctx, lecture, lectureKey, true); err != nil {
		t.Fatalf("mark playable: %v", err)
	}
	if spoken := playbackOf(t, fixture.do(http.MethodGet, "/api/videos/"+lecture+"/playback", "", cookies).Body.Bytes()); spoken["direct"] != false || spoken["webm_url"] == spoken["original_url"] {
		t.Fatalf("MP3 playback payload = %v", spoken)
	}

	other := fixture.seedVideo()
	encoded := playbackOf(t, fixture.do(http.MethodGet, "/api/videos/"+other+"/playback", "", cookies).Body.Bytes())
	if encoded["direct"] != false || encoded["webm_url"] == encoded["original_url"] ||
		!strings.HasSuffix(textOf(encoded["webm_url"]), ".mp4") || encoded["state"] != media.StatePreparing ||
		encoded["mime_type"] != media.PlaybackMimeType {
		t.Fatalf("copy playback payload = %v", encoded)
	}

	token := fixture.shareLink(share.VideoScope(direct), map[string]any{})
	opened := fixture.do(http.MethodPost, "/s/"+token+"/open", `{}`, nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open status = %d, body %s", opened.Code, opened.Body.String())
	}
	guest := map[string]string{}
	for _, header := range opened.Result().Header.Values("Set-Cookie") {
		if strings.HasPrefix(header, share.ViewCookie+"=") {
			guest[share.ViewCookie] = strings.SplitN(strings.SplitN(header, ";", 2)[0], "=", 2)[1]
		}
	}
	shared := fixture.do(http.MethodGet, "/s/"+token+"/playback", "", guest)
	if shared.Code != http.StatusOK {
		t.Fatalf("share playback status = %d, body %s", shared.Code, shared.Body.String())
	}
	guestPlayback := playbackOf(t, shared.Body.Bytes())
	if guestPlayback["direct"] != true || guestPlayback["state"] != "ready" ||
		guestPlayback["original_url"] != "/s/"+token+"/media" || guestPlayback["webm_url"] != "/s/"+token+"/media" {
		t.Fatalf("share playback payload = %v", guestPlayback)
	}
	if state := fixture.copyState(direct); state != media.StateIdle {
		t.Fatalf("copy cache state after the share = %q, want idle", state)
	}
}

// TestVideoUpdateCannotClaimDirectPlayback keeps the flag server-owned: only a
// probe of the stored file may set it, never a client.
func TestVideoUpdateCannotClaimDirectPlayback(t *testing.T) {
	fixture := newShareServer(t)
	videoID := fixture.seedVideo()
	updated := fixture.do(http.MethodPut, "/api/videos/"+videoID,
		`{"title":"新標題","media_web_playable":true}`, fixture.cookie())
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d, body %s", updated.Code, updated.Body.String())
	}
	video, err := fixture.store.GetVideo(context.Background(), videoID, nil)
	if err != nil {
		t.Fatalf("get video: %v", err)
	}
	if video["title"] != "新標題" || video["media_web_playable"] != false {
		t.Fatalf("video = title %v, media_web_playable %v; the flag must stay false", video["title"], video["media_web_playable"])
	}
}
