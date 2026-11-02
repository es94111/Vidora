package account

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The fixture was captured from vidora/account.py during the port and is frozen
// from v1.46.0 on. distanceKM and locationLabel are unexported, so this parity
// test has to live in the package rather than beside the exported API.

type activityFixture struct {
	RetentionDays          int     `json:"retention_days"`
	LookbackDays           int     `json:"lookback_days"`
	EventLimit             int     `json:"event_limit"`
	ShortWindowMinutes     int     `json:"short_window_minutes"`
	TravelWindowHours      int     `json:"travel_window_hours"`
	ManyIPThreshold        int     `json:"many_ip_threshold"`
	FailedAttemptThreshold int     `json:"failed_attempt_threshold"`
	TravelMinKM            float64 `json:"travel_min_km"`
	TravelMaxKMH           float64 `json:"travel_max_kmh"`
	Distances              []struct {
		Points [][]float64 `json:"points"`
		KM     float64     `json:"km"`
	} `json:"distances"`
	Labels []struct {
		Country string `json:"country"`
		Region  string `json:"region"`
		City    string `json:"city"`
		Label   string `json:"label"`
	} `json:"labels"`
}

func loadActivityFixture(t *testing.T) activityFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "auth", "testdata", "auth.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document struct {
		Activity json.RawMessage `json:"activity"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	var fixture activityFixture
	if err := json.Unmarshal(document.Activity, &fixture); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	return fixture
}

// TestActivityConstantsMatchPython keeps the risk thresholds aligned; a moved
// boundary silently changes which sign-ins are flagged.
func TestActivityConstantsMatchPython(t *testing.T) {
	fixture := loadActivityFixture(t)
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"retention_days", ActivityRetentionDays, fixture.RetentionDays},
		{"lookback_days", ActivityLookbackDays, fixture.LookbackDays},
		{"event_limit", ActivityEventLimit, fixture.EventLimit},
		{"short_window_minutes", shortWindowMinutes, fixture.ShortWindowMinutes},
		{"travel_window_hours", travelWindowHours, fixture.TravelWindowHours},
		{"many_ip_threshold", manyIPThreshold, fixture.ManyIPThreshold},
		{"failed_attempt_threshold", failedAttemptThreshold, fixture.FailedAttemptThreshold},
	}
	for _, item := range cases {
		if item.got != item.want {
			t.Errorf("%s = %d, want %d", item.name, item.got, item.want)
		}
	}
	if travelMinKM != fixture.TravelMinKM {
		t.Errorf("travelMinKM = %v, want %v", travelMinKM, fixture.TravelMinKM)
	}
	if travelMaxKMH != fixture.TravelMaxKMH {
		t.Errorf("travelMaxKMH = %v, want %v", travelMaxKMH, fixture.TravelMaxKMH)
	}
}

// TestDistanceMatchesPython compares the haversine result to Python's, which is
// what decides whether a pair of sign-ins counts as impossible travel.
func TestDistanceMatchesPython(t *testing.T) {
	fixture := loadActivityFixture(t)
	if len(fixture.Distances) == 0 {
		t.Fatal("fixture has no distance cases")
	}
	for _, item := range fixture.Distances {
		if len(item.Points) != 2 || len(item.Points[0]) != 2 || len(item.Points[1]) != 2 {
			t.Fatalf("malformed points: %v", item.Points)
		}
		from, to := item.Points[0], item.Points[1]
		got := distanceKM(from[0], from[1], to[0], to[1])
		if math.Abs(got-item.KM) > 1e-9 {
			t.Errorf("distanceKM(%v, %v) = %v, want %v", from, to, got, item.KM)
		}
	}
}

// TestLocationLabelMatchesPython checks city-over-region precedence and the
// " · " joiner used on the sign-in history screen.
func TestLocationLabelMatchesPython(t *testing.T) {
	fixture := loadActivityFixture(t)
	if len(fixture.Labels) == 0 {
		t.Fatal("fixture has no label cases")
	}
	for _, item := range fixture.Labels {
		got := locationLabel(item.Country, item.Region, item.City)
		if got != item.Label {
			t.Errorf("locationLabel(%q, %q, %q) = %q, want %q",
				item.Country, item.Region, item.City, got, item.Label)
		}
	}
}
