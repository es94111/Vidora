package admin

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/store"
)

const ciphertextLabel = "AI 金鑰"

func (s *Service) cipher(keyID string) (cipher.AEAD, error) {
	raw := strings.TrimSpace(s.env("VIDORA_KEY_ENCRYPTION_KEY"))
	trimmed := strings.TrimRight(raw, "=")
	key, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil || len(key) != 32 {
		return nil, New(503, "請設定 VIDORA_KEY_ENCRYPTION_KEY：32 bytes 隨機值的 URL-safe Base64，並妥善備份。")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, New(503, "伺服器無法初始化金鑰加密，請確認 VIDORA_KEY_ENCRYPTION_KEY 是 32 bytes 的 URL-safe Base64。")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, New(503, "伺服器無法初始化金鑰加密，請確認 VIDORA_KEY_ENCRYPTION_KEY 是 32 bytes 的 URL-safe Base64。")
	}
	return aead, nil
}

func (s *Service) encrypt(secret, keyID string) (string, error) {
	aead, err := s.cipher(keyID)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(secret), []byte(keyID))
	return base64.URLEncoding.EncodeToString(sealed), nil
}

func (s *Service) decrypt(ciphertext, keyID, label string) (string, error) {
	aead, err := s.cipher(keyID)
	if err != nil {
		return "", err
	}
	packed, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(ciphertext, "="))
	if err != nil || len(packed) < 12 {
		return "", Errorf(503, "無法解密 %s，請確認 VIDORA_KEY_ENCRYPTION_KEY 與建立金鑰時相同。", label)
	}
	plain, err := aead.Open(nil, packed[:12], packed[12:], []byte(keyID))
	if err != nil {
		return "", Errorf(503, "無法解密 %s，請確認 VIDORA_KEY_ENCRYPTION_KEY 與建立金鑰時相同。", label)
	}
	return string(plain), nil
}

func (s *Service) providers() map[string]ai.Provider {
	return map[string]ai.Provider{
		"chat":          ai.EnvironmentChatProvider(s.Environment),
		"transcription": ai.EnvironmentTranscriptionProvider(s.Environment),
	}
}

// SealSecret encrypts a small secret (for example a Google Drive OAuth token
// bundle) with the deployment key, bound to label as additional data.
func (s *Service) SealSecret(plain, label string) (string, error) {
	return s.encrypt(plain, label)
}

// OpenSecret reverses SealSecret under the same label.
func (s *Service) OpenSecret(ciphertext, label string) (string, error) {
	return s.decrypt(ciphertext, label, label)
}

// KeyValue resolves the secret bound to a key id, including environment keys.
func (s *Service) KeyValue(ctx context.Context, keyID string) (string, error) {
	return s.keyValueAt(ctx, s.Store.DB(), keyID)
}

func (s *Service) keyValueAt(ctx context.Context, queryer Queryer, keyID string) (string, error) {
	if kind, ok := strings.CutPrefix(keyID, "environment:"); ok {
		return s.providers()[kind].APIKey, nil
	}
	rows, err := queryMaps(ctx, queryer, "SELECT * FROM ai_keys WHERE id = ?", keyID)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	if numberValue(rows[0]["enabled"]) == 0 {
		return "", nil
	}
	return s.decrypt(stringValue(rows[0]["ciphertext"]), stringValue(rows[0]["id"]), ciphertextLabel)
}

// CredentialRedactor returns the function that strips every known secret from
// a message before it is stored or shown.
func (s *Service) CredentialRedactor(ctx context.Context) func(string) string {
	secrets := []string{}
	for _, provider := range s.providers() {
		if provider.APIKey != "" {
			secrets = append(secrets, provider.APIKey)
		}
	}
	if s.available(ctx) {
		rows, err := queryMaps(ctx, s.Store.DB(), "SELECT id, ciphertext FROM ai_keys")
		if err == nil {
			for _, row := range rows {
				if secret, decryptErr := s.decrypt(stringValue(row["ciphertext"]),
					stringValue(row["id"]), ciphertextLabel); decryptErr == nil {
					secrets = append(secrets, secret)
				}
			}
		}
	}
	sort.Slice(secrets, func(left, right int) bool { return len(secrets[left]) > len(secrets[right]) })
	return func(value string) string {
		for _, secret := range secrets {
			if secret == "" {
				continue
			}
			value = strings.ReplaceAll(value, secret, "[已隱藏金鑰]")
		}
		return store.Redact(value)
	}
}

func publicKey(row map[string]any) map[string]any {
	item := map[string]any{}
	for key, value := range row {
		item[key] = value
	}
	delete(item, "ciphertext")
	item["masked"] = "••••••••"
	item["enabled"] = numberValue(item["enabled"]) != 0
	item["source"] = "database"
	item["read_only"] = false
	return item
}

// ListKeys merges stored keys with the two environment providers.
func (s *Service) ListKeys(ctx context.Context, query map[string]string) (map[string]any, error) {
	rows, err := queryMaps(ctx, s.Store.DB(),
		"SELECT k.*, (SELECT COUNT(*) FROM ai_services s WHERE s.key_id = k.id) AS service_count "+
			"FROM ai_keys k ORDER BY k.created_at DESC")
	if err != nil {
		return nil, err
	}
	refs, err := queryMaps(ctx, s.Store.DB(),
		"SELECT key_id, COUNT(*) AS count FROM ai_services GROUP BY key_id")
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, row := range refs {
		counts[stringValue(row["key_id"])] = numberValue(row["count"])
	}
	items := make([]map[string]any, 0, len(rows)+2)
	for _, row := range rows {
		items = append(items, publicKey(row))
	}
	for kind, provider := range s.providers() {
		keyID := "environment:" + kind
		masked := "未設定"
		if provider.APIKey != "" {
			masked = "已設定"
		}
		items = append(items, map[string]any{
			"id": keyID, "name": "環境變數 / " + kind, "masked": masked, "fingerprint": "",
			"enabled": provider.APIKey != "", "source": "environment", "read_only": true,
			"created_at": "", "updated_at": "", "last_used_at": nil, "service_count": counts[keyID],
		})
	}
	return sliceResult(items, query, func(item map[string]any) string { return stringValue(item["name"]) })
}

func sliceResult(items []map[string]any, query map[string]string, name func(map[string]any) string) (map[string]any, error) {
	if needle := query["q"]; needle != "" {
		needle = strings.ToLower(truncateRunes(needle, 160))
		filtered := items[:0]
		for _, item := range items {
			if strings.Contains(strings.ToLower(name(item)), needle) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	limit, offset, err := Page(query, 100)
	if err != nil {
		return nil, err
	}
	end := min(offset+limit, len(items))
	window := []map[string]any{}
	if offset < len(items) {
		window = items[offset:end]
	}
	return map[string]any{"items": window, "total": len(items), "limit": limit, "offset": offset}, nil
}

// SaveKey creates or updates an encrypted AI key.
func (s *Service) SaveKey(ctx context.Context, actor string, payload map[string]any, keyID *string) (map[string]any, error) {
	creating := keyID == nil
	id := ""
	if creating {
		id = store.NewUUID()
	} else {
		id = *keyID
	}
	if strings.HasPrefix(id, "environment:") {
		return nil, New(409, "環境變數金鑰只能在部署設定修改。")
	}
	var result map[string]any
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		rows, err := queryMaps(ctx, tx, "SELECT * FROM ai_keys WHERE id = ?", id)
		if err != nil {
			return err
		}
		if !creating && len(rows) == 0 {
			return New(404, "找不到金鑰。")
		}
		old := map[string]any{}
		if len(rows) > 0 {
			old = rows[0]
		}
		name, err := Text(valueOr(payload, "name", old["name"]), "金鑰名稱", 120)
		if err != nil {
			return err
		}
		enabled, err := Boolean(valueOr(payload, "enabled", defaultBool(old)), "金鑰狀態")
		if err != nil {
			return err
		}
		rawSecret, ok := payload["secret"]
		if !ok {
			rawSecret = ""
		}
		secret, ok := rawSecret.(string)
		if !ok {
			return New(400, "金鑰格式不正確。")
		}
		secret = strings.TrimSpace(secret)
		ciphertext := stringValue(old["ciphertext"])
		fingerprint := stringValue(old["fingerprint"])
		if secret != "" {
			if secret, err = Text(secret, "金鑰", 4096); err != nil {
				return err
			}
			if ciphertext, err = s.encrypt(secret, id); err != nil {
				return err
			}
			sum := sha256.Sum256([]byte(secret))
			fingerprint = hex.EncodeToString(sum[:])[:16]
		} else if creating {
			return New(400, "請輸入新的 AI 金鑰。")
		}
		now := s.now()
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO ai_keys(id, name, ciphertext, fingerprint, enabled, created_at, updated_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, "+
				"ciphertext = excluded.ciphertext, fingerprint = excluded.fingerprint, "+
				"enabled = excluded.enabled, updated_at = excluded.updated_at",
			id, name, ciphertext, fingerprint, enabled, now, now); err != nil {
			return err
		}
		action := "key.update"
		if creating {
			action = "key.create"
		}
		encoded, _ := json.Marshal(map[string]any{"enabled": enabled == 1, "rotated": secret != ""})
		if err := Audit(ctx, tx, actor, action, id, string(encoded)); err != nil {
			return err
		}
		stored, err := queryMaps(ctx, tx, "SELECT * FROM ai_keys WHERE id = ?", id)
		if err != nil {
			return err
		}
		result = publicKey(stored[0])
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// DeleteKey removes an unreferenced stored key.
func (s *Service) DeleteKey(ctx context.Context, actor, keyID string) (map[string]any, error) {
	if strings.HasPrefix(keyID, "environment:") {
		return nil, New(409, "環境變數金鑰無法從後台刪除。")
	}
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var reference int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM ai_services WHERE key_id = ?", keyID).Scan(&reference)
		if err == nil {
			return New(409, "仍有 AI 服務使用此金鑰，請先修改服務綁定。")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		outcome, err := tx.ExecContext(ctx, "DELETE FROM ai_keys WHERE id = ?", keyID)
		if err != nil {
			return err
		}
		affected, err := outcome.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return New(404, "找不到金鑰。")
		}
		return Audit(ctx, tx, actor, "key.delete", keyID, "")
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true}, nil
}

func defaultBool(row map[string]any) bool {
	if _, ok := row["enabled"]; !ok {
		return true
	}
	return numberValue(row["enabled"]) != 0
}
