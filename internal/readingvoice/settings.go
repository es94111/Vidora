package readingvoice

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/es94111/vidora/internal/admin"
)

const maxKeyLength = 512

type keyStatus struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Source      string `json:"source"`
	Configured  bool   `json:"configured"`
	Stored      bool   `json:"stored"`
	Environment bool   `json:"environment_configured"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Error       string `json:"error,omitempty"`
}

type Settings struct {
	EncryptionReady bool        `json:"encryption_ready"`
	Providers       []keyStatus `json:"providers"`
}

func fingerprint(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:8])
}

func (c *Client) resolveKey(ctx context.Context, name string) (string, keyStatus, error) {
	p := c.providers[name]
	status := keyStatus{ID: name, Label: p.label, Environment: p.envKey != ""}
	if c.admin != nil && c.admin.Store != nil {
		var ciphertext string
		err := c.admin.Store.DB().QueryRowContext(ctx,
			"SELECT ciphertext, fingerprint FROM reading_tts_keys WHERE provider = ?", name).
			Scan(&ciphertext, &status.Fingerprint)
		switch {
		case err == nil:
			status.Source, status.Stored = "database", true
			key, err := c.admin.DecryptSecret(ciphertext, "reading-tts:"+name, "朗讀服務金鑰")
			if err != nil {
				status.Error = "無法解密儲存的金鑰，請檢查伺服器加密設定或重新儲存。"
				return "", status, nil
			}
			status.Configured = key != ""
			return key, status, nil
		case !errors.Is(err, sql.ErrNoRows):
			return "", status, err
		}
	}
	if p.envKey != "" {
		status.Source, status.Configured, status.Fingerprint = "environment", true, fingerprint(p.envKey)
	}
	return p.envKey, status, nil
}

func (c *Client) Settings(ctx context.Context) (Settings, error) {
	if c.admin == nil || c.admin.Store == nil {
		return Settings{}, admin.New(http.StatusServiceUnavailable, "管理資料庫尚未就緒。")
	}
	result := Settings{EncryptionReady: c.admin.EncryptionReady(), Providers: make([]keyStatus, 0, len(providerNames))}
	for _, name := range providerNames {
		_, status, err := c.resolveKey(ctx, name)
		if err != nil {
			return Settings{}, err
		}
		if name == ElevenLabs && !validElevenLabsDefault(c.providers[name].defaultVoice) {
			status.Configured = false
			status.Error = "伺服器設定的 ElevenLabs 預設音色 ID 格式不正確。"
		}
		result.Providers = append(result.Providers, status)
	}
	return result, nil
}

type keyChange struct {
	provider    string
	ciphertext  string
	fingerprint string
}

// SaveSettings updates only the supplied keys and records changes atomically.
// An empty input preserves the current key unless its clear flag is set.
func (c *Client) SaveSettings(ctx context.Context, actor string, payload map[string]any) (Settings, error) {
	if c.admin == nil || c.admin.Store == nil {
		return Settings{}, admin.New(http.StatusServiceUnavailable, "管理資料庫尚未就緒。")
	}
	for field := range payload {
		if !slices.ContainsFunc(providerNames, func(name string) bool {
			return field == name+"_key" || field == "clear_"+name
		}) {
			return Settings{}, admin.New(http.StatusBadRequest, "朗讀設定包含不支援的欄位。")
		}
	}
	var changes []keyChange
	for _, name := range providerNames {
		change, ok, err := c.keyChange(name, payload)
		if err != nil {
			return Settings{}, err
		}
		if ok {
			changes = append(changes, change)
		}
	}
	if len(changes) != 0 {
		if err := c.writeKeys(ctx, actor, changes); err != nil {
			return Settings{}, err
		}
	}
	return c.Settings(ctx)
}

func (c *Client) keyChange(name string, payload map[string]any) (keyChange, bool, error) {
	var key string
	if raw, present := payload[name+"_key"]; present {
		value, ok := raw.(string)
		if !ok {
			return keyChange{}, false, admin.New(http.StatusBadRequest, "API 金鑰格式不正確。")
		}
		key = strings.TrimSpace(value)
		if len(key) > maxKeyLength || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return keyChange{}, false, admin.New(http.StatusBadRequest, "API 金鑰須使用可列印的 ASCII 字元、限 512 字元，且中間不可有空白。")
		}
	}
	var clear bool
	if raw, present := payload["clear_"+name]; present {
		value, ok := raw.(bool)
		if !ok || (value && key != "") {
			return keyChange{}, false, admin.New(http.StatusBadRequest, "清除金鑰設定無效，請一次選擇儲存或清除。")
		}
		clear = value
	}
	if key == "" {
		return keyChange{provider: name}, clear, nil
	}
	ciphertext, err := c.admin.EncryptSecret(key, "reading-tts:"+name)
	if err != nil {
		return keyChange{}, false, err
	}
	return keyChange{provider: name, ciphertext: ciphertext, fingerprint: fingerprint(key)}, true, nil
}

func (c *Client) writeKeys(ctx context.Context, actor string, changes []keyChange) error {
	tx, err := c.admin.Store.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, change := range changes {
		detail := "replaced"
		if change.ciphertext == "" {
			detail = "cleared"
			_, err = tx.ExecContext(ctx, "DELETE FROM reading_tts_keys WHERE provider = ?", change.provider)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO reading_tts_keys(provider, ciphertext, fingerprint)
				VALUES (?, ?, ?) ON CONFLICT(provider) DO UPDATE
				SET ciphertext = excluded.ciphertext, fingerprint = excluded.fingerprint`,
				change.provider, change.ciphertext, change.fingerprint)
		}
		if err != nil {
			return err
		}
		if err := admin.Audit(ctx, tx, actor, "reading_tts.key_update", change.provider, detail); err != nil {
			return err
		}
	}
	return tx.Commit()
}
