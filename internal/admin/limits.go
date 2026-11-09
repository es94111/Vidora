package admin

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/limits"
)

// limitsError surfaces a catalog failure with its own HTTP status, the way
// admin.Error reaches the web layer.
func limitsError(err error) error {
	var typed *limits.Error
	if errors.As(err, &typed) {
		return New(typed.Status, typed.Message)
	}
	return err
}

// ModelLimitsDocument returns the structured limits catalog with its file
// status. A broken or missing file answers 200 with its error so the operator
// can open the editor and repair it.
func (s *Service) ModelLimitsDocument(ctx context.Context) (map[string]any, error) {
	if s.Limits == nil {
		return nil, New(503, "限額目錄尚未就緒。")
	}
	status := s.Limits.Status()
	result := map[string]any{"path": status.Path, "seed_written": status.SeedWritten}
	document, err := s.Limits.Document()
	if document != nil {
		result["document"] = document
	}
	if err != nil {
		result["error"] = err.Error()
	}
	return result, nil
}

// SaveModelLimits validates and persists a replacement catalog document. The
// file is the durable copy; the change paces the next call immediately.
func (s *Service) SaveModelLimits(ctx context.Context, actor string, payload map[string]any) (map[string]any, error) {
	if s.Limits == nil {
		return nil, New(503, "限額目錄尚未就緒。")
	}
	raw, ok := payload["document"].(map[string]any)
	if !ok {
		return nil, New(400, "請提供完整的限額目錄內容（document）。")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, New(400, "限額目錄格式不正確。")
	}
	document, err := limits.Parse(string(data))
	if err != nil {
		return nil, limitsError(err)
	}
	if err := s.Limits.Save(document); err != nil {
		return nil, limitsError(err)
	}
	if err := Audit(ctx, s.Store.DB(), actor, "model-limits.update", "catalog", ""); err != nil {
		return nil, err
	}
	result := map[string]any{"document": document, "saved": true}
	status := s.Limits.Status()
	result["path"] = status.Path
	return result, nil
}

// effectiveLimits resolves one service row's pacing budget. The catalog's
// bound tier wins wherever it publishes a figure; a figure the vendor does not
// publish (null) falls back to the service's own rpm/tpm/rpd columns, and a
// service with no bound tier — or one the catalog cannot match — is paced
// entirely by its own columns. The source reports which side won anything.
func (s *Service) effectiveLimits(row map[string]any) (ai.ModelLimits, string) {
	limitsValue := ai.ModelLimits{
		RPM: numberValue(row["rpm"]),
		TPM: numberValue(row["tpm"]),
		RPD: numberValue(row["rpd"]),
	}
	tier := stringValue(row["limits_tier"])
	if tier == "" || s.Limits == nil {
		return limitsValue, "manual"
	}
	entry := s.Limits.Resolve(stringValue(row["model"]), stringValue(row["kind"]), tier)
	if !entry.Found {
		return limitsValue, "manual"
	}
	fromCatalog := false
	if entry.Limits.RPM != nil {
		limitsValue.RPM, fromCatalog = *entry.Limits.RPM, true
	}
	if entry.Limits.TPM != nil {
		limitsValue.TPM, fromCatalog = *entry.Limits.TPM, true
	}
	if entry.Limits.RPD != nil {
		limitsValue.RPD, fromCatalog = *entry.Limits.RPD, true
	}
	if !fromCatalog {
		return limitsValue, "manual"
	}
	return limitsValue, "catalog"
}
