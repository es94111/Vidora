package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestVideoCaptionsDownloadFormats pins what the subtitle download serves end
// to end: a real ASS document whose style line is built from the stored
// caption style, and a WebVTT whose markup characters are escaped.
func TestVideoCaptionsDownloadFormats(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	owner := adminTestStaff
	ctx := context.Background()
	if _, err := server.store.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 1000, "source_text": "A <b> & y", "translated_text": "譯"},
	}, &owner, nil); err != nil {
		t.Fatalf("replace segments: %v", err)
	}
	if _, err := server.store.UpdateSettings(ctx, videoID, map[string]any{"font_size": 25}, &owner); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	cookie := signedIn(t, manager, adminTestStaff)

	ass := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/captions?format=ass&language=bilingual", cookie, "", nil)
	if ass.Code != http.StatusOK {
		t.Fatalf("ass status = %d (%s)", ass.Code, ass.Body)
	}
	if got := ass.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("ass content-type = %q", got)
	}
	body := ass.Body.String()
	for _, want := range []string{
		"[Script Info]", "ScriptType: v4.00+", "WrapStyle: 2", "ScaledBorderAndShadow: yes",
		"PlayResX: 1920", "PlayResY: 1080",
		// font_size 25 renders as 48-point type (25 x 1.9 rounded), while
		// the independent English style keeps its schema default.
		"Style: Default,Arial,48,",
		"Style: English,Arial,30,",
		`Dialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,譯`,
		`Dialogue: 0,0:00:00.00,0:00:01.00,English,,0,0,0,,A <b> & y`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("ass body misses %q:\n%s", want, body)
		}
	}

	vtt := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+videoID+"/captions?format=vtt&language=bilingual", cookie, "", nil)
	if vtt.Code != http.StatusOK {
		t.Fatalf("vtt status = %d (%s)", vtt.Code, vtt.Body)
	}
	if got := vtt.Header().Get("Content-Type"); got != "text/vtt; charset=utf-8" {
		t.Errorf("vtt content-type = %q", got)
	}
	text := vtt.Body.String()
	if !strings.Contains(text, "A &lt;b&gt; &amp; y") {
		t.Errorf("vtt body must escape markup:\n%s", text)
	}
	if strings.Contains(text, "<b>") {
		t.Errorf("vtt body leaks raw markup:\n%s", text)
	}

	// A brand new video inherits the remembered caption parameters: the
	// font_size 25 saved above must reach its ASS style line too.
	created, err := server.store.CreateVideo(ctx, "新影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	inherited := adminRequest(t, server, http.MethodGet,
		"/api/videos/"+textValue(created["id"])+"/captions?format=ass&language=bilingual", cookie, "", nil)
	if inherited.Code != http.StatusOK {
		t.Fatalf("inherited ass status = %d (%s)", inherited.Code, inherited.Body)
	}
	if !strings.Contains(inherited.Body.String(), "Style: Default,Arial,48,") {
		t.Errorf("a new video must inherit the remembered style:\n%s", inherited.Body.String())
	}
}
