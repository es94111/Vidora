package ai

import (
	"context"
	"testing"
	"time"
)

func TestChatAdmissionRunsAfterPacing(t *testing.T) {
	provider := Provider{ServiceID: "chat-admission-test", APIKey: "test",
		BaseURL: "https://example.invalid", Limits: ModelLimits{RPM: 1}}
	if err := Limiter.Wait(context.Background(), provider.GateKey(), provider.Limits); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var admitted bool
	client := ChatClient{BeforeSend: func() error {
		admitted = true
		return context.Canceled
	}}
	if _, err := client.Complete(ctx, provider, nil, true); err == nil || admitted {
		t.Fatalf("paced invocation with cancelled context counted as dispatched: admitted=%t, err=%v", admitted, err)
	}
}
