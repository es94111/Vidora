package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/store"
)

func TestStudyNotesArePersistedAndOwnerScoped(t *testing.T) {
	ctx := context.Background()
	handle, data := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	video, err := data.CreateVideo(ctx, "Notes video", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID, _ := video["id"].(string)

	note, err := data.CreateStudyNote(ctx, videoID, "owner@example.com", 1250, "  Important point  ")
	if err != nil {
		t.Fatalf("create note: %v", err)
	}
	if note.Text != "Important point" || note.TimestampMS != 1250 {
		t.Fatalf("created note = %#v", note)
	}
	if _, err := data.ListStudyNotes(ctx, videoID, "other@example.com"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("foreign video list error = %v, want not found", err)
	}
	if _, err := data.UpdateStudyNote(ctx, videoID, "other@example.com", note.ID, 1800, "changed"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("foreign note update error = %v, want not found", err)
	}
	if err := data.DeleteStudyNote(ctx, videoID, "other@example.com", note.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("foreign note delete error = %v, want not found", err)
	}

	updated, err := data.UpdateStudyNote(ctx, videoID, "owner@example.com", note.ID, 1800, "Revised")
	if err != nil {
		t.Fatalf("update note: %v", err)
	}
	if updated.TimestampMS != 1800 || updated.Text != "Revised" || updated.CreatedAt != note.CreatedAt {
		t.Fatalf("updated note = %#v", updated)
	}
	listed, err := data.ListStudyNotes(ctx, videoID, "owner@example.com")
	if err != nil || len(listed) != 1 || listed[0].ID != note.ID || listed[0].Text != "Revised" {
		t.Fatalf("list notes = %#v, %v", listed, err)
	}
	if err := data.DeleteStudyNote(ctx, videoID, "owner@example.com", note.ID); err != nil {
		t.Fatalf("delete note: %v", err)
	}
	listed, err = data.ListStudyNotes(ctx, videoID, "owner@example.com")
	if err != nil || len(listed) != 0 {
		t.Fatalf("list after delete = %#v, %v", listed, err)
	}
}

func TestStudyNotesAndProblemReportsValidateInput(t *testing.T) {
	ctx := context.Background()
	handle, data := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	video, err := data.CreateVideo(ctx, "Validation video", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID, _ := video["id"].(string)
	for _, test := range []struct {
		name      string
		timestamp int64
		text      string
	}{
		{name: "negative timestamp", timestamp: -1, text: "note"},
		{name: "blank note", timestamp: 0, text: " \n "},
		{name: "oversized note", timestamp: 0, text: strings.Repeat("x", store.MaxStudyNoteTextRunes+1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := data.CreateStudyNote(ctx, videoID, "owner@example.com", test.timestamp, test.text); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	for _, text := range []string{"", strings.Repeat("x", store.MaxFeedbackTextRunes+1)} {
		if _, err := data.CreateProblemReport(ctx, "owner@example.com", "", text); err == nil {
			t.Fatalf("expected feedback validation error for length %d", len(text))
		}
	}
}

func TestProblemReportsCaptureOwnedVideoContextAndPage(t *testing.T) {
	ctx := context.Background()
	handle, data := openStore(t)
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	video, err := data.CreateVideo(ctx, "Reported video", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID, _ := video["id"].(string)
	for i := 0; i < 3; i++ {
		if _, err := data.CreateProblemReport(ctx, "owner@example.com", "", "Issue description"); err != nil {
			t.Fatalf("create report: %v", err)
		}
	}
	report, err := data.CreateProblemReport(ctx, "owner@example.com", videoID, "Video issue")
	if err != nil {
		t.Fatalf("create contextual report: %v", err)
	}
	if report.VideoID != videoID || report.VideoTitle != "Reported video" {
		t.Fatalf("video context = %#v", report)
	}
	if _, err := data.CreateProblemReport(ctx, "other@example.com", videoID, "Foreign context"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("foreign video report error = %v, want not found", err)
	}
	items, total, err := data.ListProblemReports(ctx, 2, 1)
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	if total != 4 || len(items) != 2 {
		t.Fatalf("page = %d items, total %d; want 2, 4", len(items), total)
	}
	if _, _, err := data.ListProblemReports(ctx, 101, 0); err == nil {
		t.Fatal("expected page limit validation")
	}
}
