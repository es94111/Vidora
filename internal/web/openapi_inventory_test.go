package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/openapi"
)

// oadOperation is one documented (method, path) pair with the fields the
// coverage gate (b) checks. The OAD is the single source of truth; this file
// verifies it structurally, against the frozen public-route list, and against
// the real dispatch sources (FR-002、SC-001).
type oadOperation struct {
	method    string
	path      string
	authLevel authLevel
	tags      []string
	raw       map[string]any
}

// authLevel is the machine-checkable authorization level (FR-003). It is
// deliberately distinct from the frozen route list, which records
// *reachability* ("answers without a session"), not authorization.
type authLevel string

const (
	authPublic     authLevel = "public"
	authSession    authLevel = "session"
	authAdmin      authLevel = "admin"
	authShareToken authLevel = "share-token"
	// /api/v1 and /mcp: bearer credential (API key or OAuth access token).
	authToken      authLevel = "token"
	authTokenAdmin authLevel = "token-admin"
)

func (l authLevel) valid() bool {
	switch l {
	case authPublic, authSession, authAdmin, authShareToken, authToken, authTokenAdmin:
		return true
	}
	return false
}

// routeKey joins a route pair the way the frozen fixture spells it.
func routeKey(method, path string) string { return method + " " + path }

func oadDocument(t *testing.T) map[string]any {
	t.Helper()
	doc, err := openapi.DocumentMap()
	if err != nil {
		t.Fatalf("%v", err)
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
			level, _ := raw["x-vidora-auth-level"].(string)
			tags := []string{}
			if list, ok := raw["tags"].([]any); ok {
				for _, tag := range list {
					tags = append(tags, tag.(string))
				}
			}
			ops = append(ops, oadOperation{
				method:    strings.ToUpper(method),
				path:      path,
				authLevel: authLevel(level),
				tags:      tags,
				raw:       raw,
			})
		}
	}
	return ops
}

// pathSegments splits a path into segments ("/a/{b}/c" → a,{b},c).
func pathSegments(path string) []string {
	return strings.Split(strings.Trim(path, "/"), "/")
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
			t.Errorf("operationId %q 重複：%s 與 %s", id, prev, routeKey(op.method, op.path))
		} else {
			seen[id] = routeKey(op.method, op.path)
		}
		if !op.authLevel.valid() {
			t.Errorf("%s %s 的 x-vidora-auth-level 為 %q，必須是 public/session/admin/share-token/token/token-admin", op.method, op.path, op.authLevel)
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

// TestOpenAPIFrozenReachabilityDocumented compares the frozen route list with
// the OAD using the correct semantics (FR-002、SC-001):
//   - the fixture records routes that ANSWER without a session (reachability,
//     any status) — every one must be documented at some auth level;
//   - `public` records anonymous-functional authorization — every public
//     literal route must be frozen, so widening the public surface always
//     updates the freeze list in the same change.
func TestOpenAPIFrozenReachabilityDocumented(t *testing.T) {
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
		frozenSet[routeKey(route[0], route[1])] = true
	}
	documentedLiterals := map[string]bool{}
	publicLiterals := map[string]bool{}
	for _, op := range oadOperations(t) {
		if strings.Contains(op.path, "{") {
			continue
		}
		documentedLiterals[routeKey(op.method, op.path)] = true
		if op.authLevel == authPublic {
			publicLiterals[routeKey(op.method, op.path)] = true
		}
	}
	for key := range frozenSet {
		if !documentedLiterals[key] {
			t.Errorf("凍結清單的 %s 未描述於 OAD（缺口：實作存在但未描述）", key)
		}
	}
	for key := range publicLiterals {
		if !frozenSet[key] {
			t.Errorf("公開端點 %s 未列入凍結清單（公開面擴張必須同步凍結）", key)
		}
	}
}

// forwardFits is the forward-direction segment fit: an implementation
// template is covered by a documented path when every segment is equal or
// param-shaped on either side (the documented side may widen an
// implementation literal to a parameter; strictness lives in the reverse
// direction).
func forwardFits(template, documented string) bool {
	tSegs := pathSegments(template)
	dSegs := pathSegments(documented)
	if len(tSegs) != len(dSegs) {
		return false
	}
	for i := range tSegs {
		if strings.Contains(tSegs[i], "{") || strings.Contains(dSegs[i], "{") {
			continue
		}
		if tSegs[i] != dSegs[i] {
			return false
		}
	}
	return true
}

// TestOpenAPIRoutesLinkedToImplementation is gate (b)'s bidirectional half
// against the REAL dispatch chains (FR-002). Both directions consume the ONE
// derived-route scan (deriveRoutes):
//   - forward: every derived implementation shape must be covered by a
//     documented path (實作存在但未描述);
//   - reverse: every documented (method, path) must match a non-mount derived
//     template (描述存在但無實作) — enforced in the same pass via
//     documentedCoveredByDerived.
func TestOpenAPIRoutesLinkedToImplementation(t *testing.T) {
	ops := oadOperations(t)
	derived := deriveRoutes(t)
	// 實作存在但未描述：每條推導出的 (method, template) 皆須被某個已描述
	// 路徑以逐段比對涵蓋（掛載模板驗「其下有已描述路徑」）；單一掃描
	// （deriveRoutes）供雙向關卡共用，語意修正兩側同步生效。
	for _, d := range derived {
		if strings.Contains(d.template, "{mount}") {
			trimmed := strings.TrimSuffix(d.template, "/{mount}")
			found := false
			for _, op := range ops {
				if op.method == d.method && (op.path == trimmed || strings.HasPrefix(op.path, trimmed+"/")) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("掛載 %s %s 其下無任何已描述路徑（缺口：實作存在但未描述）", d.method, d.template)
			}
			continue
		}
		found := false
		for _, op := range ops {
			if op.method != d.method {
				continue
			}
			if forwardFits(d.template, op.path) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("推導路由 %s %s 未被 OAD 涵蓋（缺口：實作存在但未描述）", d.method, d.template)
		}
	}
	// 描述存在但無實作：每個已描述 (method, path) 必須對上推導出的
	// (method, template)（逐段、方法感知；文件的 {param} 僅可置於推導
	// 為參數或 enum 涵蓋字面之處）。
	for _, op := range oadOperations(t) {
		if !documentedCoveredByDerived(op, derived) {
			t.Errorf("%s %s 未對上任何分派推導模板（缺口：描述存在但無實作）", op.method, op.path)
		}
	}
}

// TestOpenAPIV1AdminMirrorComplete keeps /api/v1/admin in step with the
// console: every documented /api/admin operation must have its generated
// mirror (scripts/openapi-v1-mirror.py) with the admin-scoped credential.
func TestOpenAPIV1AdminMirrorComplete(t *testing.T) {
	ops := oadOperations(t)
	byKey := map[string]oadOperation{}
	for _, op := range ops {
		byKey[routeKey(op.method, op.path)] = op
	}
	for _, op := range ops {
		rest, ok := strings.CutPrefix(op.path, "/api/admin/")
		if !ok {
			continue
		}
		mirror, found := byKey[routeKey(op.method, "/api/v1/admin/"+rest)]
		if !found {
			t.Errorf("%s %s 缺少 /api/v1/admin 鏡像；請執行 python3 scripts/openapi-v1-mirror.py", op.method, op.path)
			continue
		}
		if mirror.authLevel != authTokenAdmin {
			t.Errorf("%s %s 的鏡像授權級別為 %q，應為 token-admin", op.method, mirror.path, mirror.authLevel)
		}
		wantID := "v1" + strings.ToUpper(op.raw["operationId"].(string)[:1]) + op.raw["operationId"].(string)[1:]
		if mirror.raw["operationId"] != wantID {
			t.Errorf("%s %s 的鏡像 operationId 為 %v，應為 %s（鏡像已過期？）", op.method, mirror.path, mirror.raw["operationId"], wantID)
		}
	}
	for _, op := range ops {
		if op.authLevel != authToken && op.authLevel != authTokenAdmin {
			continue
		}
		security, _ := op.raw["security"].([]any)
		if len(security) == 0 {
			t.Errorf("%s %s 是 token 級端點卻沒有 security", op.method, op.path)
		}
		if !strings.HasPrefix(op.path, "/api/v1/") && op.path != "/mcp" {
			t.Errorf("%s %s 是 token 級端點，但不在 /api/v1 或 /mcp 底下", op.method, op.path)
		}
	}
}

func TestOpenAPICaptionTimeline(t *testing.T) {
	doc := oadDocument(t)
	shared := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, path := range []string{
		"paths /api/videos/{videoId} get responses 200 content application/json schema properties video properties caption_timeline",
		"paths /api/videos/{videoId}/subtitles put responses 200 content application/json schema properties caption_timeline",
	} {
		var node any = doc
		for _, key := range strings.Fields(path) {
			m, _ := node.(map[string]any)
			node = m[key]
			if key == "schema" {
				node = resolveRefs(shared, node)
			}
			if node == nil {
				t.Fatalf("missing %q in video response", key)
			}
		}
		verifyCaptionTimeline(t, resolveRefs(shared, node).(map[string]any))
	}
}

func verifyCaptionTimeline(t *testing.T, schema map[string]any) {
	t.Helper()
	props := schema["properties"].(map[string]any)
	if props["repaired"] == nil || schema["readOnly"] != true {
		t.Fatal("playback timeline must be read-only")
	}
	for name, field := range map[string]string{"segments": "source_text", "translation_cues": "text", "seek_cues": "text"} {
		arr := props[name].(map[string]any)
		item := arr["items"].(map[string]any)
		fields := item["properties"].(map[string]any)
		for _, key := range []string{"id", "start_ms", "end_ms", field} {
			if fields[key] == nil {
				t.Fatalf("%s missing %s", name, key)
			}
		}
	}
}
