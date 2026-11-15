package web

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Linkage extraction: derive (method, template) route pairs from the real
// dispatch sources so gate (b) checks documented paths against implementation
// structure method-aware (FR-002、SC-001).
//
// Layers (each catches a class the others cannot): literal dispatch
// (`case "/x"`, `s.get`, mux mounts), segment-switch dispatch (`case "seg"`
// blocks × `segments[i]` joins and handler args), helper composition
// (CutPrefix base × CutSuffix tail, sharePath shapes), the admin capability
// table (`suffix == "x"`, setOf tables, translated regexes), and share
// actions (`action ==`/`resource ==` with enclosing method probes).
//
// Reverse coverage requires every documented (method, path) to match SOME
// derived template per-segment; documented `{param}` may only stand where the
// derivation has a param/mount or an enum-covered literal.
// TestLinkageGateDetectsFictionalEndpoints pins the detector's power with
// counter-examples from code review.

type derivedRoute struct {
	method   string
	template string
}

// funcMethods maps dispatch functions to the HTTP methods they serve.
var funcMethods = map[string][]string{
	"api":                {"GET", "POST", "PUT", "DELETE"},
	"apiGet":             {"GET"},
	"apiPost":            {"POST"},
	"apiPut":             {"PUT"},
	"apiDelete":          {"DELETE"},
	"videoGet":           {"GET"},
	"videoPost":          {"POST"},
	"videoPut":           {"PUT"},
	"videoDelete":        {"DELETE"},
	"authRoutes":         {"GET", "POST"},
	"mediaRoutes":        {"GET", "HEAD"},
	"publicShare":        {"GET", "POST", "DELETE"},
	"dispatchShare":      {"GET", "POST", "DELETE"},
	"adminAPI":           {"GET", "POST", "PUT", "DELETE"},
	"adminGet":           {"GET"},
	"adminWrite":         {"POST", "PUT", "DELETE"},
	"routes":             {"GET"},
	"EndpointCapability": {"GET", "POST", "PUT", "DELETE"},
	"chatGenerationPath": {"GET", "POST"},
	"jobActionPath":      {"POST"},
	"sharePath":          {"GET", "POST", "PUT", "DELETE"},
}

// dispatcherBases compose segment-switch cases into full templates.
var dispatcherBases = map[string]string{
	"videoGet":    "/api/videos/{videoId}",
	"videoPost":   "/api/videos/{videoId}",
	"videoPut":    "/api/videos/{videoId}",
	"videoDelete": "/api/videos/{videoId}",
	"mediaRoutes": "/media/{videoId}",
}

// secondaryBases compose non-slash `case` values inside the collection
// dispatchers (e.g. apiGet's `case "storyboards"` under /api/videos/{id}/).
var secondaryBases = map[string]string{
	"apiGet": "/api/videos/{param}", "apiPost": "/api/videos/{param}",
	"apiPut": "/api/videos/{param}", "apiDelete": "/api/videos/{param}",
}

var (
	funcHeaderRe    = regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)\(`)
	caseStrRe       = regexp.MustCompile(`case "([\w./-]+)":`)
	caseMultiRe     = regexp.MustCompile(`case "([\w./-]+)"(?:, "([\w.-]+)")+:`)
	actionNeqRe     = regexp.MustCompile(`action != "([\w-]+)"`)
	actionEqRe      = regexp.MustCompile(`action == "([\w./-]+)"`)
	resourceEqRe    = regexp.MustCompile(`(?:resource ==|HasPrefix\(resource,) "([\w./-]*)"`)
	segJoinRe       = regexp.MustCompile(`segments\[(\d+)\] == "([\w.-]+)"`)
	segZeroEqRe     = regexp.MustCompile(`segments\[0\] == "([\w.-]+)"`)
	segArgRe        = regexp.MustCompile(`\([^()]*(?:w, r, )?[^()]*segments\[(\d+)\]`)
	partsArgRe      = regexp.MustCompile(`\([^()]*(?:w, r, )?[^()]*parts\[\d+\]`)
	methodProbeRe   = regexp.MustCompile(`Method(\w+)`)
	suffixEqRe      = regexp.MustCompile(`suffix == "([a-z0-9][a-z0-9._/-]*)"`)
	sharePathRe     = regexp.MustCompile(`sharePath\([^,]+, "(/[^"]+)"`)
	adminSetLocalRe = regexp.MustCompile(`(readSuffixes|settingsSuffixes) = setOf\(\[\]string\{([^}]*)\}`)
	quotedTokRe     = regexp.MustCompile(`"([a-z0-9][a-z0-9._/-]*)"`)
	regexAssignRe   = regexp.MustCompile("(\\w+Pattern|\\w+Mode)\\s*=\\s*regexp\\.MustCompile\\(`([^`]+)`\\)")
	findVarRe       = regexp.MustCompile(`(\w+Pattern|\w+Mode)\.FindStringSubmatch\((?:resource|action)\)`)
	cutSuffixTailRe = regexp.MustCompile(`(?:CutSuffix|TrimSuffix)\([^,]+, "(/[\w.-]+)"`)
	cutPrefixBaseRe = regexp.MustCompile(`(?:CutPrefix|TrimPrefix)\([^,]+, "(/[^"]*)"`)
)

// translateRegex converts the simple route regexps used in this repo into
// path templates: capture groups with character classes → `{param}`,
// `(a|b)` → alternatives. Returns nil outside that vocabulary.
func translateRegex(pattern string) []string {
	p := strings.Trim(pattern, "^$")
	if p == "" {
		return nil
	}
	p = regexp.MustCompile(`\([^()]*\[[^\]]*\][^()]*\)`).ReplaceAllString(p, "{param}")
	if m := regexp.MustCompile(`\(\?:([^()]*)\)\?`).FindStringSubmatch(p); m != nil {
		out := []string{}
		for _, e := range translateRegex(strings.Replace(p, m[0], "", 1)) {
			out = append(out, e)
		}
		for _, e := range translateRegex(strings.Replace(p, m[0], m[1], 1)) {
			out = append(out, e)
		}
		return out
	}
	if strings.Contains(p, "(") {
		m := regexp.MustCompile(`\(([^()]+)\)`).FindStringSubmatch(p)
		if m == nil {
			return nil
		}
		out := []string{}
		for _, opt := range strings.Split(m[1], "|") {
			for _, e := range translateRegex(strings.Replace(p, m[0], opt, 1)) {
				out = append(out, e)
			}
		}
		return out
	}
	p = regexp.MustCompile(`\[[^\]]*\]\+`).ReplaceAllString(p, "{param}")
	p = regexp.MustCompile(`\[[^\]]*\]`).ReplaceAllString(p, "{param}")
	p = strings.ReplaceAll(p, `\.`, ".")
	p = strings.ReplaceAll(p, `\`, "")
	if strings.ContainsAny(p, "[]\\^$*+?()|") {
		return nil
	}
	return []string{p}
}

// funcBlocks splits a source file into top-level function blocks.
func funcBlocks(text string) map[string]string {
	blocks := map[string]string{}
	current := ""
	for _, line := range strings.Split(text, "\n") {
		if m := funcHeaderRe.FindStringSubmatch(line); m != nil {
			current = m[1]
			blocks[current] = ""
			continue
		}
		if current != "" {
			blocks[current] += line + "\n"
		}
	}
	return blocks
}

// deriveRoutes extracts (method, template) pairs from all dispatch sources.
func deriveRoutes(t *testing.T) []derivedRoute {
	t.Helper()
	derived := []derivedRoute{}
	add := func(methods []string, template string) {
		if template == "" {
			return
		}
		if template == "/{$}" {
			template = "/"
		}
		if isStaticAssetLiteral(template) {
			return
		}
		for _, method := range methods {
			derived = append(derived, derivedRoute{method: strings.ToUpper(method), template: template})
		}
	}
	for _, name := range dispatchSourceFiles(t) {
		data, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("讀取 %s 失敗：%v", name, err)
		}
		text := string(data)
		// 表格式 admin 路由（全域層級）。
		for _, m := range suffixEqRe.FindAllStringSubmatch(text, -1) {
			add([]string{"GET", "POST", "PUT", "DELETE"}, "/api/admin/"+m[1])
		}
		for _, m := range adminSetLocalRe.FindAllStringSubmatch(text, -1) {
			methods := []string{"GET"}
			if m[1] == "settingsSuffixes" {
				methods = []string{"GET", "PUT"}
			}
			for _, tok := range quotedTokRe.FindAllStringSubmatch(m[2], -1) {
				add(methods, "/api/admin/"+tok[1])
			}
		}
		// 正則路由表翻譯。
		ruleRegexes := map[string]string{}
		for _, m := range regexAssignRe.FindAllStringSubmatch(text, -1) {
			ruleRegexes[m[1]] = m[2]
			for _, tmpl := range translateRegex(m[2]) {
				prefix := "/api/admin/"
				if strings.HasPrefix(m[2], "^videos/") || strings.HasPrefix(m[2], "^captions/") ||
					strings.HasPrefix(m[2], "^storyboards") || strings.HasPrefix(m[2], "^playback/") {
					prefix = "/s/{token}/"
				}
				add([]string{"GET", "POST", "PUT", "DELETE"}, prefix+tmpl)
			}
		}
		for fname, body := range funcBlocks(text) {
			methods := funcMethods[fname]
			if methods == nil {
				continue
			}
			// 字面分派。
			for _, m := range caseMultiRe.FindAllStringSubmatch(body, -1) {
				for _, v := range m[1:] {
					if v != "" && strings.HasPrefix(v, "/") {
						add(methods, v)
					}
				}
			}
			for _, m := range caseStrRe.FindAllStringSubmatch(body, -1) {
				if strings.HasPrefix(m[1], "/") {
					add(methods, m[1])
				}
			}
			for _, m := range getRouteRe.FindAllStringSubmatch(body, -1) {
				add(methods, m[1])
			}
			for _, m := range muxPatternRe.FindAllStringSubmatch(body, -1) {
				lit := m[len(m)-1]
				if strings.HasSuffix(lit, "/") {
					add(methods, strings.TrimSuffix(lit, "/")+"/{mount}")
				} else {
					add(methods, lit)
				}
			}
			// CutPrefix 基底 × CutSuffix 尾段組合 + 單段項路由。
			base := ""
			for _, line := range strings.Split(body, "\n") {
				if m := cutPrefixBaseRe.FindStringSubmatch(line); m != nil {
					base = m[1]
					add(methods, strings.TrimSuffix(base, "/")+"/{param}")
				}
				if m := cutSuffixTailRe.FindStringSubmatch(line); m != nil && base != "" {
					tail := m[1]
					if tail != "/" && !strings.Contains(tail, base) {
						add(methods, strings.TrimSuffix(base, "/")+"/{param}"+tail)
					}
				}
				for _, m := range actionNeqRe.FindAllStringSubmatch(line, -1) {
					if base != "" {
						add(methods, strings.TrimSuffix(base, "/")+"/{param}/"+m[1])
					}
				}
			}
			for _, m := range sharePathRe.FindAllStringSubmatch(body, -1) {
				root := strings.TrimSuffix(m[1], "/")
				add(methods, root+"/{param}/shares")
				add(methods, root+"/{param}/shares/{param}")
			}
			// 段落式分派：case 區塊 × segments[i]／handler 參數。
			segBase, hasSeg := dispatcherBases[fname]
			if b, ok := secondaryBases[fname]; ok && !hasSeg {
				segBase, hasSeg = b, true
			}
			if hasSeg {
				inCase := false
				casePaths := []string{}
				emitJoins := func(line string) {
					for _, casePath := range casePaths {
						for _, j := range segJoinRe.FindAllStringSubmatch(line, -1) {
							idx := 0
							fmt.Sscanf(j[1], "%d", &idx)
							padded := casePath
							for i := 1; i < idx; i++ {
								padded += "/{param}"
							}
							add(methods, padded+"/"+j[2])
						}
						for _, j := range segArgRe.FindAllStringSubmatch(line, -1) {
							idx := 0
							fmt.Sscanf(j[1], "%d", &idx)
							padded := casePath
							for i := 1; i < idx; i++ {
								padded += "/{param}"
							}
							add(methods, padded+"/{param}")
						}
						if partsArgRe.MatchString(line) {
							add(methods, casePath+"/{param}")
						}
					}
				}
				for _, line := range strings.Split(body, "\n") {
					if m := segZeroEqRe.FindStringSubmatch(line); m != nil {
						casePaths = []string{segBase + "/" + m[1]}
						add(methods, casePaths[0])
						inCase = true
						emitJoins(line)
						continue
					}
					if m := caseStrRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(m[1], "/") {
						inCase = true
						casePaths = []string{segBase + "/" + m[1]}
						add(methods, casePaths[0])
						continue
					}
					if m := caseMultiRe.FindStringSubmatch(line); m != nil {
						inCase = true
						casePaths = nil
						for _, alt := range m[1:] {
							if alt == "" {
								continue
							}
							casePaths = append(casePaths, segBase+"/"+alt)
							add(methods, segBase+"/"+alt)
						}
						continue
					}
					if inCase && (strings.HasPrefix(line, "\tcase ") || strings.HasPrefix(line, "func ")) &&
						!strings.Contains(line, "case \"") {
						inCase = false
						casePaths = nil
					}
					if inCase {
						emitJoins(line)
					}
				}
			}
			// share action／resource。
			if fname == "dispatchShare" || fname == "publicShare" {
				scopeMethods := methods
				for _, line := range strings.Split(body, "\n") {
					if ms := methodProbeRe.FindAllStringSubmatch(line, -1); len(ms) > 0 {
						scopeMethods = nil
						for _, mm := range ms {
							scopeMethods = append(scopeMethods, mm[1])
						}
					}
					for _, a := range actionEqRe.FindAllStringSubmatch(line, -1) {
						add(scopeMethods, "/s/{token}/"+a[1])
					}
					for _, m := range caseStrRe.FindAllStringSubmatch(line, -1) {
						if !strings.HasPrefix(m[1], "/") {
							add(scopeMethods, "/s/{token}/"+m[1])
						}
					}
					for _, r := range resourceEqRe.FindAllStringSubmatch(line, -1) {
						if r[1] == "" {
							add(scopeMethods, "/s/{token}/videos/{videoId}")
						} else {
							add(scopeMethods, "/s/{token}/videos/{videoId}/"+r[1])
						}
					}
					for _, f := range findVarRe.FindAllStringSubmatch(line, -1) {
						pattern, ok := ruleRegexes[f[1]]
						if !ok {
							continue
						}
						for _, tmpl := range translateRegex(pattern) {
							add(scopeMethods, "/s/{token}/videos/{videoId}/"+tmpl)
							add(scopeMethods, "/s/{token}/"+tmpl)
						}
					}
				}
			}
		}
	}
	return derived
}

// documentedCoveredByDerived reports whether one documented operation matches
// some derived template per-segment (method-aware; documented `{param}` is
// accepted only where the derivation has a param/mount or a literal covered by
// the documented parameter's enum or matching suffix extension).
func documentedCoveredByDerived(op oadOperation, derived []derivedRoute) bool {
	for _, d := range derived {
		if d.method != op.method {
			continue
		}
		if templateCovers(d.template, op.path, op) {
			return true
		}
	}
	return false
}

func templateCovers(template, documented string, op oadOperation) bool {
	tSegs := pathSegments(template)
	dSegs := pathSegments(documented)
	if len(tSegs) != len(dSegs) {
		return false
	}
	enums := parameterEnums(op)
	for i := range tSegs {
		tIsParam := strings.Contains(tSegs[i], "{")
		dIsParam := strings.Contains(dSegs[i], "{")
		if tIsParam {
			continue
		}
		if dIsParam {
			name := strings.Trim(dSegs[i], "{}")
			if dot := strings.Index(name, "."); dot >= 0 {
				ext := name[dot:] // ".webm" / ".vtt" 等
				base := strings.TrimSuffix(tSegs[i], ext)
				if strings.HasSuffix(tSegs[i], ext) {
					if values, ok := enums[strings.TrimSuffix(name, ext)]; ok {
						for _, v := range values {
							if v == base {
								return continueMatch(tSegs, dSegs, i)
							}
						}
					}
					return continueMatch(tSegs, dSegs, i)
				}
				return false
			}
			if values, ok := enums[name]; ok {
				for _, v := range values {
					if v == tSegs[i] {
						return continueMatch(tSegs, dSegs, i)
					}
				}
			}
			return false
		}
		if tSegs[i] != dSegs[i] {
			return false
		}
	}
	return true
}

// continueMatch keeps scanning the remaining segments of a partially matched
// pair (the current segment is already accepted).
func continueMatch(tSegs, dSegs []string, i int) bool {
	if i == len(tSegs)-1 {
		return true
	}
	rest := templateCoversSegments(tSegs[i+1:], dSegs[i+1:])
	return rest
}

func templateCoversSegments(tSegs, dSegs []string) bool {
	for i := range tSegs {
		tIsParam := strings.Contains(tSegs[i], "{")
		dIsParam := strings.Contains(dSegs[i], "{")
		if tIsParam {
			continue
		}
		if dIsParam {
			name := strings.Trim(dSegs[i], "{}")
			if dot := strings.Index(name, "."); dot >= 0 {
				ext := name[dot:]
				if strings.HasSuffix(tSegs[i], ext) {
					continue
				}
				return false
			}
			return false
		}
		if tSegs[i] != dSegs[i] {
			return false
		}
	}
	return true
}

// parameterEnums collects enum values of path parameters per name.
func parameterEnums(op oadOperation) map[string][]string {
	out := map[string][]string{}
	params, _ := op.raw["parameters"].([]any)
	for _, item := range params {
		param, _ := item.(map[string]any)
		name, _ := param["name"].(string)
		schema, _ := param["schema"].(map[string]any)
		enum, _ := schema["enum"].([]any)
		values := []string{}
		for _, v := range enum {
			values = append(values, fmt.Sprint(v))
		}
		if name != "" && len(values) > 0 {
			out[name] = values
		}
	}
	return out
}

// TestLinkageGateDetectsFictionalEndpoints is the negative proof for gate
// (b)'s reverse half: the counter-examples found in code review must be
// detected, and real endpoints must pass (regression pin).
func TestLinkageGateDetectsFictionalEndpoints(t *testing.T) {
	derived := deriveRoutes(t)
	fictional := []oadOperation{
		{method: "GET", path: "/api/videos/{videoId}/chapters/{chapterId}", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/lexicon/{termId}", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/s/{token}/teleport", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/api/config", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/folders/{folderId}/logs", raw: map[string]any{"parameters": []any{}}},
	}
	for _, op := range fictional {
		if documentedCoveredByDerived(op, derived) {
			t.Errorf("虛構端點 %s %s 竟通過反向連結檢查（偵測器失效）", op.method, op.path)
		}
	}
	for _, real := range []oadOperation{
		{method: "GET", path: "/api/videos/{videoId}/chapters", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/videos/{videoId}/subtitle-revisions/{version}", raw: map[string]any{"parameters": []any{}}},
		{method: "POST", path: "/s/{token}/videos/{videoId}/ai/stop", raw: map[string]any{"parameters": []any{}}},
	} {
		if !documentedCoveredByDerived(real, derived) {
			t.Errorf("真實端點 %s %s 未被推導涵蓋（誤報）", real.method, real.path)
		}
	}
}
