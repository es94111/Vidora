package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/store"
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
// environment, which always yields a provider (possibly without a key). A
// managed chain keeps its 備援 services attached so a call that cannot be served
// switches over automatically.
func (s *Server) chatProvider(ctx context.Context) (ai.Provider, error) {
	return s.chatProviderWithin(ctx, nil)
}

func (s *Server) chatProviderWithin(ctx context.Context, tx *sql.Tx) (ai.Provider, error) {
	if s.admin != nil {
		var managed []ai.Provider
		var err error
		if tx == nil {
			managed, err = s.admin.ManagedProviders(ctx, "chat")
		} else {
			managed, err = s.admin.ManagedProvidersAt(ctx, tx, "chat")
		}
		if err != nil {
			return ai.Provider{}, err
		}
		if len(managed) > 0 {
			return chainProvider(managed), nil
		}
	}
	return ai.EnvironmentChatProvider(s.settings()), nil
}

// transcriptionProvider is chatProvider for speech, which may be configured
// separately from the chat model.
func (s *Server) transcriptionProvider(ctx context.Context) (ai.Provider, error) {
	env := ai.EnvironmentTranscriptionProvider(s.settings())
	var managed []ai.Provider
	if s.admin != nil {
		var err error
		if managed, err = s.admin.ManagedProviders(ctx, "transcription"); err != nil {
			return ai.Provider{}, err
		}
	}
	// Explicit local configuration takes precedence over any managed cloud service. A Mac
	// chosen in the administrator interface keeps the audio as private, so it comes first.
	if len(managed) == 0 || ai.IsLocalMLX(env.Model) && (managed[0].APIKey == "" || !ai.IsLocalMLX(managed[0].Model)) {
		return env, nil
	}
	if ai.IsLocalMLX(managed[0].Model) {
		local := managed[0]
		local.Fallbacks = nil
		local.Protocol = "openai"
		local.Peers = ai.LocalMLXPeers(s.settings())
		return local, nil
	}
	return chainProvider(managed), nil
}

// chainProvider promotes a managed chain to the primary provider with its 備援
// services attached as fallbacks.
func chainProvider(managed []ai.Provider) ai.Provider {
	primary := managed[0]
	primary.Fallbacks = append([]ai.Provider(nil), managed[1:]...)
	return primary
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

// reservationRefused marks a failure the usage ledger raised before the model
// call ran — quota, a disabled account, share dedup — which answers the whole
// question and must not switch to a 備援 service. The wrapped error keeps its
// type so the response mapping still sees the refusal's status.
type reservationRefused struct{ err error }

func (r reservationRefused) Error() string { return r.err.Error() }
func (r reservationRefused) Unwrap() error { return r.err }

func isReservationRefusal(err error) bool {
	var refused reservationRefused
	return errors.As(err, &refused)
}

// withFailover runs one AI call against the provider's chain: the 主服務 first,
// then each 備援 service, switching only when ai.Failover says the service could
// not serve the call at all and the request context is still alive. A ledger
// refusal of the question itself stops the walk immediately. Candidates
// without a key are skipped; missing names the error the caller sees when no
// candidate could run. When more than one service was tried, the failure keeps
// the last attempt's classification flags and reports both the primary's and
// the last backup's message so the switch stays visible.
func withFailover(ctx context.Context, provider ai.Provider, missing error,
	attempt func(ai.Provider) (any, error)) (any, error) {
	var first, last error
	tried := 0
	for _, candidate := range provider.Chain() {
		if strings.TrimSpace(candidate.APIKey) == "" {
			continue
		}
		result, err := attempt(candidate)
		if err == nil {
			return result, nil
		}
		if first == nil {
			first = err
		}
		last = err
		tried++
		if ctx.Err() != nil || isReservationRefusal(err) || !ai.Failover(err) {
			break
		}
	}
	if tried == 0 {
		return nil, missing
	}
	if tried == 1 {
		return nil, last
	}
	message := "主服務與備援服務都無法使用：" + first.Error()
	if last.Error() != first.Error() {
		message += "（備援：" + last.Error() + "）"
	}
	combined := &ai.PlainError{Message: message}
	var format *ai.TranslationFormatError
	if errors.As(last, &format) {
		return nil, &ai.TranslationFormatError{Message: message, Detail: format.Detail}
	}
	var plain *ai.PlainError
	if errors.As(last, &plain) {
		combined.Status = plain.Status
		combined.Overflow = plain.Overflow
		combined.Info = plain.Info
	}
	return nil, combined
}

// complete runs one chat completion inside the usage ledger. The response is
// captured whole so the provider's own token counts reach the record; only the
// reply text is handed back to the caller. Each service that answers is charged
// and recorded on its own, so a failed 主服務 attempt and the 備援 that replaces
// it both appear in the ledger — while the question's quota and share claim are
// charged exactly once.
func (s *Server) complete(ctx context.Context, attribution *usage.Context, provider ai.Provider, messages []ai.Message, jsonMode bool) (string, error) {
	return s.completeAttempt(ctx, attribution, provider, messages, jsonMode, false)
}

// completeAttempt is complete with follow-up semantics: a retry of the same
// logical call shares the first attempt's charge.
func (s *Server) completeAttempt(ctx context.Context, attribution *usage.Context, provider ai.Provider, messages []ai.Message, jsonMode bool, followUp bool) (string, error) {
	response, failure := s.completeResponse(ctx, attribution, provider, messages, jsonMode, followUp)
	if failure != nil {
		return "", failure
	}
	return ai.ChatReply(response)
}

// completeResponse also makes the provider's completion status available to
// Ask AI, inside the same accounting and failover path as other callers.
func (s *Server) completeResponse(ctx context.Context, attribution *usage.Context, provider ai.Provider, messages []ai.Message, jsonMode bool, followUp bool) (map[string]any, error) {
	return s.completeResponseWithAdmission(ctx, attribution, provider, messages, jsonMode, followUp, nil)
}

// The admission callback reserves an evaluation call after usage admission
// and just before contacting the selected model.
func (s *Server) completeResponseWithAdmission(ctx context.Context, attribution *usage.Context, provider ai.Provider,
	messages []ai.Message, jsonMode, followUp bool, admit func() error) (map[string]any, error) {
	httpClient := &http.Client{Timeout: providerTimeout}
	if admit != nil {
		// Evaluation limits count one dispatch. A redirected endpoint must be
		// fixed by the operator instead of silently sending a second request.
		httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	client := ai.ChatClient{Client: httpClient, BeforeSend: admit}
	var redactFailure func(string) string
	isTranslation := attribution != nil && (attribution.Operation == "translate" || attribution.Operation == "translate_preview" ||
		attribution.Operation == "unify_terms")
	chargedQuestion := false
	response, failure := withFailover(ctx, provider, fmt.Errorf("尚未設定 %s。", ai.ChatKeyHint),
		func(candidate ai.Provider) (any, error) {
			ran := false
			callback := func() (any, error) {
				ran = true
				var response map[string]any
				var err error
				if isTranslation {
					var logFailure func(ai.ProviderFailure)
					if s.store != nil && attribution.JobID != "" {
						logFailure = func(failure ai.ProviderFailure) {
							if redactFailure == nil {
								redactFailure = s.translationFailureRedactor(ctx, provider)
							}
							s.recordTranslationProviderFailure(ctx, attribution, candidate, failure, redactFailure)
						}
					}
					response, err = client.CompleteTranslation(ctx, candidate, messages, jsonMode, logFailure)
				} else {
					response, err = client.Complete(ctx, candidate, messages, jsonMode)
				}
				if err == nil && attribution != nil && attribution.JobID != "" {
					s.recordModelResponse(ctx, attribution, candidate, response)
				}
				return response, err
			}
			record := func() (any, error) {
				if s.usage != nil {
					return s.usage.Call(ctx, attribution, usageProvider(candidate), "chat", callback)
				}
				return callback()
			}
			recordFollowUp := func() (any, error) {
				if s.usage != nil {
					return s.usage.CallFollowUp(ctx, attribution, usageProvider(candidate), "chat", callback)
				}
				return callback()
			}
			var result any
			var err error
			if followUp || chargedQuestion {
				result, err = recordFollowUp()
			} else {
				result, err = record()
				if ran {
					chargedQuestion = true
				}
			}
			if err != nil && !ran {
				// The ledger refused the question itself (quota, disabled
				// account, share dedup) before any service ran.
				return nil, reservationRefused{err}
			}
			return result, err
		})
	if failure != nil {
		return nil, failure
	}
	decoded, ok := response.(map[string]any)
	if !ok {
		return nil, &ai.PlainError{Message: "AI 服務沒有回傳任何回答。"}
	}
	return decoded, nil
}

func (s *Server) translationFailureRedactor(ctx context.Context, provider ai.Provider) func(string) string {
	keys := make([]string, 0, len(provider.Fallbacks)+1)
	for _, service := range provider.Chain() {
		if key := strings.TrimSpace(service.APIKey); key != "" {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	redact := store.Redact
	if s.admin != nil {
		redact = s.admin.CredentialRedactor(ctx)
	}
	return func(value string) string {
		for _, key := range keys {
			value = strings.ReplaceAll(value, key, "[已隱藏金鑰]")
		}
		return redact(value)
	}
}

func (s *Server) recordTranslationProviderFailure(ctx context.Context, attribution *usage.Context, provider ai.Provider,
	failure ai.ProviderFailure, redact func(string) string) {
	parts := []string{fmt.Sprintf("供應商回報錯誤（HTTP %d）", failure.HTTPStatus)}
	for _, field := range []struct{ name, value string }{
		{"服務", provider.ServiceName},
		{"模型", provider.Model},
		{"請求 ID", failure.RequestID},
		{"錯誤代碼", failure.Code},
		{"錯誤類型", failure.Type},
		{"訊息", failure.Message},
	} {
		if value := collapseSpaces(redact(field.value)); value != "" {
			limit := 120
			if field.name == "訊息" {
				limit = 350
			}
			parts = append(parts, field.name+"："+clipText(value, limit))
		}
	}
	stage := "翻譯服務"
	if attribution.Operation == "translate_preview" {
		stage = "候選翻譯服務"
	} else if attribution.Operation == "unify_terms" {
		stage = "統一譯本服務"
	}
	if _, err := s.store.AddJobEvent(ctx, attribution.JobID, strings.Join(parts, "｜"), "warn", stage, store.MaxJobDetailBytes); err != nil && s.logger != nil {
		s.logger.Warn("unable to record translation provider failure", "job_id", attribution.JobID, "error", err)
	}
}

// transcribeAudio transcribes one clip against the provider's chain, so speech
// a service cannot serve is offered to its 備援 before the clip fails.
func (s *Server) transcribeAudio(ctx context.Context, provider ai.Provider, audioPath, language string) (map[string]any, error) {
	return s.transcribeAudioObserved(ctx, provider, audioPath, language, nil)
}

func (s *Server) transcribeAudioObserved(ctx context.Context, provider ai.Provider, audioPath, language string,
	observer func(ai.Provider, map[string]any)) (map[string]any, error) {
	return s.transcribeAudioTracked(ctx, nil, provider, audioPath, language, observer)
}

// transcribeAudioTracked is transcribeAudioObserved with usage attribution:
// every candidate attempt — including each failover — is recorded as its own
// non-charging tracked event under the job's request grouping, so a clip
// that needed three tries shows three attempts, not one opaque failure.
func (s *Server) transcribeAudioTracked(ctx context.Context, attribution *usage.Context, provider ai.Provider, audioPath, language string,
	observer func(ai.Provider, map[string]any)) (map[string]any, error) {
	if ai.IsLocalMLX(provider.Model) {
		provider.Fallbacks = nil
	}
	transcript, failure := withFailover(ctx, provider, fmt.Errorf("尚未設定 %s。", ai.TranscriptionKeyHint),
		func(candidate ai.Provider) (any, error) {
			started := time.Now()
			response, err := ai.TranscribeAudioWithObserver(ctx, s.transcriptionClient(), candidate, audioPath, language,
				func(response map[string]any) {
					if observer != nil {
						observer(candidate, response)
					}
				})
			s.trackTranscription(ctx, attribution, candidate, audioPath, time.Since(started), response, err)
			return response, err
		})
	if failure != nil {
		return nil, failure
	}
	decoded, ok := transcript.(map[string]any)
	if !ok {
		return nil, &ai.PlainError{Message: "轉錄服務沒有回傳任何結果。"}
	}
	return decoded, nil
}

// trackTranscription records one transcription attempt without charging the
// question quota. A nil attribution (the synchronous preview route) or a
// missing usage service records nothing. The response travels with the
// attempt so the token pair the provider itself reported lands on the row;
// a provider that reported none leaves both counters unknown.
func (s *Server) trackTranscription(ctx context.Context, attribution *usage.Context, candidate ai.Provider,
	audioPath string, elapsed time.Duration, response map[string]any, failure error) {
	if s.usage == nil || attribution == nil {
		return
	}
	attributed := usageProvider(candidate)
	event := usage.TrackEvent{
		Owner:       attribution.Owner,
		Operation:   "transcribe",
		Kind:        "transcription",
		ServiceID:   attributed.ServiceIDFor("transcription"),
		ServiceName: attributed.ServiceNameFor("transcription"),
		Model:       candidate.Model,
		VideoID:     attribution.VideoID,
		JobID:       attribution.JobID,
		RequestID:   attribution.RequestID,
		SegmentRef:  clipSegmentRef(audioPath),
		DurationMS:  elapsed.Milliseconds(),
		Status:      usage.StatusSuccess,
		ErrorSource: "ai",
	}
	if response != nil {
		event.InputTokens, event.OutputTokens = usage.ReportedTokens(response)
	}
	if failure != nil {
		switch {
		case ctx.Err() != nil:
			// The caller went away mid-attempt — a browser disconnect, a
			// cancelled job, a pacing-gate wait aborted by that same
			// cancellation. The provider may never have been reached, so
			// this is not a provider fault: record it as cancelled, which
			// Track keeps out of the service-error log.
			event.Status = usage.StatusCancelled
			event.ErrorCode = "cancelled"
			event.ErrorMessage = "呼叫端已取消，轉錄未完成。"
		default:
			event.Status = usage.StatusError
			event.ErrorCode = "transcription_failed"
			event.ErrorMessage = usage.SafeError(failure)
			var httpFailure usage.HTTPFailure
			if errors.As(failure, &httpFailure) && httpFailure.HTTPStatus() > 0 {
				status := httpFailure.HTTPStatus()
				event.UpstreamStatus = &status
			}
		}
	}
	trackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.usage.TrackQuiet(trackCtx, event)
}

// clipSegmentRef names the clip a transcription attempt belongs to, from
// the clip file name the pipeline extracts to ("clip-3.wav" → "clip:3").
// Any other path shape simply has no segment reference.
func clipSegmentRef(audioPath string) string {
	base := filepath.Base(audioPath)
	if !strings.HasPrefix(base, "clip-") || !strings.HasSuffix(base, ".wav") {
		return ""
	}
	index := strings.TrimSuffix(strings.TrimPrefix(base, "clip-"), ".wav")
	if index == "" {
		return ""
	}
	for _, character := range index {
		if character < '0' || character > '9' {
			return ""
		}
	}
	return "clip:" + index
}

func (s *Server) recordModelResponse(ctx context.Context, attribution *usage.Context, provider ai.Provider, response any) {
	if s.store == nil || attribution == nil || attribution.JobID == "" {
		return
	}
	body, err := json.Marshal(response)
	if err != nil {
		return
	}
	message := fmt.Sprintf("模型回應內容（%s／%s）：%s", attribution.Operation, provider.Model, body)
	s.recordJobDiagnostic(ctx, attribution.JobID, attribution.Operation, message)
}

func (s *Server) recordJobDiagnostic(ctx context.Context, jobID, stage, message string) {
	if s.store == nil || jobID == "" {
		return
	}
	if _, err := s.store.AddJobEvent(ctx, jobID, message, store.JobEventLevelDiagnostic, stage, store.MaxJobDetailBytes); err != nil && s.logger != nil {
		s.logger.Warn("unable to record AI response diagnostic", "job_id", jobID, "error", err)
	}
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
