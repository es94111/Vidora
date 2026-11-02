package costs

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type fixture struct {
	Constants struct {
		MaxValue string `json:"max_value"`
	} `json:"constants"`
	Decimals []struct {
		Name   string  `json:"name"`
		Kind   string  `json:"kind"`
		Value  any     `json:"value"`
		Result *string `json:"result"`
		Error  *string `json:"error"`
	} `json:"decimals"`
	USD []struct {
		Micro  int64  `json:"micro"`
		Result string `json:"result"`
	} `json:"usd"`
	Months []struct {
		Name      string  `json:"name"`
		Kind      string  `json:"kind"`
		Value     any     `json:"value"`
		FrozenNow bool    `json:"frozen_now"`
		Result    *string `json:"result"`
		Error     *string `json:"error"`
	} `json:"months"`
	Paging []struct {
		Name    string         `json:"name"`
		Filters map[string]any `json:"filters"`
		Result  []int          `json:"result"`
		Error   *string        `json:"error"`
	} `json:"paging"`
	Micro []struct {
		Name         string `json:"name"`
		InputRate    string `json:"input_rate"`
		OutputRate   string `json:"output_rate"`
		InputTokens  int64  `json:"input_tokens"`
		OutputTokens int64  `json:"output_tokens"`
		Result       string `json:"result"`
	} `json:"micro"`
	Coverage []struct {
		Name    string         `json:"name"`
		Known   int64          `json:"known"`
		Unknown int64          `json:"unknown"`
		Pending int64          `json:"pending"`
		Micro   int64          `json:"micro"`
		Result  map[string]any `json:"result"`
	} `json:"coverage"`
	Warnings []struct {
		Name     string         `json:"name"`
		Micro    int64          `json:"micro"`
		Budget   *string        `json:"budget"`
		Percent  string         `json:"percent"`
		Coverage map[string]any `json:"coverage"`
		Result   map[string]any `json:"result"`
	} `json:"warnings"`
}

// loadFixture reads the cost vectors captured from the reference implementation
// during the port; they are frozen from v1.46.0 on.
func loadFixture(t *testing.T) fixture {
	t.Helper()
	path := filepath.Join("testdata", "costs.json")
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	// json.Number keeps the text Python's str() would have produced.
	decoder.UseNumber()
	var data fixture
	if err := decoder.Decode(&data); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return data
}

// normalize round-trips a value through JSON so an int64 and a float64 both
// compare equal to the fixture's numbers.
func normalize(t *testing.T, value any) any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return decoded
}

func checkText(t *testing.T, result string, err error, want *string, wantError *string) {
	t.Helper()
	if wantError != nil {
		if err == nil {
			t.Fatalf("expected error %q, got result %q", *wantError, result)
		}
		if err.Error() != *wantError {
			t.Fatalf("error = %q, want %q", err.Error(), *wantError)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want == nil || result != *want {
		t.Fatalf("result = %q, want %v", result, want)
	}
}

func TestDecimalFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.Decimals {
		t.Run(item.Name, func(t *testing.T) {
			result, err := decimalValue(item.Value, "rate", maxValue)
			checkText(t, result, err, item.Result, item.Error)
		})
	}
}

func TestUSDFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.USD {
		t.Run(item.Result, func(t *testing.T) {
			if got := usd(big.NewInt(item.Micro)); got != item.Result {
				t.Fatalf("usd(%d) = %q, want %q", item.Micro, got, item.Result)
			}
		})
	}
}

func TestMonthFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.Months {
		t.Run(item.Name, func(t *testing.T) {
			result, err := monthValue(item.Value, func() string { return "2026-02" })
			checkText(t, result, err, item.Result, item.Error)
		})
	}
}

func TestPagingFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.Paging {
		t.Run(item.Name, func(t *testing.T) {
			size, offset, err := paging(item.Filters)
			if item.Error != nil {
				if err == nil {
					t.Fatalf("expected error %q, got %d/%d", *item.Error, size, offset)
				}
				if err.Error() != *item.Error {
					t.Fatalf("error = %q, want %q", err.Error(), *item.Error)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := []int{size, offset}; !reflect.DeepEqual(got, item.Result) {
				t.Fatalf("paging = %v, want %v", got, item.Result)
			}
		})
	}
}

func TestMicroFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.Micro {
		t.Run(item.Name, func(t *testing.T) {
			micro, err := microEstimate(item.InputRate, item.OutputRate, item.InputTokens, item.OutputTokens)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if micro.String() != item.Result {
				t.Fatalf("micro = %q, want %q", micro.String(), item.Result)
			}
		})
	}
}

func TestCoverageFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.Coverage {
		t.Run(item.Name, func(t *testing.T) {
			got := coverage(item.Known, item.Unknown, item.Pending, big.NewInt(item.Micro))
			if !reflect.DeepEqual(normalize(t, got), normalize(t, item.Result)) {
				t.Fatalf("coverage = %v, want %v", normalize(t, got), normalize(t, item.Result))
			}
		})
	}
}

func TestWarningFixture(t *testing.T) {
	data := loadFixture(t)
	for _, item := range data.Warnings {
		t.Run(item.Name, func(t *testing.T) {
			percent := item.Percent
			got := warning(item.Coverage, item.Budget, &percent)
			if !reflect.DeepEqual(normalize(t, got), normalize(t, item.Result)) {
				t.Fatalf("warning = %v, want %v", normalize(t, got), normalize(t, item.Result))
			}
		})
	}
}
