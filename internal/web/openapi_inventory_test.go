package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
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
)

func (l authLevel) valid() bool {
	switch l {
	case authPublic, authSession, authAdmin, authShareToken:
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

// matchPathSegments reports whether a concrete literal path is covered by a
// documented path template under strict per-segment rules: equal segment
// count, `{param}` matches exactly one non-empty segment, everything else
// must match verbatim. String-prefix "coverage" is deliberately not accepted.
func matchPathSegments(template, literal string) bool {
	tSegs := pathSegments(template)
	lSegs := pathSegments(literal)
	if len(tSegs) != len(lSegs) {
		return false
	}
	for i := range tSegs {
		if strings.HasPrefix(tSegs[i], "{") {
			if lSegs[i] == "" {
				return false
			}
			continue
		}
		if tSegs[i] != lSegs[i] {
			return false
		}
	}
	return true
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

// composedCovers matches a composed template (base + "/{param}" + tail)
// against a documented path as a sandwich: base segments must lead, tail
// segments must trail, the middle may be any non-empty segment run.
func composedCovers(composed, documented string) bool {
	parts := strings.SplitN(composed, "/{param}", 2)
	if len(parts) != 2 {
		return false
	}
	baseSegs := pathSegments(parts[0])
	tailSegs := pathSegments(parts[1])
	dSegs := pathSegments(documented)
	if len(dSegs) < len(baseSegs)+len(tailSegs)+1 {
		return false
	}
	for i, seg := range baseSegs {
		if strings.Contains(dSegs[i], "{") || dSegs[i] != seg {
			return false
		}
	}
	for i, seg := range tailSegs {
		d := dSegs[len(dSegs)-len(tailSegs)+i]
		if strings.Contains(seg, "{") {
			if d == "" {
				return false
			}
			continue
		}
		if strings.Contains(d, "{") {
			continue // 文件參數可覆蓋尾段字面（enum 於反向關卡把關）
		}
		if d != seg {
			return false
		}
	}
	return true
}

// dispatchSourceFiles derives the complete dispatch source set by glob, so a
// newly added handler file cannot silently narrow the scan.
func dispatchSourceFiles(t *testing.T) []string {
	t.Helper()
	files := []string{}
	for _, pattern := range []string{"*.go", "../access/*.go"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatalf("列舉分派檔失敗：%v", err)
		}
		for _, name := range matches {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			files = append(files, name)
		}
	}
	if len(files) < 20 {
		t.Fatalf("分派檔數量 %d 異常偏少，glob 可能失效", len(files))
	}
	return files
}

var (
	caseLiteralRe   = regexp.MustCompile(`case "(/[^"]*)"`)
	prefixLiteralRe = regexp.MustCompile(`(?:CutPrefix|TrimPrefix)\([^,]+, "(/[^"]*)"`)
	suffixLiteralRe = regexp.MustCompile(`(?:CutSuffix|TrimSuffix)\([^,]+, "(/[^"]*)"`)
	getRouteRe      = regexp.MustCompile(`s\.get\("(/[^"]*)"`)
	muxPatternRe    = regexp.MustCompile(`Handle(?:Func)?\("([A-Z]+ )?(/[^"]*)"`)
	adminSuffixRe   = regexp.MustCompile(`suffix == "([a-z0-9][a-z0-9._/-]*)"`)
	adminSetRe      = regexp.MustCompile(`(?:readSuffixes|settingsSuffixes) = setOf\(\[\]string\{([^}]*)\}`)
	quotedTokenRe   = regexp.MustCompile(`"([a-z0-9][a-z0-9._/-]*)"`)
)

// isStaticAssetLiteral reports whether a dispatch literal is a static build
// asset reference (Q7-A exclusion: /static/ and its direct asset names).
func isStaticAssetLiteral(value string) bool {
	if strings.HasPrefix(value, "/static/") {
		return true
	}
	for _, suffix := range []string{".html", ".js", ".css", ".png", ".ico", ".svg", ".woff", ".map"} {
		if strings.HasSuffix(value, suffix) {
			return true
		}
	}
	return false
}

// dispatchLiterals extracts route literals from the dispatch sources, tagged
// with how each matches a documented path.
func dispatchLiterals(t *testing.T) map[string][]string {
	t.Helper()
	kinds := map[string][]string{}
	add := func(kind, value string) {
		if value == "" {
			return
		}
		if value == "/{$}" {
			kinds["prefix"] = append(kinds["prefix"], "/")
			return
		}
		if isStaticAssetLiteral(value) {
			return
		}
		kinds[kind] = append(kinds[kind], value)
	}
	for _, name := range dispatchSourceFiles(t) {
		data, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("讀取 %s 失敗：%v", name, err)
		}
		text := string(data)
		base := ""
		for _, re := range []*regexp.Regexp{caseLiteralRe, getRouteRe} {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				add("prefix", m[len(m)-1])
			}
		}
		for _, m := range prefixLiteralRe.FindAllStringSubmatch(text, -1) {
			add("prefix", m[1])
		}
		for _, line := range strings.Split(text, "\n") {
			if m := prefixLiteralRe.FindStringSubmatch(line); m != nil {
				base = m[1]
			}
			for _, m := range suffixLiteralRe.FindAllStringSubmatch(line, -1) {
				tail := m[1]
				if tail == "/" {
					continue
				}
				if base != "" && tail != "/" && !strings.Contains(tail, strings.TrimSuffix(base, "/")) && tail != base {
					add("composed", strings.TrimSuffix(base, "/")+"/{param}"+tail)
				}
			}
		}
		for _, m := range muxPatternRe.FindAllStringSubmatch(text, -1) {
			add("prefix", m[2])
		}
		for _, m := range adminSuffixRe.FindAllStringSubmatch(text, -1) {
			add("admin", m[1])
		}
		for _, block := range adminSetRe.FindAllStringSubmatch(text, -1) {
			for _, tok := range quotedTokenRe.FindAllStringSubmatch(block[1], -1) {
				add("admin", tok[1])
			}
		}
	}
	return kinds
}

// TestOpenAPIRoutesLinkedToImplementation is gate (b)'s bidirectional half
// against the REAL dispatch chains (FR-002):
//   - forward: every dispatch literal must be covered by a documented path
//     under strict per-segment matching (no string-prefix fudging);
//   - reverse: every documented path's non-parameter segments must appear in
//     the dispatch sources, so a wholly fictional documented endpoint fails.
func TestOpenAPIRoutesLinkedToImplementation(t *testing.T) {
	ops := oadOperations(t)
	sources := ""
	for _, name := range dispatchSourceFiles(t) {
		data, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("讀取 %s 失敗：%v", name, err)
		}
		sources += string(data) + "\n"
	}
	// 實作存在但未描述：每條分派鏈字面路由皆被 OAD 涵蓋。掛載前綴
	// （mux catch-all／CutPrefix 前綴，尾隨 "/"）驗證「其下有已描述
	// 路徑」；其餘具體字面要求逐段結構比對（{param} 僅配一個非空段，
	// 不接受字串字首含糊涵蓋）。
	kinds := dispatchLiterals(t)
	seen := map[string]bool{}
	covered := func(kind, value string) bool {
		candidates := []string{value}
		if kind == "admin" {
			candidates = []string{"/api/admin/" + value}
		}
		for _, cand := range candidates {
			trimmed := strings.TrimSuffix(cand, "/")
			isMount := strings.HasSuffix(cand, "/") || cand == "/api/admin"
			if kind == "suffix" {
				return true // 純尾段已由 "composed"（基底×尾段）取代驗證
			}
			if kind == "composed" {
				for _, op := range ops {
					if composedCovers(cand, op.path) {
						return true
					}
				}
				return false
			}
			for _, op := range ops {
				if isMount {
					if op.path == trimmed || strings.HasPrefix(op.path, trimmed+"/") {
						return true
					}
					continue
				}
				if matchPathSegments(op.path, cand) {
					return true
				}
			}
		}
		return false
	}
	for _, kind := range []string{"prefix", "composed", "admin"} {
		for _, value := range kinds[kind] {
			if seen[kind+"\x00"+value] {
				continue
			}
			seen[kind+"\x00"+value] = true
			if !covered(kind, value) {
				t.Errorf("分派鏈字面路由 %q（%s）未被 OAD 涵蓋（缺口：實作存在但未描述）", value, kind)
			}
		}
	}
	// 描述存在但無實作：每個已描述 (method, path) 必須對上推導出的
	// (method, template)（逐段、方法感知；文件的 {param} 僅可置於推導
	// 為參數或 enum 涵蓋字面之處）。
	derived := deriveRoutes(t)
	for _, op := range oadOperations(t) {
		if !documentedCoveredByDerived(op, derived) {
			t.Errorf("%s %s 未對上任何分派推導模板（缺口：描述存在但無實作）", op.method, op.path)
		}
	}
}
