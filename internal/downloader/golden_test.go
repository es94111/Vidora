package downloader_test

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/testsupport"
)

// TestDownloaderGolden compares the importer's URL policy and YouTube helpers
// against the frozen baseline in testdata/downloader.json, captured from the
// reference implementation during the port.
func TestDownloaderGolden(t *testing.T) {
	section := testsupport.MustMap(t, testsupport.Load(t, "testdata/downloader.json")["downloader"])
	checks := map[string]func(t *testing.T, want any){
		"constants":  checkConstants,
		"addresses":  checkAddresses,
		"validate":   checkValidate,
		"location":   checkLocation,
		"youtube":    checkYouTube,
		"thumbnails": checkThumbnails,
		"limits":     checkLimits,
	}
	names := make([]string, 0, len(checks))
	for name := range checks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		want, present := section[name]
		if !present {
			t.Fatalf("fixture has no %s section", name)
		}
		t.Run(name, func(t *testing.T) {
			checks[name](t, want)
		})
	}
}

func checkConstants(t *testing.T, want any) {
	t.Helper()
	statuses := make([]int, 0, len(downloader.RedirectStatuses))
	for status := range downloader.RedirectStatuses {
		statuses = append(statuses, status)
	}
	sort.Ints(statuses)

	extensions := make([]string, 0, len(downloader.VideoExtensions))
	for extension := range downloader.VideoExtensions {
		extensions = append(extensions, extension)
	}
	sort.Strings(extensions)

	testsupport.CompareJSON(t, want, map[string]any{
		"blocked_message":        downloader.BlockedMessage,
		"duration_limit_message": downloader.DurationLimitMessage,
		"max_redirects":          downloader.MaxRedirects,
		"redirect_statuses":      statuses,
		"size_limit_message":     downloader.SizeLimitMessage,
		"user_agent":             downloader.UserAgent,
		"video_extensions":       extensions,
	})
}

func checkAddresses(t *testing.T, want any) {
	t.Helper()
	for _, row := range testsupport.MapsOf(t, want) {
		address := testsupport.Field(t, row, "address")
		if got := downloader.IsPublicAddress(address); got != row["public"] {
			t.Fatalf("%s: want public=%v, got %v", address, row["public"], got)
		}
	}
}

func checkValidate(t *testing.T, want any) {
	t.Helper()
	// Every row shares one lookup table, so a stub answers by name the same way
	// the exported Python run did.
	for _, row := range testsupport.MapsOf(t, want) {
		raw := testsupport.Field(t, row, "url")
		guard := &downloader.Guard{Resolve: resolverFor(t, row["addresses"])}
		value, err := guard.Validate(context.Background(), raw)
		testsupport.ExpectOutcome(t, row["outcome"],
			func() any { return value },
			func() error { return err })
		if err != nil && value != "" {
			t.Fatalf("%q: returned both %q and %v", raw, value, err)
		}
	}
}

func checkLocation(t *testing.T, want any) {
	t.Helper()
	for _, row := range testsupport.MapsOf(t, want) {
		current := testsupport.Field(t, row, "current")
		location, _ := row["location"].(string)
		guard := &downloader.Guard{Resolve: locationResolver}
		value, err := guard.LocationTarget(context.Background(), current, location)
		testsupport.ExpectOutcome(t, row["outcome"],
			func() any { return value },
			func() error { return err })
	}
}

func checkYouTube(t *testing.T, want any) {
	t.Helper()
	for _, row := range testsupport.MapsOf(t, want) {
		raw := testsupport.Field(t, row, "url")
		if got := downloader.IsYouTubePlaylistURL(raw); got != row["playlist"] {
			t.Fatalf("%q: want playlist=%v, got %v", raw, row["playlist"], got)
		}
		videoID := "abcdefghijk"
		single, ok := downloader.YouTubeSingleVideoURL(raw)
		if row["single"] == nil {
			if ok {
				t.Fatalf("%q: want no single target, got %q", raw, single)
			}
		} else if want := testsupport.Text(t, row["single"]); !ok || single != want {
			t.Fatalf("%q: want single %q, got %q (found %v)", raw, want, single, ok)
		}
		if got, want := downloader.YouTubeThumbnailURL(raw, videoID), testsupport.Text(t, row["thumbnail"]); got != want {
			t.Fatalf("%q: want thumbnail %q, got %q", raw, want, got)
		}
	}
}

func checkThumbnails(t *testing.T, want any) {
	t.Helper()
	for _, row := range testsupport.MapsOf(t, want) {
		value := testsupport.Field(t, row, "value")
		videoID := testsupport.Field(t, row, "video_id")
		got := downloader.YouTubeThumbnailURL(value, videoID)
		testsupport.ExpectOutcome(t, row["outcome"],
			func() any { return got },
			func() error { return errors.New("thumbnail lookup never fails") })
	}
}

func checkLimits(t *testing.T, want any) {
	t.Helper()
	for _, row := range testsupport.MapsOf(t, want) {
		info := testsupport.MustMap(t, row["info"])
		filter := downloader.LimitFilter(numberOrZero(t, row["max_bytes"]), numberOrZero(t, row["max_duration_ms"]))
		message := filter(info)
		testsupport.ExpectOutcome(t, row["outcome"],
			func() any {
				if message == "" {
					return nil
				}
				return message
			},
			func() error { return errors.New("the limit filter never fails") })
	}
}

// locationResolver answers the names the redirect cases use; anything else fails
// to look up, which Python reported as "cannot reach".
func locationResolver(_ context.Context, host string) ([]string, error) {
	switch host {
	case "cdn.example.com", "other.example.com":
		return []string{"93.184.216.34"}, nil
	case "localhost", "127.0.0.1":
		return []string{"127.0.0.1"}, nil
	case "169.254.169.254":
		return []string{"169.254.169.254"}, nil
	}
	return nil, errors.New("no dns")
}

func numberOrZero(t *testing.T, want any) int64 {
	t.Helper()
	if want == nil {
		return 0
	}
	return int64(testsupport.Number(t, want))
}

// resolverFor turns a recorded address list into an injected resolver. A null
// list means the lookup itself failed, which Python reported separately from a
// resolved-but-private answer.
func resolverFor(t *testing.T, want any) downloader.Resolver {
	t.Helper()
	if want == nil {
		return func(context.Context, string) ([]string, error) {
			return nil, errors.New("no dns")
		}
	}
	addresses := testsupport.TextsOf(t, want)
	return func(context.Context, string) ([]string, error) {
		return addresses, nil
	}
}
