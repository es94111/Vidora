package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/testpg"
)

const fixtureSecret = "s3cret"

// collectFixture is one seeded source case exported from the Python module.
type collectFixture struct {
	Name       string         `json:"name"`
	Settings   map[string]any `json:"settings"`
	Evaluated  []string       `json:"evaluated"`
	Candidates []struct {
		Key      string         `json:"key"`
		Kind     string         `json:"kind"`
		Title    string         `json:"title"`
		Message  string         `json:"message"`
		Severity string         `json:"severity"`
		Metadata map[string]any `json:"metadata"`
	} `json:"candidates"`
}

type goldenFixture struct {
	Acknowledge []struct {
		ID             string         `json:"id"`
		Payload        map[string]any `json:"payload"`
		Message        *string        `json:"message"`
		AcknowledgedAt *string        `json:"acknowledged_at"`
		AcknowledgedBy *string        `json:"acknowledged_by"`
	} `json:"acknowledge"`
	Addresses []struct {
		Address string `json:"address"`
		Global  bool   `json:"global"`
	} `json:"addresses"`
	Backoff []struct {
		Attempts int64 `json:"attempts"`
		Delay    int64 `json:"delay_seconds"`
	} `json:"backoff"`
	Bounds   map[string][2]int64 `json:"bounds"`
	Collect  []collectFixture    `json:"collect"`
	Defaults map[string]any      `json:"defaults"`
	Delivery struct {
		Body           string `json:"body"`
		Signature      string `json:"signature"`
		Timestamp      string `json:"timestamp"`
		IdempotencyKey string `json:"idempotency_key"`
	} `json:"delivery"`
	Paging []struct {
		Filters  map[string]any `json:"filters"`
		Message  *string        `json:"message"`
		Page     *int64         `json:"page"`
		PageSize *int64         `json:"page_size"`
		Limit    *int64         `json:"limit"`
		Offset   *int64         `json:"offset"`
		Total    *int64         `json:"total"`
	} `json:"paging"`
	Settings []struct {
		Payload any            `json:"payload"`
		Public  map[string]any `json:"public"`
		Message *string        `json:"message"`
	} `json:"settings"`
	URLs []struct {
		URL     string  `json:"url"`
		Host    *string `json:"host"`
		Path    *string `json:"path"`
		Message *string `json:"message"`
	} `json:"urls"`
}

func loadGolden(t *testing.T) goldenFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "alerts.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture goldenFixture
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return fixture
}

func goldenDB(t *testing.T) *sql.DB {
	t.Helper()
	key, err := hex.DecodeString(strings.Repeat("5a", 32))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ctx := context.Background()
	handle, err := testpg.OpenForParity(t, ctx, filepath.Join(t.TempDir(), "vidora.sqlite3"), key)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if err := InstallSchema(ctx, handle); err != nil {
		t.Fatalf("install schema: %v", err)
	}
	return handle
}

// equalJSON compares through a plain unmarshal so an integer and its float
// spelling, which Python prints differently, still match.
func equalJSON(t *testing.T, label string, want, got any) {
	t.Helper()
	normalizeValue := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("%s: marshal: %v", label, err)
		}
		var restored any
		if err := json.Unmarshal(raw, &restored); err != nil {
			t.Fatalf("%s: unmarshal: %v", label, err)
		}
		return restored
	}
	if !reflect.DeepEqual(normalizeValue(want), normalizeValue(got)) {
		t.Fatalf("%s: mismatch\n want %#v\n  got %#v", label, want, got)
	}
}

func TestGoldenDefaults(t *testing.T) {
	fixture := loadGolden(t)
	if len(SettingKeys) != len(fixture.Defaults) {
		t.Fatalf("setting count: want %d got %d", len(fixture.Defaults), len(SettingKeys))
	}
	equalJSON(t, "defaults", fixture.Defaults, Defaults())
}

func TestGoldenBounds(t *testing.T) {
	fixture := loadGolden(t)
	got := map[string][2]int64{}
	for key := range fixture.Bounds {
		low, high, ok := Bound(key)
		if !ok {
			t.Fatalf("bound %s missing", key)
		}
		got[key] = [2]int64{low, high}
	}
	equalJSON(t, "bounds", fixture.Bounds, got)
}

func TestGoldenAddresses(t *testing.T) {
	fixture := loadGolden(t)
	for _, item := range fixture.Addresses {
		address, err := netip.ParseAddr(item.Address)
		if err != nil {
			t.Fatalf("%s: parse: %v", item.Address, err)
		}
		if got := IsGlobal(address); got != item.Global {
			t.Fatalf("%s: want global=%v got %v", item.Address, item.Global, got)
		}
	}
}

func TestGoldenURLs(t *testing.T) {
	fixture := loadGolden(t)
	for _, item := range fixture.URLs {
		host, path, err := parseWebhook(item.URL)
		if item.Message != nil {
			if err == nil {
				t.Fatalf("%s: expected rejection", item.URL)
			}
			if err.Error() != *item.Message {
				t.Fatalf("%s: message want %q got %q", item.URL, *item.Message, err.Error())
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected rejection: %v", item.URL, err)
		}
		if item.Host != nil && host != *item.Host {
			t.Fatalf("%s: host want %q got %q", item.URL, *item.Host, host)
		}
		if item.Path != nil && path != *item.Path {
			t.Fatalf("%s: path want %q got %q", item.URL, *item.Path, path)
		}
	}
}

func TestGoldenSettings(t *testing.T) {
	fixture := loadGolden(t)
	ctx := context.Background()
	for _, item := range fixture.Settings {
		handle := goldenDB(t)
		if _, err := handle.ExecContext(ctx,
			"UPDATE alert_settings SET payload=? WHERE id=1", mustJSON(t, Defaults())); err != nil {
			t.Fatalf("reset settings: %v", err)
		}
		payload, isObject := item.Payload.(map[string]any)
		patch := map[string]any{}
		if !isObject {
			patch = nil
		}
		secret := false
		for key, value := range payload {
			if key == "secret" {
				secret = true
				continue
			}
			patch[key] = value
		}
		getenv := func(string) string { return "" }
		if secret {
			getenv = func(name string) string {
				if name == "VIDORA_ALERT_WEBHOOK_SECRET" {
					return fixtureSecret
				}
				return ""
			}
		}
		saved, err := Save(ctx, handle, "tester", patch)
		if item.Message != nil {
			if err == nil {
				t.Fatalf("%s: expected rejection", mustJSON(t, item.Payload))
			}
			if err.Error() != *item.Message {
				t.Fatalf("%s: message want %q got %q", mustJSON(t, item.Payload), *item.Message, err.Error())
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected rejection: %v", mustJSON(t, item.Payload), err)
		}
		equalJSON(t, "public "+mustJSON(t, item.Payload), item.Public, Public(saved, getenv))
	}
}

func TestGoldenPaging(t *testing.T) {
	fixture := loadGolden(t)
	ctx := context.Background()
	handle := goldenDB(t)
	if _, err := handle.ExecContext(ctx, "DELETE FROM admin_alerts"); err != nil {
		t.Fatalf("clear alerts: %v", err)
	}
	for index, item := range fixture.Paging {
		page, err := List(ctx, handle, item.Filters)
		if item.Message != nil {
			if err == nil {
				t.Fatalf("case %d: expected rejection", index)
			}
			if err.Error() != *item.Message {
				t.Fatalf("case %d: message want %q got %q", index, *item.Message, err.Error())
			}
			continue
		}
		if err != nil {
			t.Fatalf("case %d: unexpected rejection: %v", index, err)
		}
		if item.Page != nil && page.Page != *item.Page {
			t.Fatalf("case %d: page want %d got %d", index, *item.Page, page.Page)
		}
		if item.PageSize != nil && page.PageSize != *item.PageSize {
			t.Fatalf("case %d: page_size want %d got %d", index, *item.PageSize, page.PageSize)
		}
		if item.Limit != nil && page.Limit != *item.Limit {
			t.Fatalf("case %d: limit want %d got %d", index, *item.Limit, page.Limit)
		}
		if item.Offset != nil && page.Offset != *item.Offset {
			t.Fatalf("case %d: offset want %d got %d", index, *item.Offset, page.Offset)
		}
		if item.Total != nil && page.Total != *item.Total {
			t.Fatalf("case %d: total want %d got %d", index, *item.Total, page.Total)
		}
	}
}

func TestGoldenAcknowledge(t *testing.T) {
	fixture := loadGolden(t)
	ctx := context.Background()
	handle := goldenDB(t)
	now := "2026-02-01T12:00:00+00:00"
	if _, err := handle.ExecContext(ctx, `INSERT INTO admin_alerts
        (id,dedup_key,kind,title,message,severity,metadata,created_at,updated_at,last_notified_at,
         webhook_state,attempts,next_attempt_at)
        VALUES ('alert-1','quota','quota','Quota','Nearing quota.','warning','{"count": 2}',?,?,?,'pending',0,?)`,
		now, now, now, now); err != nil {
		t.Fatalf("seed alert: %v", err)
	}
	for index, item := range fixture.Acknowledge {
		payload := map[string]any{}
		for key, value := range item.Payload {
			payload[key] = value
		}
		item2, err := Acknowledge(ctx, handle, "tester", item.ID, payload)
		if item.Message != nil {
			if err == nil {
				t.Fatalf("case %d: expected rejection", index)
			}
			if err.Error() != *item.Message {
				t.Fatalf("case %d: message want %q got %q", index, *item.Message, err.Error())
			}
			continue
		}
		if err != nil {
			t.Fatalf("case %d: unexpected rejection: %v", index, err)
		}
		if item.AcknowledgedBy != nil && (item2.AcknowledgedBy == nil || *item2.AcknowledgedBy != *item.AcknowledgedBy) {
			t.Fatalf("case %d: acknowledged_by want %q got %v", index, *item.AcknowledgedBy, item2.AcknowledgedBy)
		}
		if item.AcknowledgedAt == nil && item2.AcknowledgedAt != nil {
			t.Fatalf("case %d: acknowledged_at want nil", index)
		}
		if item.AcknowledgedAt != nil && item2.AcknowledgedAt == nil {
			t.Fatalf("case %d: acknowledged_at missing", index)
		}
	}
}

func TestGoldenDeliverySignature(t *testing.T) {
	fixture := loadGolden(t)
	body, err := json.Marshal(payload{ID: "alert-1", Kind: "quota", Severity: "critical",
		OccurredAt: "2026-02-01T12:00:00+00:00", Occurrence: 3})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if string(body) != fixture.Delivery.Body {
		t.Fatalf("body want %s got %s", fixture.Delivery.Body, body)
	}
	if key := "alert-1:3"; key != fixture.Delivery.IdempotencyKey {
		t.Fatalf("idempotency key mismatch")
	}
	mac := hmac.New(sha256.New, []byte(fixtureSecret))
	mac.Write([]byte(fixture.Delivery.Timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	if signature := "sha256=" + hex.EncodeToString(mac.Sum(nil)); signature != fixture.Delivery.Signature {
		t.Fatalf("signature want %s got %s", fixture.Delivery.Signature, signature)
	}
}

func TestGoldenBackoff(t *testing.T) {
	fixture := loadGolden(t)
	for _, item := range fixture.Backoff {
		if got := backoffSeconds(item.Attempts); got != item.Delay {
			t.Fatalf("attempts %d: want %d got %d", item.Attempts, item.Delay, got)
		}
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}
