// Package limits holds the AI model call-limit catalog: one structured,
// user-editable JSON document that records every provider's RPM/TPM/RPD
// figures per usage tier, exactly as the vendor's own documentation publishes
// them. Nothing in Go code carries the numbers themselves; the document is the
// single source of truth and the administrator interface reads and writes it.
package limits

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/es94111/vidora/internal/textlayout"
)

// SchemaVersion is the document format this build understands.
const SchemaVersion = 1

// Value ceilings keep the document sane. They are looser than the ai_services
// columns (rpm 0–10000 there): the catalog records what the vendor publishes —
// Grow-tier tables reach 30,000 RPM — while a hand-entered service figure keeps
// the tighter column ceiling. 0 means "explicitly unlimited", a null means "the
// vendor publishes no figure".
const (
	MaxRPM = 1000000
	MaxTPM = 1000000000
	MaxRPD = 1000000000

	// MaxModels bounds one provider's model list so a hostile document cannot
	// make lookups expensive.
	MaxModels = 2000
	// MaxTiers bounds one provider's tier list.
	MaxTiers = 40
	// MaxProviders bounds the provider list.
	MaxProviders = 200
	// MaxMatchPatterns bounds one model's match patterns.
	MaxMatchPatterns = 20
)

// ManualTier is the limits_tier value that means "use the service's own
// rpm/tpm/rpd columns"; the empty string means the same for legacy rows.
const ManualTier = "manual"

// TierSeparator joins provider and tier IDs in a service's limits_tier value.
const TierSeparator = ":"

// Limits is one tier's published figures. A nil field means the vendor
// publishes no figure; 0 means unlimited.
type Limits struct {
	RPM *int `json:"rpm"`
	TPM *int `json:"tpm"`
	RPD *int `json:"rpd"`
	// Note records the vendor's own qualifier next to the figures.
	Note string `json:"note,omitempty"`
}

// Source records where a model's figures came from so an operator can verify
// them against the vendor's document.
type Source struct {
	URL       string `json:"url"`
	Retrieved string `json:"retrieved,omitempty"`
	Note      string `json:"note,omitempty"`
}

// Model is one model (or model family) and its figures per tier.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Kind narrows the entry to "chat" or "transcription" services; empty
	// matches both.
	Kind string `json:"kind,omitempty"`
	// Match are case-insensitive glob patterns matched against the service's
	// model name when the ID does not match exactly. The most specific
	// matching pattern wins.
	Match []string `json:"match,omitempty"`
	// Limits maps the provider's tier IDs to the published figures.
	Limits map[string]Limits `json:"limits"`
	Source *Source           `json:"source,omitempty"`
	Note   string            `json:"note,omitempty"`
}

// Tier is one usage/payment tier of a provider.
type Tier struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Qualify describes what puts an account in this tier (spend thresholds
	// and similar), taken from the vendor's documentation.
	Qualify string `json:"qualify,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Provider is one vendor's slice of the catalog.
type Provider struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Docs   string  `json:"docs,omitempty"`
	Tiers  []Tier  `json:"tiers"`
	Models []Model `json:"models"`
}

// Document is the whole structured file.
type Document struct {
	SchemaVersion int        `json:"schema_version"`
	UpdatedAt     string     `json:"updated_at,omitempty"`
	Note          string     `json:"note,omitempty"`
	Providers     []Provider `json:"providers"`
}

// Entry is the figures one service should pace with after a lookup.
type Entry struct {
	// Found reports whether the tier reference matched a model entry.
	Found bool
	// Limits holds the matched tier's figures; zero values mean unlimited
	// where the field was 0 or absent.
	Limits Limits
	// ModelID and Model name identify the entry that matched.
	ModelID string
	Model   string
	// Note is the matched entry's qualifier (the model note first, then the
	// tier figures' note).
	Note string
}

// Error is a user-facing catalog failure; Status is the HTTP status the admin
// API should answer with. It mirrors internal/admin.Error without importing
// it, because the admin package resolves limits.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// StatusCode lets the web layer map the failure to a response status.
func (e *Error) StatusCode() int { return e.Status }

func invalid(message string) error { return &Error{Status: 400, Message: message} }

func label(text, name string, maximum int, required bool) (string, error) {
	value := strings.TrimFunc(text, textlayout.IsSpace)
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return "", invalid(fmt.Sprintf("限額目錄的%s不可包含控制字元。", name))
		}
	}
	if (required && value == "") || len([]rune(value)) > maximum {
		return "", invalid(fmt.Sprintf("限額目錄的%s格式不正確。", name))
	}
	return value, nil
}

// idValue validates a provider, tier or model ID: the characters a tier
// reference ("provider:tier") can carry safely.
func idValue(text, name string) (string, error) {
	value, err := label(text, name, 64, true)
	if err != nil {
		return "", err
	}
	for _, r := range value {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '/'
		if !ok {
			return "", invalid(fmt.Sprintf("限額目錄的%s只能包含字母、數字、- _ . /。", name))
		}
	}
	if strings.Contains(value, TierSeparator) {
		return "", invalid(fmt.Sprintf("限額目錄的%s不可包含「%s」。", name, TierSeparator))
	}
	return value, nil
}

// urlValue validates a documentation link: only plain http(s) URLs may render
// as clickable anchors in the administrator interface.
func urlValue(text, name string) (string, error) {
	value, err := label(text, name, 2000, false)
	if err != nil {
		return "", err
	}
	if value == "" {
		return value, nil
	}
	lowered := strings.ToLower(value)
	if !strings.HasPrefix(lowered, "http://") && !strings.HasPrefix(lowered, "https://") {
		return "", invalid(fmt.Sprintf("限額目錄的%s必須是 http:// 或 https:// 網址。", name))
	}
	return value, nil
}

// Parse decodes and validates one catalog document.
func Parse(text string) (*Document, error) {
	decoder := json.NewDecoder(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	decoder.DisallowUnknownFields()
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return nil, invalid("限額目錄不是格式正確的 JSON（欄位名稱無法識別也會被拒絕）。")
	}
	// One document per file: trailing content means a botched paste or a
	// leftover fragment, and silently keeping only the first value would
	// discard the operator's edit without a trace.
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, invalid("限額目錄檔尾有多餘內容；一份檔案只能有一個 JSON 物件。")
	}
	if document.SchemaVersion != SchemaVersion {
		return nil, invalid(fmt.Sprintf("限額目錄的 schema_version 必須是 %d。", SchemaVersion))
	}
	if _, err := label(document.Note, "說明", 2000, false); err != nil {
		return nil, err
	}
	if _, err := label(document.UpdatedAt, "更新日期", 40, false); err != nil {
		return nil, err
	}
	if len(document.Providers) > MaxProviders {
		return nil, invalid("限額目錄的供應商數量過多。")
	}
	providers := map[string]bool{}
	for providerIndex := range document.Providers {
		provider := &document.Providers[providerIndex]
		if err := validateProvider(provider); err != nil {
			return nil, err
		}
		// Duplicate provider IDs would make every lookup inert for the second
		// block (Resolve and HasTier dispatch to the first match only).
		if providers[provider.ID] {
			return nil, invalid(fmt.Sprintf("限額目錄有重複的供應商 ID「%s」。", provider.ID))
		}
		providers[provider.ID] = true
	}
	return &document, nil
}

func validateProvider(provider *Provider) error {
	var err error
	if provider.ID, err = idValue(provider.ID, "供應商 ID"); err != nil {
		return err
	}
	if provider.Name, err = label(provider.Name, "供應商名稱", 120, true); err != nil {
		return err
	}
	if provider.Docs, err = urlValue(provider.Docs, "供應商文件網址"); err != nil {
		return err
	}
	if len(provider.Tiers) > MaxTiers {
		return invalid(fmt.Sprintf("限額目錄的 %s 付費等級數量過多。", provider.Name))
	}
	tiers := map[string]bool{}
	for tierIndex := range provider.Tiers {
		tier := &provider.Tiers[tierIndex]
		if tier.ID, err = idValue(tier.ID, "付費等級 ID"); err != nil {
			return err
		}
		if tiers[tier.ID] {
			return invalid(fmt.Sprintf("限額目錄的 %s 有重複的付費等級 ID「%s」。", provider.Name, tier.ID))
		}
		tiers[tier.ID] = true
		if tier.Name, err = label(tier.Name, "付費等級名稱", 120, true); err != nil {
			return err
		}
		if tier.Qualify, err = label(tier.Qualify, "付費等級條件", 400, false); err != nil {
			return err
		}
		if tier.Note, err = label(tier.Note, "付費等級備註", 400, false); err != nil {
			return err
		}
	}
	if len(provider.Models) > MaxModels {
		return invalid(fmt.Sprintf("限額目錄的 %s 模型數量過多。", provider.Name))
	}
	models := map[string]bool{}
	for modelIndex := range provider.Models {
		model := &provider.Models[modelIndex]
		if model.ID, err = idValue(model.ID, "模型 ID"); err != nil {
			return err
		}
		if models[model.ID] {
			return invalid(fmt.Sprintf("限額目錄的 %s 有重複的模型 ID「%s」。", provider.Name, model.ID))
		}
		models[model.ID] = true
		if model.Name, err = label(model.Name, "模型名稱", 200, false); err != nil {
			return err
		}
		if model.Kind != "" && model.Kind != "chat" && model.Kind != "transcription" {
			return invalid(fmt.Sprintf("限額目錄的 %s 模型「%s」的 kind 只能是 chat、transcription 或留空。", provider.Name, model.ID))
		}
		if len(model.Match) > MaxMatchPatterns {
			return invalid(fmt.Sprintf("限額目錄的 %s 模型「%s」的 match 數量過多。", provider.Name, model.ID))
		}
		for _, pattern := range model.Match {
			if _, err := label(pattern, "模型 match 模式", 200, true); err != nil {
				return err
			}
		}
		if model.Note, err = label(model.Note, "模型備註", 1000, false); err != nil {
			return err
		}
		if model.Source != nil {
			if model.Source.URL, err = urlValue(model.Source.URL, "資料來源網址"); err != nil {
				return err
			}
			if model.Source.URL == "" {
				return invalid("限額目錄的資料來源缺少網址。")
			}
			if model.Source.Retrieved, err = label(model.Source.Retrieved, "資料取得日期", 40, false); err != nil {
				return err
			}
			if model.Source.Note, err = label(model.Source.Note, "資料來源備註", 400, false); err != nil {
				return err
			}
		}
		for tierID := range model.Limits {
			if !tiers[tierID] {
				return invalid(fmt.Sprintf("限額目錄的 %s 模型「%s」引用了未宣告的付費等級「%s」。", provider.Name, model.ID, tierID))
			}
		}
		for tierID, entry := range model.Limits {
			what := provider.Name + " 模型「" + model.ID + "」"
			if model.Name != "" {
				what = provider.Name + " " + model.Name
			}
			if err := validateLimits(entry, what+"（"+tierID+"）"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateLimits(entry Limits, what string) error {
	for _, pair := range []struct {
		name    string
		value   *int
		maximum int
	}{
		{"每分鐘請求數 RPM", entry.RPM, MaxRPM},
		{"每分鐘 Token 數 TPM", entry.TPM, MaxTPM},
		{"每日請求數 RPD", entry.RPD, MaxRPD},
	} {
		if pair.value != nil && (*pair.value < 0 || *pair.value > pair.maximum) {
			return invalid(fmt.Sprintf("限額目錄 %s 的%s超出 0–%d。", what, pair.name, pair.maximum))
		}
	}
	if _, err := label(entry.Note, "限額備註", 400, false); err != nil {
		return err
	}
	return nil
}

// Marshal renders a document for the file: two-space indent and a trailing
// newline, so hand edits stay diff-friendly.
func Marshal(document *Document) ([]byte, error) {
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// SplitTier splits a "provider:tier" reference. The manual marker and the
// empty string return false, because no catalog lookup applies to them.
func SplitTier(reference string) (providerID, tierID string, ok bool) {
	reference = strings.TrimSpace(reference)
	if reference == "" || reference == ManualTier {
		return "", "", false
	}
	providerID, tierID, found := strings.Cut(reference, TierSeparator)
	if !found || providerID == "" || tierID == "" || strings.Contains(tierID, TierSeparator) {
		return "", "", false
	}
	return providerID, tierID, true
}
