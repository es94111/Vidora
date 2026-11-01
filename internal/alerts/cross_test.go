package alerts

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
)

// crossRow mirrors the columns tests/test_go_alerts.py compares. The alert id is
// random on both sides, so the dedup key is the identity under test.
type crossRow struct {
	DedupKey       string          `json:"dedup_key"`
	Kind           string          `json:"kind"`
	Title          string          `json:"title"`
	Message        string          `json:"message"`
	Severity       string          `json:"severity"`
	Metadata       json.RawMessage `json:"metadata"`
	Active         bool            `json:"active"`
	Occurrences    int             `json:"occurrences"`
	AcknowledgedAt *string         `json:"acknowledged_at"`
	AcknowledgedBy *string         `json:"acknowledged_by"`
	ResolvedAt     *string         `json:"resolved_at"`
	WebhookState   string          `json:"webhook_state"`
	Attempts       int             `json:"attempts"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	LastNotifiedAt string          `json:"last_notified_at"`
	NextAttemptAt  *string         `json:"next_attempt_at"`
	DeliveredAt    *string         `json:"delivered_at"`
}

func nullable(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

// TestCrossLanguageEvaluate is driven by tests/test_go_alerts.py. Python seeds
// the operational tables and evaluates the alerts with vidora.alerts; this test
// evaluates the same database from scratch and dumps the rows, so the two
// implementations are compared on one set of source rows.
func TestCrossLanguageEvaluate(t *testing.T) {
	path := os.Getenv("VIDORA_ALERTS_DB")
	if path == "" {
		t.Skip("VIDORA_ALERTS_DB is not set")
	}
	key, err := hex.DecodeString(os.Getenv("VIDORA_ALERTS_DB_KEY"))
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	var stamps []string
	if err := json.Unmarshal([]byte(os.Getenv("VIDORA_ALERTS_NOW")), &stamps); err != nil {
		t.Fatalf("decode now: %v", err)
	}
	ctx := context.Background()
	handle, err := db.Open(ctx, path, key, db.Options{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer handle.Close()

	service := New(handle)
	var evaluated map[string]int
	for _, stamp := range stamps {
		now, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			t.Fatalf("parse now %q: %v", stamp, err)
		}
		evaluated, err = service.Evaluate(ctx, now)
		if err != nil {
			t.Fatalf("evaluate %q: %v", stamp, err)
		}
	}
	rows := make([]crossRow, 0, 8)
	result, err := handle.QueryContext(ctx, `SELECT dedup_key,kind,title,message,severity,metadata,
		active,occurrences,acknowledged_at,acknowledged_by,resolved_at,webhook_state,attempts,
		created_at,updated_at,last_notified_at,next_attempt_at,delivered_at
		FROM admin_alerts ORDER BY dedup_key`)
	if err != nil {
		t.Fatalf("select alerts: %v", err)
	}
	defer result.Close()
	for result.Next() {
		var row crossRow
		var metadata string
		var acknowledgedAt, acknowledgedBy, resolvedAt, nextAttemptAt, deliveredAt sql.NullString
		if err := result.Scan(&row.DedupKey, &row.Kind, &row.Title, &row.Message, &row.Severity,
			&metadata, &row.Active, &row.Occurrences, &acknowledgedAt, &acknowledgedBy,
			&resolvedAt, &row.WebhookState, &row.Attempts, &row.CreatedAt, &row.UpdatedAt,
			&row.LastNotifiedAt, &nextAttemptAt, &deliveredAt); err != nil {
			t.Fatalf("scan alert: %v", err)
		}
		row.Metadata = json.RawMessage(metadata)
		row.AcknowledgedAt = nullable(acknowledgedAt)
		row.AcknowledgedBy = nullable(acknowledgedBy)
		row.ResolvedAt = nullable(resolvedAt)
		row.NextAttemptAt = nullable(nextAttemptAt)
		row.DeliveredAt = nullable(deliveredAt)
		rows = append(rows, row)
	}
	if err := result.Err(); err != nil {
		t.Fatalf("iterate alerts: %v", err)
	}
	encoded, err := json.Marshal(map[string]any{"evaluated": evaluated, "rows": rows})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := os.WriteFile(os.Getenv("VIDORA_ALERTS_OUT"), encoded, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}
