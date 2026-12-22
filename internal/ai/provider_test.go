package ai_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// TestProviderGolden compares the endpoint and provider resolution against the
// frozen baseline in testdata/provider.json, captured from the reference
// implementation during the port.
func TestProviderGolden(t *testing.T) {
	fixture := loadJSONFixture(t, "provider.json")["provider"].(map[string]any)
	checks := map[string]func(t *testing.T, want any){
		"constants":              checkProviderConstants,
		"normalize":              checkNormalizeProtocol,
		"resolve":                checkResolveProtocol,
		"openai_base":            checkOpenAIBase,
		"defaults":               checkModelDefaults,
		"roots":                  checkRoots,
		"language_map":           checkLanguageMap,
		"environment":            checkEnvironment,
		"gemini_provider":        checkGeminiProvider,
		"language_from_tag":      checkLanguageFromTag,
		"is_gemini":              checkIsGemini,
		"is_meta":                checkIsMeta,
		"is_mai":                 checkIsMAI,
		"is_gemini_model":        checkIsGeminiModel,
		"is_meta_model":          checkIsMetaModel,
		"is_mai_model":           checkIsMAIModel,
		"is_mai_streaming_model": checkIsMAIStreamingModel,
		"is_mai_batch_model":     checkIsMAIBatchModel,
		"is_live_model":          checkIsLiveModel,
		"transcription_protocol": checkTranscriptionProtocol,
		"live_urls":              checkLiveURLs,
		"mai_urls":               checkMAIURLs,
		"mai_batch_url":          checkMAIBatchURL,
		"mai_language":           checkMAILanguage,
		"vision":                 checkVision,
		"correction_passes":      checkCorrectionPasses,
	}
	for _, name := range sortedKeys(checks) {
		want, present := fixture[name]
		if !present {
			t.Fatalf("fixture has no %s section", name)
		}
		t.Run(name, func(t *testing.T) {
			checks[name](t, want)
		})
	}
}

func loadJSONFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var document map[string]any
	decodeJSON(t, string(body), &document)
	return document
}

// compareJSON fails when got differs from want. Numbers compare by value so a
// Python float and a Go int that denote the same quantity are equal, and any
// slice or map is flattened to the JSON shape both sides share.
func compareJSON(t *testing.T, want, got any) {
	t.Helper()
	left := normalizeNumbers(t, want)
	right := normalizeNumbers(t, got)
	if reflect.DeepEqual(left, right) {
		return
	}
	t.Fatalf("value differs from the Python baseline\nwant: %s\n got: %s",
		mustJSON(t, left), mustJSON(t, right))
}

func normalizeNumbers(t *testing.T, value any) any {
	t.Helper()
	switch typed := value.(type) {
	case nil:
		return nil
	case json.Number:
		return canonicalNumber(typed.String())
	case int:
		return canonicalNumber(strconv.Itoa(typed))
	case int64:
		return canonicalNumber(strconv.FormatInt(typed, 10))
	case float64:
		return canonicalNumber(strconv.FormatFloat(typed, 'g', -1, 64))
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Slice, reflect.Array:
		items := make([]any, reflected.Len())
		for index := range items {
			items[index] = normalizeNumbers(t, reflected.Index(index).Interface())
		}
		return items
	case reflect.Map:
		fields := make(map[string]any, reflected.Len())
		for _, key := range reflected.MapKeys() {
			fields[fmt.Sprint(key.Interface())] = normalizeNumbers(t, reflected.MapIndex(key).Interface())
		}
		return fields
	}
	return value
}

// canonicalNumber is one spelling per value: 12, 12.0 and 12e0 all become "12".
func canonicalNumber(text string) string {
	if !strings.ContainsAny(text, ".eE") {
		if value, err := strconv.ParseInt(text, 10, 64); err == nil {
			return strconv.FormatInt(value, 10)
		}
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	return strconv.FormatFloat(value, 'g', -1, 64)
}

// expectOutcome compares a recorded outcome: either a value or the error text.
func expectOutcome(t *testing.T, want any, value func() any, failure func() error) {
	t.Helper()
	fields := mustMap(t, want)
	if recorded, present := fields["value"]; present {
		compareJSON(t, recorded, value())
		return
	}
	err := failure()
	if err == nil {
		t.Fatalf("expected an error, got nil")
	}
	if wantErr := mustMap(t, fields["error"]); wantErr["message"] != err.Error() {
		t.Fatalf("error message differs\nwant: %v\n got: %v", wantErr["message"], err)
	}
}

func stringField(t *testing.T, fields map[string]any, name string) string {
	t.Helper()
	value, present := fields[name]
	if !present || value == nil {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		t.Fatalf("%s: want text, got %T", name, value)
	}
	return text
}

func boolField(t *testing.T, fields map[string]any, name string) bool {
	t.Helper()
	value, present := fields[name]
	if !present || value == nil {
		return false
	}
	flag, ok := value.(bool)
	if !ok {
		t.Fatalf("%s: want bool, got %T", name, value)
	}
	return flag
}

func providerFrom(t *testing.T, fields map[string]any) ai.Provider {
	t.Helper()
	return ai.Provider{
		APIKey:          stringField(t, fields, "api_key"),
		BaseURL:         stringField(t, fields, "base_url"),
		Model:           stringField(t, fields, "model"),
		Protocol:        stringField(t, fields, "protocol"),
		ModelIsExplicit: boolField(t, fields, "model_is_explicit"),
	}
}

func checkProviderConstants(t *testing.T, want any) {
	constants := mustMap(t, want)
	compareJSON(t, constants, map[string]any{
		"protocols":                     ai.Protocols,
		"default_base_url":              ai.DefaultBaseURL,
		"default_chat_model":            ai.DefaultChatModel,
		"default_transcription_model":   ai.DefaultTranscriptionModel,
		"gemini_chat_model":             ai.GeminiChatModel,
		"gemini_transcription_model":    ai.GeminiTranscriptionModel,
		"meta_transcription_model":      ai.MetaTranscriptionModel,
		"mai_host":                      ai.MAIHost,
		"mai_speech_host":               ai.MAISpeechHost,
		"mai_cognitive_host":            ai.MAICognitiveHost,
		"mai_transcription_model":       ai.MAITranscriptionModel,
		"mai_batch_transcription_model": ai.MAIBatchTranscriptionModel,
		"mai_realtime_path":             ai.MAIRealtimePath,
		"mai_batch_path":                ai.MAIBatchPath,
		"mai_batch_api_version":         ai.MAIBatchAPIVersion,
		"mai_batch_timeout":             ai.MAIBatchTimeout,
		"mai_chunk_bytes":               ai.MAIChunkBytes,
		"mai_silence_peak":              ai.MAISilencePeak,
		"mai_commit_silence_seconds":    ai.MAICommitSilenceSeconds,
		"mai_commit_max_seconds":        ai.MAICommitMaxSeconds,
		"mai_language_codes":            ai.MAILanguageCodes,
		"gemini_openai_suffix":          ai.GeminiOpenAISuffix,
		"gemini_base_version":           ai.GeminiBaseVersion,
		"gemini_live_path":              ai.GeminiLivePath,
		"meta_asr_path":                 ai.MetaASRPath,
		"gemini_language_codes":         ai.GeminiLanguageCodes,
		"meta_language_names":           ai.MetaLanguageNames,
		"audio_types":                   ai.GeminiAudioTypes,
		"docker_host_alias":             ai.DockerHostAlias,
		"auth_failure_hint":             ai.AuthFailureHint,
		"rate_limit_hint":               ai.RateLimitHint,
		"unavailable_hint":              ai.UnavailableHint,
		"transcription_not_found_hint":  ai.TranscriptionNotFoundHint,
		"missing_audio_hint":            ai.MissingAudioHint,
		"network_retry_delays":          ai.NetworkRetryDelays,
		"http_retry_codes":              ai.HTTPRetryCodes,
		"http_retry_delays":             ai.HTTPRetryDelays,
		"retry_after_limit_seconds":     ai.RetryAfterLimitSeconds,
		"chat_timeout":                  ai.ChatTimeout,
		"gemini_timeout":                ai.GeminiTimeout,
		"meta_timeout":                  ai.MetaTimeout,
		"segment_gap_seconds":           ai.GeminiSegmentGapSeconds,
		"segment_max_seconds":           ai.GeminiSegmentMaxSeconds,
		"segment_target_width":          ai.GeminiSegmentTargetWidth,
		"segment_max_width":             ai.GeminiSegmentMaxWidth,
		"segment_breaks":                ai.GeminiSegmentBreaksSorted,
		"live_chunk_bytes":              ai.GeminiLiveChunkBytes,
		"live_setup_timeout":            ai.GeminiLiveSetupTimeout,
		"live_idle_seconds":             ai.GeminiLiveIdleSeconds,
		"translation_raw_limit":         ai.TranslationRawLimit,
		"translation_id_limit":          ai.TranslationIDLimit,
		"translation_retry_limit":       ai.TranslationRetryLimit,
		"search_query_limit":            ai.SearchQueryLimit,
		"transcript_budget":             ai.TranscriptBudget,
		"chunk_budget":                  ai.ChunkBudget,
		"chunk_min_share":               ai.ChunkMinShare,
	})
}

func checkNormalizeProtocol(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		value, _ := fields["value"].(string)
		got := ai.NormalizeProtocol(value)
		if recorded := mustMap(t, fields["outcome"])["value"]; recorded != got {
			t.Fatalf("case %d (%q): want %v, got %v", index, value, recorded, got)
		}
	}
}

func checkResolveProtocol(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		got := ai.ResolveProtocol(stringField(t, fields, "base_url"), stringField(t, fields, "protocol"))
		if recorded := mustMap(t, fields["outcome"])["value"]; recorded != got {
			t.Fatalf("case %d: want %v, got %v", index, recorded, got)
		}
	}
}

func checkOpenAIBase(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		got := ai.OpenAIBase(stringField(t, fields, "base_url"), stringField(t, fields, "protocol"))
		if recorded := mustMap(t, fields["outcome"])["value"]; recorded != got {
			t.Fatalf("case %d: want %v, got %v", index, recorded, got)
		}
	}
}

func checkModelDefaults(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		base := stringField(t, fields, "base_url")
		protocol := stringField(t, fields, "protocol")
		t.Run(strconv.Itoa(index), func(t *testing.T) {
			compareJSON(t, mustMap(t, fields["chat"])["value"],
				ai.ChatModelDefault(base, protocol))
			compareJSON(t, mustMap(t, fields["transcription"])["value"],
				ai.TranscriptionModelDefault(base, protocol))
		})
	}
}

func checkRoots(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		base := stringField(t, fields, "base_url")
		t.Run(strconv.Itoa(index), func(t *testing.T) {
			compareJSON(t, mustMap(t, fields["gemini"])["value"], ai.GeminiRoot(base))
			compareJSON(t, mustMap(t, fields["gateway"])["value"], ai.GeminiGatewayRoot(base))
			compareJSON(t, mustMap(t, fields["api_roots"])["value"], ai.GeminiAPIRoots(base))
			compareJSON(t, mustMap(t, fields["meta_url"])["value"], ai.MetaTranscriptionURL(base))
		})
	}
}

func checkLanguageMap(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		language := stringField(t, fields, "language")
		compareJSON(t, mustMap(t, fields["gemini"])["value"], ai.GeminiLanguageCode(language))
		compareJSON(t, mustMap(t, fields["meta"])["value"], ai.MetaLanguageName(language))
		_ = index
	}
}

func checkLanguageFromTag(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.LanguageFromTag(stringField(t, fields, "tag")))
	}
}

func checkIsGemini(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsGemini(stringField(t, fields, "base_url")))
	}
}

func checkIsMeta(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsMeta(stringField(t, fields, "base_url")))
	}
}

func checkIsMAI(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsMAI(stringField(t, fields, "base_url")))
	}
}

func checkIsGeminiModel(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsGeminiModel(stringField(t, fields, "model")))
	}
}

func checkIsMetaModel(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsMetaModel(stringField(t, fields, "model")))
	}
}

func checkIsMAIModel(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsMAIModel(stringField(t, fields, "model")))
	}
}

func checkIsMAIStreamingModel(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsMAIStreamingModel(stringField(t, fields, "model")))
	}
}

func checkIsMAIBatchModel(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsMAIBatchModel(stringField(t, fields, "model")))
	}
}

func checkIsLiveModel(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"], ai.IsLiveModel(stringField(t, fields, "model")))
	}
}

func checkTranscriptionProtocol(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		got := ai.TranscriptionProtocol(providerFrom(t, fields))
		if recorded := mustMap(t, fields["outcome"])["value"]; recorded != got {
			t.Fatalf("case %d: want %v, got %v (%v)", index, recorded, got, fields)
		}
	}
}

func checkLiveURLs(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		roots := make([]string, 0, 4)
		for _, root := range mustSlice(t, fields["roots"]) {
			roots = append(roots, root.(string))
		}
		compareJSON(t, mustMap(t, fields["outcome"])["value"],
			ai.GeminiLiveURLs(roots, stringField(t, fields, "api_key")))
	}
}

func checkMAIURLs(t *testing.T, want any) {
	previous := ai.InContainer
	ai.InContainer = func() bool { return false }
	t.Cleanup(func() { ai.InContainer = previous })
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"],
			ai.MAIRealtimeURLs(stringField(t, fields, "base_url")))
	}
}

func checkMAIBatchURL(t *testing.T, want any) {
	previous := ai.InContainer
	ai.InContainer = func() bool { return false }
	t.Cleanup(func() { ai.InContainer = previous })
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"],
			ai.MAIBatchURL(stringField(t, fields, "base_url")))
	}
}

func checkMAILanguage(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		compareJSON(t, mustMap(t, fields["outcome"])["value"],
			ai.MAILanguageCode(stringField(t, fields, "language")))
	}
}

func checkVision(t *testing.T, want any) {
	for _, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		env := map[string]string{
			"VIDORA_CHAT_API_KEY": "ck",
			"VIDORA_VISION_MODEL": stringField(t, fields, "value"),
		}
		compareJSON(t, mustMap(t, fields["outcome"])["value"],
			ai.VisionAvailable(ai.EnvironmentChatProvider(env), env))
	}
}

func checkCorrectionPasses(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		env := map[string]string{}
		if value, ok := fields["value"].(string); ok {
			env["VIDORA_AI_CORRECTION_PASSES"] = value
		}
		var jobDefault any
		switch typed := fields["default"].(type) {
		case nil:
		case json.Number:
			converted, err := strconv.Atoi(typed.String())
			if err != nil {
				number, _ := strconv.ParseFloat(typed.String(), 64)
				converted = int(number)
			}
			jobDefault = converted
		default:
			jobDefault = typed
		}
		got := ai.CorrectionPasses(env, jobDefault)
		if recorded := mustMap(t, fields["outcome"])["value"]; recorded != anyInt(got) {
			t.Fatalf("case %d (%v): want %v, got %v", index, fields, recorded, got)
		}
	}
}

// Job parameters come back from the database as json.Number.
func TestCorrectionPassesReadsStoredParameters(t *testing.T) {
	for text, want := range map[string]int{"0": 0, "3": 3, "7": 7, "12": 7, "1.0": 1} {
		if got := ai.CorrectionPasses(nil, json.Number(text)); got != want {
			t.Errorf("CorrectionPasses(%s) = %d, want %d", text, got, want)
		}
	}
}

// anyInt keeps the recorded JSON number comparable to an int.
func anyInt(value int) any { return json.Number(strconv.Itoa(value)) }

func checkEnvironment(t *testing.T, want any) {
	previous := ai.InContainer
	ai.InContainer = func() bool { return false }
	t.Cleanup(func() { ai.InContainer = previous })
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		env := map[string]string{}
		for name, value := range mustMap(t, fields["settings"]) {
			if text, ok := value.(string); ok {
				env[name] = text
			}
		}
		chat := ai.EnvironmentChatProvider(env)
		transcription := ai.EnvironmentTranscriptionProvider(env)
		t.Run(strconv.Itoa(index), func(t *testing.T) {
			compareJSON(t, mustMap(t, fields["chat"])["value"], environmentJSON(chat))
			compareJSON(t, mustMap(t, fields["transcription"])["value"], environmentJSON(transcription))
			compareJSON(t, mustMap(t, fields["vision"])["value"], ai.VisionAvailable(chat, env))
		})
	}
}

// environmentJSON is the shape the environment provider helpers record: the
// protocol is only present when one was configured.
func environmentJSON(provider ai.Provider) map[string]any {
	fields := map[string]any{
		"api_key":  provider.APIKey,
		"base_url": provider.BaseURL,
		"model":    provider.Model,
	}
	if provider.Protocol != "" {
		fields["protocol"] = provider.Protocol
	}
	return fields
}

func checkGeminiProvider(t *testing.T, want any) {
	for index, item := range mustSlice(t, want) {
		fields := mustMap(t, item)
		provider := providerFrom(t, mustMap(t, fields["provider"]))
		got := ai.GeminiTranscriptionProvider(provider)
		expected := map[string]any{"base_url": provider.BaseURL, "model": got.Model}
		t.Run(strconv.Itoa(index), func(t *testing.T) {
			compareJSON(t, mustMap(t, fields["outcome"])["value"], expected)
		})
	}
}
