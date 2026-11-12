package store_test

import (
	"context"
	"testing"

	"github.com/es94111/vidora/internal/store"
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
