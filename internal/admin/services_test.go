package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func statusMessage(t *testing.T, err error, want int) string {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %d, got nil", want)
	}
	if status := StatusOf(err); status != want {
		t.Fatalf("status = %d (%v), want %d", status, err, want)
	}
	var adminErr *Error
	if errors.As(err, &adminErr) {
		return adminErr.Message
	}
	return err.Error()
}

func TestBaseURLPolicy(t *testing.T) {
	cases := []struct {
		value string
		want  string
		bad   bool
	}{
		{value: "https://api.example.com/v1/", want: "https://api.example.com/v1"},
		{value: "http://localhost:11434/v1", want: "http://localhost:11434/v1"},
		{value: "http://127.0.0.1:8080", want: "http://127.0.0.1:8080"},
		{value: "http://[::1]:9000", want: "http://[::1]:9000"},
		{value: "http://[::ffff:127.0.0.1]:1", want: "http://[::ffff:127.0.0.1]:1"},
		{value: "http://10.1.2.3:8000", want: "http://10.1.2.3:8000"},
		{value: "http://100.64.0.1", want: "http://100.64.0.1"},
		{value: "http://gateway.localhost:8080", want: "http://gateway.localhost:8080"},
		{value: "http://api.example.com", bad: true},
		{value: "http://8.8.8.8", bad: true},
		{value: "http://evil.localhost.example.com", bad: true},
		{value: "ftp://localhost/x", bad: true},
		{value: "https://user:pw@api.example.com", bad: true},
		{value: "https://api.example.com/v1?key=x", bad: true},
		{value: "https://api.example.com/v1#frag", bad: true},
		{value: "https://api.example.com:0", bad: true},
		{value: "https://api.example.com:99999", bad: true},
		{value: "https://[::1", bad: true},
		{value: `https://api.example.com\@evil`, bad: true},
		{value: "", bad: true},
	}
	for _, testCase := range cases {
		got, err := BaseURL(testCase.value)
		if testCase.bad {
			statusMessage(t, err, 400)
			continue
		}
		if err != nil {
			t.Fatalf("BaseURL(%q): %v", testCase.value, err)
		}
		if got != testCase.want {
			t.Fatalf("BaseURL(%q) = %q, want %q", testCase.value, got, testCase.want)
		}
	}
}

func TestBaseURLMessages(t *testing.T) {
	if message := statusMessage(t, mustBaseURL(t, "http://8.8.8.8"), 400); !strings.Contains(message, "HTTP 僅限本機端點") {
		t.Fatalf("public http message = %q", message)
	}
	if message := statusMessage(t, mustBaseURL(t, "ftp://localhost/x"), 400); message != "API 網址僅支援 HTTPS。" {
		t.Fatalf("scheme message = %q", message)
	}
	if message := statusMessage(t, mustBaseURL(t, "https://u:p@api.example.com"), 400); !strings.Contains(message, "不可含帳密") {
		t.Fatalf("credentials message = %q", message)
	}
	if message := statusMessage(t, mustBaseURL(t, "https://[::1"), 400); message != "API 網址格式不正確。" {
		t.Fatalf("format message = %q", message)
	}
}

func mustBaseURL(t *testing.T, value string) error {
	t.Helper()
	_, err := BaseURL(value)
	return err
}

func TestSafeEndpoint(t *testing.T) {
	cases := map[string]string{
		"https://user:pw@API.example.com:8443/v1/chat?key=secret#x": "https://api.example.com:8443/v1/chat",
		"https://[2001:db8::1]:443/v1":                              "https://[2001:db8::1]:443/v1",
		"https://api.example.com:bad/v1":                            "設定格式錯誤",
		"not a url":                                                 "not a url",
	}
	for value, want := range cases {
		if got := SafeEndpoint(value); got != want {
			t.Fatalf("SafeEndpoint(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestModelRole(t *testing.T) {
	cases := []struct {
		identifier string
		methods    []string
		want       string
	}{
		{identifier: "whisper-1", want: "transcription"},
		{identifier: "whisper-large-v3-turbo", want: "transcription"},
		{identifier: "gemini-3.5-transcribe-live", want: "transcription"},
		{identifier: "MAI-Transcribe-2-Streaming", want: "transcription"},
		{identifier: "MAI-Transcribe-2", want: "transcription"},
		{identifier: "MAI-Transcribe-1.5", want: "transcription"},
		{identifier: "gpt-4o-mini", want: "chat"},
		{identifier: "o3-mini", want: "chat"},
		{identifier: "grok-4", want: "chat"},
		{identifier: "gemini-2.5-flash", want: "chat"},
		{identifier: "my-custom-model", want: "other"},
		{identifier: "text-embedding-3-small", want: "unsupported"},
		{identifier: "gemini-embedding-001", want: "unsupported"},
		{identifier: "gemini-2.5-pro-preview-tts", want: "unsupported"},
		{identifier: "veo-3.0-generate-001", want: "unsupported"},
		{identifier: "sora-2", want: "unsupported"},
		{identifier: "speech-02-hd", want: "unsupported"},
		{identifier: "nano-banana", want: "unsupported"},
		{identifier: "mystery", methods: []string{"bidiGenerateContent"}, want: "unsupported"},
		{identifier: "mystery", methods: []string{"generateContent"}, want: "chat"},
		{identifier: "realtime-preview", want: "unsupported"},
	}
	for _, testCase := range cases {
		if got := ModelRole(testCase.identifier, testCase.methods); got != testCase.want {
			t.Fatalf("ModelRole(%q, %v) = %q, want %q", testCase.identifier, testCase.methods, got, testCase.want)
		}
	}
}

func TestParseModelsShapes(t *testing.T) {
	openAI := map[string]any{"data": []any{
		map[string]any{"id": "whisper-1"},
		map[string]any{"id": "gpt-4o-mini", "display_name": "GPT 4o mini"},
		map[string]any{"id": "gpt-4o-mini"},
		map[string]any{"id": ""},
		42,
	}}
	models, err := ParseModels(openAI, "openai")
	if err != nil {
		t.Fatalf("parse openai: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("openai models = %v", models)
	}
	if models[0]["id"] != "gpt-4o-mini" || models[0]["label"] != "GPT 4o mini" {
		t.Fatalf("first model = %v", models[0])
	}
	if models[1]["role"] != "transcription" {
		t.Fatalf("role = %v", models[1])
	}

	gemini := map[string]any{"models": []any{
		map[string]any{"name": "models/gemini-2.5-flash", "displayName": "Gemini 2.5 Flash",
			"supportedGenerationMethods": []any{"generateContent", 7, "  "}},
		map[string]any{"name": "models/text-embedding-004"},
	}}
	models, err = ParseModels(gemini, "gemini")
	if err != nil {
		t.Fatalf("parse gemini: %v", err)
	}
	if len(models) != 2 || models[0]["id"] != "gemini-2.5-flash" {
		t.Fatalf("gemini models = %v", models)
	}
	methods := models[0]["methods"].([]string)
	if len(methods) != 1 || methods[0] != "generateContent" {
		t.Fatalf("methods = %v", methods)
	}
	if models[1]["label"] != "text-embedding-004" || models[1]["role"] != "unsupported" {
		t.Fatalf("embedding model = %v", models[1])
	}

	models, err = ParseModels([]any{"zeta", "Alpha"}, "openai")
	if err != nil || len(models) != 2 || models[0]["id"] != "Alpha" {
		t.Fatalf("string list = %v, %v", models, err)
	}
	if _, err := ParseModels("nope", "openai"); err == nil {
		t.Fatal("invalid payload must be a 502")
	} else if StatusOf(err) != 502 {
		t.Fatalf("invalid payload status = %v", err)
	}
}

func TestListServicesMergesEnvironment(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_CHAT_API_KEY":  adminSecret,
		"VIDORA_CHAT_BASE_URL": "https://api.example.com/v1",
		"VIDORA_CHAT_MODEL":    "gpt-4o-mini",
	})
	ctx := context.Background()
	key, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "Stored", "secret": "sk-stored"}, nil)
	if err != nil {
		t.Fatalf("save key: %v", err)
	}
	created, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Custom chat", "kind": "chat", "base_url": "http://127.0.0.1:8080/v1",
		"model": "my-model", "key_id": key["id"], "protocol": "openai_compatible",
	}, nil)
	if err != nil {
		t.Fatalf("save service: %v", err)
	}
	if created["kind"] != "chat" || created["name"] != "Custom chat" {
		t.Fatalf("created = %v", created)
	}
	result, err := service.ListServices(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list services: %v", err)
	}
	items := result["items"].([]map[string]any)
	if len(items) != 3 {
		t.Fatalf("items = %v", items)
	}
	byID := map[string]map[string]any{}
	for _, item := range items {
		byID[stringValue(item["id"])] = item
	}
	envChat := byID["env-chat"]
	if envChat["is_default"] != false || envChat["read_only"] != true {
		t.Fatalf("env chat = %v", envChat)
	}
	if envChat["base_url"] != "https://api.example.com/v1" {
		t.Fatalf("env base = %v", envChat["base_url"])
	}
	custom := byID[stringValue(created["id"])]
	if custom["effective"] != true || custom["key_available"] != true || custom["source"] != "database" {
		t.Fatalf("custom = %v", custom)
	}
	envTranscription := byID["env-transcription"]
	if envTranscription["is_default"] != true || envTranscription["effective"] != true {
		t.Fatalf("env transcription = %v", envTranscription)
	}
	filtered, err := service.ListServices(ctx, map[string]string{"q": "custom"})
	if err != nil || filtered["total"] != 1 {
		t.Fatalf("filtered = %v, %v", filtered, err)
	}
}

func TestMacServiceKeepsItsModels(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	const cohere, qwen, bear = ai.LocalMLXModel, "mlx-local/qwen3-asr-1.7b", "mlx-local/blackbear-asr"
	payload := func(changes map[string]any) map[string]any {
		value := map[string]any{"name": "Mac", "kind": "transcription", "base_url": "http://100.64.0.10:8766/v1",
			"model": cohere, "key_id": "environment:chat", "voters": qwen + ", " + bear}
		for key, change := range changes {
			value[key] = change
		}
		return value
	}
	for _, wrong := range []map[string]any{{"voters": qwen}, {"voters": qwen + "," + qwen}, {"voters": cohere + "," + bear},
		{"voters": "whisper-1," + bear}, {"voters": qwen + "," + bear + "," + cohere}, {"base_url": "https://api.example.com/v1"}} {
		statusMessage(t, saveServiceErr(service, payload(wrong), nil), 400)
	}
	created, err := service.SaveService(t.Context(), adminStaff, payload(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	id := ptr(stringValue(created["id"]))
	voters := func() string {
		t.Helper()
		managed, err := service.ManagedProviders(t.Context(), "transcription")
		if err != nil || len(managed) == 0 {
			t.Fatalf("%v, %v", managed, err)
		}
		tested, err := service.transcriptionTestProvider(t.Context(), *id)
		if err != nil || tested.Voters != managed[0].Voters {
			t.Fatalf("a test uses %q, a job %q (%v)", tested.Voters, managed[0].Voters, err)
		}
		return managed[0].Voters
	}
	if got := voters(); got != qwen+","+bear {
		t.Fatalf("voters = %q", got)
	}
	// A page that does not know the setting keeps it. Another model drops it.
	if err := saveServiceErr(service, map[string]any{"name": "Renamed"}, id); err != nil || voters() != qwen+","+bear {
		t.Fatalf("%v, voters = %q", err, voters())
	}
	if err := saveServiceErr(service, map[string]any{"voters": ai.VotersOff}, id); err != nil || voters() != ai.VotersOff {
		t.Fatalf("%v, voters = %q", err, voters())
	}
	if err := saveServiceErr(service, map[string]any{"model": "whisper-1"}, id); err != nil || voters() != "" {
		t.Fatalf("%v, voters = %q", err, voters())
	}
	for _, model := range []string{cohere, qwen, bear} {
		if ModelRole(model, nil) != transcriptionKind {
			t.Errorf("%s is not listed for transcription", model)
		}
	}
}

func TestSaveServiceValidation(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	ctx := context.Background()
	if message := statusMessage(t, saveServiceErr(service, map[string]any{}, ptr("env-chat")), 409); !strings.Contains(message, "自訂服務") {
		t.Fatalf("environment message = %q", message)
	}
	statusMessage(t, saveServiceErr(service, map[string]any{"name": "x", "kind": "image",
		"base_url": "https://api.example.com/v1", "model": "m", "key_id": "environment:chat"}, nil), 400)
	statusMessage(t, saveServiceErr(service, map[string]any{"name": "",
		"base_url": "https://api.example.com/v1", "model": "m", "key_id": "environment:chat"}, nil), 400)
	statusMessage(t, saveServiceErr(service, map[string]any{"name": "x",
		"base_url": "http://8.8.8.8", "model": "m", "key_id": "environment:chat"}, nil), 400)
	statusMessage(t, saveServiceErr(service, map[string]any{"name": "x",
		"base_url": "https://api.example.com/v1", "model": "m", "key_id": "missing"}, nil), 400)
	statusMessage(t, saveServiceErr(service, map[string]any{"name": "x",
		"base_url": "https://api.example.com/v1", "model": "m", "key_id": "environment:chat",
		"protocol": "bogus"}, nil), 400)
	statusMessage(t, deleteServiceErr(service, "env-chat"), 409)
	statusMessage(t, deleteServiceErr(service, "missing"), 404)

	first, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "First", "base_url": "https://api.example.com/v1", "model": "m",
		"key_id": "environment:chat"}, nil)
	if err != nil {
		t.Fatalf("first service: %v", err)
	}
	second, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Second", "base_url": "https://api.example.com/v1", "model": "m",
		"key_id": "environment:chat", "is_default": true}, nil)
	if err != nil {
		t.Fatalf("second service: %v", err)
	}
	rows, err := queryMaps(ctx, service.Store.DB(),
		"SELECT id, is_default FROM ai_services WHERE kind = 'chat' ORDER BY name")
	if err != nil {
		t.Fatalf("read services: %v", err)
	}
	if numberValue(rows[0]["is_default"]) != 0 || numberValue(rows[1]["is_default"]) != 1 {
		t.Fatalf("defaults = %v", rows)
	}
	statusMessage(t, saveServiceErr(service, map[string]any{"kind": "transcription"},
		ptr(stringValue(first["id"]))), 400)
	updated, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "First renamed"}, ptr(stringValue(first["id"])))
	if err != nil || updated["name"] != "First renamed" {
		t.Fatalf("update = %v, %v", updated, err)
	}
	rows, err = queryMaps(ctx, service.Store.DB(),
		"SELECT name, base_url, model, key_id, protocol, is_default FROM ai_services WHERE id = ?",
		stringValue(first["id"]))
	if err != nil || len(rows) != 1 {
		t.Fatalf("stored = %v, %v", rows, err)
	}
	if rows[0]["base_url"] != "https://api.example.com/v1" || numberValue(rows[0]["is_default"]) != 0 {
		t.Fatalf("update dropped fields = %v", rows[0])
	}
	if _, err := service.DeleteService(ctx, adminStaff, stringValue(second["id"])); err != nil {
		t.Fatalf("delete: %v", err)
	}
	audits := auditRows(t, service, "service.create")
	if len(audits) != 2 {
		t.Fatalf("audits = %v", audits)
	}
	if audits[0]["detail"] != `{"kind": "chat", "protocol": "auto", "enabled": true, "is_default": true, "key_id": "environment:chat", "backup_id": "", "retry_count": 3, "retry_wait_seconds": 30, "rpm": 0, "tpm": 0, "rpd": 0, "limits_tier": ""}` {
		t.Fatalf("audit detail = %v", audits[0]["detail"])
	}
}

func deleteServiceErr(service *Service, id string) error {
	_, err := service.DeleteService(context.Background(), adminStaff, id)
	return err
}

func saveServiceErr(service *Service, payload map[string]any, id *string) error {
	_, err := service.SaveService(context.Background(), adminStaff, payload, id)
	return err
}

// TestServiceBackupBinding pins the 備援 contract: the binding must exist,
// share the service kind, never loop, and produce the failover chain in saved
// order; deleting a backup clears every reference to it.
func TestServiceBackupBinding(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	ctx := context.Background()
	primaryKey, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "Primary key", "secret": "sk-primary-1"}, nil)
	if err != nil {
		t.Fatalf("save primary key: %v", err)
	}
	backupKey, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "Backup key", "secret": "sk-backup-1"}, nil)
	if err != nil {
		t.Fatalf("save backup key: %v", err)
	}
	primary, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Primary", "kind": "chat", "base_url": "https://primary.example.test/v1",
		"model": "m", "key_id": stringValue(primaryKey["id"]), "is_default": true}, nil)
	if err != nil {
		t.Fatalf("save primary: %v", err)
	}
	backup, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Backup", "kind": "chat", "base_url": "https://backup.example.test/v1",
		"model": "m", "key_id": stringValue(backupKey["id"])}, nil)
	if err != nil {
		t.Fatalf("save backup: %v", err)
	}
	voice, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Voice", "kind": "transcription", "base_url": "https://voice.example.test/v1",
		"model": "whisper-1", "key_id": stringValue(primaryKey["id"])}, nil)
	if err != nil {
		t.Fatalf("save voice: %v", err)
	}
	primaryID, backupID, voiceID := stringValue(primary["id"]), stringValue(backup["id"]), stringValue(voice["id"])

	if message := statusMessage(t, saveServiceErr(service, map[string]any{"backup_id": "missing"}, ptr(primaryID)), 400); !strings.Contains(message, "請選擇存在的備援服務") {
		t.Fatalf("missing backup message = %q", message)
	}
	if message := statusMessage(t, saveServiceErr(service, map[string]any{"backup_id": primaryID}, ptr(primaryID)), 400); !strings.Contains(message, "不能是服務自己") {
		t.Fatalf("self backup message = %q", message)
	}
	if message := statusMessage(t, saveServiceErr(service, map[string]any{"backup_id": voiceID}, ptr(primaryID)), 400); !strings.Contains(message, "服務類型相同") {
		t.Fatalf("kind message = %q", message)
	}
	if err := saveServiceErr(service, map[string]any{"backup_id": backupID}, ptr(primaryID)); err != nil {
		t.Fatalf("bind backup: %v", err)
	}
	if message := statusMessage(t, saveServiceErr(service, map[string]any{"backup_id": primaryID}, ptr(backupID)), 400); !strings.Contains(message, "循環") {
		t.Fatalf("cycle message = %q", message)
	}

	providers, err := service.ManagedProviders(ctx, "chat")
	if err != nil || len(providers) != 2 {
		t.Fatalf("chain = %v, %v", providers, err)
	}
	if providers[0].ServiceID != primaryID || providers[1].ServiceID != backupID {
		t.Fatalf("chain order = %s -> %s", providers[0].ServiceID, providers[1].ServiceID)
	}
	if providers[0].APIKey != "sk-primary-1" || providers[1].APIKey != "sk-backup-1" {
		t.Fatalf("chain keys = %q, %q", providers[0].APIKey, providers[1].APIKey)
	}

	result, err := service.ListServices(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list services: %v", err)
	}
	for _, item := range result["items"].([]map[string]any) {
		if stringValue(item["id"]) == primaryID && stringValue(item["backup_name"]) != "Backup" {
			t.Fatalf("backup_name = %v, want Backup", item["backup_name"])
		}
	}

	// A disabled 備援 drops out of the chain but keeps its binding.
	if err := saveServiceErr(service, map[string]any{"enabled": false}, ptr(backupID)); err != nil {
		t.Fatalf("disable backup: %v", err)
	}
	providers, err = service.ManagedProviders(ctx, "chat")
	if err != nil || len(providers) != 1 {
		t.Fatalf("disabled chain = %v, %v", providers, err)
	}
	if err := saveServiceErr(service, map[string]any{"enabled": true}, ptr(backupID)); err != nil {
		t.Fatalf("enable backup: %v", err)
	}

	// Deleting the backup clears the binding so failover never walks onto a
	// missing row.
	if _, err := service.DeleteService(ctx, adminStaff, backupID); err != nil {
		t.Fatalf("delete backup: %v", err)
	}
	rows, err := queryMaps(ctx, service.Store.DB(), "SELECT backup_id FROM ai_services WHERE id = ?", primaryID)
	if err != nil || len(rows) != 1 || stringValue(rows[0]["backup_id"]) != "" {
		t.Fatalf("cleared binding = %v, %v", rows, err)
	}
}

func modelsServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func TestListModelsUsesProviderCatalogue(t *testing.T) {
	var requested string
	server := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		requested = request.URL.Path + "|" + request.Header.Get("Authorization")
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":[
			{"id":"gpt-4o-mini"},
			{"id":"whisper-1"},
			{"id":"custom-model"},
			{"id":"text-embedding-3-small"}
		]}`))
	})
	service := adminStore(t, map[string]string{})
	result, err := service.ListModels(context.Background(), adminStaff, map[string]any{
		"base_url": server.URL + "/v1", "protocol": "openai", "kind": "chat", "secret": "sk-temp"})
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	if requested != "/v1/models|Bearer sk-temp" {
		t.Fatalf("requested = %q", requested)
	}
	if result["total"] != 1 || result["other_total"] != 1 || result["filtered"] != 2 {
		t.Fatalf("counts = %v", result)
	}
	models := result["models"].([]map[string]any)
	if len(models) != 1 || models[0]["id"] != "gpt-4o-mini" {
		t.Fatalf("models = %v", models)
	}
	other := result["other"].([]map[string]any)
	if len(other) != 1 || other[0]["id"] != "custom-model" {
		t.Fatalf("other = %v", other)
	}
	audits := auditRows(t, service, "service.models")
	if len(audits) != 1 || audits[0]["target"] != server.URL+"/v1" {
		t.Fatalf("audits = %v", audits)
	}
	if !strings.Contains(stringValue(audits[0]["detail"]), `"temporary_key": true`) {
		t.Fatalf("audit detail = %v", audits[0]["detail"])
	}
}

func TestListModelsFailures(t *testing.T) {
	service := adminStore(t, map[string]string{})
	unauthorized := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
	})
	message := statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": unauthorized.URL + "/v1", "protocol": "openai", "kind": "chat", "secret": "sk"}),
		502)
	if !strings.Contains(message, "供應商回應 401") || !strings.Contains(message, "請確認 API Key 有效") {
		t.Fatalf("401 message = %q", message)
	}
	if len(auditRows(t, service, "service.models_failed")) != 1 {
		t.Fatal("a failed catalogue read must be audited")
	}

	redirect := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Location", "/elsewhere")
		writer.WriteHeader(http.StatusFound)
	})
	message = statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": redirect.URL + "/v1", "protocol": "openai", "kind": "chat", "secret": "sk"}), 502)
	if !strings.Contains(message, "供應商回應 302") {
		t.Fatalf("redirect message = %q", message)
	}

	huge := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"data":["`))
		_, _ = writer.Write([]byte(strings.Repeat("a", modelListResponseLimit)))
		_, _ = writer.Write([]byte(`"]}`))
	})
	message = statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": huge.URL + "/v1", "protocol": "openai", "kind": "chat", "secret": "sk"}), 502)
	if message != "供應商模型清單回應過大。" {
		t.Fatalf("oversized message = %q", message)
	}

	broken := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte("not json"))
	})
	message = statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": broken.URL + "/v1", "protocol": "openai", "kind": "chat", "secret": "sk"}), 502)
	if message != "供應商模型清單格式無法解析。" {
		t.Fatalf("broken message = %q", message)
	}

	statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": "https://api.example.com/v1", "kind": "chat"}), 400)
	statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": "https://api.example.com/v1", "kind": "chat", "key_id": "missing"}), 400)
	statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": "https://api.example.com/v1", "kind": "chat", "secret": 42}), 400)
	statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": "https://api.example.com/v1", "kind": "image", "secret": "sk"}), 400)
	statusMessage(t, listModelsErr(service, map[string]any{
		"base_url": "https://api.example.com/v1", "kind": "chat", "protocol": "bogus", "secret": "sk"}), 400)
}

func listModelsErr(service *Service, payload map[string]any) error {
	_, err := service.ListModels(context.Background(), adminStaff, payload)
	return err
}

func TestTestServiceChat(t *testing.T) {
	server := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"data":[{"id":"gpt-4o-mini"}]}`))
	})
	service := adminStore(t, map[string]string{
		"VIDORA_CHAT_API_KEY":  adminSecret,
		"VIDORA_CHAT_BASE_URL": server.URL + "/v1",
		"VIDORA_CHAT_MODEL":    "gpt-4o-mini",
	})
	var captured ai.Provider
	var messages []map[string]any
	service.Complete = func(ctx context.Context, owner, operation string, sent []map[string]any,
		provider ai.Provider) (string, error) {
		if owner != adminStaff || operation != "管理員對話模型測試" {
			t.Fatalf("usage context = %q/%q", owner, operation)
		}
		captured = provider
		messages = sent
		return "  hi  ", nil
	}
	result, err := service.TestService(context.Background(), adminStaff, "env-chat")
	if err != nil {
		t.Fatalf("test service: %v", err)
	}
	if result["reply"] != "hi" || result["ok"] != true {
		t.Fatalf("result = %v", result)
	}
	if !strings.Contains(stringValue(result["message"]), "SAY HI") {
		t.Fatalf("message = %v", result["message"])
	}
	if captured.APIKey != adminSecret || captured.BaseURL != server.URL+"/v1" || captured.Model != "gpt-4o-mini" {
		t.Fatalf("provider = %+v", captured)
	}
	if len(messages) != 1 || messages[0]["content"] != "SAY HI" || messages[0]["role"] != "user" {
		t.Fatalf("messages = %v", messages)
	}
	audits := auditRows(t, service, "service.test")
	if len(audits) != 1 || audits[0]["detail"] != "reply_chars=2" {
		t.Fatalf("audits = %v", audits)
	}

	service.Complete = func(context.Context, string, string, []map[string]any, ai.Provider) (string, error) {
		return "   ", nil
	}
	statusMessage(t, testServiceErr(service, "env-chat"), 502)

	service.Complete = func(context.Context, string, string, []map[string]any, ai.Provider) (string, error) {
		return "", errors.New("AI 服務回應 500")
	}
	message := statusMessage(t, testServiceErr(service, "env-chat"), 502)
	if message != "測試推論失敗：AI 服務回應 500" {
		t.Fatalf("completion failure = %q", message)
	}
	if len(auditRows(t, service, "service.test_failed")) == 0 {
		t.Fatal("completion failure must be audited")
	}
}

type slowProviderError struct{}

func (slowProviderError) Error() string   { return "context deadline exceeded" }
func (slowProviderError) Timeout() bool   { return true }
func (slowProviderError) Temporary() bool { return true }

func TestTestServiceChatTimeoutMessage(t *testing.T) {
	server := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"data":[{"id":"gpt-4o-mini"}]}`))
	})
	service := adminStore(t, map[string]string{
		"VIDORA_CHAT_API_KEY":  adminSecret,
		"VIDORA_CHAT_BASE_URL": server.URL + "/v1",
		"VIDORA_CHAT_MODEL":    "gpt-4o-mini",
	})
	service.Complete = func(context.Context, string, string, []map[string]any, ai.Provider) (string, error) {
		return "", slowProviderError{}
	}
	message := statusMessage(t, testServiceErr(service, "env-chat"), 502)
	if !strings.Contains(message, "逾時") {
		t.Fatalf("timeout message = %q", message)
	}
}

func TestTestServiceEnvironmentAndErrors(t *testing.T) {
	ctx := context.Background()
	failing := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
	})
	service := adminStore(t, map[string]string{
		"VIDORA_CHAT_API_KEY":  adminSecret,
		"VIDORA_CHAT_BASE_URL": failing.URL + "/v1",
	})
	message := statusMessage(t, testServiceErr(service, "env-chat"), 502)
	if !strings.Contains(message, "供應商回應 500") || !strings.Contains(message, "未送出推論請求") {
		t.Fatalf("provider failure = %q", message)
	}
	statusMessage(t, testServiceErr(service, "env-image"), 404)

	empty := adminStore(t, map[string]string{"VIDORA_CHAT_BASE_URL": "https://api.example.com/v1"})
	statusMessage(t, testServiceErr(empty, "env-chat"), 409)

	transcription := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"data":[]}`))
	})
	service = adminStore(t, map[string]string{
		"VIDORA_TRANSCRIPTION_API_KEY":  "sk-transcribe",
		"VIDORA_TRANSCRIPTION_BASE_URL": transcription.URL + "/v1",
	})
	result, err := service.TestService(ctx, adminStaff, "env-transcription")
	if err != nil {
		t.Fatalf("transcription connection test: %v", err)
	}
	if !strings.Contains(stringValue(result["message"]), "測試轉錄") {
		t.Fatalf("transcription message = %v", result["message"])
	}
}

func testServiceErr(service *Service, id string) error {
	_, err := service.TestService(context.Background(), adminStaff, id)
	return err
}

func TestTestTranscription(t *testing.T) {
	service := adminStore(t, map[string]string{
		"VIDORA_TRANSCRIPTION_API_KEY": "sk-transcribe",
	})
	ctx := context.Background()
	envProvider, err := service.transcriptionTestProvider(ctx, "env-transcription")
	if err != nil || envProvider.ServiceName != "環境預設 / transcription" ||
		envProvider.KeyID != "environment:transcription" {
		t.Fatalf("environment provider = %+v, %v", envProvider, err)
	}
	key, err := service.SaveKey(ctx, adminStaff, map[string]any{"name": "Transcribe", "secret": "sk-db"}, nil)
	if err != nil {
		t.Fatalf("save key: %v", err)
	}
	created, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Speech", "kind": "transcription", "base_url": "https://api.example.com/v1",
		"model": "whisper-1", "key_id": key["id"]}, nil)
	if err != nil {
		t.Fatalf("save service: %v", err)
	}
	serviceID := stringValue(created["id"])
	var captured ai.Provider
	service.Transcribe = func(ctx context.Context, owner, operation, audioPath string,
		provider ai.Provider) (map[string]any, error) {
		if owner != adminStaff || operation != "管理員轉錄模型測試" || audioPath != "/tmp/audio.wav" {
			t.Fatalf("args = %q/%q/%q", owner, operation, audioPath)
		}
		captured = provider
		return map[string]any{"text": " hello ", "segments": []map[string]any{{"text": "hello"}}}, nil
	}
	result, err := service.TestTranscription(ctx, adminStaff, serviceID, "/tmp/audio.wav")
	if err != nil {
		t.Fatalf("test transcription: %v", err)
	}
	if result["character_count"] != 5 || result["segment_count"] != 1 {
		t.Fatalf("counts = %v", result)
	}
	if captured.APIKey != "sk-db" || !captured.ModelIsExplicit || captured.ServiceName != "Speech" ||
		captured.KeyID != stringValue(key["id"]) || captured.ServiceID != serviceID {
		t.Fatalf("provider = %+v", captured)
	}

	service.Transcribe = func(context.Context, string, string, string, ai.Provider) (map[string]any, error) {
		return map[string]any{"text": "   "}, nil
	}
	message := statusMessage(t, testTranscriptionErr(service, serviceID), 502)
	if message != "轉錄模型未回傳可用文字；未保存音訊或供應商回應內容。" {
		t.Fatalf("empty message = %q", message)
	}

	service.Transcribe = func(context.Context, string, string, string, ai.Provider) (map[string]any, error) {
		return nil, errors.New("AI 服務回應 404：供應商回應內容未保存。")
	}
	message = statusMessage(t, testTranscriptionErr(service, serviceID), 502)
	if !strings.Contains(message, "請確認所選 API 格式") {
		t.Fatalf("404 message = %q", message)
	}

	service.Transcribe = func(context.Context, string, string, string, ai.Provider) (map[string]any, error) {
		return nil, errors.New("無法連線至 AI 服務：timeout")
	}
	message = statusMessage(t, testTranscriptionErr(service, serviceID), 502)
	if message != "無法連線至轉錄服務；請檢查服務網址與伺服器網路設定。" {
		t.Fatalf("connection message = %q", message)
	}

	statusMessage(t, testTranscriptionErr(service, "env-chat"), 400)
	if len(auditRows(t, service, "service.transcription_test_failed")) == 0 {
		t.Fatal("a failed transcription test must be audited")
	}
}

func testTranscriptionErr(service *Service, id string) error {
	_, err := service.TestTranscription(context.Background(), adminStaff, id, "/tmp/audio.wav")
	return err
}

func TestListModelsMAIFamilyBuiltIn(t *testing.T) {
	// A Microsoft speech endpoint answers Fast Transcription instead of an
	// OpenAI /models catalogue; the picker gets the MAI deployments built in
	// and no network request is made.
	service := adminStore(t, map[string]string{})
	result, err := service.ListModels(context.Background(), adminStaff, map[string]any{
		"base_url": "https://eastus.api.cognitive.microsoft.com/", "kind": "transcription", "secret": "sk-speech"})
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	models := result["models"].([]map[string]any)
	if len(models) != 3 || result["total"] != 3 || result["other_total"] != 0 {
		t.Fatalf("counts = %v", result)
	}
	wanted := []string{"MAI-Transcribe-2", "MAI-Transcribe-2.5", "MAI-Transcribe-2-Streaming"}
	for index, model := range models {
		if model["id"] != wanted[index] || model["label"] != wanted[index] {
			t.Fatalf("model %d = %v", index, model)
		}
	}
	if len(auditRows(t, service, "service.models")) != 1 {
		t.Fatal("a model listing must be audited")
	}
}

func TestTestServiceMAIBatchEndpoint(t *testing.T) {
	var path, query, key string
	server := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		path, query, key = request.URL.Path, request.URL.RawQuery, request.Header.Get("Ocp-Apim-Subscription-Key")
		writer.WriteHeader(http.StatusBadRequest)
	})
	service := adminStore(t, map[string]string{
		"VIDORA_TRANSCRIPTION_API_KEY":  "sk-speech",
		"VIDORA_TRANSCRIPTION_BASE_URL": server.URL,
		"VIDORA_TRANSCRIPTION_MODEL":    "MAI-Transcribe-2",
	})
	result, err := service.TestService(context.Background(), adminStaff, "env-transcription")
	if err != nil {
		t.Fatalf("connection test: %v", err)
	}
	if result["ok"] != true || !strings.Contains(stringValue(result["message"]), "Fast Transcription") {
		t.Fatalf("result = %v", result)
	}
	if path != "/speechtotext/transcriptions:transcribe" || query != "api-version=2025-10-15" || key != "sk-speech" {
		t.Fatalf("probe = %q?%q key=%q", path, query, key)
	}
	if len(auditRows(t, service, "service.test")) != 1 {
		t.Fatal("a passing connection test must be audited")
	}

	blocked := modelsServer(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
	})
	service = adminStore(t, map[string]string{
		"VIDORA_TRANSCRIPTION_API_KEY":  "sk-speech",
		"VIDORA_TRANSCRIPTION_BASE_URL": blocked.URL,
		"VIDORA_TRANSCRIPTION_MODEL":    "MAI-Transcribe-2",
	})
	message := statusMessage(t, testServiceErr(service, "env-transcription"), 502)
	if !strings.Contains(message, "供應商回應 401") || !strings.Contains(message, "API Key") {
		t.Fatalf("message = %q", message)
	}
}

func TestTestServiceMAIStreamingNoCatalogue(t *testing.T) {
	// The streaming model answers on a WebSocket instead of a model catalogue;
	// the connection test defers to the transcription test without probing.
	service := adminStore(t, map[string]string{
		"VIDORA_TRANSCRIPTION_API_KEY":  "sk-speech",
		"VIDORA_TRANSCRIPTION_BASE_URL": "https://my-resource.services.ai.azure.com",
		"VIDORA_TRANSCRIPTION_MODEL":    "MAI-Transcribe-2-Streaming",
	})
	result, err := service.TestService(context.Background(), adminStaff, "env-transcription")
	if err != nil {
		t.Fatalf("connection test: %v", err)
	}
	message := stringValue(result["message"])
	if !strings.Contains(message, "WebSocket") || !strings.Contains(message, "測試轉錄") {
		t.Fatalf("message = %q", message)
	}
}

func TestServiceCallLimits(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	ctx := context.Background()
	base := map[string]any{
		"name": "Limits", "kind": "chat", "base_url": "https://api.example.com/v1",
		"model": "m", "key_id": "environment:chat",
	}
	created, err := service.SaveService(ctx, adminStaff, map[string]any{
		"name": "Limits", "kind": "chat", "base_url": "https://api.example.com/v1",
		"model": "m", "key_id": "environment:chat",
		"retry_count": 5, "retry_wait_seconds": 12,
		"rpm": 6, "tpm": 50000, "rpd": 900,
	}, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := stringValue(created["id"])

	// The saved knobs round-trip through the service list, with today's
	// dispatch count beside the advisory RPD figure.
	listed, err := service.ListServices(ctx, map[string]string{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	row := map[string]any{}
	for _, item := range listed["items"].([]map[string]any) {
		if stringValue(item["id"]) == id {
			row = item
		}
	}
	for field, want := range map[string]any{
		"retry_count": 5, "retry_wait_seconds": 12, "rpm": 6, "tpm": 50000,
		"rpd": 900, "today_requests": 0,
	} {
		if numberValue(row[field]) != numberValue(want) {
			t.Fatalf("%s = %v, want %v", field, row[field], want)
		}
	}

	// The managed provider carries the retry policy and pacing budget to the
	// call path.
	provider, err := service.ManagedProvider(ctx, "chat")
	if err != nil || provider == nil {
		t.Fatalf("managed provider = %v, %v", provider, err)
	}
	if provider.Retry == nil || provider.Retry.Retries != 5 || provider.Retry.WaitSeconds != 12 {
		t.Fatalf("retry = %+v", provider.Retry)
	}
	if provider.Limits != (ai.ModelLimits{RPM: 6, TPM: 50000, RPD: 900}) {
		t.Fatalf("limits = %+v", provider.Limits)
	}

	// A partial update keeps the knobs it did not name.
	if _, err := service.SaveService(ctx, adminStaff, map[string]any{"rpm": 2}, ptr(id)); err != nil {
		t.Fatalf("partial update: %v", err)
	}
	provider, err = service.ManagedProvider(ctx, "chat")
	if err != nil || provider == nil {
		t.Fatalf("managed provider = %v, %v", provider, err)
	}
	if provider.Retry.Retries != 5 || provider.Limits.RPM != 2 || provider.Limits.TPM != 50000 {
		t.Fatalf("after partial update: %+v %+v", provider.Retry, provider.Limits)
	}

	// Out-of-range and non-integer knobs are refused before touching the row.
	bad := []map[string]any{
		{"retry_count": 11}, {"retry_count": -1},
		{"retry_wait_seconds": 0}, {"retry_wait_seconds": 3601},
		{"rpm": 10001}, {"tpm": 1000000001}, {"rpd": 1000000001},
		{"rpm": "6"}, {"tpm": 1.5},
	}
	for _, patch := range bad {
		payload := map[string]any{}
		for key, value := range base {
			payload[key] = value
		}
		for key, value := range patch {
			payload[key] = value
		}
		if _, err := service.SaveService(ctx, adminStaff, payload, ptr(id)); StatusOf(err) != 400 {
			t.Fatalf("payload %v = %v, want 400", patch, err)
		}
	}
}
