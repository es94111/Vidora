package share

import "testing"

func TestHistoryUsesShareTargetName(t *testing.T) {
	h := newHarness(t)
	viewer := "viewer@example.com"

	videoID := h.seedVideo(testOwner, "單部影片名稱")
	videoShare, _ := h.create(VideoScope(videoID), nil)
	if _, err := h.store.SaveHistory(h.ctx, viewer, textOf(videoShare["id"]), videoID, 1200); err != nil {
		t.Fatalf("save video history: %v", err)
	}

	folderID := h.seedFolder(testOwner, "資料夾名稱")
	folderVideoID := h.seedVideo(testOwner, "資料夾內影片名稱")
	h.addToFolder(folderVideoID, folderID, testOwner)
	folderShare, _ := h.create(FolderScope(folderID), map[string]any{"video_ids": []any{folderVideoID}})
	if _, err := h.store.SaveHistory(h.ctx, viewer, textOf(folderShare["id"]), folderVideoID, 2400); err != nil {
		t.Fatalf("save folder history: %v", err)
	}

	items, err := h.share.History(h.ctx, viewer)
	if err != nil {
		t.Fatalf("list history: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("history items = %d, want 2: %v", len(items), items)
	}
	labels := map[string]bool{}
	for _, item := range items {
		labels[textOf(item["label"])] = true
	}
	for _, want := range []string{"單部影片名稱", "資料夾名稱"} {
		if !labels[want] {
			t.Errorf("history labels = %v, missing %q", labels, want)
		}
	}
}
