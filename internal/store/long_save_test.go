package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/corrections"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/testpg"
)

// A long recording has well over a thousand subtitles, and the application has one
// database connection. While a save waits for an answer per subtitle, no other request
// and no other job can do anything.
const (
	longTranscript = 1500
	maxRoundTrips  = 120
)

func TestPostgresLongTranscriptSavesInFewRoundTrips(t *testing.T) {
	ctx := t.Context()
	address, trips := countRoundTrips(t, testpg.URL(t))
	handle, err := db.OpenPostgres(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	records, videoID := longSaveStore(t, handle)
	measure := func(name string, save func() error) {
		t.Helper()
		before := trips.Load()
		if err := save(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		count := trips.Load() - before
		t.Logf("%s: %d round trips", name, count)
		if count > maxRoundTrips {
			t.Errorf("%s needs %d round trips for %d subtitles, want at most %d", name, count, longTranscript, maxRoundTrips)
		}
	}

	rows := make([]map[string]any, longTranscript)
	for i := range rows {
		rows[i] = map[string]any{"start_ms": i * 1000, "end_ms": i*1000 + 900,
			"source_text": fmt.Sprintf("sentence %d", i), "translated_text": fmt.Sprintf("第 %d 句", i)}
	}
	var saved []map[string]any
	measure("replace", func() (err error) {
		saved, err = records.ReplaceSegments(ctx, videoID, rows, nil, nil)
		return err
	})
	if len(saved) != longTranscript {
		t.Fatalf("saved %d subtitles, want %d", len(saved), longTranscript)
	}
	measure("proofread", func() error {
		updates, sources := []any{}, map[string]string{}
		for i, row := range saved {
			sources[textOf(row["id"])] = textOf(row["source_text"])
			if i%2 == 0 {
				updates = append(updates, []any{toInt(row["id"]), fmt.Sprintf("corrected %d", i)})
			}
		}
		result, err := records.ApplyAITranscriptCorrection(ctx, videoID, updates, nil, sources, ArchiveProofread)
		if err == nil && toInt(result["changed"]) != longTranscript/2 {
			err = fmt.Errorf("changed %v subtitles", result["changed"])
		}
		return err
	})
	measure("translate one batch", func() error {
		batch := []TranslationText{}
		for _, row := range saved[:20] {
			batch = append(batch, TranslationText{ID: toInt(row["id"]), Text: "新譯文"})
		}
		_, err := records.UpdateTranslations(ctx, videoID, batch, nil, nil, nil, nil)
		return err
	})

	rowsNow, cues, err := records.captionTracks(ctx, videoID, nil)
	if err != nil || len(rowsNow) != longTranscript {
		t.Fatalf("%d subtitles left (%v)", len(rowsNow), err)
	}
	for i, row := range rowsNow {
		source, translated := fmt.Sprintf("sentence %d", i), fmt.Sprintf("第 %d 句", i)
		if i%2 == 0 {
			source, translated = fmt.Sprintf("corrected %d", i), ""
		}
		if i < 20 {
			translated = "新譯文"
		}
		if toInt(row["ordinal"]) != int64(i) || textOf(row["source_text"]) != source || textOf(row["translated_text"]) != translated {
			t.Fatalf("subtitle %d is %v, want %q / %q", i, row, source, translated)
		}
	}
	if want := 20 + (longTranscript-20)/2; len(cues) != want {
		t.Fatalf("%d translation cues, want %d", len(cues), want)
	}
	for i, cue := range cues {
		if toInt(cue["ordinal"]) != int64(i) {
			t.Fatalf("translation cue %d has ordinal %v", i, cue["ordinal"])
		}
	}

	measure("dictionary", func() error {
		_, err := records.ApplyCorrectionRules(ctx, videoID, []corrections.Rule{{Source: "sentence", Target: "phrase"}}, nil)
		return err
	})
	rowsNow, cues, err = records.captionTracks(ctx, videoID, nil)
	if err != nil || len(cues) != 10 || textOf(rowsNow[21]["source_text"]) != "phrase 21" || textOf(rowsNow[22]["source_text"]) != "corrected 22" {
		t.Fatalf("after the dictionary: %d translation cues, %v, %v (%v)", len(cues), rowsNow[21], rowsNow[22], err)
	}
}

// The write holds the job's row and the only connection, so nobody can renew the lease
// meanwhile. The work it just finished must not be given away and paid for again.
func TestSaveLongerThanTheLeaseKeepsTheJob(t *testing.T) {
	ctx := t.Context()
	records, now, videoID, jobID := leasedJob(t, 120)
	segments, err := records.ReplaceSegments(ctx, videoID, []map[string]any{
		{"start_ms": 0, "end_ms": 900, "source_text": "one"}, {"start_ms": 1000, "end_ms": 1900, "source_text": "two"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := records.SaveProofreading(ctx, videoID, 0, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	slow := func([]byte) (any, int, error) {
		*now = now.Add(3 * time.Minute)
		return nil, 0, nil
	}
	lease := SubtitleWriteLease{JobID: jobID, Owner: "worker"}
	if _, err := records.TidyTranscript(ctx, videoID, map[int64]string{toInt(segments[0]["id"]): "first"}, nil, nil, slow, lease); err != nil {
		t.Fatal(err)
	}
	if ids, err := records.ReclaimExpiredJobs(ctx); err != nil || len(ids) != 0 {
		t.Errorf("the job was given away after its own save: %v (%v)", ids, err)
	}
	if kept, err := records.SaveJobCheckpoint(ctx, jobID, "worker", map[string]any{"ai_correction_done": true}); err != nil || kept == nil {
		t.Errorf("the job cannot record that its save is done: %v (%v)", kept, err)
	}
	*now = now.Add(3 * time.Minute)
	if ids, err := records.ReclaimExpiredJobs(ctx); err != nil || len(ids) != 1 {
		t.Errorf("a worker that stopped after its save kept the job: %v (%v)", ids, err)
	}
}

// A heartbeat sent in time may have to wait for another job's save. It counts from the
// moment it arrives.
func TestHeartbeatThatWaitedForTheDatabaseRenewsTheLease(t *testing.T) {
	ctx := t.Context()
	records, now, _, jobID := leasedJob(t, 120)
	busy, err := records.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Rollback() }()
	waiting := records.db.Stats().WaitCount
	type answer struct {
		alive bool
		err   error
	}
	beat := make(chan answer, 1)
	go func() {
		alive, err := records.HeartbeatJob(ctx, jobID, "worker", 120)
		beat <- answer{alive, err}
	}()
	for deadline := time.Now().Add(5 * time.Second); records.db.Stats().WaitCount == waiting; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the heartbeat did not wait for the connection")
		}
	}
	*now = now.Add(3 * time.Minute)
	if err := busy.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := <-beat; got.err != nil || !got.alive {
		t.Fatalf("heartbeat: alive %t (%v)", got.alive, got.err)
	}
	if ids, err := records.ReclaimExpiredJobs(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("the job was given away although its worker is alive: %v (%v)", ids, err)
	}
}

func leasedJob(t *testing.T, seconds float64) (*Store, *time.Time, string, string) {
	t.Helper()
	ctx := t.Context()
	handle, err := testpg.OpenForParity(t, ctx, t.TempDir()+"/vidora.sqlite3", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	records, videoID := longSaveStore(t, handle)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	records.SetClock(func() time.Time { return now })
	job, err := records.CreateJob(ctx, JobOptions{VideoID: videoID, Kind: "transcribe"})
	if err != nil {
		t.Fatal(err)
	}
	jobID := textOf(job["id"])
	if claimed, err := records.ClaimJob(ctx, jobID, "worker", seconds); err != nil || claimed == nil {
		t.Fatalf("claim: %v (%v)", claimed, err)
	}
	return records, &now, videoID, jobID
}

func longSaveStore(t *testing.T, handle *sql.DB) (*Store, string) {
	t.Helper()
	if _, err := Apply(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
	records := New(handle)
	video, err := records.CreateVideo(t.Context(), "長片", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	return records, textOf(video["id"])
}

// countRoundTrips puts a relay before the database that counts how often the client waits
// for an answer. Every such wait ends a message sequence with Sync, or is a simple query.
func countRoundTrips(t *testing.T, address string) (string, *atomic.Int64) {
	t.Helper()
	target, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	upstream, trips := target.Host, &atomic.Int64{}
	if target.Port() == "" {
		upstream = net.JoinHostPort(target.Hostname(), "5432")
	}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", upstream)
			if err != nil {
				client.Close()
				return
			}
			go func() {
				defer client.Close()
				_, _ = io.Copy(client, server)
			}()
			go func() {
				defer server.Close()
				relayRequests(server, client, trips)
			}()
		}
	}()
	query := target.Query()
	query.Set("sslmode", "disable") // the relay has to read what passes
	target.Host, target.RawQuery = listener.Addr().String(), query.Encode()
	return target.String(), trips
}

func relayRequests(server io.Writer, client io.Reader, trips *atomic.Int64) {
	header := make([]byte, 5)
	for first := 1; ; first = 0 { // only the first message has no type
		if _, err := io.ReadFull(client, header[first:]); err != nil {
			return
		}
		size := int64(binary.BigEndian.Uint32(header[1:])) - 4
		if _, err := server.Write(header[first:]); err != nil {
			return
		}
		if _, err := io.CopyN(server, client, size); err != nil {
			return
		}
		if first == 0 && (header[0] == 'S' || header[0] == 'Q') {
			trips.Add(1)
		}
	}
}
