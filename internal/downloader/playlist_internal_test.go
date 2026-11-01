package downloader

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/testsupport"
)

// TestPlaylistGolden replays the recorded yt-dlp output through the JSON
// sanitiser and BuildPlaylist, then compares the preview with Python's.
func TestPlaylistGolden(t *testing.T) {
	section := testsupport.MustMap(t, testsupport.Load(t, "testdata/downloader.json")["downloader"])
	rows := testsupport.MapsOf(t, section["playlists"])
	if len(rows) == 0 {
		t.Fatal("fixture has no playlist cases")
	}
	for _, row := range rows {
		t.Run(testsupport.Field(t, row, "name"), func(t *testing.T) {
			info, decodeErr := metadata([]byte(testsupport.Field(t, row, "stdout")))
			if decodeErr != nil {
				t.Fatalf("decode recorded stdout: %v", decodeErr)
			}
			playlist, buildErr := BuildPlaylist(info)
			testsupport.ExpectOutcome(t, row["outcome"],
				func() any {
					if buildErr != nil {
						t.Fatalf("unexpected error: %v", buildErr)
					}
					return roundTrip(t, playlist)
				},
				func() error { return buildErr },
			)
		})
	}
}

// TestPlaylistIsNeverNilSlices keeps the JSON shape stable: an empty preview
// still answers with [] rather than null.
func TestPlaylistIsNeverNilSlices(t *testing.T) {
	playlist, err := BuildPlaylist(map[string]any{
		"title": "只有一支",
		"entries": []any{
			map[string]any{"id": "abcdefghijk", "title": "一支"},
		},
	})
	if err != nil {
		t.Fatalf("BuildPlaylist: %v", err)
	}
	body, marshalErr := json.Marshal(playlist)
	if marshalErr != nil {
		t.Fatalf("marshal: %v", marshalErr)
	}
	if !strings.Contains(string(body), `"skipped_entries":[]`) {
		t.Fatalf("skipped_entries is not an empty array: %s", body)
	}
}

// TestPlaylistErrors pins the refusals the API turns into 400s.
func TestPlaylistErrors(t *testing.T) {
	cases := map[string]struct {
		info map[string]any
		want error
	}{
		"missing entries": {map[string]any{"title": "x"}, ErrNotPlaylist},
		"null entries":    {map[string]any{"entries": nil}, ErrNotPlaylist},
		"empty entries":   {map[string]any{"entries": []any{}}, ErrEmptyPlaylist},
		"all skipped": {map[string]any{"entries": []any{
			map[string]any{"id": "private", "availability": "private"},
		}}, nil},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			playlist, err := BuildPlaylist(testCase.info)
			if testCase.want != nil {
				if !errors.Is(err, testCase.want) {
					t.Fatalf("want %v, got %v", testCase.want, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if playlist.SkippedCount != 1 || len(playlist.Entries) != 0 {
				t.Fatalf("want one skipped position, got %+v", playlist)
			}
		})
	}
}

// TestSanitizeJSONOnlyRewritesValueTokens checks the NaN rewrite never reaches
// inside a string.
func TestSanitizeJSONOnlyRewritesValueTokens(t *testing.T) {
	cases := map[string]string{
		`{"a": NaN}`:                `{"a": null}`,
		`{"a": Infinity}`:           `{"a": null}`,
		`{"a": -Infinity}`:          `{"a": null}`,
		`{"a": "NaN"}`:              `{"a": "NaN"}`,
		`{"a": "hello Infinity x"}`: `{"a": "hello Infinity x"}`,
		`{"a": [NaN, 1, Infinity]}`: `{"a": [null, 1, null]}`,
		`{"a": NaNish}`:             `{"a": NaNish}`,
		`{"a": "quote \" NaN"}`:     `{"a": "quote \" NaN"}`,
	}
	for input, want := range cases {
		if got := string(sanitizeJSON([]byte(input))); got != want {
			t.Fatalf("sanitizeJSON(%s) = %s, want %s", input, got, want)
		}
	}
}

// TestSanitizeJSONKeepsNonFiniteNumbersDecodable is the reason the rewriter
// exists: encoding/json rejects NaN, and yt-dlp emits it for a missing duration.
func TestSanitizeJSONKeepsNonFiniteNumbersDecodable(t *testing.T) {
	info, err := metadata([]byte(`{"title":"a","duration": NaN,"filesize": Infinity}`))
	if err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if value, present := info["duration"]; !present || value != nil {
		t.Fatalf("want duration null, got %v", value)
	}
}

// roundTrip renders a value the way the HTTP layer would, so the comparison sees
// the same JSON both sides.
func roundTrip(t *testing.T, value any) any {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return decoded
}
