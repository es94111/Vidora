package store_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// The read layer is checked against the Python implementation rather than
// against hand-written expectations: the fixture database is built by
// scripts/export_store_reads.py, Python answers every query first, and Go must
// produce the same JSON. A changed default, ordering or dropped column then
// shows up as a diff naming the query that moved.

// pythonReadsPath keeps the fixture database while the test runs.
func pythonReadsPath(t *testing.T, directory string) string {
	t.Helper()
	root := repoRoot(t)
	python := filepath.Join(root, ".venv", "bin", "python")
	if _, err := os.Stat(python); err != nil {
		t.Skip("no .venv python; run .venv/bin/python -m pip install -r requirements.txt")
	}
	command := exec.Command(python, filepath.Join("scripts", "export_store_reads.py"),
		"--db", filepath.Join(directory, "fixture.sqlite3"))
	command.Dir = root
	command.Env = append(os.Environ(),
		"VIDORA_DATABASE_KEY="+hex.EncodeToString(testKey),
		"PYTHONPATH="+root,
	)
	output, err := command.Output()
	if err != nil {
		t.Fatalf("python fixture build failed: %v", err)
	}
	return string(output)
}

// TestReadLayerMatchesPython compares Go's answers with Python's on identical
// rows.
func TestReadLayerMatchesPython(t *testing.T) {
	directory := t.TempDir()
	baseline := pythonReadsPath(t, directory)
	databasePath := filepath.Join(directory, "fixture.sqlite3")
	handle, err := db.Open(context.Background(), databasePath, testKey, db.Options{})
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	reads := store.New(handle)

	ctx := context.Background()
	ownerA := "owner-a"
	ownerB := "owner-b"
	folderAlpha := "folder-alpha"
	folderGamma := "folder-gamma"
	truth := true
	falsehood := false

	videoIDs := func(videos []map[string]any) []any {
		ids := make([]any, 0, len(videos))
		for _, video := range videos {
			ids = append(ids, video["id"])
		}
		return ids
	}
	mustVideos := func(query store.LibraryQuery) []any {
		videos, err := reads.ListVideos(ctx, query)
		if err != nil {
			t.Fatalf("list videos %+v: %v", query, err)
		}
		return videoIDs(videos)
	}
	mustCount := func(query store.LibraryQuery) int {
		total, err := reads.CountVideos(ctx, query)
		if err != nil {
			t.Fatalf("count videos %+v: %v", query, err)
		}
		return total
	}
	mustFolders := func(archived *bool, owner *string) []any {
		folders, err := reads.ListFolders(ctx, archived, owner)
		if err != nil {
			t.Fatalf("list folders: %v", err)
		}
		rows := make([]any, 0, len(folders))
		for _, folder := range folders {
			rows = append(rows, folder)
		}
		return rows
	}

	videoList := func() map[string]any {
		return map[string]any{
			"scoped_folder":          mustVideos(store.LibraryQuery{FolderID: &folderAlpha}),
			"scoped_folder_archived": mustVideos(store.LibraryQuery{FolderID: &folderGamma}),
			"unscoped":               mustVideos(store.LibraryQuery{}),
			"owned":                  mustVideos(store.LibraryQuery{Owner: &ownerA}),
			"other_owner":            mustVideos(store.LibraryQuery{Owner: &ownerB}),
			"archived":               mustVideos(store.LibraryQuery{Archived: &truth}),
			"active":                 mustVideos(store.LibraryQuery{Archived: &falsehood}),
			"search":                 mustVideos(store.LibraryQuery{Search: "alpha"}),
			"search_space":           mustVideos(store.LibraryQuery{Search: "  alpha   one  "}),
			"search_translated":      mustVideos(store.LibraryQuery{Search: "第二"}),
			"search_filename":        mustVideos(store.LibraryQuery{Search: "beta1"}),
			"search_wildcard":        mustVideos(store.LibraryQuery{Search: "%pct"}),
			"search_underscore":      mustVideos(store.LibraryQuery{Search: "alpha_"}),
			"tags_and":               mustVideos(store.LibraryQuery{Tags: []string{"intro", "demo"}}),
			"tags_and_missing":       mustVideos(store.LibraryQuery{Tags: []string{"intro", "archive"}}),
			"tags_or":                mustVideos(store.LibraryQuery{Tags: []string{"intro", "archive"}, TagMode: "or"}),
			"tags_dedupe":            mustVideos(store.LibraryQuery{Tags: []string{"  INTRO ", "intro"}}),
			"limited":                mustVideos(store.LibraryQuery{Limit: 2}),
			"limited_floor":          mustVideos(store.LibraryQuery{Limit: -3}),
			"offset":                 mustVideos(store.LibraryQuery{Limit: 2, Offset: 2}),
			"combined": mustVideos(store.LibraryQuery{
				FolderID: &folderAlpha,
				Search:   "alpha",
				Tags:     []string{"intro"},
			}),
		}
	}

	countList := map[string]any{
		"unscoped": mustCount(store.LibraryQuery{}),
		"owned":    mustCount(store.LibraryQuery{Owner: &ownerA}),
		"archived": mustCount(store.LibraryQuery{Archived: &truth}),
		"folder":   mustCount(store.LibraryQuery{FolderID: &folderAlpha}),
		"search":   mustCount(store.LibraryQuery{Search: "alpha"}),
		"tags_and": mustCount(store.LibraryQuery{Tags: []string{"intro", "demo"}}),
		"tags_or":  mustCount(store.LibraryQuery{Tags: []string{"intro", "archive"}, TagMode: "or"}),
	}

	folderList := func() map[string]any {
		detail, err := reads.GetFolder(ctx, folderAlpha, nil)
		if err != nil {
			t.Fatalf("get folder: %v", err)
		}
		if _, err := reads.GetFolder(ctx, "folder-missing", nil); err != store.ErrNotFound {
			t.Fatalf("missing folder: got %v", err)
		}
		if _, err := reads.GetFolder(ctx, "folder-delta", &ownerA); err != store.ErrNotFound {
			t.Fatalf("foreign folder: got %v", err)
		}
		return map[string]any{
			"all":            mustFolders(nil, nil),
			"active":         mustFolders(&falsehood, nil),
			"archived":       mustFolders(&truth, nil),
			"owned":          mustFolders(nil, &ownerA),
			"detail":         detail,
			"detail_missing": nil,
			"detail_foreign": nil,
		}
	}

	details := map[string]any{}
	segments := map[string]any{}
	cues := map[string]any{}
	revisions := map[string]any{}
	for _, id := range []string{"video-1", "video-2", "video-3", "video-4", "video-5", "video-6", "video-7"} {
		video, err := reads.GetVideo(ctx, id, nil)
		if err != nil {
			t.Fatalf("get video %s: %v", id, err)
		}
		details[id] = video
		segmentRows, err := reads.ListSegments(ctx, id, nil)
		if err != nil {
			t.Fatalf("segments %s: %v", id, err)
		}
		segments[id] = segmentRows
		cueRows, err := reads.ListTranslationCues(ctx, id, nil)
		if err != nil {
			t.Fatalf("cues %s: %v", id, err)
		}
		cues[id] = cueRows
		revision, err := reads.SubtitleRevision(ctx, id, nil)
		if err != nil {
			t.Fatalf("revision %s: %v", id, err)
		}
		revisions[id] = revision
	}
	foreignSegments, err := reads.ListSegments(ctx, "video-7", &ownerA)
	if err != nil {
		t.Fatalf("foreign segments: %v", err)
	}
	if _, err := reads.SubtitleRevision(ctx, "video-7", &ownerA); err != store.ErrNotFound {
		t.Fatalf("foreign revision: got %v", err)
	}
	foreignVideo, err := reads.GetVideo(ctx, "video-7", &ownerA)
	if err != store.ErrNotFound || foreignVideo != nil {
		t.Fatalf("foreign video: got %v %v", foreignVideo, err)
	}

	got := map[string]any{
		"videos":           videoList(),
		"counts":           countList,
		"folders":          folderList(),
		"detail":           details,
		"detail_foreign":   nil,
		"segments":         segments,
		"cues":             cues,
		"segments_foreign": foreignSegments,
		"revisions":        revisions,
		"revision_foreign": nil,
	}
	compareReads(t, baseline, got)
}

// compareReads diffs the two JSON documents one leaf at a time so a failure
// names the exact query instead of dumping the whole library.
func compareReads(t *testing.T, baselineJSON string, got map[string]any) {
	t.Helper()
	var baseline map[string]any
	if err := json.Unmarshal([]byte(baselineJSON), &baseline); err != nil {
		t.Fatalf("parse python baseline: %v", err)
	}
	normalised, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal Go result: %v", err)
	}
	var goSide map[string]any
	if err := json.Unmarshal(normalised, &goSide); err != nil {
		t.Fatalf("reparse Go result: %v", err)
	}
	for _, group := range sortedKeys(baseline) {
		want := baseline[group]
		have := goSide[group]
		wantMap, wantIsMap := want.(map[string]any)
		haveMap, haveIsMap := have.(map[string]any)
		if wantIsMap && haveIsMap {
			for _, key := range sortedKeys(wantMap) {
				if !reflect.DeepEqual(wantMap[key], haveMap[key]) {
					t.Errorf("%s.%s\n Python: %s\n Go:     %s",
						group, key, describe(wantMap[key]), describe(haveMap[key]))
				}
			}
			continue
		}
		if !reflect.DeepEqual(want, have) {
			t.Errorf("%s\n Python: %s\n Go:     %s", group, describe(want), describe(have))
		}
	}
}

func sortedKeys(object map[string]any) []string {
	if object == nil {
		return nil
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	for index := 1; index < len(keys); index++ {
		for back := index; back > 0 && keys[back] < keys[back-1]; back-- {
			keys[back], keys[back-1] = keys[back-1], keys[back]
		}
	}
	return keys
}

func describe(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "<unencodable>"
	}
	if len(encoded) > 1200 {
		return string(encoded[:1200]) + "…"
	}
	return string(encoded)
}
