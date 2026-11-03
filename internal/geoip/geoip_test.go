package geoip

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestLabelMatchesAuthFixture pins the location label against the same
// auth.json activity.labels cases TestLocationLabelMatchesPython checks: the
// device list and the sign-in history must render one label format ("city ·
// country", falling back to the region).
func TestLabelMatchesAuthFixture(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "auth", "testdata", "auth.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document struct {
		Activity struct {
			Labels []struct {
				Country string `json:"country"`
				Region  string `json:"region"`
				City    string `json:"city"`
				Label   string `json:"label"`
			} `json:"labels"`
		} `json:"activity"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if len(document.Activity.Labels) == 0 {
		t.Fatal("fixture has no label cases")
	}
	for _, item := range document.Activity.Labels {
		if got := Label(item.Country, item.Region, item.City); got != item.Label {
			t.Errorf("Label(%q, %q, %q) = %q, want %q",
				item.Country, item.Region, item.City, got, item.Label)
		}
	}
}
