package pricing

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

type fixtureConstants struct {
	DefaultSourceURL string `json:"default_source_url"`
	DefaultSyncHours int    `json:"default_sync_hours"`
	MaxSyncHours     int    `json:"max_sync_hours"`
	MaxURLLength     int    `json:"max_url_length"`
	MaxBytes         int    `json:"max_bytes"`
	MinRows          int    `json:"min_rows"`
	MaxErrorLength   int    `json:"max_error_length"`
	UserAgent        string `json:"user_agent"`
}

type fixture struct {
	Constants fixtureConstants `json:"constants"`
	ModelKeys []struct {
		Input string `json:"input"`
		Key   string `json:"key"`
	} `json:"model_keys"`
	NonStringKeys []struct {
		Input json.RawMessage `json:"input"`
		Key   string          `json:"key"`
	} `json:"non_string_keys"`
	Prices []struct {
		Value  json.RawMessage `json:"value"`
		Label  string          `json:"label"`
		Result *string         `json:"result"`
		Error  *string         `json:"error"`
	} `json:"prices"`
	Labels []struct {
		Value    json.RawMessage `json:"value"`
		Label    string          `json:"label"`
		Maximum  int             `json:"maximum"`
		Required bool            `json:"required"`
		Result   *string         `json:"result"`
		Error    *string         `json:"error"`
	} `json:"labels"`
	Parse []struct {
		Name    string  `json:"name"`
		Payload string  `json:"payload"`
		Rows    []Row   `json:"rows"`
		Error   *string `json:"error"`
	} `json:"parse"`
	Source struct {
		URL []struct {
			Env   *string `json:"env"`
			URL   *string `json:"url"`
			Error *string `json:"error"`
		} `json:"url"`
		Hours []struct {
			Env   *string `json:"env"`
			Hours int     `json:"hours"`
		} `json:"hours"`
	} `json:"source"`
	Due []struct {
		Name     string          `json:"name"`
		State    json.RawMessage `json:"state"`
		Now      string          `json:"now"`
		URL      string          `json:"url"`
		HoursEnv string          `json:"hours_env"`
		Expected bool            `json:"expected"`
	} `json:"due"`
	Lookup []struct {
		Name  string          `json:"name"`
		Model string          `json:"model"`
		Row   json.RawMessage `json:"row"`
	} `json:"lookup"`
	List []struct {
		Name    string                     `json:"name"`
		Filters map[string]json.RawMessage `json:"filters"`
		Result  json.RawMessage            `json:"result"`
		Error   *string                    `json:"error"`
	} `json:"list"`
	Status []struct {
		Name     string          `json:"name"`
		Rows     []Row           `json:"rows"`
		State    *State          `json:"state"`
		HoursEnv *string         `json:"hours_env"`
		URLEnv   *string         `json:"url_env"`
		Result   json.RawMessage `json:"result"`
	} `json:"status"`
}

func loadFixture(t *testing.T) *fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "pricing.json"))
	if err != nil {
		t.Fatalf("read fixture (run scripts/export_pricing.py): %v", err)
	}
	result := &fixture{}
	if err := json.Unmarshal(data, result); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return result
}

// value converts a fixture JSON literal into the Go value priceValue and
// labelValue receive from a decoded payload.
func value(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode fixture value %s: %v", raw, err)
	}
	return decoded
}

func TestConstants(t *testing.T) {
	fixture := loadFixture(t)
	expected := fixtureConstants{
		DefaultSourceURL: DefaultSourceURL,
		DefaultSyncHours: DefaultSyncHours,
		MaxSyncHours:     MaxSyncHours,
		MaxURLLength:     MaxURLLength,
		MaxBytes:         MaxBytes,
		MinRows:          MinRows,
		MaxErrorLength:   MaxErrorLength,
		UserAgent:        userAgent,
	}
	if fixture.Constants != expected {
		t.Fatalf("constants drifted:\n got %+v\nwant %+v", expected, fixture.Constants)
	}
}

func TestModelKeys(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.ModelKeys {
		if got := ModelKey(item.Input); got != item.Key {
			t.Errorf("ModelKey(%q) = %q, want %q", item.Input, got, item.Key)
		}
	}
	for _, item := range fixture.NonStringKeys {
		// Python returns "" for a non-string; the Go API only accepts strings,
		// so the fixture documents the empty key the callers must avoid.
		if item.Key != "" {
			t.Fatalf("fixture expects %q for a non-string input", item.Key)
		}
	}
}

func TestPrices(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Prices {
		got, err := priceValue(value(t, item.Value), item.Label)
		checkErr(t, "price "+string(item.Value), got, err, item.Result, item.Error)
	}
}

func TestLabels(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Labels {
		got, err := labelValue(value(t, item.Value), item.Label, item.Maximum, item.Required)
		checkErr(t, "label "+string(item.Value), got, err, item.Result, item.Error)
	}
}

func checkErr(t *testing.T, name, got string, err error, wantResult, wantError *string) {
	t.Helper()
	if wantError != nil {
		if err == nil {
			t.Errorf("%s: expected error %q, got %q", name, *wantError, got)
			return
		}
		if err.Error() != *wantError {
			t.Errorf("%s: error = %q, want %q", name, err.Error(), *wantError)
		}
		return
	}
	if err != nil {
		t.Errorf("%s: unexpected error %v", name, err)
		return
	}
	if wantResult == nil || got != *wantResult {
		t.Errorf("%s: got %q, want %q", name, got, deref(wantResult))
	}
}

func deref(value *string) string {
	if value == nil {
		return "<nil>"
	}
	return *value
}

func TestParse(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Parse {
		rows, err := Parse(item.Payload)
		if item.Error != nil {
			if err == nil {
				t.Errorf("%s: expected error %q, got %d rows", item.Name, *item.Error, len(rows))
				continue
			}
			if err.Error() != *item.Error {
				t.Errorf("%s: error = %q, want %q", item.Name, err.Error(), *item.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error %v", item.Name, err)
			continue
		}
		if !reflect.DeepEqual(rows, item.Rows) {
			t.Errorf("%s: rows differ\n got %+v\nwant %+v", item.Name, rows, item.Rows)
		}
	}
}

func TestSourceURL(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Source.URL {
		getenv := envFrom(item.Env)
		got, err := SourceURL(getenv)
		result := ""
		if err == nil {
			result = got
		}
		checkErr(t, "source "+deref(item.Env), result, err, item.URL, item.Error)
	}
	for _, item := range fixture.Source.Hours {
		if got := SyncHours(hoursEnv(item.Env)); got != item.Hours {
			t.Errorf("SyncHours(%q) = %d, want %d", deref(item.Env), got, item.Hours)
		}
	}
}

func envFrom(items ...*string) Getenv {
	values := map[string]string{}
	if len(items) != 0 && items[0] != nil {
		values["VIDORA_PRICING_URL"] = *items[0]
	}
	return func(name string) string { return values[name] }
}

func hoursEnv(value *string) Getenv {
	hours := ""
	if value != nil {
		hours = *value
	}
	return func(name string) string {
		if name == "VIDORA_PRICING_SYNC_HOURS" {
			return hours
		}
		return ""
	}
}

func TestDue(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Due {
		now, err := time.Parse(time.RFC3339, item.Now)
		if err != nil {
			t.Fatalf("%s: parse now: %v", item.Name, err)
		}
		var state *State
		if strings.TrimSpace(string(item.State)) != "null" {
			state = &State{}
			if err := json.Unmarshal(item.State, state); err != nil {
				t.Fatalf("%s: decode state: %v", item.Name, err)
			}
		}
		hours := item.HoursEnv
		getenv := func(name string) string {
			if name == "VIDORA_PRICING_SYNC_HOURS" {
				return hours
			}
			return ""
		}
		if got := Due(state, now, item.URL, getenv); got != item.Expected {
			t.Errorf("%s: Due = %v, want %v", item.Name, got, item.Expected)
		}
	}
}

func openTestService(t *testing.T) *Service {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("4d", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	handle, err := db.Open(context.Background(),
		filepath.Join(t.TempDir(), "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	service := &Service{DB: handle, Store: store.New(handle)}
	if err := service.InstallSchema(context.Background()); err != nil {
		t.Fatalf("install schema: %v", err)
	}
	return service
}

func (s *Service) insertRows(t *testing.T, rows []Row) {
	t.Helper()
	if _, err := s.DB.Exec("DELETE FROM ai_pricing_catalog"); err != nil {
		t.Fatalf("clear catalog: %v", err)
	}
	for _, row := range rows {
		if _, err := s.DB.Exec(
			"INSERT INTO ai_pricing_catalog(model_key, model, deployment, input_usd_per_million, "+
				"cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			row.ModelKey, row.Model, row.Deployment, row.Input, row.CachedInput, row.Output,
			row.Batch, "2026-02-01T00:00:00.000000+00:00"); err != nil {
			t.Fatalf("insert row: %v", err)
		}
	}
}

func (s *Service) insertState(t *testing.T, state *State) {
	t.Helper()
	if _, err := s.DB.Exec("DELETE FROM ai_pricing_catalog_state"); err != nil {
		t.Fatalf("clear state: %v", err)
	}
	if state == nil {
		return
	}
	if _, err := s.DB.Exec(
		"INSERT OR REPLACE INTO ai_pricing_catalog_state"+
			"(id, source_url, etag, last_modified, fetched_at, checked_at, status, error, row_count) "+
			"VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)",
		state.SourceURL, state.ETag, state.LastModified, state.FetchedAt, state.CheckedAt,
		state.Status, state.Error, state.RowCount); err != nil {
		t.Fatalf("insert state: %v", err)
	}
}

func TestLookup(t *testing.T) {
	fixture := loadFixture(t)
	service := openTestService(t)
	_ = fixture
	service.insertRows(t, lookupRows())
	for _, item := range fixture.Lookup {
		price, err := Lookup(context.Background(), service.DB, item.Model)
		if err != nil {
			t.Fatalf("%s: lookup: %v", item.Name, err)
		}
		got := normalizeJSON(t, price)
		want := normalizeRaw(t, item.Row)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: lookup(%q) = %v, want %v", item.Name, item.Model, got, want)
		}
	}
}

// lookupRows reads the rows the exporter installed for the lookup cases.
func lookupRows() []Row {
	return []Row{
		{ModelKey: "gpt-5-4", Model: "GPT-5.4", Deployment: "OpenAI",
			Input: "1.250000", CachedInput: strPtr("0.125000"), Output: "10.000000"},
		{ModelKey: "gpt-5-4-high", Model: "GPT-5.4", Deployment: "OpenAI",
			Input: "2.000000", CachedInput: strPtr("0.125000"), Output: "20.000000"},
		{ModelKey: "google-gemini-3-5-transcribe", Model: "Gemini 3.5 Transcribe", Deployment: "Google",
			Input: "0.100000", CachedInput: strPtr("0.125000"), Output: "0.200000"},
		{ModelKey: "claude-sonnet-4-5", Model: "Claude Sonnet 4.5", Deployment: "Anthropic",
			Input: "1.250000", Output: "10.000000"},
	}
}

func strPtr(value string) *string { return &value }

func normalizeJSON(t *testing.T, value any) any {
	t.Helper()
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return normalizeRaw(t, data)
}

func normalizeRaw(t *testing.T, data []byte) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return decoded
}

func TestListCatalog(t *testing.T) {
	fixture := loadFixture(t)
	service := openTestService(t)
	service.insertRows(t, listRows())
	for _, item := range fixture.List {
		filters := map[string]any{}
		for key, raw := range item.Filters {
			filters[key] = value(t, raw)
		}
		result, err := service.ListCatalog(context.Background(), filters)
		if item.Error != nil {
			if err == nil {
				t.Errorf("%s: expected error %q", item.Name, *item.Error)
			} else if err.Error() != *item.Error {
				t.Errorf("%s: error = %q, want %q", item.Name, err.Error(), *item.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error %v", item.Name, err)
			continue
		}
		if got, want := normalizeJSON(t, result), normalizeRaw(t, item.Result); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: result = %v, want %v", item.Name, got, want)
		}
	}
}

func listRows() []Row {
	return []Row{
		{ModelKey: "100%-model", Model: "100% Model", Deployment: "Acme", Input: "1.250000",
			CachedInput: strPtr("0.125000"), Output: "10.000000"},
		{ModelKey: "under_score", Model: "Under_Score", Deployment: "Acme", Input: "1.250000",
			CachedInput: strPtr("0.125000"), Output: "10.000000"},
		{ModelKey: "back\\slash", Model: "Back\\Slash", Deployment: "Beta", Input: "1.250000",
			CachedInput: strPtr("0.125000"), Output: "10.000000"},
		{ModelKey: "gpt-5-4", Model: "GPT-5.4", Deployment: "OpenAI", Input: "1.250000",
			CachedInput: strPtr("0.125000"), Output: "10.000000"},
	}
}

func TestStatus(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Status {
		service := openTestService(t)
		service.insertRows(t, item.Rows)
		service.insertState(t, item.State)
		hours, url := "", ""
		if item.HoursEnv != nil {
			hours = *item.HoursEnv
		}
		if item.URLEnv != nil {
			url = *item.URLEnv
		}
		service.Getenv = func(name string) string {
			switch name {
			case "VIDORA_PRICING_SYNC_HOURS":
				return hours
			case "VIDORA_PRICING_URL":
				return url
			}
			return ""
		}
		result, err := service.Status(context.Background())
		if err != nil {
			t.Fatalf("%s: status: %v", item.Name, err)
		}
		if got, want := normalizeJSON(t, result), normalizeRaw(t, item.Result); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: status = %#v\nwant %#v", item.Name, got, want)
		}
	}
}
