package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
)

// ChatTimeoutSeconds is the ceiling one chat completion may take. A model that
// thinks for longer than this is treated as unreachable rather than left to
// hold the request open.
const ChatTimeoutSeconds = 300

// fixedTemperature holds the models, by address and name, that take no other
// temperature than their own. Reasoning models refuse a whole request for it, so
// the first refusal is remembered.
var fixedTemperature sync.Map

// ChatClient performs one chat completion against a provider.
//
// Complete returns the decoded response rather than only the text so the usage
// ledger can read the provider's own token counts from it; ChatReply then pulls
// the answer out. Tests substitute Doer and Sleep, so no test reaches a provider.
type ChatClient struct {
	Client Doer
	// Timeout is the read timeout in seconds; zero uses ChatTimeoutSeconds.
	Timeout float64
	// BeforeSend runs after pacing and request construction, before dispatch.
	BeforeSend func() error
}

// Complete sends the messages and returns the provider's decoded response. The
// dispatch queues on the model's pacing gate first, so a burst of callers takes
// turns instead of hitting the provider at once.
func (c ChatClient) Complete(ctx context.Context, provider Provider, messages []Message, jsonMode bool) (map[string]any, error) {
	return c.complete(ctx, provider, messages, jsonMode, false, nil)
}

// CompleteTranslation classifies unreadable and rejected translation
// envelopes. An observer can record provider details before retries.
func (c ChatClient) CompleteTranslation(ctx context.Context, provider Provider, messages []Message, jsonMode bool, onFailure func(ProviderFailure)) (map[string]any, error) {
	return c.complete(ctx, provider, messages, jsonMode, true, onFailure)
}

func (c ChatClient) complete(ctx context.Context, provider Provider, messages []Message, jsonMode, validateTranslation bool, onFailure func(ProviderFailure)) (map[string]any, error) {
	if strings.TrimSpace(provider.APIKey) == "" {
		return nil, runtimeErrorf("尚未設定 %s。", ChatKeyHint)
	}
	key := provider.GateKey()
	if err := Limiter.Wait(ctx, key, provider.Limits); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":    provider.Model,
		"messages": messages,
	}
	model := provider.BaseURL + "|" + provider.Model
	if _, fixed := fixedTemperature.Load(model); !fixed {
		payload["temperature"] = 0.2
	}
	if provider.Effort != "" {
		payload["reasoning_effort"] = provider.Effort
	}
	if jsonMode {
		payload["response_format"] = map[string]any{"type": "json_object"}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = ChatTimeoutSeconds
	}
	var observeHTTPFailure func(HTTPResponse)
	if onFailure != nil {
		observeHTTPFailure = func(response HTTPResponse) {
			if payload["temperature"] != nil && refusesTemperature(response) {
				return // sent again below
			}
			var fields map[string]any
			if len(response.Body) <= 64<<10 {
				_ = json.Unmarshal(response.Body, &fields)
			}
			failure, _ := chatProviderFailure(response, fields)
			onFailure(failure)
		}
	}
	admitted := false
	send := func() (HTTPResponse, error) {
		body, err := json.Marshal(payload)
		if err != nil {
			return HTTPResponse{}, runtimeErrorf("無法編碼 AI 請求：%v", err)
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost,
			ReachableURL(strings.TrimSuffix(provider.BaseURL, "/")+"/chat/completions"),
			bytes.NewReader(body))
		if err != nil {
			return HTTPResponse{}, runtimeErrorf("無法建立 AI 請求：%v", err)
		}
		request.Header.Set("Authorization", "Bearer "+provider.APIKey)
		request.Header.Set("Content-Type", "application/json")
		if c.BeforeSend != nil && !admitted {
			if err := ctx.Err(); err != nil {
				return HTTPResponse{}, err
			}
			if err := c.BeforeSend(); err != nil {
				return HTTPResponse{}, err
			}
			admitted = true
		}
		return openWithObservedRetry(c.Client, request, timeout, provider.Retry, observeHTTPFailure)
	}
	response, err := send()
	var refused *PlainError
	if errors.As(err, &refused) && refused.Temperature && payload["temperature"] != nil {
		// The model did nothing yet, so this is still the same call.
		fixedTemperature.Store(model, true)
		delete(payload, "temperature")
		response, err = send()
	}
	if err != nil {
		return nil, err
	}
	var decoded map[string]any
	decodeErr := json.Unmarshal(response.Body, &decoded)
	if validateTranslation {
		failure, err := chatProviderFailure(response, decoded)
		if decodeErr != nil {
			failure, err = malformedTranslationResponse(response)
		}
		if err != nil {
			if onFailure != nil {
				onFailure(failure)
			}
			if decodeErr == nil {
				Limiter.Observe(key, responseTokens(decoded))
				return decoded, err
			}
			return nil, err
		}
	}
	if decodeErr != nil {
		return nil, runtimeErrorf("AI 服務回應不是有效的 JSON：%v", decodeErr)
	}
	Limiter.Observe(key, responseTokens(decoded))
	return decoded, nil
}

// ChatReply reads choices[0].message.content out of a completion response.
func ChatReply(response map[string]any) (string, error) {
	_, message := firstChatChoice(response)
	content, ok := message["content"].(string)
	if !ok {
		return "", runtimeErrorf("AI 服務沒有回傳任何回答。")
	}
	return content, nil
}

func firstChatChoice(response map[string]any) (choice, message map[string]any) {
	choices, _ := response["choices"].([]any)
	if len(choices) > 0 {
		choice, _ = choices[0].(map[string]any)
		message, _ = choice["message"].(map[string]any)
	}
	return choice, message
}
