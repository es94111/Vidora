package web

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

// The player shows the timeline, not the stored rows. An edit that answers
// without it would put the old layout on screen until the page is loaded again.
func TestSubtitleEditsAnswerWithTheTimeline(t *testing.T) {
	f := newShareServer(t)
	owner := shareTestOwner
	cookie := signedIn(t, f.auth, owner)
	id := f.seedVideo()
	rows := []map[string]any{
		{"id": 1, "start_ms": 0, "end_ms": 6000, "source_text": "So what we found after a whole year of asking everybody"},
		{"id": 2, "start_ms": 6000, "end_ms": 12000, "source_text": "was that nobody in the whole company had read it."},
		{"id": 3, "start_ms": 12500, "end_ms": 16000, "source_text": "And that was new."},
		{"id": 4, "start_ms": 16500, "end_ms": 20000, "source_text": "We started again with an empty page."},
	}
	cues := translationCueInputs([]map[string]any{
		{"start_ms": 0, "end_ms": 12000, "text": "我們問了大家整整一年，結果發現全公司沒有一個人讀過它。", "source_segment_ids": []any{"1", "2"}},
		{"start_ms": 12500, "end_ms": 16000, "text": "這倒是新鮮事，沒有人想到。", "source_segment_ids": []any{"3"}},
		{"start_ms": 16500, "end_ms": 20000, "text": "我們從一張白紙重新開始。", "source_segment_ids": []any{"4"}},
	})
	if _, err := f.store.ReplaceSegments(context.Background(), id, rows, &owner, cues); err != nil {
		t.Fatal(err)
	}
	open := func() map[string]any {
		return decodeJSON(t, adminRequest(t, f.server, http.MethodGet, "/api/videos/"+id, cookie, "", nil))["video"].(map[string]any)
	}
	cue := func(i int) map[string]any { return open()["translation_cues"].([]any)[i].(map[string]any) }
	segment := open()["segments"].([]any)[2].(map[string]any)
	path := "/api/videos/" + id
	for _, edit := range []struct {
		name, method, target string
		body                 func() map[string]any
	}{
		{"move a row", http.MethodPut, path + "/transcript/" + textValue(segment["id"]), func() map[string]any { return map[string]any{"end_ms": 15900} }},
		{"correct a row", http.MethodPut, path + "/transcript/" + textValue(segment["id"]), func() map[string]any { return map[string]any{"source_text": "And that was news."} }},
		{"change a translation", http.MethodPut, path + "/translation-cues/" + textValue(cue(0)["id"]), func() map[string]any {
			return map[string]any{"start_ms": 0, "end_ms": 12000, "text": "我們問了整整一年，結果發現全公司沒有人讀過。"}
		}},
		{"split a translation", http.MethodPost, path + "/translation-cues/%v/split", func() map[string]any {
			return map[string]any{"first_text": "我們從一張白紙", "second_text": "重新開始。", "split_at_ms": 18000}
		}},
		{"merge translations", http.MethodPost, path + "/translation-cues/merge", func() map[string]any {
			last := len(open()["translation_cues"].([]any)) - 1
			return map[string]any{"cue_ids": []any{cue(last - 1)["id"], cue(last)["id"]}}
		}},
	} {
		target := edit.target
		if edit.name == "split a translation" {
			target = fmt.Sprintf(target, textValue(cue(len(open()["translation_cues"].([]any)) - 1)["id"]))
		}
		answer := adminRequest(t, f.server, edit.method, target, cookie, "application/json", edit.body())
		if answer.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", edit.name, answer.Code, answer.Body)
		}
		got, want := decodeJSON(t, answer), open()
		if want["caption_timeline"] == nil {
			t.Fatalf("%s: the example has no timeline", edit.name)
		}
		for _, field := range []string{"segments", "translation_cues", "caption_timeline"} {
			if !reflect.DeepEqual(got[field], want[field]) {
				t.Errorf("%s: %s differs from the video\ngot  %v\nwant %v", edit.name, field, got[field], want[field])
			}
		}
		if numberOf(got["revision"]) != numberOf(want["current_subtitle_revision"]) {
			t.Errorf("%s: revision %v, the video has %v", edit.name, got["revision"], want["current_subtitle_revision"])
		}
	}
}
