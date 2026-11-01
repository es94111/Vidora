package quality

import (
	"bytes"
	"context"
	"database/sql"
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

type fixture struct {
	Constants struct {
		MaxRecords int `json:"max_records"`
		MaxGroups  int `json:"max_groups"`
	} `json:"constants"`
	Dates []struct {
		Value  any     `json:"value"`
		Label  string  `json:"label"`
		Result *string `json:"result"`
		Error  *string `json:"error"`
	} `json:"dates"`
	Reports []struct {
		Name      string          `json:"name"`
		Filters   map[string]any  `json:"filters"`
		Rows      []fixtureRow    `json:"rows"`
		FrozenNow bool            `json:"frozen_now"`
		Result    json.RawMessage `json:"result"`
		Error     *string         `json:"error"`
	} `json:"reports"`
}

type fixtureRow struct {
	ID          string `json:"id"`
	ServiceID   string `json:"service_id"`
	ServiceName string `json:"service_name"`
	Kind        string `json:"kind"`
	Model       string `json:"model"`
	Status      string `json:"status"`
	Duration    any    `json:"duration_ms"`
	CreatedAt   string `json:"created_at"`
}

func loadFixture(t *testing.T) *fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "quality.json"))
	if err != nil {
		t.Fatalf("read fixture (run scripts/export_quality.py): %v", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	result := &fixture{}
	if err := decoder.Decode(result); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return result
}

func TestConstants(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.Constants.MaxRecords != MaxRecords || fixture.Constants.MaxGroups != MaxGroups {
		t.Fatalf("constants drifted: fixture %+v, Go %d/%d",
			fixture.Constants, MaxRecords, MaxGroups)
	}
}

func TestDate(t *testing.T) {
	fixture := loadFixture(t)
	for _, item := range fixture.Dates {
		result, err := date(item.Value, item.Label)
		if item.Error != nil {
			if err == nil {
				t.Errorf("%v: expected error %q, got %v", item.Value, *item.Error, result)
				continue
			}
			if err.Error() != *item.Error {
				t.Errorf("%v: error = %q, want %q", item.Value, err.Error(), *item.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%v: unexpected error %v", item.Value, err)
			continue
		}
		if item.Result == nil || result.Format("2006-01-02") != *item.Result {
			t.Errorf("%v: result = %v, want %v", item.Value, result, item.Result)
		}
	}
}

func openTestDB(t *testing.T) *sql.DB {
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
	if _, err := store.Apply(context.Background(), handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return handle
}

func insertRows(t *testing.T, handle *sql.DB, rows []fixtureRow) {
	t.Helper()
	if _, err := handle.Exec("DELETE FROM ai_usage"); err != nil {
		t.Fatalf("clear ai_usage: %v", err)
	}
	tx, err := handle.Begin()
	if err != nil {
		t.Fatalf("begin insert: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	statement, err := tx.Prepare(
		"INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, status, " +
			"duration_ms, created_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		t.Fatalf("prepare insert: %v", err)
	}
	defer statement.Close()
	for _, row := range rows {
		duration := row.Duration
		if number, ok := duration.(json.Number); ok {
			if parsed, err := number.Int64(); err == nil {
				duration = parsed
			} else if parsed, err := number.Float64(); err == nil {
				duration = parsed
			}
		}
		if _, err := statement.Exec(row.ID, "owner", row.ServiceID, row.ServiceName, row.Kind,
			row.Model, row.Status, duration, row.CreatedAt, row.CreatedAt); err != nil {
			t.Fatalf("%s: insert: %v", row.ID, err)
		}
	}
	statement.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit insert: %v", err)
	}
}

// normalize renders any value the way the fixture's JSON does, so decoded
// numbers and typed structs compare equal.
func normalize(t *testing.T, value any) any {
	t.Helper()
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	// Python's averages and rates are floats, so 50.0 and 50 are the same
	// value but not the same json.Number; compare as float64.
	return floats(decoded)
}

func floats(value any) any {
	switch typed := value.(type) {
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return typed
		}
		return number
	case map[string]any:
		for key, item := range typed {
			typed[key] = floats(item)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = floats(item)
		}
		return typed
	default:
		return value
	}
}

func TestReport(t *testing.T) {
	fixture := loadFixture(t)
	handle := openTestDB(t)
	for _, item := range fixture.Reports {
		insertRows(t, handle, item.Rows)
		service := &Service{DB: handle}
		if item.FrozenNow {
			frozen := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
			service.Now = func() time.Time { return frozen }
		}
		result, err := service.Report(context.Background(), item.Filters)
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
		if got, want := normalize(t, result), normalize(t, json.RawMessage(item.Result)); !reflect.DeepEqual(got, want) {
			encoded, _ := json.Marshal(got)
			expected, _ := json.Marshal(want)
			t.Errorf("%s: report differs\n got %s\nwant %s", item.Name, encoded, expected)
		}
	}
}
