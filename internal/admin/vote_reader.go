package admin

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/store"
)

const (
	voteReaderPromptLimit = 8000
	voteReaderTermsLimit  = 2000
	voteReaderModel       = "gpt-6.1-terra"
	voteReaderEffort      = "high"
)

// voteReaderEfforts are the choices of how hard the model thinks. Empty sends none.
var voteReaderEfforts = []string{"", "low", "medium", "high"}

// VoteReader is how an AI reads what three recognisers heard. Without a service it uses
// the one that proofreads.
type VoteReader struct {
	Enabled   bool
	ServiceID string
	Model     string
	Effort    string
	Prompt    string
	Terms     string
}

// VoteReader returns the settings a job works with.
func (s *Service) VoteReader(ctx context.Context) (VoteReader, error) {
	row, err := s.voteReaderRow(ctx, s.Store.DB())
	if err != nil {
		return VoteReader{}, err
	}
	reader := VoteReader{
		Enabled: numberValue(row["enabled"]) != 0, ServiceID: stringValue(row["service_id"]), Model: stringValue(row["model"]),
		Effort: stringValue(row["effort"]), Prompt: stringValue(row["prompt"]), Terms: stringValue(row["terms"]),
	}
	if reader.Prompt == "" {
		reader.Prompt = ai.VoteReaderPrompt
	}
	if reader.Terms == "" {
		reader.Terms = ai.VoteReaderTerms
	}
	return reader, nil
}

// voteReaderRow is the saved row, or what a deployment starts with. The prompt and the
// terms are empty while the built-in ones apply.
func (s *Service) voteReaderRow(ctx context.Context, queryer Queryer) (map[string]any, error) {
	rows, err := queryMaps(ctx, queryer, "SELECT * FROM vote_reader_settings WHERE id = 1")
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		return rows[0], nil
	}
	return map[string]any{"enabled": int64(0), "service_id": "", "model": voteReaderModel, "effort": voteReaderEffort,
		"prompt": "", "terms": "", "updated_at": ""}, nil
}

// VoteReaderSettings is what the administrator interface edits.
func (s *Service) VoteReaderSettings(ctx context.Context) (map[string]any, error) {
	row, err := s.voteReaderRow(ctx, s.Store.DB())
	if err != nil {
		return nil, err
	}
	reader, err := s.VoteReader(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := queryMaps(ctx, s.Store.DB(),
		"SELECT id, name, model, is_default FROM ai_services WHERE kind = 'chat' AND enabled = 1 ORDER BY is_default DESC, created_at DESC")
	if err != nil {
		return nil, err
	}
	services := make([]map[string]any, 0, len(rows))
	for _, service := range rows {
		services = append(services, map[string]any{"id": stringValue(service["id"]), "name": stringValue(service["name"]),
			"model": stringValue(service["model"]), "is_default": numberValue(service["is_default"]) != 0})
	}
	return map[string]any{
		"enabled": reader.Enabled, "service_id": reader.ServiceID, "model": reader.Model, "effort": reader.Effort,
		"prompt": reader.Prompt, "prompt_custom": stringValue(row["prompt"]) != "", "prompt_default": ai.VoteReaderPrompt,
		"terms": reader.Terms, "terms_custom": stringValue(row["terms"]) != "", "terms_default": ai.VoteReaderTerms,
		"format": ai.VoteReaderFormat, "services": services, "updated_at": stringValue(row["updated_at"]),
	}, nil
}

// SaveVoteReaderSettings stores the fields a request names. An empty prompt or list of
// terms, or one equal to the built-in text, goes back to the built-in text.
func (s *Service) SaveVoteReaderSettings(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		old, err := s.voteReaderRow(ctx, tx)
		if err != nil {
			return err
		}
		enabled, err := Boolean(valueOr(payload, "enabled", numberValue(old["enabled"]) != 0), "三份文字判讀")
		if err != nil {
			return err
		}
		serviceID, err := OptionalText(valueOr(payload, "service_id", old["service_id"]), "AI 服務", 100)
		if err != nil {
			return err
		}
		// A service that was deleted since must not keep anyone from switching this off.
		if _, chosen := payload["service_id"]; serviceID != "" && (enabled != 0 || chosen) {
			rows, err := queryMaps(ctx, tx, "SELECT 1 FROM ai_services WHERE id = ? AND kind = 'chat' AND enabled = 1", serviceID)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return New(400, "請選擇已啟用的對話服務。")
			}
		}
		model, err := Text(valueOr(payload, "model", old["model"]), "模型名稱", 160)
		if err != nil {
			return err
		}
		effort, isText := valueOr(payload, "effort", old["effort"]).(string)
		if !isText || !slices.Contains(voteReaderEfforts, effort) {
			return New(400, "思考強度只能是 low、medium、high，或留空由模型決定。")
		}
		prompt, err := customText(valueOr(payload, "prompt", old["prompt"]), "提示詞", voteReaderPromptLimit, ai.VoteReaderPrompt)
		if err != nil {
			return err
		}
		terms, err := customText(valueOr(payload, "terms", old["terms"]), "可能出現的詞", voteReaderTermsLimit, ai.VoteReaderTerms)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO vote_reader_settings(id, enabled, service_id, model, effort, prompt, terms, updated_at) VALUES (1, ?, ?, ?, ?, ?, ?, ?) "+
				"ON CONFLICT(id) DO UPDATE SET enabled = excluded.enabled, service_id = excluded.service_id, model = excluded.model, "+
				"effort = excluded.effort, prompt = excluded.prompt, terms = excluded.terms, updated_at = excluded.updated_at",
			enabled, serviceID, model, effort, prompt, terms, store.Now()); err != nil {
			return err
		}
		// The audit tells that the prompt changed, not what it says.
		return Audit(ctx, tx, actor, "vote_reader.update", "settings", jsonDetail("enabled", enabled != 0, "service_id", serviceID,
			"model", model, "effort", effort, "prompt_chars", utf8.RuneCountInString(prompt), "terms_chars", utf8.RuneCountInString(terms)))
	})
	if err != nil {
		return nil, err
	}
	return s.VoteReaderSettings(ctx)
}

// customText is a text an administrator wrote, or "" when it says what is built in.
func customText(value any, label string, most int, builtIn string) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", New(400, label+"必須是文字。")
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if utf8.RuneCountInString(text) > most {
		return "", New(400, label+"太長，請縮短後再儲存。")
	}
	if text == builtIn {
		return "", nil
	}
	return text, nil
}

// ChatService is one enabled chat service with its key, or nil when it is gone.
func (s *Service) ChatService(ctx context.Context, id string) (*ai.Provider, error) {
	rows, err := queryMaps(ctx, s.Store.DB(), "SELECT * FROM ai_services WHERE id = ? AND kind = 'chat' AND enabled = 1", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	key, err := s.keyValueAt(ctx, s.Store.DB(), stringValue(rows[0]["key_id"]))
	if err != nil {
		return nil, err
	}
	provider := s.managedProvider(rows[0], key)
	return &provider, nil
}
