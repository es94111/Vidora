package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

type proofreadingNote struct {
	Kept []string `json:"kept"`
}

func TestProofreadingReportFollowsItsVideo(t *testing.T) {
	ctx := context.Background()
	for _, engine := range []string{"sqlcipher", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var handle *sql.DB
			if engine == "postgres" {
				var err error
				if handle, err = db.OpenPostgres(ctx, testpg.URL(t)); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { handle.Close() })
				if _, err := Apply(ctx, handle); err != nil {
					t.Fatal(err)
				}
			} else {
				handle = buildAtVersion(t, LatestVersion())
			}
			data := New(handle)
			video, err := data.CreateVideo(ctx, "影片", nil, nil, "owner", "")
			if err != nil {
				t.Fatal(err)
			}
			id := textOf(video["id"])
			var report proofreadingNote
			if at, err := data.Proofreading(ctx, id, &report); err != nil || at != "" {
				t.Fatalf("before any run: %q (%v)", at, err)
			}
			if err := data.ChangeProofreading(ctx, id, nil); !errors.Is(err, ErrNotFound) {
				t.Fatalf("changing a missing report: %v", err)
			}
			for _, kept := range [][]string{{"舊"}, {"甲"}} {
				if err := data.SaveProofreading(ctx, id, 3, proofreadingNote{Kept: kept}); err != nil {
					t.Fatal(err)
				}
			}
			err = data.ChangeProofreading(ctx, id, func(raw []byte) (any, int, error) {
				var current proofreadingNote
				if err := json.Unmarshal(raw, &current); err != nil {
					return nil, 0, err
				}
				current.Kept = append(current.Kept, "乙")
				return current, 2, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			at, err := data.Proofreading(ctx, id, &report)
			if err != nil || at == "" || len(report.Kept) != 2 || report.Kept[0] != "甲" || report.Kept[1] != "乙" {
				t.Fatalf("report %+v at %q (%v)", report, at, err)
			}
			if _, err := handle.ExecContext(ctx, "DELETE FROM videos WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
			if at, err := data.Proofreading(ctx, id, &report); err != nil || at != "" {
				t.Fatalf("the report outlived its video: %q (%v)", at, err)
			}
		})
	}
}
