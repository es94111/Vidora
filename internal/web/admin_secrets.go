package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/es94111/vidora/internal/admin"
)

const adminSecretsConfirmMessage = "請輸入 EXPORT 以確認匯出環境設定與密鑰清單。"

// adminManifest is a secrets manifest streamed after the dispatch result has
// been validated. The bytes exist only for this response; nothing persists.
type adminManifest struct {
	body     []byte
	filename string
}

func writeAdminManifest(w http.ResponseWriter, manifest adminManifest) {
	writeAttachmentHeaders(w, manifest.filename, "application/json; charset=utf-8", int64(len(manifest.body)))
	_, _ = w.Write(manifest.body)
}

// adminExportSecretsManifest serves POST /api/admin/backups/secrets-manifest.
// The typed EXPORT confirmation gates it: the manifest carries plaintext
// deployment secrets and must never be produced, logged or stored implicitly.
func (s *Server) adminExportSecretsManifest(ctx context.Context, actor string, payload map[string]any) (int, any, error) {
	if s.admin == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	confirm, _ := payload["confirm"].(string)
	if strings.TrimSpace(confirm) != admin.SecretsManifestConfirm {
		return 0, nil, admin.New(http.StatusBadRequest, adminSecretsConfirmMessage)
	}
	manifest, err := s.admin.SecretsManifest()
	if err != nil {
		return 0, nil, err
	}
	body, err := admin.MarshalSecretsManifest(manifest)
	if err != nil {
		return 0, nil, err
	}
	// The audit trail records that an export happened, never its contents.
	if err := admin.Audit(ctx, s.admin.Store.DB(), actor, "backup.secrets-export", admin.SecretsManifestFilename, ""); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, adminManifest{body: body, filename: admin.SecretsManifestFilename}, nil
}

// adminCheckSecretsManifest serves POST /api/admin/backups/secrets-manifest/check.
// The uploaded manifest is compared in memory only; the response carries names
// and statuses, never a secret value.
func (s *Server) adminCheckSecretsManifest(ctx context.Context, actor string, payload map[string]any) (int, any, error) {
	if s.admin == nil {
		return 0, nil, admin.New(http.StatusServiceUnavailable, adminNotReadyMessage)
	}
	result, err := s.admin.CheckSecretsManifest(payload)
	if err != nil {
		return 0, nil, err
	}
	if err := admin.Audit(ctx, s.admin.Store.DB(), actor, "backup.secrets-check", admin.SecretsManifestFilename, ""); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, result, nil
}
