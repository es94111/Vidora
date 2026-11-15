package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/openapi"
	"gopkg.in/yaml.v3"
)

// oadOperation is one documented (method, path) pair with the fields the
// coverage gate (b) checks. The OAD is the single source of truth; this file
// verifies it structurally and against the frozen public-route list.
type oadOperation struct {
	method    string
	path      string
	authLevel string
	tags      []string
	raw       map[string]any
}

func oadDocument(t *testing.T) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(openapi.YAML, &doc); err != nil {
		t.Fatalf("解析 openapi.yaml 失敗：%v", err)
	}
	return doc
}

func oadOperations(t *testing.T) []oadOperation {
	t.Helper()
	doc := oadDocument(t)
	paths, _ := doc["paths"].(map[string]any)
	ops := []oadOperation{}
	for path, item := range paths {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("paths[%q] 不是物件", path)
		}
		for method, value := range entry {
			raw, ok := value.(map[string]any)
			if !ok {
				t.Fatalf("%s %s 不是 operation 物件", method, path)
			}
			authLevel, _ := raw["x-vidora-auth-level"].(string)
			tags := []string{}
			if list, ok := raw["tags"].([]any); ok {
				for _, tag := range list {
					tags = append(tags, tag.(string))
				}
			}
			ops = append(ops, oadOperation{
				method:    strings.ToUpper(method),
				path:      path,
				authLevel: authLevel,
				tags:      tags,
				raw:       raw,
			})
		}
	}
	return ops
}

var validAuthLevels = map[string]bool{
	"public": true, "session": true, "admin": true, "share-token": true,
}

// TestOpenAPIOperationsAreStructurallyComplete checks every operation against
// the oad-contract §2 requirements: stable operationId, a machine-checkable
// auth level (FR-003), a domain tag, and the shared error envelope.
func TestOpenAPIOperationsAreStructurallyComplete(t *testing.T) {
	seen := map[string]string{}
	for _, op := range oadOperations(t) {
		id, _ := op.raw["operationId"].(string)
		if id == "" {
			t.Errorf("%s %s 缺 operationId", op.method, op.path)
		} else if prev, dup := seen[id]; dup {
			t.Errorf("operationId %q 重複：%s 與 %s", id, prev, op.method+" "+op.path)
		} else {
			seen[id] = op.method + " " + op.path
		}
		if !validAuthLevels[op.authLevel] {
			t.Errorf("%s %s 的 x-vidora-auth-level 為 %q，必須是 public/session/admin/share-token", op.method, op.path, op.authLevel)
		}
		if len(op.tags) == 0 {
			t.Errorf("%s %s 未標註 tags（功能域）", op.method, op.path)
		}
		responses, _ := op.raw["responses"].(map[string]any)
		if len(responses) == 0 {
			t.Errorf("%s %s 未描述任何回應", op.method, op.path)
			continue
		}
		if _, ok := responses["default"]; !ok {
			t.Errorf("%s %s 缺 default 錯誤封套回應（契約 §1.2）", op.method, op.path)
		}
	}
}

// TestOpenAPIStaticAssetsExcluded enforces the Q7-A exclusion rule: static
// build assets stay out of the OAD and out of coverage counting.
func TestOpenAPIStaticAssetsExcluded(t *testing.T) {
	for _, op := range oadOperations(t) {
		if strings.HasPrefix(op.path, "/static/") {
			t.Errorf("%s %s 屬靜態資產，應排除於 OAD（Q7-A）", op.method, op.path)
		}
	}
	raw := oadDocument(t)
	exclusions, _ := raw["x-vidora-exclusions"].([]any)
	found := false
	for _, item := range exclusions {
		rule, _ := item.(map[string]any)
		if prefix, _ := rule["prefix"].(string); prefix == "/static/" {
			found = true
		}
	}
	if !found {
		t.Error("x-vidora-exclusions 未列管 /static/ 排除規則")
	}
}

// TestOpenAPIPublicSurfaceMatchesFrozenList is the bidirectional zero-gap
// check for the public surface (FR-002、SC-001): every route that answers
// without a session is documented as public, and every documented public
// route answers without a session.
func TestOpenAPIPublicSurfaceMatchesFrozenList(t *testing.T) {
	raw, err := os.ReadFile(filepath.Clean("../../tests/fixtures/public_routes.json"))
	if err != nil {
		t.Fatalf("讀取公開路由凍結清單失敗：%v", err)
	}
	var frozen [][2]string
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatalf("解析公開路由凍結清單失敗：%v", err)
	}
	frozenSet := map[string]bool{}
	for _, route := range frozen {
		if strings.HasPrefix(route[1], "/static/") {
			continue // documented exclusion (Q7-A)
		}
		frozenSet[route[0]+" "+route[1]] = true
	}
	documented := map[string]bool{}
	for _, op := range oadOperations(t) {
		if strings.Contains(op.path, "{") {
			if op.authLevel == "public" {
				t.Errorf("%s %s 標為 public 但帶路徑參數（公開凍結清單僅收字面路徑）", op.method, op.path)
			}
			continue
		}
		if op.authLevel == "public" {
			documented[op.method+" "+op.path] = true
		}
	}
	for key := range frozenSet {
		if !documented[key] {
			t.Errorf("凍結清單的 %s 未以 public 描述於 OAD（缺口：實作存在但未描述）", key)
		}
	}
	for key := range documented {
		if !frozenSet[key] {
			t.Errorf("OAD 的公開端點 %s 未列入凍結清單（缺口：描述存在但清單未列）", key)
		}
	}
}
