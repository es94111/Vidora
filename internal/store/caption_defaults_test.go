package store_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// The remembered caption parameters: a new video starts from the last style
// the owner actually changed, and only a save that changes the style (or the
// format) updates that memory.

func newDefaultsStore(t *testing.T) *store.Store {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("3c", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return store.New(handle)
}

func videoID(t *testing.T, video map[string]any) string {
	t.Helper()
	return fmt.Sprint(video["id"])
}

func settingOf(t *testing.T, video map[string]any, key string) string {
	t.Helper()
	settings, ok := video["settings"].(map[string]any)
	if !ok {
		t.Fatalf("video has no settings: %+v", video)
	}
	return fmt.Sprint(settings[key])
}

func TestCaptionDefaultsFollowTheLastChangedStyle(t *testing.T) {
	ctx := context.Background()
	handle := newDefaultsStore(t)
	owner := "owner@example.com"

	first, err := handle.CreateVideo(ctx, "第一支", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	stale, err := handle.CreateVideo(ctx, "舊影片", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create stale video: %v", err)
	}
	if got := settingOf(t, first, "font_size"); got != "22" {
		t.Fatalf("factory font_size = %s, want 22", got)
	}

	if _, err := handle.UpdateSettings(ctx, videoID(t, first),
		map[string]any{"font_size": 30, "caption_format": "ass"}, &owner); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	existing, err := handle.GetVideo(ctx, videoID(t, stale), &owner)
	if err != nil {
		t.Fatalf("get existing video: %v", err)
	}
	if got := settingOf(t, existing, "font_size"); got != "30" {
		t.Errorf("existing video's shared font_size = %s, want 30", got)
	}
	listed, err := handle.ListVideos(ctx, store.LibraryQuery{Owner: &owner})
	if err != nil {
		t.Fatalf("list videos: %v", err)
	}
	listedExisting := false
	for _, video := range listed {
		if videoID(t, video) == videoID(t, stale) {
			listedExisting = true
			if got := settingOf(t, video, "font_size"); got != "30" {
				t.Errorf("listed existing video's shared font_size = %s, want 30", got)
			}
			break
		}
	}
	if !listedExisting {
		t.Errorf("existing video %s missing from list", videoID(t, stale))
	}

	// A sparse patch to an old video can contain a value that matches the
	// shared format while its other saved style fields are stale.
	if _, err := handle.UpdateSettings(ctx, videoID(t, stale),
		map[string]any{"caption_format": "ass"}, &owner); err != nil {
		t.Fatalf("stale video format save: %v", err)
	}
	second, err := handle.CreateVideo(ctx, "第二支", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := settingOf(t, second, "font_size"); got != "30" {
		t.Errorf("inherited font_size = %s, want 30", got)
	}
	if got := settingOf(t, second, "caption_format"); got != "ass" {
		t.Errorf("inherited caption_format = %s, want ass", got)
	}

	// A glossary or playback-mode save leaves the remembered style alone.
	if _, err := handle.UpdateSettings(ctx, videoID(t, first), map[string]any{
		"glossary": []any{map[string]any{"source": "cat", "target": "貓"}},
	}, &owner); err != nil {
		t.Fatalf("glossary save: %v", err)
	}
	if _, err := handle.UpdateSettings(ctx, videoID(t, first),
		map[string]any{"caption_mode": "translated"}, &owner); err != nil {
		t.Fatalf("mode save: %v", err)
	}
	third, err := handle.CreateVideo(ctx, "第三支", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := settingOf(t, third, "font_size"); got != "30" {
		t.Errorf("memory after unrelated saves = %s, want 30", got)
	}

	// Restoring the schema defaults becomes the remembered value again.
	if _, err := handle.UpdateSettings(ctx, videoID(t, second),
		map[string]any{"font_size": 22, "caption_format": "vtt"}, &owner); err != nil {
		t.Fatalf("reset save: %v", err)
	}
	fourth, err := handle.CreateVideo(ctx, "第四支", nil, nil, owner, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := settingOf(t, fourth, "font_size"); got != "22" {
		t.Errorf("font_size after reset = %s, want 22", got)
	}
	if got := settingOf(t, fourth, "caption_format"); got != "vtt" {
		t.Errorf("caption_format after reset = %s, want vtt", got)
	}

	// The memory is per owner: someone else still gets the factory defaults.
	stranger, err := handle.CreateVideo(ctx, "別人的", nil, nil, "other@example.com", "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := settingOf(t, stranger, "font_size"); got != "22" {
		t.Errorf("other owner font_size = %s, want 22", got)
	}
}
