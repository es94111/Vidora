package web

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/es94111/vidora/internal/usage"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testsupport"
)

type savedSpeechProvider struct {
	readingSpeechStub
	calls      atomic.Int32
	configured atomic.Bool
	model      string
	audio      []byte
	onCall     func(int32) error
}

func (p *savedSpeechProvider) Providers(context.Context) []string {
	if p.configured.Load() {
		return []string{"openai", "elevenlabs"}
	}
	return nil
}

func (p *savedSpeechProvider) ResolveSynthesis(_ string, voice string) (readingvoice.SynthesisSettings, error) {
	if voice == "" {
		voice = "test_voice"
	}
	return readingvoice.SynthesisSettings{Model: p.model, Voice: voice, VoiceLabel: voice, OutputProfile: "mp3"}, nil
}

func (p *savedSpeechProvider) Synthesize(_ context.Context, _, voice, _ string) (*readingvoice.Result, error) {
	count := p.calls.Add(1)
	if p.onCall != nil {
		if err := p.onCall(count); err != nil {
			return nil, err
		}
	}
	cost := int64(44)
	audio := p.audio
	if audio == nil {
		audio = testsupport.ReadingMP3()
	}
	return &readingvoice.Result{Audio: audio, Voice: voice,
		Model: p.model, UpstreamStatus: http.StatusOK, ReportedChars: &cost, ProviderRequestID: "request-test"}, nil
}

type savedSpeechFixture struct {
	*translateJobFixture
	provider *savedSpeechProvider
	cookie   *http.Cookie
	base     string
	revision string
}

func makeSavedSpeechFixture(t *testing.T, storage media.Storage) *savedSpeechFixture {
	t.Helper()
	f := newTranslateJobFixture(t, []map[string]any{englishSource(1, 0, 1000, strings.Repeat("a", 2200))})
	f.server.storage = storage
	provider := &savedSpeechProvider{model: "test-model"}
	provider.configured.Store(true)
	f.server.readingSpeech = provider
	wireUsageTracking(f)
	cookie := signedIn(t, f.server.sessions, f.owner)
	return &savedSpeechFixture{translateJobFixture: f, provider: provider, cookie: cookie,
		base: "/api/videos/" + f.videoID + "/reading/speech/generations", revision: readingRevision(t, f, cookie)}
}

func savedLocalStorage(t *testing.T) *media.LocalStorage {
	t.Helper()
	storage, err := media.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return storage
}

func (f *savedSpeechFixture) request(method, path string, payload map[string]any, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	resp := adminRequest(f.t, f.server, method, path, f.cookie, "application/json", payload)
	if resp.Code != want {
		f.t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.Code, want, resp.Body)
	}
	return resp
}

func (f *savedSpeechFixture) lookup() map[string]any {
	return decodeJSON(f.t, f.request(http.MethodGet, f.base+"?kind=transcript_original&provider=openai", nil, 200))
}

func (f *savedSpeechFixture) start(request, mode, expected string, confirmed bool, want int) map[string]any {
	return decodeJSON(f.t, f.request(http.MethodPost, f.base, map[string]any{
		"kind": "transcript_original", "provider": "openai", "revision": f.revision,
		"request_id": request, "mode": mode, "expected_generation_id": expected, "confirmed": confirmed,
	}, want))
}

func (f *savedSpeechFixture) version(id string) *store.ReadingSpeechGeneration {
	f.t.Helper()
	g, err := f.server.store.ReadingSpeechGeneration(context.Background(), f.owner, f.videoID, id)
	if err != nil || g == nil {
		f.t.Fatalf("generation %s: %v, %v", id, g, err)
	}
	return g
}

func (f *savedSpeechFixture) complete() string {
	f.t.Helper()
	g := f.start("first-generation", "reuse", "", false, 202)
	id := textOf(g["id"])
	for range int(numberOf(g["total_parts"])) {
		f.server.tickReadingSpeech(context.Background())
	}
	if f.version(id).State != store.ReadingSpeechActive {
		f.t.Fatal("first generation did not publish")
	}
	return id
}

func (f *savedSpeechFixture) costs() (int, int64) {
	f.t.Helper()
	var calls int
	var cost int64
	err := f.server.db.QueryRowContext(context.Background(),
		"SELECT COUNT(*), COALESCE(SUM(reported_chars),0) FROM ai_usage WHERE operation='reading_tts' AND status IN ('success','error')").
		Scan(&calls, &cost)
	if err != nil {
		f.t.Fatal(err)
	}
	return calls, cost
}

func openSecondReadingNodeDB(t *testing.T, existing *sql.DB) *sql.DB {
	t.Helper()
	ctx := context.Background()
	var second *sql.DB
	var err error
	if db.IsPostgres(existing) {
		var database string
		if err := existing.QueryRowContext(ctx, "SELECT current_database()").Scan(&database); err != nil {
			t.Fatal(err)
		}
		connection, err := url.Parse(os.Getenv("VIDORA_TEST_POSTGRES_URL"))
		if err != nil {
			t.Fatal(err)
		}
		connection.Path = "/" + database
		opened, err := db.OpenPostgres(ctx, connection.String())
		if err != nil {
			t.Fatal(err)
		}
		second = opened
	} else {
		var index int
		var schema, path string
		if err := existing.QueryRowContext(ctx, "PRAGMA database_list").Scan(&index, &schema, &path); err != nil {
			t.Fatal(err)
		}
		second, err = db.Open(ctx, path, bytes.Repeat([]byte{0x5a}, 32), db.Options{})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = second.Close() })
	return second
}

func TestSavedReadingSpeechPlaybackAcrossWorkersWithoutKey(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	if lookup := f.lookup(); lookup["status"] != "not_generated" || f.provider.calls.Load() != 0 {
		t.Fatalf("lookup sent upstream or had an unexpected status: %v", lookup)
	}
	id := textOf(f.start("first-generation", "reuse", "", false, 202)["id"])
	if duplicate := f.start("second-tab-generation", "reuse", "", false, 202); duplicate["id"] != id {
		t.Fatalf("duplicate generation: %v", duplicate)
	}
	secondDB := openSecondReadingNodeDB(t, f.server.db)
	second, err := New(Options{StaticDir: f.server.staticDir, DB: secondDB, Store: store.New(secondDB),
		Sessions: f.server.sessions, Media: f.server.storage, Usage: usage.New(secondDB, nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	second.readingSpeech = f.provider
	ctx := context.Background()
	var concurrent sync.WaitGroup
	for _, worker := range []*Server{f.server, second} {
		concurrent.Go(func() { worker.tickReadingSpeech(ctx) })
	}
	concurrent.Wait()
	early := adminRequest(t, second, http.MethodGet, f.base+"/"+id+"/parts/0", f.cookie, "", nil)
	if early.Code != 200 || !bytes.Equal(early.Body.Bytes(), testsupport.ReadingMP3()) {
		t.Fatalf("first part = %d %s", early.Code, early.Body)
	}
	for range f.version(id).Total {
		second.tickReadingSpeech(ctx)
	}
	total := f.version(id).Total
	if total < 2 || f.provider.calls.Load() != int32(total) {
		t.Fatalf("got %d provider calls for %d segments", f.provider.calls.Load(), total)
	}

	f.provider.configured.Store(false)
	cookie := signedIn(t, f.server.sessions, f.owner)
	resp := adminRequestWithHeaders(t, second, http.MethodGet, f.base+"/"+id+"/parts/0", cookie,
		map[string]string{"Range": "bytes=0-2", "X-Reading-Request-Id": "playback-no-provider"}, nil, 0)
	if resp.Code != 206 || resp.Body.String() != "ID3" || resp.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("play after key removal = %d %s", resp.Code, resp.Body)
	}
	invalid := adminRequestWithHeaders(t, second, http.MethodGet, f.base+"/"+id+"/parts/0", cookie,
		map[string]string{"Range": "bytes=0-2,4-6"}, nil, 0)
	if invalid.Code != 416 || invalid.Header().Get("Content-Range") == "" ||
		!strings.HasPrefix(invalid.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("invalid single-range contract: %d %v", invalid.Code, invalid.Header())
	}

	foreign := signedIn(t, f.server.sessions, adminTestViewer)
	for _, path := range []string{f.base + "?kind=transcript_original", f.base + "/" + id, f.base + "/" + id + "/parts/0"} {
		if got := adminRequest(t, second, http.MethodGet, path, foreign, "", nil); got.Code != 404 {
			t.Fatalf("foreign access %s returned %d", path, got.Code)
		}
	}
	legacy := strings.TrimSuffix(f.base, "/generations")
	reply := f.request(http.MethodPost, legacy, map[string]any{"kind": "transcript_original", "provider": "openai",
		"revision": f.revision, "part": 0}, 200)
	if reply.Header().Get("Content-Type") != "audio/mpeg" || reply.Header().Get("X-Reading-Speech-Parts") != fmt.Sprint(total) {
		t.Fatalf("legacy playback headers: %v", reply.Header())
	}
	if calls, chars := f.costs(); calls != total || chars != int64(total)*44 {
		t.Fatalf("metered %d calls and %d chars after cached playback", calls, chars)
	}
}

func TestSavedReadingSpeechReplacementKeepsOldAndRetriesOnlyMissing(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	old := f.complete()
	ctx := context.Background()
	f.provider.onCall = func(count int32) error {
		if count == int32(f.version(old).Total+2) {
			return readingvoice.SavedFailure(readingvoice.CodeTimeout)
		}
		return nil
	}
	f.start("unsafe-replace", "regenerate", old, false, 400)
	replacement := textOf(f.start("confirm-replace", "regenerate", old, true, 202)["id"])
	f.server.tickReadingSpeech(ctx)
	f.server.tickReadingSpeech(ctx)
	pending := f.version(replacement)
	if pending.Ready != 1 || !pending.NeedsNewAttempt || pending.Problem != readingvoice.CodeTimeout {
		t.Fatalf("replacement must stop on an uncertain attempt: %+v", pending)
	}
	f.request(http.MethodGet, f.base+"/"+old+"/parts/0", nil, 200)
	retry := f.base + "/" + replacement + "/retry"
	f.request(http.MethodPost, retry, map[string]any{"request_id": "retry-without-confirmation"}, 409)
	f.request(http.MethodPost, retry, map[string]any{"request_id": "retry-confirmed", "confirmed": true}, 202)
	f.provider.onCall = nil
	for range pending.Total {
		f.server.tickReadingSpeech(ctx)
	}
	f.request(http.MethodGet, f.base+"/"+old+"/parts/0", nil, 404)
	if g := f.version(replacement); g.State != store.ReadingSpeechActive || g.Ready != g.Total {
		t.Fatalf("replacement did not publish: %+v", g)
	}
	if calls := f.provider.calls.Load(); calls != int32(pending.Total*2+1) {
		t.Fatalf("replacement attempted %d calls for two %d-part versions", calls, pending.Total)
	}
}

func TestSavedReadingSpeechRecoversDurableAudioAfterMetadataFailure(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	id := textOf(f.start("commit-fault-generation", "reuse", "", false, 202)["id"])
	ctx := context.Background()
	statement := `CREATE TRIGGER vidora_test_failed_commit BEFORE UPDATE ON reading_speech_parts
		WHEN NEW.state='ready' BEGIN SELECT RAISE(ABORT, 'simulated publish failure'); END`
	remove := "DROP TRIGGER vidora_test_failed_commit"
	if db.IsPostgres(f.server.db) {
		if _, err := f.server.db.ExecContext(ctx, `CREATE FUNCTION vidora_test_reading_commit() RETURNS trigger
			LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'simulated publish failure'; END; $$`); err != nil {
			t.Fatal(err)
		}
		statement = "CREATE TRIGGER vidora_test_failed_commit BEFORE UPDATE ON reading_speech_parts FOR EACH ROW WHEN (NEW.state='ready') EXECUTE FUNCTION vidora_test_reading_commit()"
		remove += " ON reading_speech_parts"
	}
	if _, err := f.server.db.ExecContext(ctx, statement); err != nil {
		t.Fatal(err)
	}
	f.server.tickReadingSpeech(ctx)
	if f.provider.calls.Load() != 1 || f.version(id).Ready != 0 {
		t.Fatal("expected a durable provider result before the failed metadata commit")
	}
	if _, err := f.server.db.ExecContext(ctx, remove); err != nil {
		t.Fatal(err)
	}
	f.server.tickReadingSpeech(ctx)
	if f.version(id).Ready != 1 || f.provider.calls.Load() != 1 {
		t.Fatal("recovery failed to promote the private staging file")
	}
	resp := f.request(http.MethodGet, f.base+"/"+id+"/parts/0", nil, 200)
	if calls, chars := f.costs(); calls != 1 || chars != 44 || !bytes.Equal(resp.Body.Bytes(), testsupport.ReadingMP3()) {
		t.Fatalf("recovery produced %d calls, %d billed chars, audio %s", calls, chars, resp.Body)
	}
}

func TestSavedReadingSpeechPrivateS3RepairAndOrphanCleanup(t *testing.T) {
	var mux sync.Mutex
	objects := map[string][]byte{}
	// The mock bucket rejects anonymous requests, just like the private store.
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "private bucket", http.StatusForbidden)
			return
		}
		mux.Lock()
		defer mux.Unlock()
		switch r.Method {
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "write failed", 500)
				return
			}
			objects[r.URL.Path] = data
		case http.MethodGet:
			if data, ok := objects[r.URL.Path]; ok {
				_, _ = w.Write(data)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(bucket.Close)
	storage, err := media.NewS3StorageWithCredentials("private", "us-east-1", bucket.URL,
		media.Credentials{AccessKey: "test-key", SecretKey: "test-fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	f := makeSavedSpeechFixture(t, storage)
	id := f.complete()
	ctx := context.Background()
	part, err := f.server.store.ReadingSpeechPart(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	mux.Lock()
	objects["/private/"+part.ObjectKey] = []byte(strings.Repeat("x", int(part.Size)))
	mux.Unlock()
	f.request(http.MethodGet, f.base+"/"+id+"/parts/0", nil, 409)
	if lookup := f.lookup(); lookup["status"] != "needs_repair" || f.provider.calls.Load() != int32(f.version(id).Total) {
		t.Fatalf("damaged audio triggered generation or wrong status: %v", lookup)
	}
	f.request(http.MethodDelete, f.base+"?kind=transcript_original", nil, 204)
	f.request(http.MethodGet, f.base+"/"+id+"/parts/0", nil, 404)
	f.server.store.SetClock(func() time.Time { return time.Now().Add(time.Hour) })
	f.server.cleanReadingSpeech(ctx)
	mux.Lock()
	remaining := len(objects)
	mux.Unlock()
	if remaining != 0 {
		t.Fatalf("%d retired bucket objects were left behind", remaining)
	}
	if _, err := f.server.store.ReadingSpeechPart(ctx, id, 0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("retired part remains readable: %v", err)
	}
}

func TestLegacySavedReadingWaitsForAlreadyClaimedPart(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	id := textOf(f.start("background-owned", "reuse", "", false, 202)["id"])
	ctx := context.Background()
	work, err := f.server.store.ClaimReadingSpeechPart(ctx, id, 0)
	if err != nil || work == nil {
		t.Fatalf("claim: %v %v", work, err)
	}
	g := f.version(id)
	started, release := make(chan struct{}), make(chan struct{})
	f.provider.onCall = func(_ int32) error {
		close(started)
		<-release
		return nil
	}
	background := make(chan error, 1)
	go func() {
		_, err := f.server.generateReadingSpeechPart(ctx, g, work, "spoken text")
		background <- err
	}()
	<-started
	reply := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reply <- adminRequest(t, f.server, http.MethodPost, strings.TrimSuffix(f.base, "/generations"), f.cookie,
			"application/json", map[string]any{"kind": "transcript_original", "provider": "openai", "revision": f.revision, "part": 0, "request_id": "legacy-waiter"})
	}()
	select {
	case early := <-reply:
		close(release)
		<-background
		t.Fatalf("legacy request returned %d before the shared lease settled", early.Code)
	case <-time.After(100 * time.Millisecond):
		close(release)
	}
	if err := <-background; err != nil {
		t.Fatal(err)
	}
	select {
	case response := <-reply:
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "audio/mpeg" ||
			response.Header().Get("X-Reading-Event-Id") == "" || f.provider.calls.Load() != 1 {
			t.Fatalf("leased part = %d %s, calls %d", response.Code, response.Body, f.provider.calls.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiting HTTP request did not receive the committed MP3")
	}
	var cacheHits int
	if err := f.server.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_usage WHERE generation_id=? AND status='cache_hit'", id).Scan(&cacheHits); err != nil || cacheHits != 1 {
		t.Fatalf("shared lease playback log = %d, %v", cacheHits, err)
	}

}

func TestAdminCanClearSavedReadingSpeechWithJSONContentType(t *testing.T) {
	f := makeSavedSpeechFixture(t, savedLocalStorage(t))
	id := f.complete()
	path := "/api/admin/users/" + f.owner + "/reading-speech"
	if resp := adminRequest(t, f.server, http.MethodDelete, path, f.cookie, "", nil); resp.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("admin clear without a type = %d", resp.Code)
	}
	if resp := adminRequest(t, f.server, http.MethodDelete, path, f.cookie, "application/json", nil); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "cleared") {
		t.Fatalf("admin clear = %d %s", resp.Code, resp.Body.String())
	}
	f.request(http.MethodGet, f.base+"/"+id+"/parts/0", nil, 404)
}
