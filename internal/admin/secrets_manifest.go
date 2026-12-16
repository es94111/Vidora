package admin

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/es94111/vidora/internal/version"
)

// SecretsManifestFormat identifies the "環境設定與密鑰" checklist a full export
// produces next to the encrypted .vdb archive. The .vdb deliberately never
// contains deployment secrets; this manifest is the separate channel that
// makes a move to a new machine complete.
const SecretsManifestFormat = "vidora-secrets"

// SecretsManifestVersion is the manifest schema version written today.
const SecretsManifestVersion = 1

// SecretsManifestFilename is the download filename the web layer uses.
const SecretsManifestFilename = "vidora-secrets.json"

// SecretsManifestConfirm is the exact confirmation word the export requires.
const SecretsManifestConfirm = "EXPORT"

// kekCheckLabel binds the verification token to this purpose so a token from
// another context can never be replayed as a valid check.
const kekCheckLabel = "kek-check"

// kekCheckPlaintext is the fixed value sealed under VIDORA_KEY_ENCRYPTION_KEY.
// The import side decrypts and compares it, proving the key matches without
// ever transmitting the key itself.
const kekCheckPlaintext = "vidora-kek-check-v1"

// manifestEnvPrefixes names the environment namespaces a deployment restore
// needs: Vidora's own settings plus the AI and S3 credentials the process
// reads directly from the environment.
var manifestEnvPrefixes = []string{"VIDORA_", "AWS_", "OPENAI_"}

// manifestRequiredKeys are the keys whose absence makes a restore incomplete
// or unrecoverable.
var manifestRequiredKeys = []string{
	"VIDORA_DATABASE_KEY",
	"VIDORA_KEY_ENCRYPTION_KEY",
	"VIDORA_SESSION_SECRET",
}

// manifestRecommendedKeys lose only convenience features when absent, but a
// complete move should carry them too.
var manifestRecommendedKeys = []string{
	"VIDORA_SHARE_LINK_SECRET",
	"VIDORA_AUTH_ALLOWED_EMAILS",
	"VIDORA_CHAT_API_KEY",
	"OPENAI_API_KEY",
	"VIDORA_TRANSCRIPTION_API_KEY",
	"VIDORA_GOOGLE_CLIENT_ID",
	"VIDORA_GOOGLE_CLIENT_SECRET",
}

// SecretsManifest is the exported "環境設定與密鑰" checklist. Its env values are
// plaintext secrets: it is streamed once to the administrator and never
// persisted on the server.
type SecretsManifest struct {
	Format          string            `json:"format"`
	FormatVersion   int               `json:"format_version"`
	CreatedAt       string            `json:"created_at"`
	AppVersion      string            `json:"app_version"`
	KekCheck        string            `json:"kek_check"`
	RequiredKeys    []string          `json:"required_keys"`
	RecommendedKeys []string          `json:"recommended_keys"`
	Env             map[string]string `json:"env"`
	RestoreSteps    []string          `json:"restore_steps"`
}

// manifestRestoreSteps is the checklist the manifest carries so the file alone
// suffices on the new machine.
var manifestRestoreSteps = []string{
	"準備相同版本的 Vidora 部署與空資料目錄（VIDORA_DATA_DIR）。",
	"依本清單 env 區塊設定環境變數，至少必須包含 required_keys 全部；VIDORA_DATABASE_KEY 必須與原部署完全相同，否則資料庫與 .vdb 備份都會完全無法讀取。",
	"啟動服務；schema 會自動建立與遷移，不需手動步驟。",
	"以管理員登入 → 備份復原 →「完整匯入」：上傳 .vdb、用本清單比對環境金鑰、驗證備份、輸入 RESTORE 執行完整覆蓋還原。",
	"S3 儲存模式的物件不在 .vdb 內，請另行還原 S3 物件。",
	"本清單包含明文密鑰，請離線妥善保存，勿提交到版本控制或上傳到公開位置。",
}

// manifestStatusSet, manifestStatusMissing and manifestStatusNotInManifest are
// the whole per-key vocabulary the check reports: presence only. Secret values
// are never compared or echoed; equality of the key-encryption key is verified
// exclusively through the sealed kek_check token.
const (
	manifestStatusSet           = "set"
	manifestStatusMissing       = "missing"
	manifestStatusNotInManifest = "not_in_manifest"
)

// The kek_check vocabulary: the sealed token matched, did not match, cannot be
// verified on this deployment, or was not in the manifest at all.
const (
	kekStatusMatch    = "match"
	kekStatusMismatch = "mismatch"
	kekStatusMissing  = "missing"
	kekStatusAbsent   = "absent"
)

// manifestEnvironments returns the sorted environment keys a restore needs.
func manifestEnvironment(environment map[string]string) map[string]string {
	captured := map[string]string{}
	for name, value := range environment {
		if value != "" && manifestCapturedName(name) {
			captured[name] = value
		}
	}
	return captured
}

func manifestCapturedName(name string) bool {
	for _, prefix := range manifestEnvPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func (s *Service) appVersion() string {
	if value := strings.TrimSpace(s.env("VIDORA_VERSION")); value != "" {
		return value
	}
	return version.Version
}

// SecretsManifest assembles the checklist from the injected environment. It
// must only ever be called at download time: the result carries plaintext
// secrets and is never stored.
func (s *Service) SecretsManifest() (*SecretsManifest, error) {
	manifest := &SecretsManifest{
		Format:          SecretsManifestFormat,
		FormatVersion:   SecretsManifestVersion,
		CreatedAt:       s.now(),
		AppVersion:      s.appVersion(),
		RecommendedKeys: append([]string(nil), manifestRecommendedKeys...),
		Env:             manifestEnvironment(s.Environment),
		RestoreSteps:    append([]string(nil), manifestRestoreSteps...),
	}
	// A required key only applies when this deployment actually uses it: a
	// deployment without a key-encryption key seals nothing under one, so the
	// restore does not require it.
	for _, name := range manifestRequiredKeys {
		if strings.TrimSpace(s.env(name)) != "" {
			manifest.RequiredKeys = append(manifest.RequiredKeys, name)
		}
	}
	// A missing key-encryption key means nothing is sealed under it; a present
	// but malformed one must fail loudly instead of exporting a manifest that
	// can never validate.
	if strings.TrimSpace(s.env("VIDORA_KEY_ENCRYPTION_KEY")) != "" {
		token, err := s.encrypt(kekCheckPlaintext, kekCheckLabel)
		if err != nil {
			return nil, err
		}
		manifest.KekCheck = token
	}
	return manifest, nil
}

// MarshalSecretsManifest renders the manifest as stable, indented JSON.
func MarshalSecretsManifest(manifest *SecretsManifest) ([]byte, error) {
	var buffer strings.Builder
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(manifest); err != nil {
		return nil, err
	}
	return []byte(buffer.String()), nil
}

const secretsManifestWarning = "本回應只回報名稱與是否已設定，不比對、不回顯任何密鑰值；金鑰相符性只以 kek_check 驗證。上傳的清單只在記憶體中處理，不會保存。"

// manifestVersionSupported accepts an absent version (older hand-trimmed
// manifests) or the current integer version. The web JSON decoder yields
// float64, so no other shape needs handling.
func manifestVersionSupported(value any) bool {
	switch version := value.(type) {
	case nil:
		return true
	case float64:
		return version == SecretsManifestVersion
	}
	return false
}

// manifestRequiredNames reads the manifest's own required list so the exported
// file is self-describing; a manifest without one falls back to the static
// list so a hand-trimmed file can never claim "nothing is required".
func manifestRequiredNames(payload map[string]any) []string {
	if raw, ok := payload["required_keys"].([]any); ok && len(raw) > 0 {
		names := make([]string, 0, len(raw))
		for _, entry := range raw {
			if name, ok := entry.(string); ok && name != "" {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			return names
		}
	}
	return manifestRequiredKeys
}

// CheckSecretsManifest compares an uploaded manifest against the current
// deployment. It reports presence only — never a comparison of secret values —
// and the payload is never logged or persisted. Equality proof for the
// key-encryption key comes solely from the sealed kek_check token.
func (s *Service) CheckSecretsManifest(payload map[string]any) (map[string]any, error) {
	if format, _ := payload["format"].(string); format != SecretsManifestFormat {
		return nil, New(400, "這不是 Vidora 環境設定與密鑰清單（format 不符）。")
	}
	if !manifestVersionSupported(payload["format_version"]) {
		return nil, New(400, "不支援的密鑰清單版本。")
	}
	rawEnv, ok := payload["env"].(map[string]any)
	if !ok {
		return nil, New(400, "密鑰清單缺少 env 區塊。")
	}
	status := func(name string) string {
		if strings.TrimSpace(s.env(name)) == "" {
			return manifestStatusMissing
		}
		return manifestStatusSet
	}
	keys := []map[string]any{}
	inManifest := map[string]bool{}
	names := make([]string, 0, len(rawEnv))
	for name := range rawEnv {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := rawEnv[name].(string); !ok {
			return nil, New(400, "密鑰清單的 env 值必須是字串。")
		}
		inManifest[name] = true
		keys = append(keys, map[string]any{"name": name, "status": status(name)})
	}
	required := []map[string]any{}
	for _, name := range manifestRequiredNames(payload) {
		if !inManifest[name] {
			required = append(required, map[string]any{"name": name, "status": manifestStatusNotInManifest})
			continue
		}
		required = append(required, map[string]any{"name": name, "status": status(name)})
	}
	extra := []string{}
	for name, value := range s.Environment {
		if value != "" && manifestCapturedName(name) && !inManifest[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	kekCheck := kekStatusAbsent
	if token, _ := payload["kek_check"].(string); token != "" {
		switch {
		case strings.TrimSpace(s.env("VIDORA_KEY_ENCRYPTION_KEY")) == "":
			kekCheck = kekStatusMissing
		default:
			if opened, err := s.decrypt(token, kekCheckLabel, "驗證標記"); err == nil && opened == kekCheckPlaintext {
				kekCheck = kekStatusMatch
			} else {
				kekCheck = kekStatusMismatch
			}
		}
	}
	ok = kekCheck == kekStatusMatch || kekCheck == kekStatusAbsent
	for _, entry := range required {
		if entry["status"] != manifestStatusSet {
			ok = false
		}
	}
	return map[string]any{
		"ok":         ok,
		"kek_check":  kekCheck,
		"keys":       keys,
		"required":   required,
		"extra_keys": extra,
		"warning":    secretsManifestWarning,
	}, nil
}
