package admin

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/limits"
	"github.com/es94111/vidora/internal/store"
)

// providerKinds is the order environment rows are appended in.
var providerKinds = []string{"chat", "transcription"}

func protocolOf(provider ai.Provider) string {
	if provider.Protocol == "" {
		return "auto"
	}
	return provider.Protocol
}

func knownProtocol(value string) bool {
	for _, known := range ai.Protocols {
		if value == known {
			return true
		}
	}
	return false
}

// serviceKeyExists rejects a binding to a key that was deleted between the form
// load and the save.
func serviceKeyExists(ctx context.Context, queryer Queryer, keyID string) error {
	if keyID == "environment:chat" || keyID == "environment:transcription" {
		return nil
	}
	rows, err := queryMaps(ctx, queryer, "SELECT 1 FROM ai_keys WHERE id = ?", keyID)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return New(400, "請選擇存在的 AI 金鑰。")
	}
	return nil
}

// serviceBackupValid rejects a 備援 binding to a missing service, a service of
// another kind, or one whose chain loops back (A 備援 B、B 備援 A), so failover
// always walks a finite order.
func serviceBackupValid(ctx context.Context, queryer Queryer, id, kind, backupID string) error {
	seen := map[string]bool{}
	current := backupID
	for current != "" && !seen[current] {
		if current == id {
			return New(400, "備援服務不可形成循環；請選擇其他服務。")
		}
		seen[current] = true
		rows, err := queryMaps(ctx, queryer, "SELECT kind, backup_id FROM ai_services WHERE id = ?", current)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return New(400, "請選擇存在的備援服務。")
		}
		if stringValue(rows[0]["kind"]) != kind {
			return New(400, "備援服務必須與服務類型相同。")
		}
		current = stringValue(rows[0]["backup_id"])
	}
	return nil
}

// ListServices merges saved services with the two environment providers, which
// stay read-only because their settings belong to the deployment.
func (s *Service) ListServices(ctx context.Context, query map[string]string) (map[string]any, error) {
	rows, err := queryMaps(ctx, s.Store.DB(),
		"SELECT * FROM ai_services ORDER BY kind, is_default DESC, created_at DESC")
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	keyRows, err := queryMaps(ctx, s.Store.DB(), "SELECT id, enabled, ciphertext FROM ai_keys")
	if err != nil {
		return nil, err
	}
	for _, row := range keyRows {
		available := numberValue(row["enabled"]) != 0
		if available {
			_, decryptErr := s.decrypt(stringValue(row["ciphertext"]), stringValue(row["id"]), ciphertextLabel)
			available = decryptErr == nil
		}
		keys[stringValue(row["id"])] = available
	}
	providers := s.providers()
	kinds := map[string]bool{}
	for _, row := range rows {
		kinds[stringValue(row["kind"])] = true
	}
	items := make([]map[string]any, 0, len(rows)+len(providerKinds))
	names := map[string]string{}
	for _, row := range rows {
		names[stringValue(row["id"])] = stringValue(row["name"])
	}
	for _, row := range rows {
		item := map[string]any{}
		for key, value := range row {
			item[key] = value
		}
		keyID := stringValue(item["key_id"])
		available := false
		if kind, ok := strings.CutPrefix(keyID, "environment:"); ok {
			available = providers[kind].APIKey != ""
		} else {
			available = keys[keyID]
		}
		enabled := numberValue(item["enabled"]) != 0
		isDefault := numberValue(item["is_default"]) != 0
		item["source"] = "database"
		item["read_only"] = false
		item["enabled"] = enabled
		item["is_default"] = isDefault
		item["key_available"] = available
		item["effective"] = isDefault && enabled && available
		item["backup_name"] = names[stringValue(item["backup_id"])]
		effective, source := s.effectiveLimits(row)
		item["rpm_effective"] = effective.RPM
		item["tpm_effective"] = effective.TPM
		item["rpd_effective"] = effective.RPD
		item["limits_source"] = source
		item["today_requests"] = ai.Limiter.Today("service:" + stringValue(item["id"]))
		items = append(items, item)
	}
	for _, kind := range providerKinds {
		provider := providers[kind]
		available := provider.APIKey != ""
		defaulted := !kinds[kind]
		items = append(items, map[string]any{
			"id": "env-" + kind, "name": "環境預設 / " + kind, "kind": kind,
			"base_url": SafeEndpoint(provider.BaseURL), "model": provider.Model,
			"protocol": protocolOf(provider), "key_id": "environment:" + kind,
			"backup_id": "", "enabled": available, "is_default": defaulted, "source": "environment",
			"read_only": true, "key_available": available,
			"effective":      defaulted && available,
			"backup_name":    "",
			"today_requests": ai.Limiter.Today(provider.GateKey()),
		})
	}
	return sliceResult(items, query, func(item map[string]any) string { return stringValue(item["name"]) })
}

// SaveService validates and upserts one AI service.
func (s *Service) SaveService(ctx context.Context, actor string, payload map[string]any, serviceID *string) (map[string]any, error) {
	creating := serviceID == nil
	id := store.NewUUID()
	if serviceID != nil {
		id = *serviceID
	}
	if strings.HasPrefix(id, "env-") {
		return nil, New(409, "請新增自訂服務覆蓋環境預設，環境變數只能在部署設定修改。")
	}
	result := map[string]any{}
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		rows, err := queryMaps(ctx, tx, "SELECT * FROM ai_services WHERE id = ?", id)
		if err != nil {
			return err
		}
		old := map[string]any{}
		if len(rows) > 0 {
			old = rows[0]
		}
		if !creating && len(rows) == 0 {
			return New(404, "找不到 AI 服務。")
		}
		kind := stringValue(valueOr(payload, "kind", defaultString(old["kind"], "chat")))
		if kind != "chat" && kind != "transcription" {
			return New(400, "服務類型只支援 chat 或 transcription。")
		}
		if len(old) > 0 && stringValue(old["kind"]) != kind {
			return New(400, "既有服務不可更改類型，請新增服務。")
		}
		name, err := Text(valueOr(payload, "name", defaultValue(old["name"], "")), "服務名稱", 120)
		if err != nil {
			return err
		}
		baseURL, err := BaseURL(valueOr(payload, "base_url", defaultValue(old["base_url"], "")))
		if err != nil {
			return err
		}
		model, err := Text(valueOr(payload, "model", defaultValue(old["model"], "")), "模型名稱", 160)
		if err != nil {
			return err
		}
		keyID, err := Text(valueOr(payload, "key_id", defaultValue(old["key_id"], "")), "綁定金鑰", 100)
		if err != nil {
			return err
		}
		if err := serviceKeyExists(ctx, tx, keyID); err != nil {
			return err
		}
		backupID, err := OptionalText(valueOr(payload, "backup_id", defaultValue(old["backup_id"], "")), "備援服務", 100)
		if err != nil {
			return err
		}
		if backupID != "" {
			if backupID == id {
				return New(400, "備援服務不能是服務自己。")
			}
			if err := serviceBackupValid(ctx, tx, id, kind, backupID); err != nil {
				return err
			}
		}
		protocol := "auto"
		if raw, ok := payload["protocol"]; ok {
			text, isText := raw.(string)
			if !isText || !knownProtocol(text) {
				return New(400, "API 格式不正確。")
			}
			protocol = text
		} else if stored := stringValue(old["protocol"]); stored != "" {
			protocol = stored
		}
		enabledDefault := true
		isDefaultDefault := len(old) == 0
		if len(old) > 0 {
			enabledDefault = numberValue(old["enabled"]) != 0
			isDefaultDefault = numberValue(old["is_default"]) != 0
		}
		enabled, err := Boolean(valueOr(payload, "enabled", enabledDefault), "服務狀態")
		if err != nil {
			return err
		}
		hasDefault, err := queryMaps(ctx, tx,
			"SELECT 1 FROM ai_services WHERE kind = ? AND is_default = 1", kind)
		if err != nil {
			return err
		}
		if len(old) == 0 {
			isDefaultDefault = len(hasDefault) == 0
		}
		isDefault, err := Boolean(valueOr(payload, "is_default", isDefaultDefault), "預設服務")
		if err != nil {
			return err
		}
		if isDefault != 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE ai_services SET is_default = 0 WHERE kind = ?", kind); err != nil {
				return err
			}
		}
		retryCount, err := Integer(valueOr(payload, "retry_count", defaultValue(old["retry_count"], 3)), "失敗重試次數", 0, 10)
		if err != nil {
			return err
		}
		retryWaitSeconds, err := Integer(valueOr(payload, "retry_wait_seconds", defaultValue(old["retry_wait_seconds"], 30)), "錯誤等待秒數", 1, 3600)
		if err != nil {
			return err
		}
		rpm, err := Integer(valueOr(payload, "rpm", defaultValue(old["rpm"], 0)), "每分鐘請求數", 0, 10000)
		if err != nil {
			return err
		}
		tpm, err := Integer(valueOr(payload, "tpm", defaultValue(old["tpm"], 0)), "每分鐘 Token 數", 0, 1000000000)
		if err != nil {
			return err
		}
		rpd, err := Integer(valueOr(payload, "rpd", defaultValue(old["rpd"], 0)), "每日請求數", 0, 1000000000)
		if err != nil {
			return err
		}
		limitsTier, err := limitsTierValue(s, valueOr(payload, "limits_tier", defaultValue(old["limits_tier"], "")))
		if err != nil {
			return err
		}
		voters, err := OptionalText(valueOr(payload, "voters", defaultValue(old["voters"], "")), "投票模型", 400)
		if err != nil {
			return err
		}
		if kind == transcriptionKind && ai.IsLocalMLX(model) {
			if !ai.LocalMLXEndpoint(baseURL) {
				return New(400, "Mac 轉錄只能使用本機、內網或 Tailscale 的 IP 位址。")
			}
			var valid bool
			if voters, valid = ai.LocalMLXVoters(model, voters); !valid {
				return New(400, "投票需要另外兩個不同的 Mac 模型，也不能和主要模型相同。")
			}
		} else {
			voters = ""
		}
		now := store.Now()
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO ai_services(id, name, kind, base_url, model, protocol, key_id, backup_id, enabled, is_default, "+
				"retry_count, retry_wait_seconds, rpm, tpm, rpd, limits_tier, voters, created_at, updated_at) "+
				"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, "+
				"base_url = excluded.base_url, model = excluded.model, protocol = excluded.protocol, key_id = excluded.key_id, "+
				"backup_id = excluded.backup_id, enabled = excluded.enabled, is_default = excluded.is_default, retry_count = excluded.retry_count, "+
				"retry_wait_seconds = excluded.retry_wait_seconds, rpm = excluded.rpm, tpm = excluded.tpm, rpd = excluded.rpd, "+
				"limits_tier = excluded.limits_tier, voters = excluded.voters, updated_at = excluded.updated_at",
			id, name, kind, baseURL, model, protocol, keyID, backupID, enabled, isDefault,
			retryCount, retryWaitSeconds, rpm, tpm, rpd, limitsTier, voters, now, now); err != nil {
			return err
		}
		action := "service.update"
		if creating {
			action = "service.create"
		}
		detail := []any{
			"kind", kind, "protocol", protocol, "enabled", enabled != 0,
			"is_default", isDefault != 0, "key_id", keyID, "backup_id", backupID,
			"retry_count", retryCount, "retry_wait_seconds", retryWaitSeconds,
			"rpm", rpm, "tpm", tpm, "rpd", rpd, "limits_tier", limitsTier}
		if voters != "" {
			detail = append(detail, "voters", voters)
		}
		if err := Audit(ctx, tx, actor, action, id, jsonDetail(detail...)); err != nil {
			return err
		}
		result = map[string]any{"id": id, "name": name, "kind": kind}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// DeleteService removes a saved service; environment entries are deployment
// settings and cannot be deleted from the administrator interface. Services
// that named the deleted one as their 備援 drop the binding, so failover never
// walks onto a missing row.
func (s *Service) DeleteService(ctx context.Context, actor, serviceID string) (map[string]any, error) {
	if strings.HasPrefix(serviceID, "env-") {
		return nil, New(409, "環境預設服務無法刪除。")
	}
	result, err := s.Store.DB().ExecContext(ctx, "DELETE FROM ai_services WHERE id = ?", serviceID)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, New(404, "找不到 AI 服務。")
	}
	if _, err := s.Store.DB().ExecContext(ctx,
		"UPDATE ai_services SET backup_id = '' WHERE backup_id = ?", serviceID); err != nil {
		return nil, err
	}
	if err := Audit(ctx, s.Store.DB(), actor, "service.delete", serviceID, ""); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true}, nil
}

// limitsTierValue validates one 付費等級 binding: "manual" and "" both mean the
// service's own rpm/tpm/rpd columns, anything else must be a well-formed
// "provider:tier" reference — and must exist in the catalog when the catalog
// is readable. A broken catalog never blocks saving the service itself.
func limitsTierValue(s *Service, value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", New(400, "付費等級格式不正確。")
	}
	text = strings.TrimSpace(text)
	if text == "" || text == limits.ManualTier {
		return "", nil
	}
	providerID, tierID, valid := limits.SplitTier(text)
	if !valid {
		return "", New(400, "付費等級必須是「供應商ID:等級ID」，或「自訂」使用服務自身的 RPM／TPM／RPD。")
	}
	reference := providerID + limits.TierSeparator + tierID
	if s.Limits != nil {
		exists, err := s.Limits.HasTier(reference)
		if err == nil && !exists {
			return "", New(400, "限額目錄沒有這個付費等級；請先在限額目錄新增，或改選其他等級。")
		}
	}
	return reference, nil
}

// managedProvider renders one saved row as the provider its settings describe.
func (s *Service) managedProvider(row map[string]any, key string) ai.Provider {
	limitsValue, _ := s.effectiveLimits(row)
	return ai.Provider{
		APIKey:          key,
		BaseURL:         stringValue(row["base_url"]),
		Model:           stringValue(row["model"]),
		Protocol:        stringValue(row["protocol"]),
		ModelIsExplicit: true,
		ServiceID:       stringValue(row["id"]),
		ServiceName:     stringValue(row["name"]),
		KeyID:           stringValue(row["key_id"]),
		Voters:          stringValue(row["voters"]),
		Retry: &ai.RetryPolicy{
			Retries:     numberValue(row["retry_count"]),
			WaitSeconds: numberValue(row["retry_wait_seconds"]),
		},
		Limits: limitsValue,
	}
}

// ManagedProviders is the chain the server should call for a kind: the primary
// service first (keyed only while it is the effective default, exactly as
// before), then each 備援 service that is enabled with a resolvable key, walking
// backup_id links with a visited set so a saved cycle can never loop. The chain
// is empty when the deployment still uses the environment setting.
func (s *Service) ManagedProviders(ctx context.Context, kind string) ([]ai.Provider, error) {
	if !s.available(ctx) {
		return nil, nil
	}
	return s.ManagedProvidersAt(ctx, s.Store.DB(), kind)
}

// ManagedProvidersAt resolves services and keys using the supplied database
// view. An activation uses its write transaction so it checks the same
// configuration snapshot it publishes against.
func (s *Service) ManagedProvidersAt(ctx context.Context, queryer Queryer, kind string) ([]ai.Provider, error) {
	rows, err := queryMaps(ctx, queryer,
		"SELECT * FROM ai_services WHERE kind = ? ORDER BY is_default DESC, created_at DESC", kind)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	byID := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		byID[stringValue(row["id"])] = row
	}
	primary := rows[0]
	key := ""
	if numberValue(primary["enabled"]) != 0 && numberValue(primary["is_default"]) != 0 {
		key, err = s.keyValueAt(ctx, queryer, stringValue(primary["key_id"]))
		if err != nil {
			return nil, err
		}
	}
	providers := []ai.Provider{s.managedProvider(primary, key)}
	seen := map[string]bool{stringValue(primary["id"]): true}
	current := primary
	for {
		backupID := stringValue(current["backup_id"])
		if backupID == "" || seen[backupID] {
			break
		}
		row, ok := byID[backupID]
		if !ok {
			break
		}
		seen[backupID] = true
		current = row
		if numberValue(row["enabled"]) == 0 {
			continue
		}
		backupKey, err := s.keyValueAt(ctx, queryer, stringValue(row["key_id"]))
		if err != nil || backupKey == "" {
			continue
		}
		providers = append(providers, s.managedProvider(row, backupKey))
	}
	return providers, nil
}

// ManagedProvider is the service the server should actually call for a kind, or
// nil when the deployment still uses the environment setting.
func (s *Service) ManagedProvider(ctx context.Context, kind string) (*ai.Provider, error) {
	providers, err := s.ManagedProviders(ctx, kind)
	if err != nil || len(providers) == 0 {
		return nil, err
	}
	return &providers[0], nil
}

// errNotWired marks the provider calls PR-11d still has to connect.
var errNotWired = errors.New("provider call is not wired yet")

func defaultValue(stored, fallback any) any {
	if stored == nil {
		return fallback
	}
	return stored
}
