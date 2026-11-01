package store_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// The write layer is checked the same way as the read layer: a scripted
// sequence of mutations runs through the Python implementation and through Go
// on two copies of the same fixture, and the observable library state after
// every step must agree. Generated identifiers are left out of the snapshots on
// purpose — they are random in both implementations — so what is compared is
// names, ordering, revisions, version counts and the errors, which is exactly
// what a user or a reader can observe.
//
// See scripts/export_store_writes.py for the script the two sides share.

// pythonWriteSnapshot runs the mutation script and returns its JSON baseline.
func pythonWriteSnapshot(t *testing.T, directory string) string {
	t.Helper()
	root := repoRoot(t)
	python := filepath.Join(root, ".venv", "bin", "python")
	if _, err := os.Stat(python); err != nil {
		t.Skip("no .venv python; run .venv/bin/python -m pip install -r requirements.txt")
	}
	command := exec.Command(python, filepath.Join("scripts", "export_store_writes.py"),
		"--fixture", filepath.Join(directory, "fixture.sqlite3"))
	command.Dir = root
	command.Env = append(os.Environ(),
		"VIDORA_DATABASE_KEY="+hex.EncodeToString(testKey),
		"PYTHONPATH="+root,
	)
	output, err := command.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("python write baseline failed: %v\n%s", err, exitErr.Stderr)
		}
		t.Fatalf("python write baseline failed: %v", err)
	}
	return string(output)
}

// writeHarness is the Go side of the shared mutation script.
type writeHarness struct {
	t      *testing.T
	ctx    context.Context
	store  *store.Store
	owner  string
	folder map[string]string
	video  map[string]string
}

func (h *writeHarness) refresh() {
	h.t.Helper()
	folders, err := h.store.ListFolders(h.ctx, nil, nil)
	if err != nil {
		h.t.Fatalf("list folders: %v", err)
	}
	h.folder = make(map[string]string, len(folders))
	for _, folder := range folders {
		h.folder[storeText(folder["name"])] = storeText(folder["id"])
	}
	videos, err := h.store.ListVideos(h.ctx, store.LibraryQuery{Limit: 1000})
	if err != nil {
		h.t.Fatalf("list videos: %v", err)
	}
	h.video = make(map[string]string, len(videos))
	for _, video := range videos {
		h.video[storeText(video["title"])] = storeText(video["id"])
	}
}

func (h *writeHarness) folderID(name string) string {
	h.refresh()
	id, present := h.folder[name]
	if !present {
		h.t.Fatalf("no folder named %q", name)
	}
	return id
}

func (h *writeHarness) videoID(title string) string {
	h.refresh()
	id, present := h.video[title]
	if !present {
		h.t.Fatalf("no video titled %q", title)
	}
	return id
}

func (h *writeHarness) snapshot() map[string]any {
	h.t.Helper()
	snapshot := map[string]any{}
	folders, err := h.store.ListFolders(h.ctx, nil, nil)
	if err != nil {
		h.t.Fatalf("snapshot folders: %v", err)
	}
	folderRows := make([]any, 0, len(folders))
	for _, folder := range folders {
		inFolder, err := h.store.ListVideos(h.ctx, store.LibraryQuery{
			FolderID: stringPointer(storeText(folder["id"])),
			Owner:    &h.owner,
		})
		if err != nil {
			h.t.Fatalf("snapshot folder videos: %v", err)
		}
		titles := make([]any, 0, len(inFolder))
		for _, video := range inFolder {
			titles = append(titles, video["title"])
		}
		folderRows = append(folderRows, map[string]any{
			"name":           folder["name"],
			"archived":       folder["archived"],
			"video_count":    folder["video_count"],
			"playable_count": folder["playable_count"],
			"revision":       folder["revision"],
			"titles":         titles,
		})
	}
	snapshot["folders"] = folderRows

	videos, err := h.store.ListVideos(h.ctx, store.LibraryQuery{Limit: 1000})
	if err != nil {
		h.t.Fatalf("snapshot videos: %v", err)
	}
	sort.SliceStable(videos, func(left, right int) bool {
		return storeText(videos[left]["title"]) < storeText(videos[right]["title"])
	})
	videoRows := make([]any, 0, len(videos))
	for _, video := range videos {
		videoID := storeText(video["id"])
		revision, err := h.store.SubtitleRevision(h.ctx, videoID, nil)
		if err != nil {
			h.t.Fatalf("snapshot revision: %v", err)
		}
		settings, _ := video["settings"].(map[string]any)
		segments, err := h.store.ListSegments(h.ctx, videoID, nil)
		if err != nil {
			h.t.Fatalf("snapshot segments: %v", err)
		}
		segmentRows := make([]any, 0, len(segments))
		for _, segment := range segments {
			words, _ := segment["word_timings"].([]any)
			segmentRows = append(segmentRows, []any{
				segment["ordinal"], segment["start_ms"], segment["end_ms"],
				segment["source_text"], segment["translated_text"],
				len(words), segment["speaker"],
			})
		}
		cues, err := h.store.ListTranslationCues(h.ctx, videoID, nil)
		if err != nil {
			h.t.Fatalf("snapshot cues: %v", err)
		}
		cueRows := make([]any, 0, len(cues))
		for _, cue := range cues {
			sources, _ := cue["source_segment_ids"].([]any)
			cueRows = append(cueRows, []any{
				cue["ordinal"], cue["start_ms"], cue["end_ms"], cue["text"], len(sources),
				cue["source_word_ranges"],
			})
		}
		versions, err := h.store.ListTranscriptVersions(h.ctx, videoID, nil)
		if err != nil {
			h.t.Fatalf("snapshot versions: %v", err)
		}
		versionRows := make([]any, 0, len(versions))
		for _, version := range versions {
			versionRows = append(versionRows, []any{
				version["kind"], version["revision"], version["reason"],
				version["segment_count"], version["translation_cue_count"],
			})
		}
		assets, err := h.store.ListReadingAssetVersions(h.ctx, videoID, nil)
		if err != nil {
			h.t.Fatalf("snapshot reading assets: %v", err)
		}
		assetRows := make([]any, 0, len(assets))
		for _, asset := range assets {
			assetRows = append(assetRows, []any{
				asset["kind"], asset["version"], asset["status"], asset["source_revision"],
			})
		}
		videoRows = append(videoRows, map[string]any{
			"title":                     video["title"],
			"translated_title":          video["translated_title"],
			"folder":                    video["folder_name"],
			"position":                  video["folder_position"],
			"archived":                  video["folder_archived"],
			"revision":                  revision,
			"filename":                  video["filename"],
			"media_type":                video["media_type"],
			"source_version":            video["current_source_version"],
			"has_media":                 video["has_media"],
			"favorite":                  video["favorite"],
			"tags":                      video["tags"],
			"caption_mode":              settings["caption_mode"],
			"caption_format":            settings["caption_format"],
			"font_size":                 settings["font_size"],
			"caption_language_override": settings["caption_language_override"],
			"segments":                  segmentRows,
			"cues":                      cueRows,
			"versions":                  versionRows,
			"reading_assets":            assetRows,
		})
	}
	snapshot["videos"] = videoRows

	undos, err := h.store.ListMoveUndos(h.ctx, h.owner)
	if err != nil {
		h.t.Fatalf("snapshot undos: %v", err)
	}
	undoRows := make([]any, 0, len(undos))
	for _, undo := range undos {
		undoRows = append(undoRows, undo["video_count"])
	}
	snapshot["undos"] = undoRows
	return snapshot
}

// classify maps an error to the same {kind, message} pair the Python baseline
// records, so a conflict and a validation error stay distinguishable.
func classify(err error) map[string]any {
	if err == nil {
		return nil
	}
	kind := "other"
	switch err.(type) {
	case *store.ConflictError:
		kind = "conflict"
	case *store.ValidationError:
		kind = "validation"
	}
	return map[string]any{"kind": kind, "message": err.Error()}
}

// TestWriteLayerMatchesPython replays the shared mutation script on both
// implementations and compares the resulting library state step by step.
func TestWriteLayerMatchesPython(t *testing.T) {
	directory := t.TempDir()
	baselineJSON := pythonWriteSnapshot(t, directory)

	handle, err := db.Open(context.Background(), filepath.Join(directory, "fixture.sqlite3"), testKey, db.Options{})
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	reads := store.New(handle)
	harness := &writeHarness{t: t, ctx: context.Background(), store: reads, owner: "owner-a"}

	// The fixture is the same one the read test uses; the script and the
	// snapshot must therefore start from an identical library.
	initial := map[string]any{"initial": harness.snapshot(), "steps": []any{}}

	steps := []struct {
		name string
		run  func() error
	}{
		{"create-folder", func() error {
			_, err := reads.CreateFolder(harness.ctx, "  新  資料夾  ", harness.owner)
			return err
		}},
		{"rename-folder", func() error {
			_, err := reads.UpdateFolder(harness.ctx, harness.folderID("新 資料夾"),
				map[string]any{"name": "改名後"}, &harness.owner)
			return err
		}},
		{"archive-folder", func() error {
			_, err := reads.UpdateFolder(harness.ctx, harness.folderID("改名後"),
				map[string]any{"archived": true}, &harness.owner)
			return err
		}},
		{"unarchive-folder", func() error {
			_, err := reads.UpdateFolder(harness.ctx, harness.folderID("改名後"),
				map[string]any{"archived": false}, &harness.owner)
			return err
		}},
		{"create-video", func() error {
			_, err := reads.CreateVideo(harness.ctx, "新影片",
				stringPointer(harness.folderID("改名後")),
				stringPointer("https://example.test/new"), harness.owner, "新譯名")
			return err
		}},
		{"move-one-video", func() error {
			_, err := reads.MoveVideos(harness.ctx, []string{harness.videoID("Alpha two")},
				harness.folderID("改名後"), harness.owner, true)
			return err
		}},
		{"undo-move", func() error {
			undos, err := reads.ListMoveUndos(harness.ctx, harness.owner)
			if err != nil {
				return err
			}
			_, err = reads.UndoMove(harness.ctx, storeText(undos[len(undos)-1]["id"]), harness.owner)
			return err
		}},
		{"move-again", func() error {
			_, err := reads.MoveVideos(harness.ctx, []string{harness.videoID("Alpha two")},
				harness.folderID("改名後"), harness.owner, true)
			return err
		}},
		{"reorder-folder", func() error {
			folderID := harness.folderID("改名後")
			snapshot, err := reads.FolderOrderSnapshot(harness.ctx, folderID, harness.owner)
			if err != nil {
				return err
			}
			order := make([]string, 0, 4)
			for index := len(snapshot["videos"].([]any)) - 1; index >= 0; index-- {
				order = append(order, storeText(snapshot["videos"].([]any)[index].(map[string]any)["id"]))
			}
			_, err = reads.ReorderFolderVideos(harness.ctx, folderID, order, harness.owner,
				toInt64(snapshot["revision"]))
			return err
		}},
		{"stale-reorder", func() error {
			folderID := harness.folderID("改名後")
			snapshot, err := reads.FolderOrderSnapshot(harness.ctx, folderID, harness.owner)
			if err != nil {
				return err
			}
			videos := snapshot["videos"].([]any)
			order := make([]string, 0, len(videos))
			for index := len(videos) - 1; index >= 0; index-- {
				order = append(order, storeText(videos[index].(map[string]any)["id"]))
			}
			_, err = reads.ReorderFolderVideos(harness.ctx, folderID, order, harness.owner, 0)
			return err
		}},
		{"undo-after-reorder", func() error {
			undos, err := reads.ListMoveUndos(harness.ctx, harness.owner)
			if err != nil {
				return err
			}
			_, err = reads.UndoMove(harness.ctx, storeText(undos[len(undos)-1]["id"]), harness.owner)
			return err
		}},
		{"replace-segments", func() error {
			_, err := reads.ReplaceSegments(harness.ctx, harness.videoID("Alpha one"), []map[string]any{
				{
					"start_ms": 0, "end_ms": 900,
					"source_text": "第一句", "translated_text": "First",
					"word_timings": []any{
						map[string]any{"text": "第一", "start_ms": 0, "end_ms": 400},
						map[string]any{"text": "句", "start_ms": 200, "end_ms": 900},
						map[string]any{"text": "越界", "start_ms": 800, "end_ms": 4000},
					},
				},
				{"start_ms": 900, "end_ms": 1800, "source_text": "第二句"},
				{"start_ms": 1800, "end_ms": 2700, "source_text": "", "translated_text": ""},
			}, nil, nil)
			return err
		}},
		{"update-settings", func() error {
			_, err := reads.UpdateSettings(harness.ctx, harness.videoID("Alpha one"), map[string]any{
				"caption_mode": "original", "caption_format": "ass", "font_size": 999,
				"font_color": "<script>",
				"glossary":   []any{map[string]any{"source": " a ", "target": "b"}},
			}, nil)
			return err
		}},
		{"update-video", func() error {
			_, err := reads.UpdateVideo(harness.ctx, harness.videoID("Alpha one"), map[string]any{
				"title": "改名影片", "tags": []any{" Z ", "z", "a"},
			}, &harness.owner)
			return err
		}},
		{"replace-media", func() error {
			_, _, err := reads.ReplaceMedia(harness.ctx, harness.videoID("改名影片"),
				"renamed.mp4", "media/renamed.mp4", "video/mp4")
			return err
		}},
		{"delete-video", func() error {
			_, err := reads.DeleteVideo(harness.ctx, harness.videoID("Beta one"), &harness.owner)
			return err
		}},
		{"archive-and-delete-folder", func() error {
			if _, err := reads.UpdateFolder(harness.ctx, harness.folderID("改名後"),
				map[string]any{"archived": true}, &harness.owner); err != nil {
				return err
			}
			_, err := reads.DeleteFolder(harness.ctx, harness.folderID("改名後"), &harness.owner)
			return err
		}},
	}

	observed := []any{}
	payload := map[string]any{"initial": initial["initial"], "steps": observed}
	for _, step := range steps {
		observed = append(observed, map[string]any{
			"name": step.name, "error": classify(step.run()), "state": harness.snapshot(),
		})
	}
	payload["steps"] = observed

	var baseline map[string]any
	if err := json.Unmarshal([]byte(baselineJSON), &baseline); err != nil {
		t.Fatalf("parse python baseline: %v", err)
	}
	normalised, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal Go result: %v", err)
	}
	var goSide map[string]any
	if err := json.Unmarshal(normalised, &goSide); err != nil {
		t.Fatalf("reparse Go result: %v", err)
	}
	if !reflect.DeepEqual(baseline["initial"], goSide["initial"]) {
		t.Fatalf("initial state differs\n Python: %s\n Go:     %s",
			describe(baseline["initial"]), describe(goSide["initial"]))
	}
	wantSteps, _ := baseline["steps"].([]any)
	haveSteps, _ := goSide["steps"].([]any)
	if len(wantSteps) != len(haveSteps) {
		t.Fatalf("step count: Python %d, Go %d", len(wantSteps), len(haveSteps))
	}
	for index := range wantSteps {
		want := wantSteps[index].(map[string]any)
		have := haveSteps[index].(map[string]any)
		name := want["name"]
		if !reflect.DeepEqual(want["error"], have["error"]) {
			t.Errorf("%v: error\n Python: %s\n Go:     %s",
				name, describe(want["error"]), describe(have["error"]))
		}
		if !reflect.DeepEqual(want["state"], have["state"]) {
			t.Errorf("%v: state\n Python: %s\n Go:     %s",
				name, describe(want["state"]), describe(have["state"]))
		}
	}
}

// stringPointer and storeText keep the harness readable.
func stringPointer(value string) *string { return &value }

func storeText(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func toInt64(value any) int64 {
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	default:
		return 0
	}
}
