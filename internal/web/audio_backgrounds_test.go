package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
)

func audioUploadFixture(t *testing.T, extension string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg is required for real audio fixtures")
	}
	path := filepath.Join(t.TempDir(), "recording."+extension)
	args := []string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=2"}
	if extension == "mp3" {
		args = append(args, "-c:a", "libmp3lame")
	}
	if output, err := exec.Command("ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
		t.Fatalf("generate %s: %v: %s", extension, err, output)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAudioMediaResumableUploadAndPlayback(t *testing.T) {
	for _, extension := range []string{"mp3", "m4a", "wav"} {
		t.Run(extension, func(t *testing.T) {
			server, manager := uploadTestServer(t)
			server.playback = media.NewPlaybackCache(server.storage, filepath.Join(server.dataDir, "playback"))
			t.Cleanup(server.playback.Close)
			owner := signedIn(t, manager, adminTestStaff)
			draft, err := server.store.CreateVideo(t.Context(), "錄音", nil, nil, adminTestStaff, "")
			if err != nil {
				t.Fatal(err)
			}
			videoID := textOf(draft["id"])
			path := "/api/videos/" + videoID
			body := audioUploadFixture(t, extension)
			create := adminRequest(t, server, http.MethodPost, path+"/uploads", owner, "application/json",
				map[string]any{"filename": "recording." + extension, "content_type": "application/octet-stream", "size": len(body)})
			if create.Code != http.StatusCreated {
				t.Fatalf("create upload = %d %s", create.Code, create.Body)
			}
			upload := path + "/uploads/" + textOf(decodeJSON(t, create)["upload"].(map[string]any)["upload_id"])
			half := len(body) / 2
			first := uploadRequest(t, server, http.MethodPut, upload+"?offset=0", owner,
				"application/octet-stream", body[:half])
			if first.Code != http.StatusOK {
				t.Fatalf("first chunk = %d %s", first.Code, first.Body)
			}
			status := adminRequest(t, server, http.MethodGet, upload, owner, "", nil)
			if status.Code != http.StatusOK || numberOf(decodeJSON(t, status)["upload"].(map[string]any)["offset"]) != int64(half) {
				t.Fatalf("resume = %d %s", status.Code, status.Body)
			}
			second := uploadRequest(t, server, http.MethodPut, upload+fmt.Sprintf("?offset=%d", half), owner,
				"application/octet-stream", body[half:])
			if second.Code != http.StatusOK {
				t.Fatalf("second chunk = %d %s", second.Code, second.Body)
			}
			complete := adminRequest(t, server, http.MethodPost, upload+"/complete", owner, "application/json", nil)
			if complete.Code != http.StatusCreated {
				t.Fatalf("complete = %d %s", complete.Code, complete.Body)
			}
			video := decodeJSON(t, complete)["video"].(map[string]any)
			if video["media_kind"] != "audio" || numberOf(video["duration_ms"]) < 1900 {
				t.Fatalf("audio persisted with unexpected fields: %v", video)
			}
			status = adminRequest(t, server, http.MethodGet, path+"/playback", owner, "", nil)
			p := decodeJSON(t, status)["playback"].(map[string]any)
			if status.Code != http.StatusOK || p["media_kind"] != "audio" ||
				p["background"].(map[string]any)["id"] != defaultAudioPreset {
				t.Fatalf("playback = %d %s", status.Code, status.Body)
			}
			// A player jumps in an MP3 by estimate and lands seconds away from the subtitles.
			if extension != "m4a" {
				if _, err := server.playback.Ensure(textOf(video["media_key"]), sourceVersion(video)); err != nil {
					t.Fatalf("AAC copy: %v", err)
				}
				if p["direct"] != false {
					t.Fatalf("the original would be played: %v", p)
				}
				copy := adminRequest(t, server, http.MethodGet, textOf(p["webm_url"]), owner, "", nil)
				if copy.Code != http.StatusOK || copy.Header().Get("Content-Type") != "audio/mp4" {
					t.Fatalf("AAC stream = %d %v", copy.Code, copy.Header())
				}
			} else if p["direct"] != true {
				t.Fatalf("original can play directly: %v", p)
			}
			download := adminRequest(t, server, http.MethodGet, path+"/download", owner, "", nil)
			if download.Code != http.StatusOK || !bytes.Equal(body, download.Body.Bytes()) {
				t.Fatalf("download does not match original = %d", download.Code)
			}
			bad := uploadRequest(t, server, http.MethodPut, path+"/media?filename=bad."+extension, owner,
				"application/octet-stream", []byte("broken audio"))
			if bad.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("corrupt audio = %d %s", bad.Code, bad.Body)
			}
			if extension == "wav" {
				truncated := uploadRequest(t, server, http.MethodPut, path+"/media?filename=cut.wav", owner,
					"audio/wav", body[:len(body)-1])
				if truncated.Code != http.StatusUnsupportedMediaType {
					t.Fatalf("audio with a truncated last sample = %d", truncated.Code)
				}
			}
			download = adminRequest(t, server, http.MethodGet, path+"/download", owner, "", nil)
			if download.Code != http.StatusOK || !bytes.Equal(body, download.Body.Bytes()) {
				t.Fatal("rejected replacement affected the original")
			}
		})
	}
}

func TestPersonalAudioBackgroundAndShareAuthorization(t *testing.T) {
	fixture := newShareServer(t)
	s := fixture.server
	ctx := t.Context()
	owner := &http.Cookie{Name: "vidora_session", Value: fixture.cookie()["vidora_session"]}
	id1, id2 := fixture.seedVideo(), fixture.seedVideo()
	for _, id := range []string{id1, id2} {
		if _, _, err := s.store.ReplaceMedia(ctx, id, "recording.mp3", id+"/recording.mp3", "audio/mpeg"); err != nil {
			t.Fatal(err)
		}
	}
	catalog := adminRequest(t, s, http.MethodGet, "/api/audio-backgrounds", owner, "", nil)
	rows := decodeJSON(t, catalog)["presets"].([]any)
	if catalog.Code != http.StatusOK || len(rows) != 20 {
		t.Fatalf("catalog = %d %s", catalog.Code, catalog.Body)
	}
	groups := make(map[string]int)
	for _, raw := range rows {
		row := raw.(map[string]any)
		groups[textOf(row["category"])]++
		for _, field := range []string{"image_url", "thumbnail_url"} {
			if _, err := os.Stat(filepath.Join("../../static", "audio-backgrounds", filepath.Base(textOf(row[field])))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, group := range []string{"landscape", "technology", "space", "fantasy"} {
		if groups[group] != 5 {
			t.Fatalf("%s contains %d pictures", group, groups[group])
		}
	}
	data, err := os.ReadFile("../../static/audio-backgrounds/misty-lake-thumb.webp")
	if err != nil {
		t.Fatal(err)
	}
	uploaded := uploadRequest(t, s, http.MethodPost, "/api/audio-backgrounds?filename=lake.webp", owner, "image/webp", data)
	if uploaded.Code != http.StatusCreated {
		t.Fatalf("upload image = %d %s", uploaded.Code, uploaded.Body)
	}
	item := decodeJSON(t, uploaded)["background"].(map[string]any)
	imageID := textOf(item["id"])
	privateURL := textOf(item["image_url"])
	thumbURL := textOf(item["thumbnail_url"])
	if imageID == "" || privateURL == "" || thumbURL == "" {
		t.Fatalf("asset = %v", item)
	}
	if other, err := s.store.AudioBackground(ctx, "other@example.com", imageID); err != nil || other != nil {
		t.Fatalf("other account read image: %v %v", other, err)
	}
	if err := s.store.SetAudioBackground(ctx, "other@example.com", id1, imageID, true); err != store.ErrNotFound {
		t.Fatalf("other account applied image: %v", err)
	}
	for _, id := range []string{id1, id2} {
		applied := adminRequest(t, s, http.MethodPut, "/api/videos/"+id+"/audio-background", owner,
			"application/json", map[string]any{"id": imageID})
		if applied.Code != http.StatusOK {
			t.Fatalf("apply = %d %s", applied.Code, applied.Body)
		}
	}
	personal := adminRequest(t, s, http.MethodGet, privateURL, owner, "", nil)
	thumbnail := adminRequest(t, s, http.MethodGet, thumbURL, owner, "", nil)
	if personal.Code != http.StatusOK || thumbnail.Code != http.StatusOK || personal.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("owner cannot retrieve stored picture or thumbnail: %d %d", personal.Code, thumbnail.Code)
	}
	if resp := fixture.do(http.MethodGet, privateURL, "", nil); resp.Code != http.StatusUnauthorized {
		t.Fatalf("private image without session = %d", resp.Code)
	}
	if head := adminRequest(t, s, http.MethodHead, privateURL, owner, "", nil); head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("private image HEAD = %d, %d body bytes", head.Code, head.Body.Len())
	}
	bad := uploadRequest(t, s, http.MethodPost, "/api/audio-backgrounds", owner, "image/jpeg", []byte("bad image bytes"))
	if bad.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("invalid image = %d %s", bad.Code, bad.Body)
	}

	created, err := fixture.shares.Create(ctx, share.VideoScope(id1), shareTestOwner, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	base := textOf(created["path"])
	if base[len(base)-1] != '/' {
		base += "/"
	}
	view := fixture.do(http.MethodPost, base+"open", "{}", nil)
	if view.Code != http.StatusOK {
		t.Fatalf("open share = %d %s", view.Code, view.Body)
	}
	cookies := map[string]string{}
	for _, cookie := range view.Result().Cookies() {
		cookies[cookie.Name] = cookie.Value
	}
	shared := fixture.do(http.MethodGet, base+"background", "", cookies)
	if shared.Code != http.StatusOK || !bytes.Equal(shared.Body.Bytes(), personal.Body.Bytes()) {
		t.Fatalf("share image = %d %s", shared.Code, shared.Body)
	}
	if head := fixture.do(http.MethodHead, base+"background", "", cookies); head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("shared image HEAD = %d, %d body bytes", head.Code, head.Body.Len())
	}
	if resp := fixture.do(http.MethodGet, base+"background", "", nil); resp.Code == http.StatusOK {
		t.Fatal("share image was accessible without viewing authorization")
	}
	if err := fixture.shares.Revoke(context.Background(), share.VideoScope(id1), textOf(created["id"]), shareTestOwner); err != nil {
		t.Fatal(err)
	}
	if resp := fixture.do(http.MethodGet, base+"background", "", cookies); resp.Code == http.StatusOK {
		t.Fatal("revoked link still returns the private image")
	}
	kept, err := s.store.GetVideo(ctx, id2, nil)
	if err != nil || kept["audio_background"] != imageID {
		t.Fatalf("other audio backdrop = %v, %v", kept, err)
	}
	folder, err := fixture.shares.Create(ctx, share.FolderScope(textOf(kept["folder_id"])), shareTestOwner,
		map[string]any{"video_ids": []any{id2}})
	if err != nil {
		t.Fatal(err)
	}
	folderURL := textOf(folder["path"])
	if folderURL[len(folderURL)-1] != '/' {
		folderURL += "/"
	}
	folderView := fixture.do(http.MethodPost, folderURL+"open", "{}", nil)
	if folderView.Code != http.StatusOK {
		t.Fatalf("open folder = %d %s", folderView.Code, folderView.Body)
	}
	folderCookies := map[string]string{}
	for _, cookie := range folderView.Result().Cookies() {
		folderCookies[cookie.Name] = cookie.Value
	}
	folderImage := folderURL + "videos/" + id2 + "/background"
	if head := fixture.do(http.MethodHead, folderImage, "", folderCookies); head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("folder background HEAD = %d, %d body bytes", head.Code, head.Body.Len())
	}
	if _, err := fixture.store.DB().ExecContext(ctx, "UPDATE share_views SET expires_at = 0 WHERE share_id = ?", textOf(folder["id"])); err != nil {
		t.Fatal(err)
	}
	if resp := fixture.do(http.MethodGet, folderImage, "", folderCookies); resp.Code != http.StatusUnauthorized {
		t.Fatalf("expired folder background = %d, want 401", resp.Code)
	}
}
