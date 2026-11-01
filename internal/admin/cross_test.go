package admin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/store"
)

// These two harnesses are driven by tests/test_go_admin.py: the Python suite
// writes one output file and compares it with what vidora.admin returns, so a
// green Go-only suite cannot hide a behavioural drift.

type crossBaseURL struct {
	Value   string `json:"value"`
	Result  string `json:"result"`
	Status  int    `json:"status"`
	Message string `json:"message"`
}

type crossModel struct {
	ID      string   `json:"id"`
	Methods []string `json:"methods"`
	Role    string   `json:"role"`
}

type crossParsed struct {
	Wire   string   `json:"wire"`
	Models []any    `json:"models"`
	Status int      `json:"status"`
	Error  string   `json:"error"`
	IDs    []string `json:"ids"`
}

func crossOutput(t *testing.T) string {
	t.Helper()
	path := os.Getenv("VIDORA_ADMIN_CROSS_OUT")
	if path == "" {
		t.Skip("VIDORA_ADMIN_CROSS_OUT is not set")
	}
	return path
}

func writeCrossOutput(t *testing.T, path string, payload any) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCrossLanguageHelpers(t *testing.T) {
	output := crossOutput(t)
	inputPath := os.Getenv("VIDORA_ADMIN_CROSS_INPUT")
	if inputPath == "" {
		inputPath = "testdata/cross_input.json"
	}
	raw, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatalf("read %s: %v", inputPath, err)
	}
	var input struct {
		BaseURLs      []string `json:"base_urls"`
		SafeEndpoints []string `json:"safe_endpoints"`
		Models        []struct {
			ID      string   `json:"id"`
			Methods []string `json:"methods"`
		} `json:"models"`
		Payloads []struct {
			Wire string `json:"wire"`
			Body any    `json:"body"`
		} `json:"payloads"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatalf("parse input: %v", err)
	}
	baseURLs := make([]crossBaseURL, 0, len(input.BaseURLs))
	for _, value := range input.BaseURLs {
		entry := crossBaseURL{Value: value}
		if result, err := BaseURL(value); err != nil {
			entry.Status = StatusOf(err)
			entry.Message = err.Error()
			var adminErr *Error
			if errors.As(err, &adminErr) {
				entry.Message = adminErr.Message
			}
		} else {
			entry.Result = result
		}
		baseURLs = append(baseURLs, entry)
	}
	endpoints := map[string]string{}
	for _, value := range input.SafeEndpoints {
		endpoints[value] = SafeEndpoint(value)
	}
	models := make([]crossModel, 0, len(input.Models))
	for _, entry := range input.Models {
		methods := entry.Methods
		if methods == nil {
			methods = []string{}
		}
		models = append(models, crossModel{
			ID: entry.ID, Methods: methods, Role: ModelRole(entry.ID, methods),
		})
	}
	parsed := make([]crossParsed, 0, len(input.Payloads))
	for _, entry := range input.Payloads {
		result := crossParsed{Wire: entry.Wire, Models: []any{}, IDs: []string{}}
		values, err := ParseModels(entry.Body, entry.Wire)
		if err != nil {
			result.Status = StatusOf(err)
			result.Error = err.Error()
		} else {
			result.Models = make([]any, 0, len(values))
			for _, value := range values {
				result.Models = append(result.Models, value)
				result.IDs = append(result.IDs, stringValue(value["id"]))
			}
		}
		parsed = append(parsed, result)
	}
	writeCrossOutput(t, output, map[string]any{
		"base_urls": baseURLs, "safe_endpoints": endpoints, "models": models, "payloads": parsed,
	})
}

func TestCrossLanguageLists(t *testing.T) {
	output := crossOutput(t)
	path := os.Getenv("VIDORA_ADMIN_CROSS_DB")
	if path == "" {
		t.Fatal("VIDORA_ADMIN_CROSS_DB is not set")
	}
	key, err := hex.DecodeString(os.Getenv("VIDORA_ADMIN_CROSS_DB_KEY"))
	if err != nil {
		t.Fatalf("decode db key: %v", err)
	}
	environment := map[string]string{}
	if raw := os.Getenv("VIDORA_ADMIN_CROSS_ENV"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &environment); err != nil {
			t.Fatalf("parse environment: %v", err)
		}
	}
	for name, value := range environment {
		t.Setenv(name, value)
	}
	handle, err := db.Open(context.Background(), path, key, db.Options{})
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	service := NewService(store.New(handle), environment)
	service.Now = time.Now
	ctx := context.Background()
	users, err := service.ListUsers(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	services, err := service.ListServices(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list services: %v", err)
	}
	recordErrors, err := service.ListRecords(ctx, "errors", map[string]string{}, 100)
	if err != nil {
		t.Fatalf("list errors: %v", err)
	}
	audits, err := service.ListRecords(ctx, "audit", map[string]string{}, 100)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	writeCrossOutput(t, output, map[string]any{
		"users": users, "services": services, "errors": recordErrors, "audit": audits,
	})
}

func TestCrossInputFixtureIsCurrent(t *testing.T) {
	raw, err := os.ReadFile("testdata/cross_input.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if !json.Valid(raw) || !strings.Contains(string(raw), "base_urls") {
		t.Fatal("cross_input.json is not a valid fixture")
	}
}
