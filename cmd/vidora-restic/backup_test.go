package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/readingvoice"
)

func TestDownloadPacerSharesBudgetBetweenObjects(t *testing.T) {
	pace := &downloadPacer{bytesPerSecond: 1}
	first := pacedReader{ctx: context.Background(), reader: strings.NewReader("first"), pace: pace}
	buffer := make([]byte, 8)
	if n, err := first.Read(buffer); n != 5 || err != nil {
		t.Fatalf("first read = %d, %v", n, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	second := pacedReader{ctx: ctx, reader: strings.NewReader("second"), pace: pace}
	if n, err := second.Read(buffer); n != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second object bypassed the previous object's limit: %d, %v", n, err)
	}
}

func TestDownloadObjectStopsAfterBodyStalls(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "4")
				w.Header().Set("ETag", `"object"`)
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "a")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			storage, err := media.NewS3StorageWithCredentials("media", "local", server.URL, media.Credentials{})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			info := media.S3ObjectInfo{Size: 4, ETag: `"object"`}
			_, err = downloadObject(ctx, storage, "clip", info, filepath.Join(t.TempDir(), "clip"), nil, 100*time.Millisecond)
			if !errors.Is(err, errObjectStalled) {
				t.Fatalf("download error = %v, want stalled body error", err)
			}
		})
	}
}

func TestReadingBackupKeepsOnlyRecoverableAttempts(t *testing.T) {
	const audioKey = "reading-speech/g/a.mp3"
	const receiptKey = audioKey + ".json"
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, tc := range []struct {
		name      string
		audio     bool
		published bool
		meterOnly bool
		receipt   *readingvoice.SavedReceipt
		want      []string
	}{
		{name: "receipt before audio", receipt: &readingvoice.SavedReceipt{Size: 4, SHA256: hash}},
		{name: "audio without receipt", audio: true},
		{name: "matching pair", audio: true, receipt: &readingvoice.SavedReceipt{Size: 4, SHA256: hash}, want: []string{audioKey, receiptKey}},
		{name: "mismatch", audio: true, receipt: &readingvoice.SavedReceipt{Size: 5, SHA256: hash}},
		{name: "failure receipt", receipt: &readingvoice.SavedReceipt{FailureCode: "timeout"}, want: []string{receiptKey}},
		{name: "meter-only receipt", meterOnly: true, receipt: &readingvoice.SavedReceipt{Size: 4, SHA256: hash}, want: []string{receiptKey}},
		{name: "published audio", audio: true, published: true, want: []string{audioKey}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stage := t.TempDir()
			var objects []mediaObject
			write := func(key string, data []byte) {
				t.Helper()
				path := filepath.Join(stage, "media", filepath.FromSlash(key))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
				objects = append(objects, mediaObject{Key: key, Size: int64(len(data)), SHA256: hash})
			}
			if tc.audio {
				write(audioKey, []byte("clip"))
			}
			if tc.receipt != nil {
				data, err := json.Marshal(tc.receipt)
				if err != nil {
					t.Fatal(err)
				}
				write(receiptKey, data)
			}
			required := map[string]bool{}
			if !tc.meterOnly {
				required[audioKey] = tc.published
			}
			got, err := completeReadingMedia(stage, required, []string{receiptKey}, objects)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, object := range got {
				keys = append(keys, object.Key)
			}
			disk := gotKeysOnDisk(t, stage, audioKey, receiptKey)
			if !slices.Equal(disk, tc.want) || !slices.Equal(keys, tc.want) {
				t.Fatalf("listed keys = %v, on disk = %v, want %v", keys, disk, tc.want)
			}
		})
	}
}

func gotKeysOnDisk(t *testing.T, stage string, keys ...string) []string {
	t.Helper()
	var present []string
	for _, key := range keys {
		if _, err := os.Stat(filepath.Join(stage, "media", filepath.FromSlash(key))); err == nil {
			present = append(present, key)
		} else if !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return present
}

func TestStageDirOnlyReclaimsInterruptedRuns(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{capturePrefix + "42", restorePrefix + "69", capturePrefix + "notes", "dataset"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	newDir, err := newStageDir(root, capturePrefix)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, capturePrefix+"42")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("abandoned run was kept: %v", err)
	}
	for _, name := range []string{newDir, filepath.Join(root, restorePrefix+"69"), filepath.Join(root, capturePrefix+"notes"), filepath.Join(root, "dataset")} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
}
