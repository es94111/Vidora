package store_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

func TestListVideosSearchesSourceURLWithinOwnerFilter(t *testing.T) {
	reads := openMigratedStore(t)
	ctx := context.Background()
	owner := "owner-a@example.com"
	otherOwner := "owner-b@example.com"
	needle := "source-url-search-7a"
	ownerURL := "https://media.example/watch?v=" + needle
	otherURL := "https://media.example/watch?v=" + needle
	unmatchedURL := "https://media.example/watch?v=elsewhere"

	owned, err := reads.CreateVideo(ctx, "Owner video", nil, &ownerURL, owner, "")
	if err != nil {
		t.Fatalf("create owned video: %v", err)
	}
	if _, err := reads.CreateVideo(ctx, "Other owner video", nil, &otherURL, otherOwner, ""); err != nil {
		t.Fatalf("create other owner's video: %v", err)
	}
	if _, err := reads.CreateVideo(ctx, "Unmatched video", nil, &unmatchedURL, owner, ""); err != nil {
		t.Fatalf("create unmatched video: %v", err)
	}

	archived := false
	query := store.LibraryQuery{Owner: &owner, Archived: &archived, Search: needle}
	videos, err := reads.ListVideos(ctx, query)
	if err != nil {
		t.Fatalf("list videos: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("matched %d videos, want only the owner's URL match: %#v", len(videos), videos)
	}
	if got := videos[0]["id"]; got != owned["id"] {
		t.Fatalf("matched video id = %v, want %v", got, owned["id"])
	}
	count, err := reads.CountVideos(ctx, query)
	if err != nil {
		t.Fatalf("count videos: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}

	query.Search = "Owner video"
	videos, err = reads.ListVideos(ctx, query)
	if err != nil {
		t.Fatalf("list videos by title: %v", err)
	}
	if len(videos) != 1 || videos[0]["id"] != owned["id"] {
		t.Fatalf("title search changed unexpectedly: %#v", videos)
	}
}

func TestLibraryFiltersPreserveSQLiteTextMatching(t *testing.T) {
	ctx := context.Background()
	handle, err := testpg.OpenForParity(t, ctx, filepath.Join(t.TempDir(), "library.sqlite3"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatal(err)
	}
	library := store.New(handle)
	const owner = "owner@example.com"
	original, err := library.CreateFolder(ctx, "École", owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.CreateFolder(ctx, "ÉCOLE", owner); err == nil {
		t.Fatal("allowed an ASCII case variant of an existing folder name")
	}
	variant, err := library.CreateFolder(ctx, "école", owner)
	if err != nil {
		t.Fatalf("SQLite distinguishes the accented variants: %v", err)
	}
	if _, err := library.UpdateFolder(ctx, variant["id"].(string), map[string]any{"name": original["name"]}, nil); err == nil {
		t.Fatal("renamed a folder to an existing name")
	}

	video, err := library.CreateVideo(ctx, "Éclair\x01\x00hidden", nil, nil, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	videoID := video["id"].(string)
	if _, err := library.UpdateVideo(ctx, videoID, map[string]any{"tags": []any{"Étiquette", "prefix\x00suffix", "\x01"}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name  string
		query store.LibraryQuery
		match bool
	}{
		{"ASCII title case", store.LibraryQuery{Search: "ÉCLAIR"}, true},
		{"accented title case", store.LibraryQuery{Search: "éclair"}, false},
		{"text after NUL", store.LibraryQuery{Search: "hidden"}, false},
		{"encoded SOH", store.LibraryQuery{Search: "\x01"}, true},
		{"unrelated STX", store.LibraryQuery{Search: "\x02"}, false},
		{"NUL in pattern", store.LibraryQuery{Search: "Éclair\x01\x00ignored"}, true},
		{"no trailing wildcard after NUL", store.LibraryQuery{Search: "Éclair\x00ignored"}, false},
		{"escaped wildcard", store.LibraryQuery{Search: "%"}, false},
		{"ASCII tag case", store.LibraryQuery{Tags: []string{"ÉTIQUETTE"}}, true},
		{"accented tag case", store.LibraryQuery{Tags: []string{"étiquette"}, TagMode: "or"}, false},
		{"JSON tag before NUL", store.LibraryQuery{Tags: []string{"prefix"}}, true},
		{"JSON tag with NUL", store.LibraryQuery{Tags: []string{"prefix\x00suffix"}}, false},
		{"literal SOH tag", store.LibraryQuery{Tags: []string{"\x01"}}, true},
	} {
		t.Run(check.name, func(t *testing.T) {
			want := 0
			if check.match {
				want = 1
			}
			videos, err := library.ListVideos(ctx, check.query)
			if err != nil || len(videos) != want || (want == 1 && videos[0]["id"] != videoID) {
				t.Fatalf("matched %d videos, want %d: %v", len(videos), want, err)
			}
			if count, err := library.CountVideos(ctx, check.query); err != nil || count != want {
				t.Fatalf("count = %d, want %d: %v", count, want, err)
			}
		})
	}
}
