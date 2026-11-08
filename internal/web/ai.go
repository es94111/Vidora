package web

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/usage"
)

// providerTimeout bounds one provider request. It matches ai.ChatTimeoutSeconds
// because the two are the same call from the ledger's point of view.
const providerTimeout = ai.ChatTimeoutSeconds * time.Second

// settings returns the deployment environment, reading it once per call. A
// deployment that wired a map gets that map, so tests pin the provider.
func (s *Server) settings() map[string]string {
	if s.environment != nil {
		return s.environment
	}
	values := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, found := strings.Cut(entry, "=")
		if found {
			values[name] = value
		}
	}
	return values
}

// chatProvider resolves the provider one request runs against: a managed
// service saved in the administrator interface first, then the deployment
// environment, which always yields a provider (possibly without a key).
func (s *Server) chatProvider(ctx context.Context) (ai.Provider, error) {
	if s.admin != nil {
		managed, err := s.admin.ManagedProvider(ctx, "chat")
		if err != nil {
			return ai.Provider{}, err
		}
		if managed != nil {
			return *managed, nil
		}
	}
	return ai.EnvironmentChatProvider(s.settings()), nil
}

// transcriptionProvider is chatProvider for speech, which may be configured
// separately from the chat model.
func (s *Server) transcriptionProvider(ctx context.Context) (ai.Provider, error) {
	if s.admin != nil {
		managed, err := s.admin.ManagedProvider(ctx, "transcription")
		if err != nil {
			return ai.Provider{}, err
		}
		if managed != nil {
			return *managed, nil
		}
	}
	return ai.EnvironmentTranscriptionProvider(s.settings()), nil
}

// UsageProvider converts a resolved provider into the ledger's attribution, for
// callers outside this package that also bill provider calls.
func UsageProvider(provider ai.Provider) usage.Provider { return usageProvider(provider) }

// usageProvider converts a resolved provider into the ledger's attribution.
func usageProvider(provider ai.Provider) usage.Provider {
	attribution := usage.Provider{APIKey: provider.APIKey, Model: provider.Model}
	if provider.ServiceID != "" {
		value := provider.ServiceID
		attribution.ServiceID = &value
	}
	if provider.ServiceName != "" {
		value := provider.ServiceName
		attribution.ServiceName = &value
	}
	if provider.KeyID != "" {
		value := provider.KeyID
		attribution.KeyID = &value
	}
	return attribution
}

// complete runs one chat completion inside the usage ledger. The response is
// captured whole so the provider's own token counts reach the record; only the
// reply text is handed back to the caller.
func (s *Server) complete(ctx context.Context, attribution *usage.Context, provider ai.Provider, messages []ai.Message, jsonMode bool) (string, error) {
	client := ai.ChatClient{Client: &http.Client{Timeout: providerTimeout}}
	callback := func() (any, error) {
		return client.Complete(ctx, provider, messages, jsonMode)
	}
	var response any
	var failure error
	if s.usage != nil {
		response, failure = s.usage.Call(ctx, attribution, usageProvider(provider), "chat", callback)
	} else {
		response, failure = callback()
	}
	if failure != nil {
		return "", failure
	}
	decoded, ok := response.(map[string]any)
	if !ok {
		return "", &ai.PlainError{Message: "AI 服務沒有回傳任何回答。"}
	}
	return ai.ChatReply(decoded)
}

// completeFunc is the AI stage signature the summary, translation and chapter
// ports take. It runs against the deployment's chat provider and records the
// call, so a job is charged exactly like an interactive request.
func (s *Server) completeFunc(ctx context.Context, attribution *usage.Context) (ai.CompleteFunc, error) {
	provider, err := s.chatProvider(ctx)
	if err != nil {
		return nil, err
	}
	return func(messages []ai.Message, jsonMode bool) (string, error) {
		return s.complete(ctx, attribution, provider, messages, jsonMode)
	}, nil
}
