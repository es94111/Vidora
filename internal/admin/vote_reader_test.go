package admin

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

func TestVoteReaderSettings(t *testing.T) {
	service := adminStore(t, map[string]string{"VIDORA_CHAT_API_KEY": adminSecret})
	ctx := t.Context()
	save := func(payload map[string]any) error {
		_, err := service.SaveVoteReaderSettings(ctx, adminStaff, payload)
		return err
	}
	reader, err := service.VoteReader(ctx)
	if err != nil || reader.Enabled || reader.Model != "gpt-6.1-terra" || reader.Effort != "high" || reader.Prompt != ai.VoteReaderPrompt || reader.Terms != ai.VoteReaderTerms {
		t.Fatalf("a new deployment starts with %+v (%v)", reader, err)
	}
	for _, wrong := range []map[string]any{{"effort": "extreme"}, {"model": ""}, {"service_id": "missing"}, {"enabled": "yes"},
		{"prompt": strings.Repeat("字", voteReaderPromptLimit+1)}, {"terms": 3}} {
		if statusMessage(t, save(wrong), 400); t.Failed() {
			t.Fatalf("accepted %v", wrong)
		}
	}
	if err := save(map[string]any{"enabled": true, "model": "gpt-6-luna", "effort": "", "prompt": " 第一行\r\n第二行 ", "terms": "甲、乙"}); err != nil {
		t.Fatal(err)
	}
	if err := save(map[string]any{"effort": "low"}); err != nil { // the rest stays
		t.Fatal(err)
	}
	want := VoteReader{Enabled: true, Model: "gpt-6-luna", Effort: "low", Prompt: "第一行\n第二行", Terms: "甲、乙"}
	if reader, err = service.VoteReader(ctx); err != nil || reader != want {
		t.Fatalf("saved %+v (%v), want %+v", reader, err, want)
	}
	rows, err := queryMaps(ctx, service.Store.DB(), "SELECT detail FROM admin_audit WHERE action = 'vote_reader.update' ORDER BY created_at DESC")
	if err != nil || len(rows) != 2 || strings.Contains(stringValue(rows[0]["detail"]), "第一行") {
		t.Errorf("audit = %v, %v", rows, err)
	}
	// A chosen service brings its address and key. Once it is gone the reader can still be switched off.
	created, err := service.SaveService(ctx, adminStaff, map[string]any{"name": "OpenAI", "kind": "chat", "base_url": "https://api.example.com/v1",
		"model": "gpt-6-luna", "key_id": "environment:chat"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := stringValue(created["id"])
	if err := save(map[string]any{"service_id": id}); err != nil {
		t.Fatal(err)
	}
	if provider, err := service.ChatService(ctx, id); err != nil || provider == nil || provider.APIKey != adminSecret || provider.BaseURL != "https://api.example.com/v1" {
		t.Errorf("provider = %v, %v", provider, err)
	}
	if _, err := service.DeleteService(ctx, adminStaff, id); err != nil {
		t.Fatal(err)
	}
	if provider, err := service.ChatService(ctx, id); err != nil || provider != nil {
		t.Errorf("deleted service = %v, %v", provider, err)
	}
	if err := save(map[string]any{"enabled": false}); err != nil {
		t.Error(err)
	}
	statusMessage(t, save(map[string]any{"enabled": true}), 400)
	// The built-in text is not a copy, so a later version of it applies.
	if err := save(map[string]any{"prompt": ai.VoteReaderPrompt, "terms": ""}); err != nil {
		t.Fatal(err)
	}
	row, err := service.voteReaderRow(ctx, service.Store.DB())
	if err != nil || row["prompt"] != "" || row["terms"] != "" {
		t.Errorf("saved = %v, %v", row, err)
	}
	settings, err := service.VoteReaderSettings(ctx)
	if err != nil || settings["prompt"] != ai.VoteReaderPrompt || settings["terms"] != ai.VoteReaderTerms {
		t.Errorf("settings = %v, %v", settings, err)
	}
}
