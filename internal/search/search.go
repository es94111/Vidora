// Package search ports the settings half of vidora/search.py: the two
// supported web-search providers and their encrypted API keys.
//
// Running a query belongs to the Ask AI path; this package only owns the
// administrator-visible configuration so there is one source of truth.
package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/es94111/vidora/internal/admin"
)

// DefaultProvider answers when neither the database nor the environment
// names a provider.
const DefaultProvider = "serpkite"

// keyLimit is the longest key save_settings accepts, in code points.
const keyLimit = 512

type provider struct {
	ID    string
	Label string
	Env   string
}

// providers keeps declaration order, which is the order the admin page shows.
var providers = []provider{
	{ID: "serpkite", Label: "SerpKite", Env: "SERPKITE_API_KEY"},
	{ID: "exa", Label: "Exa", Env: "EXA_API_KEY"},
}

var providerByID = func() map[string]provider {
	result := make(map[string]provider, len(providers))
	for _, entry := range providers {
		result[entry.ID] = entry
	}
	return result
}()

// saveFields is search.SAVE_FIELDS: any other field rejects the request.
var saveFields = map[string]bool{
	"provider": true, "fallback_enabled": true,
	"serpkite_key": true, "exa_key": true,
	"clear_serpkite": true, "clear_exa": true,
}

// Service is the stored web-search configuration.
type Service struct {
	Admin *admin.Service
	// Getenv reads deployment fallbacks; nil uses os.Getenv.
	Getenv func(string) string
	// Now supplies updated_at; tests freeze it.
	Now func() time.Time
	// Client sends provider requests; nil uses a timeout-bounded default.
	Client Doer
}

// New builds a Service over the management database.
func New(service *admin.Service) *Service {
	return &Service{Admin: service, Getenv: os.Getenv, Now: time.Now}
}

func (s *Service) env(name string) string {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	return strings.TrimSpace(getenv(name))
}

// now renders updated_at exactly like search._now.
func (s *Service) now() string {
	clock := s.Now
	if clock == nil {
		clock = time.Now
	}
	return clock().UTC().Format("2006-01-02T15:04:05Z")
}

type storedKey struct {
	ciphertext  string
	fingerprint string
}

type storedRow struct {
	exists   bool
	provider string
	fallback any
	keys     map[string]storedKey
}

// readRow mirrors search._stored_row: a missing row, table or database yields
// an empty mapping instead of an error.
func (s *Service) readRow(ctx context.Context) storedRow {
	row := storedRow{keys: map[string]storedKey{}}
	if s.Admin == nil || s.Admin.Store == nil {
		return row
	}
	rows, err := s.Admin.Store.DB().QueryContext(ctx, "SELECT * FROM web_search_settings WHERE id = 1")
	if err != nil {
		return row
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return row
	}
	if !rows.Next() {
		return row
	}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for index := range values {
		pointers[index] = &values[index]
	}
	if err := rows.Scan(pointers...); err != nil {
		return row
	}
	entry := make(map[string]any, len(columns))
	for index, column := range columns {
		if raw, ok := values[index].([]byte); ok {
			entry[column] = string(raw)
		} else {
			entry[column] = values[index]
		}
	}
	row.exists = true
	row.provider = textOf(entry["provider"])
	row.fallback = entry["fallback_enabled"]
	for _, name := range providers {
		row.keys[name.ID] = storedKey{
			ciphertext:  textOf(entry[name.ID+"_ciphertext"]),
			fingerprint: textOf(entry[name.ID+"_fingerprint"]),
		}
	}
	return row
}

func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return fmt.Sprint(typed)
	}
}

// providerName mirrors search._provider_name: a stored choice wins, then the
// environment, then the default.
func (s *Service) providerName(row storedRow) string {
	stored := strings.ToLower(strings.TrimSpace(row.provider))
	if _, ok := providerByID[stored]; ok {
		return stored
	}
	requested := strings.ToLower(s.env("VIDORA_SEARCH_PROVIDER"))
	if _, ok := providerByID[requested]; ok {
		return requested
	}
	return DefaultProvider
}

func fallbackEnabled(row storedRow) bool {
	if !row.exists || row.fallback == nil {
		return true
	}
	number, err := strconv.Atoi(strings.TrimSpace(textOf(row.fallback)))
	if err != nil {
		return true
	}
	return number != 0
}

type keyInfo struct {
	secret                string
	source                string
	fingerprint           string
	stored                bool
	environmentConfigured bool
	err                   string
}

func (s *Service) keyInfo(ctx context.Context, name string, row storedRow) keyInfo {
	definition := providerByID[name]
	environment := s.env(definition.Env)
	stored := row.keys[name]
	info := keyInfo{
		stored:                stored.ciphertext != "",
		environmentConfigured: environment != "",
	}
	if stored.ciphertext != "" {
		secret, err := s.Admin.DecryptSecret(stored.ciphertext, "web-search:"+name,
			definition.Label+" 搜尋金鑰")
		if err == nil {
			info.secret = secret
			info.source = "database"
			info.fingerprint = stored.fingerprint
			return info
		}
		info.err = fmt.Sprintf(
			"已儲存的 %s 金鑰無法解密，請確認 VIDORA_KEY_ENCRYPTION_KEY 未變更，或重新設定金鑰。",
			definition.Label)
	}
	if environment != "" {
		info.secret = environment
		info.source = "environment"
		info.fingerprint = ""
		return info
	}
	if stored.ciphertext != "" {
		info.fingerprint = stored.fingerprint
	}
	return info
}

type state struct {
	row      storedRow
	provider string
	fallback bool
	keys     map[string]keyInfo
}

func (s *Service) state(ctx context.Context) state {
	row := s.readRow(ctx)
	current := state{
		row:      row,
		provider: s.providerName(row),
		fallback: fallbackEnabled(row),
		keys:     map[string]keyInfo{},
	}
	for _, name := range providers {
		current.keys[name.ID] = s.keyInfo(ctx, name.ID, row)
	}
	return current
}

func otherProviders(current state) []string {
	result := make([]string, 0, len(providers)-1)
	for _, name := range providers {
		if name.ID != current.provider {
			result = append(result, name.ID)
		}
	}
	return result
}

func availableFrom(current state) bool {
	if current.keys[current.provider].secret != "" {
		return true
	}
	if !current.fallback {
		return false
	}
	for _, name := range otherProviders(current) {
		if current.keys[name].secret != "" {
			return true
		}
	}
	return false
}

func notice(current state) string {
	primary := providerByID[current.provider]
	info := current.keys[current.provider]
	var others []string
	for _, name := range otherProviders(current) {
		if current.keys[name].secret != "" {
			others = append(others, name)
		}
	}
	if info.secret != "" {
		if info.err != "" {
			return info.err + "目前改用環境變數中的金鑰。"
		}
		return ""
	}
	if current.fallback && len(others) > 0 {
		prefix := ""
		if info.err != "" {
			prefix = info.err + " "
		}
		return fmt.Sprintf("%s主要供應商 %s 尚未設定金鑰，將使用 %s 備援。",
			prefix, primary.Label, providerByID[others[0]].Label)
	}
	if info.err != "" {
		return info.err
	}
	if len(others) > 0 {
		return fmt.Sprintf("主要供應商 %s 尚未設定金鑰，且備援已停用；請在後台設定或啟用備援。",
			primary.Label)
	}
	return "網路搜尋未啟用。管理員可在後台「網路搜尋」設定 SerpKite 或 Exa 的 API 金鑰。"
}

// labelFrom names the provider that would answer, including fallback.
func labelFrom(current state) string {
	order := []string{current.provider}
	if current.fallback {
		order = append(order, otherProviders(current)...)
	}
	for _, name := range order {
		if current.keys[name].secret != "" {
			return providerByID[name].Label
		}
	}
	return providerByID[current.provider].Label
}

// Available reports whether at least one configured provider can run a query.
// Like search.available() it never surfaces a configuration error.
func (s *Service) Available(ctx context.Context) bool {
	if s.Admin == nil {
		return false
	}
	current := s.state(ctx)
	return availableFrom(current)
}

// Status is the viewer-facing description of web search, matching
// search.status() field for field.
func (s *Service) Status(ctx context.Context) map[string]any {
	current := s.state(ctx)
	items := make([]map[string]any, 0, len(providers))
	for _, name := range providers {
		items = append(items, map[string]any{
			"id":         name.ID,
			"label":      name.Label,
			"configured": current.keys[name.ID].secret != "",
		})
	}
	return map[string]any{
		"provider":         current.provider,
		"label":            labelFrom(current),
		"available":        availableFrom(current),
		"notice":           notice(current),
		"fallback_enabled": current.fallback,
		"providers":        items,
	}
}

// Settings is the administrator view: key sources and fingerprints, never the
// secrets themselves.
func (s *Service) Settings(ctx context.Context) (map[string]any, error) {
	if s.Admin == nil {
		return nil, admin.New(503, "管理資料庫尚未就緒。")
	}
	current := s.state(ctx)
	items := make([]map[string]any, 0, len(providers))
	for _, name := range providers {
		info := current.keys[name.ID]
		items = append(items, map[string]any{
			"id":                     name.ID,
			"label":                  name.Label,
			"configured":             info.secret != "",
			"source":                 info.source,
			"fingerprint":            info.fingerprint,
			"stored":                 info.stored,
			"environment_configured": info.environmentConfigured,
			"error":                  info.err,
			"env":                    name.Env,
		})
	}
	providerSaved := ""
	if current.row.exists {
		providerSaved = current.row.provider
	}
	return map[string]any{
		"provider":         current.provider,
		"provider_saved":   providerSaved,
		"label":            providerByID[current.provider].Label,
		"fallback_enabled": current.fallback,
		"available":        availableFrom(current),
		"notice":           notice(current),
		"encryption_ready": s.Admin.EncryptionReady(),
		"providers":        items,
	}, nil
}

// SaveSettings validates and stores providers and encrypted keys, then returns
// the administrator view without echoing any secret.
func (s *Service) SaveSettings(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	if s.Admin == nil {
		return nil, admin.New(503, "管理資料庫尚未就緒。")
	}
	if payload == nil {
		return nil, admin.New(400, "搜尋設定格式不正確。")
	}
	for field := range payload {
		if !saveFields[field] {
			return nil, admin.New(400, "搜尋設定包含不支援的欄位。")
		}
	}
	providerName := ""
	if raw, ok := payload["provider"].(string); ok {
		providerName = strings.ToLower(strings.TrimSpace(raw))
	}
	if _, known := providerByID[providerName]; !known {
		return nil, admin.New(400, "請選擇 SerpKite 或 Exa 作為搜尋供應商。")
	}
	fallback := true
	if raw, present := payload["fallback_enabled"]; present {
		typed, isBool := raw.(bool)
		if !isBool {
			return nil, admin.New(400, "備援設定必須是開或關。")
		}
		fallback = typed
	}

	changes := map[string]string{}
	updates := map[string]string{}
	for _, name := range providers {
		rawKey, present := payload[name.ID+"_key"]
		if !present || rawKey == nil {
			rawKey = ""
		}
		key, isText := rawKey.(string)
		if !isText {
			return nil, admin.New(400, name.Label+" API 金鑰格式不正確。")
		}
		secret := strings.TrimSpace(key)
		rawClear, present := payload["clear_"+name.ID]
		if !present || rawClear == nil {
			rawClear = false
		}
		clear, isBool := rawClear.(bool)
		if !isBool {
			return nil, admin.New(400, "清除 "+name.Label+" 金鑰的設定格式不正確。")
		}
		if secret != "" && clear {
			return nil, admin.New(400, "不可同時輸入並清除 "+name.Label+" 金鑰。")
		}
		if utf8.RuneCountInString(secret) > keyLimit {
			return nil, admin.New(400, name.Label+" API 金鑰過長。")
		}
		if hasSpace(secret) {
			return nil, admin.New(400, name.Label+" API 金鑰不可包含空白。")
		}
		if secret != "" {
			ciphertext, err := s.Admin.EncryptSecret(secret, "web-search:"+name.ID)
			if err != nil {
				return nil, err
			}
			digest := sha256.Sum256([]byte(secret))
			updates[name.ID+"_ciphertext"] = ciphertext
			updates[name.ID+"_fingerprint"] = hex.EncodeToString(digest[:])[:16]
			changes[name.ID] = "updated"
		} else if clear {
			updates[name.ID+"_ciphertext"] = ""
			updates[name.ID+"_fingerprint"] = ""
			changes[name.ID] = "cleared"
		}
	}

	stamp := s.now()
	columns := []string{"provider = ?", "fallback_enabled = ?", "updated_at = ?"}
	values := []any{providerName, boolInt(fallback), stamp}
	for _, name := range providers {
		for _, suffix := range []string{"_ciphertext", "_fingerprint"} {
			column := name.ID + suffix
			if value, ok := updates[column]; ok {
				columns = append(columns, column+" = ?")
				values = append(values, value)
			}
		}
	}

	tx, err := s.Admin.Store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO web_search_settings(id, updated_at) VALUES (1, ?) ON CONFLICT DO NOTHING", s.now()); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE web_search_settings SET "+strings.Join(columns, ", ")+" WHERE id = 1", values...); err != nil {
		return nil, err
	}
	if err := admin.Audit(ctx, tx, actor, "web_search.update", "settings",
		auditDetail(providerName, fallback, changes)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Settings(ctx)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func hasSpace(value string) bool {
	for _, character := range value {
		if unicode.IsSpace(character) {
			return true
		}
	}
	return false
}

// auditDetail keeps the keys in declaration order so the stored JSON matches
// json.dumps in the Python implementation.
func auditDetail(provider string, fallback bool, changes map[string]string) string {
	parts := make([]string, 0, len(providers))
	for _, name := range providers {
		if change, ok := changes[name.ID]; ok {
			parts = append(parts, strconv.Quote(name.ID)+": "+strconv.Quote(change))
		}
	}
	return fmt.Sprintf(`{"provider": %s, "fallback_enabled": %t, "keys": {%s}}`,
		strconv.Quote(provider), fallback, strings.Join(parts, ", "))
}
