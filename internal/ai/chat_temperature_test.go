package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"
)

// chatStub answers like a provider and keeps what it was sent.
type chatStub struct {
	sent   []map[string]any
	answer func(payload map[string]any) (int, string)
}

func (s *chatStub) Do(request *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	s.sent = append(s.sent, payload)
	status, reply := s.answer(payload)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader([]byte(reply)))}, nil
}

const (
	chatAnswer         = `{"choices":[{"message":{"content":"好"}}]}`
	refusedTemperature = `{"error":{"message":"Unsupported value: 'temperature' does not support 0.2 with this model. Only the default (1) value is supported.","type":"invalid_request_error","param":"temperature","code":"unsupported_value"}}`
)

// OpenAI's reasoning models refuse a request that sets the temperature. The first refusal
// is enough to know a model.
func TestAModelThatTakesNoTemperature(t *testing.T) {
	stub := &chatStub{answer: func(payload map[string]any) (int, string) {
		if _, set := payload["temperature"]; set && payload["model"] == "thinker" {
			return 400, refusedTemperature
		}
		return 200, chatAnswer
	}}
	told := 0
	client := ChatClient{Client: stub}
	ask := func(model string) {
		t.Helper()
		provider := Provider{APIKey: "test", BaseURL: "https://chat.example/v1", Model: model, ServiceID: "one"}
		response, err := client.CompleteTranslation(context.Background(), provider, []Message{{Role: "user", Content: "JSON"}}, true, func(ProviderFailure) { told++ })
		if err != nil {
			t.Fatal(err)
		}
		if reply, _ := ChatReply(response); reply != "好" {
			t.Fatalf("reply %q", reply)
		}
	}
	for _, model := range []string{"thinker", "thinker", "plain"} {
		ask(model)
	}
	got := []any{}
	for _, payload := range stub.sent {
		got = append(got, payload["model"], payload["temperature"])
		if payload["response_format"] == nil || len(payload["messages"].([]any)) != 1 {
			t.Errorf("the request lost something else: %v", payload)
		}
	}
	if want := []any{"thinker", 0.2, "thinker", nil, "thinker", nil, "plain", 0.2}; !slices.Equal(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}
	if told != 0 {
		t.Errorf("the job log heard of %d failures although every request was answered", told)
	}
}

func TestOtherRefusalsAreNotSentAgain(t *testing.T) {
	stub := &chatStub{answer: func(map[string]any) (int, string) {
		return 400, `{"error":{"message":"The model does not exist.","code":"model_not_found"}}`
	}}
	told := 0
	_, err := ChatClient{Client: stub}.CompleteTranslation(context.Background(), Provider{APIKey: "test", BaseURL: "https://chat.example/v1", Model: "missing"},
		[]Message{{Role: "user", Content: "hi"}}, false, func(ProviderFailure) { told++ })
	if err == nil || len(stub.sent) != 1 || told != 1 {
		t.Errorf("error %v after %d requests, %d reported", err, len(stub.sent), told)
	}
}
