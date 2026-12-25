package web

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Linkage extraction: derive (method, template) route pairs from the real
// dispatch sources so gate (b) checks documented paths against implementation
// structure method-aware (FR-002、SC-001).
//
// Reverse coverage requires every documented (method, path) to match SOME
// non-mount derived template per-segment; documented `{param}` may only stand
// where the derivation has a param/mount or an enum-covered literal.
// TestLinkageGateDetectsFictionalEndpoints pins the detector's power with
// counter-examples from code review (rounds 3-4).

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
	"mediaRoutes":        {"GET"}, // HEAD 語意涵蓋於 GET 描述（HTTP 慣例）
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

// singleItemRoutes lists the (func, CutPrefix base) pairs whose dispatch
// really routes the BARE item (evidence: a direct handler call on the
// remainder). Composed deeper shapes are derived separately; bases without
// bare-item routing (e.g. jobActionPath's /api/jobs/ → retry|cancel only)
// must NOT emit a phantom item route.
var singleItemRoutes = map[string]bool{
	"apiGet /api/videos/":                        true, // apiVideoItem(segments[0])
	"apiGet /api/jobs/":                          true, // apiJobItem(rest)（!Contains(rest,"/")）
	"apiPut /api/videos/":                        true, // apiUpdateVideo(rest)
	"apiPut /api/folders/":                       true, // apiUpdateFolder(rest)
	"apiDelete /api/videos/":                     true, // apiDeleteVideo(rest)
	"apiDelete /api/folders/":                    true, // apiDeleteFolder(rest)
	"apiPut /api/user/reading-voice-presets/":    true, // apiReadingVoicePresets(voiceID)
	"apiDelete /api/user/reading-voice-presets/": true, // apiReadingVoicePresets(voiceID)
	"apiDelete /api/user/sessions/":              true, // apiUserRevokeSession(jti)
	"mediaRoutes /media/":                        true, // serveMedia(segments[0])
	"chatGenerationPath /api/chat/generations/":  true, // apiChatGeneration(generationID)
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
	funcHeaderRe     = regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)\(`)
	caseStrRe        = regexp.MustCompile(`case "([\w./-]+)":`)
	caseMultiRe      = regexp.MustCompile(`case "([\w./-]+)"(?:, "([\w.-]+)")+:`)
	methodCaseRe     = regexp.MustCompile(`case "(GET|POST|PUT|DELETE)":`)
	methodEqProbeRe  = regexp.MustCompile(`(?:method|r\.Method) == (?:http\.)?Method(\w+)`)
	negMethodProbeRe = regexp.MustCompile(`(?:method|r\.Method) != (?:http\.)?Method(\w+)`)
	actionNeqRe      = regexp.MustCompile(`action != "([\w-]+)"`)
	actionEqRe       = regexp.MustCompile(`action == "([\w./-]+)"`)
	resourceEqRe     = regexp.MustCompile(`(?:resource ==|HasPrefix\(resource,) "([\w./-]*)"`)
	segJoinRe        = regexp.MustCompile(`segments\[(\d+)\] == "([\w.-]+)"`)
	segZeroEqRe      = regexp.MustCompile(`segments\[0\] == "([\w.-]+)"`)
	numericPathRe    = regexp.MustCompile(`numericPath\(segments\[(\d+)\]\)`)
	segArgRe         = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])s\.\w+\([^()]*(?:w, r, )?[^()]*segments\[(\d+)\]`)
	nameVarRe        = regexp.MustCompile(`:= strings\.TrimSuffix\(segments\[(\d+)\], "(\.[\w]+)"`)
	bareLen1Re       = regexp.MustCompile(`len\(segments\) == 1`)
	baseCallRe       = regexp.MustCompile(`\(w, r, (?:videoID|name|rest)\)|\(w, r, segments\[0\]\)|\(w, r, videoID, (?:false|true)\)`)
	partsArgRe       = regexp.MustCompile(`\([^()]*(?:w, r, )?[^()]*parts\[\d+\]`)
	methodProbeRe    = regexp.MustCompile(`Method(\w+)`)
	suffixEqRe       = regexp.MustCompile(`suffix == "([a-z0-9][a-z0-9._/-]*)"`)
	patternNameRe    = regexp.MustCompile(`(\w+Pattern|\w+Mode)`)
	sharePathRe      = regexp.MustCompile(`sharePath\([^,]+, "(/[^"]+)"`)
	adminSetLocalRe  = regexp.MustCompile(`(readSuffixes|settingsSuffixes) = setOf\(\[\]string\{([^}]*)\}`)
	quotedTokRe      = regexp.MustCompile(`"([a-z0-9][a-z0-9._/-]*)"`)
	regexAssignRe    = regexp.MustCompile("(\\w+Pattern|\\w+Mode)\\s*=\\s*regexp\\.MustCompile\\(`([^`]+)`\\)")
	findVarRe        = regexp.MustCompile(`(\w+Pattern|\w+Mode)\.FindStringSubmatch\((resource|action)\)`)
	cutSuffixTailRe  = regexp.MustCompile(`(?:CutSuffix|TrimSuffix)\([^,]+, "(/[\w.-]+)"`)
	cutPrefixBaseRe  = regexp.MustCompile(`(?:CutPrefix|TrimPrefix)\([^+,]+, "(/[^"]*)"`)
	getRouteRe       = regexp.MustCompile(`s\.get\("(/[^"]*)"`)
	muxPatternRe     = regexp.MustCompile(`Handle(?:Func)?\("([A-Z]+ )?(/[^"]*)"`)
)

// translateRegex converts the simple route regexps used in this repo into
// path templates: capture groups with character classes → `{param}`,
// `(a|b)` → alternatives, `(?:X)?` → both variants.
func translateRegex(pattern string) []string {
	p := strings.Trim(pattern, "^$")
	if p == "" {
		return nil
	}
	p = regexp.MustCompile(`\[[0-9a-fA-Fx\-]+\]\{(\d+)\}`).ReplaceAllString(p, "{hex$1}")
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
	pendingBare := []string{}
	bareEvidenceFor := map[string]bool{}
	seenAdd := map[string]bool{}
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
			key := strings.ToUpper(method) + " " + template
			if seenAdd[key] {
				continue
			}
			seenAdd[key] = true
			derived = append(derived, derivedRoute{method: strings.ToUpper(method), template: template})
		}
	}
	for _, name := range dispatchSourceFiles(t) {
		data, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("讀取 %s 失敗：%v", name, err)
		}
		text := string(data)
		ruleRegexes := map[string]string{}
		for _, m := range regexAssignRe.FindAllStringSubmatch(text, -1) {
			ruleRegexes[m[1]] = m[2]
		}
		// admin 集合表（GET；settings 為 GET+PUT）。
		for _, m := range adminSetLocalRe.FindAllStringSubmatch(text, -1) {
			methods := []string{"GET"}
			if m[1] == "settingsSuffixes" {
				methods = []string{"GET", "PUT"}
			}
			for _, tok := range quotedTokRe.FindAllStringSubmatch(m[2], -1) {
				add(methods, "/api/admin/"+tok[1])
			}
		}
		for fname, body := range funcBlocks(text) {
			methods := funcMethods[fname]
			if methods == nil {
				continue
			}
			guardedCase := false
			guardMax := -1
			numSlots := map[int]bool{}
			for _, m := range numericPathRe.FindAllStringSubmatch(body, -1) {
				n, _ := strconv.Atoi(m[1])
				numSlots[n] = true
			}
			finalizeBare := func() {
				for _, p := range pendingBare {
					if bareEvidenceFor[p] {
						add(methods, p)
					}
				}
				pendingBare = nil
			}
			beginBare := func(p string) {
				finalizeBare()
				pendingBare = append(pendingBare, p)
				bareEvidenceFor[p] = false
				guardedCase = false
				guardMax = -1
			}
			// authRoutes 逐形狀方法：logout 僅 POST、callback 僅 GET。
			shapeMethods := func(shape string, base []string) []string {
				if fname == "authRoutes" {
					switch shape {
					case "/auth/logout", "/auth/mobile/token":
						return []string{"POST"}
					case "/auth/callback", "/auth/mobile/start":
						return []string{"GET"}
					}
				}
				return base
			}
			// 字面分派（case／s.get／mux）。掛載前綴僅供正向使用。
			for _, m := range caseMultiRe.FindAllStringSubmatch(body, -1) {
				for _, v := range m[1:] {
					if v != "" && strings.HasPrefix(v, "/") {
						add(methods, v)
					}
				}
			}
			for _, m := range caseStrRe.FindAllStringSubmatch(body, -1) {
				if strings.HasPrefix(m[1], "/") {
					add(shapeMethods(m[1], methods), m[1])
				}
			}
			for _, m := range getRouteRe.FindAllStringSubmatch(body, -1) {
				add(methods, m[1])
			}
			for _, m := range muxPatternRe.FindAllStringSubmatch(body, -1) {
				lit := strings.TrimSuffix(m[len(m)-1], "/")
				if m[1] != "" {
					add([]string{strings.TrimSpace(m[1])}, lit)
				} else {
					add(methods, lit+"/{mount}")
				}
			}
			// CutPrefix 基底 × CutSuffix 尾段組合 + 單段項路由 + action !=。
			base := ""
			for _, line := range strings.Split(body, "\n") {
				if m := cutPrefixBaseRe.FindStringSubmatch(line); m != nil {
					base = m[1]
					// 單段項路由需明確證據（bare item handler）；下列為
					// 分派鏈逐項盤點確認實際存在的組合（phantom 防護）。
					if singleItemRoutes[fname+" "+base] {
						bareMethods := methods
						tail := "{param}"
						if fname == "chatGenerationPath" {
							bareMethods = []string{"GET"} // bare item 僅 GET（cancel 為 POST）
							tail = "{uuid36}"             // objectIDParam 同界
						} else if fname == "apiDelete" && base == "/api/user/sessions/" {
							tail = "{hex32}" // deviceJTI 同界
						}
						add(bareMethods, strings.TrimSuffix(base, "/")+"/"+tail)
					}
				}
				if m := cutSuffixTailRe.FindStringSubmatch(line); m != nil && base != "" && base != "/api/admin/" {
					tail := m[1]
					if composeTailValid(base, tail) {
						tailMethods := methods
						mid := "{param}"
						if fname == "chatGenerationPath" {
							tailMethods = []string{"POST"} // /cancel 僅 POST
							mid = "{uuid36}"               // objectIDParam 同界
						}
						add(tailMethods, strings.TrimSuffix(base, "/")+"/"+mid+tail)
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
				// collection 表單：清單／建立；item 表單：更新／撤銷。
				add([]string{"GET", "POST"}, root+"/{param}/shares")
				add([]string{"PUT", "DELETE"}, root+"/{param}/shares/{param}")
			}
			// 方法守衛的表／正則使用點（EndpointCapability 的 method case
			// 範圍、adminAPI 的行內方法探針）。
			scope := methods
			for _, line := range strings.Split(body, "\n") {
				if m := methodCaseRe.FindStringSubmatch(line); m != nil {
					scope = []string{m[1]}
					continue
				}
				if negMethodProbeRe.MatchString(line) {
					scope = nil // 否定守衛內是驗證分支，非路由；僅肯定行恢復推導
					continue
				} else if m := methodEqProbeRe.FindStringSubmatch(line); m != nil {
					scope = []string{m[1]}
				} else if ms := methodProbeRe.FindAllStringSubmatch(line, -1); len(ms) > 0 && strings.Contains(line, "r.Method") {
					scope = nil
					for _, mm := range ms {
						scope = append(scope, mm[1])
					}
				}
				for _, m := range suffixEqRe.FindAllStringSubmatch(line, -1) {
					if strings.Contains(line, "suffix") {
						add(scope, "/api/admin/"+m[1])
					}
				}
				if fname == "EndpointCapability" || fname == "adminAPI" ||
					fname == "adminGet" || fname == "adminWrite" {
					for _, m := range patternNameRe.FindAllStringSubmatch(line, -1) {
						if pattern, ok := ruleRegexes[m[1]]; ok {
							for _, tmpl := range translateRegex(pattern) {
								add(scope, "/api/admin/"+tmpl)
							}
						}
					}
				}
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
					// media 家族的 segments 含基底段（segments[0]=videoID），
					// 其餘家族的 segments 為基底之後的餘段。
					padOffset := 1
					if fname == "mediaRoutes" {
						padOffset = 2
					}
					for _, casePath := range casePaths {
						for _, j := range segJoinRe.FindAllStringSubmatch(line, -1) {
							idx := 0
							fmt.Sscanf(j[1], "%d", &idx)
							if idx > guardMax {
								guardMax = idx
							}
							if idx < 1 {
								continue // segments[0]== 即 case 字面本身
							}
							padded := casePath
							for i := 1; i < idx; i++ {
								slot := "{param}"
								if numSlots[i] {
									slot = "{num}" // numericPath 中間槽
								}
								padded += "/" + slot
							}
							add(methods, padded+"/"+j[2])
						}
						for _, j := range nameVarRe.FindAllStringSubmatch(line, -1) {
							idx := 0
							fmt.Sscanf(j[1], "%d", &idx)
							if idx <= guardMax {
								continue // 深層守衛內的中間槽不生淺層模板
							}
							padded := casePath
							for i := 0; i < idx-padOffset; i++ {
								padded += "/{param}"
							}
							add(methods, padded+"/{hex64}"+j[2]) // 名稱槽須 64-hex＋擴展
						}
						if nameVarRe.MatchString(line) {
							continue
						}
						for _, j := range numericPathRe.FindAllStringSubmatch(line, -1) {
							idx := 0
							fmt.Sscanf(j[1], "%d", &idx)
							if idx < padOffset || idx <= guardMax {
								continue
							}
							padded := casePath
							for i := 0; i < idx-padOffset; i++ {
								padded += "/{param}"
							}
							add(methods, padded+"/{num}")
						}
						for _, j := range segArgRe.FindAllStringSubmatch(line, -1) {
							idx := 0
							fmt.Sscanf(j[1], "%d", &idx)
							if idx < padOffset || idx <= guardMax {
								continue
							}
							tail := "{param}"
							if strings.Contains(line, "numericPath(segments[") {
								tail = "{num}" // numericPath 守衛：數值槽
							}
							padded := casePath
							for i := 0; i < idx-padOffset; i++ {
								padded += "/{param}"
							}
							add(methods, padded+"/"+tail)
						}
						if partsArgRe.MatchString(line) {
							add(methods, casePath+"/{param}")
						}
					}
				}
				for _, line := range strings.Split(body, "\n") {
					if m := segZeroEqRe.FindStringSubmatch(line); m != nil {
						casePaths = []string{segBase + "/" + m[1]}
						beginBare(casePaths[0])
						inCase = true
						emitJoins(line)
						continue
					}
					if m := caseStrRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(m[1], "/") {
						inCase = true
						casePaths = []string{segBase + "/" + m[1]}
						beginBare(casePaths[0])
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
							beginBare(segBase + "/" + alt)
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
						if strings.Contains(line, "segments[") && strings.Contains(line, "==") {
							guardedCase = true // 條件式深層守衛內
						}
						stripped := strings.ReplaceAll(line, "segments[0]", "")
						hasDeepArg := strings.Contains(stripped, "segments[")
						if !guardedCase && !hasDeepArg &&
							(bareLen1Re.MatchString(line) || baseCallRe.MatchString(line)) {
							for _, p := range pendingBare {
								bareEvidenceFor[p] = true
							}
						}
					}
				}
				finalizeBare()
			}
			//（各 case 於下一 case 開始時已結算；此處收尾最後一個。）
			// share action／resource（方法探針守衛）。
			if fname == "publicShare" {
				add([]string{"GET"}, "/s/{token}") // 正規化 302 僅 GET
			}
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
						} else if strings.HasSuffix(r[1], "/") {
							add(scopeMethods, "/s/{token}/videos/{videoId}/"+strings.TrimSuffix(r[1], "/")+"/{param}")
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
							if f[2] == "resource" {
								// resource 變體可再巢化於資料夾分享之下。
								add(scopeMethods, "/s/{token}/videos/{videoId}/"+tmpl)
							}
							add(scopeMethods, "/s/{token}/"+tmpl)
						}
					}
				}
			}
		}
	}
	// Library operations use an explicit, method-specific registry.
	for _, route := range v1Routes {
		add([]string{route.method}, "/api/v1/"+strings.TrimPrefix(route.path, "/api/"))
	}
	// /api/v1/admin/* forwards to /api/admin/* (apiV1Admin): every admin
	// shape is also served under the v1 mount, so mirror it.
	if seenAdd["GET /api/v1/admin/{mount}"] {
		for _, d := range slices.Clone(derived) {
			if rest, ok := strings.CutPrefix(d.template, "/api/admin/"); ok && !strings.Contains(d.template, "{mount}") {
				add([]string{d.method}, "/api/v1/admin/"+rest)
			}
		}
	}
	return derived
}

// documentedCoveredByDerived reports whether one documented operation matches
// some non-mount derived template per-segment (method-aware; documented
// `{param}` may only stand where the derivation has a param or an
// enum-covered literal). Mount templates ({mount}) never satisfy the reverse
// direction: they only prove a namespace exists.
//
// Enum integrity: where the documented parameter declares an enum and any
// covering derivation pins that slot to literals, EVERY enum value must be
// routed (a covering literal per value) — an inflated enum cannot smuggle in
// unrouted values.
func documentedCoveredByDerived(op oadOperation, derived []derivedRoute) bool {
	covered := false
	literalSlots := map[string]map[string]bool{} // param 名 → 已路由字面值
	for _, d := range derived {
		if d.method != op.method || strings.Contains(d.template, "{mount}") {
			continue
		}
		ok, slots := templateCoversWithSlots(d.template, op.path, op)
		if !ok {
			continue
		}
		covered = true
		for name, values := range slots {
			if literalSlots[name] == nil {
				literalSlots[name] = map[string]bool{}
			}
			for _, v := range values {
				literalSlots[name][v] = true
			}
		}
	}
	if !covered {
		return false
	}
	for name, values := range parameterEnums(op) {
		routed, pinned := literalSlots[name]
		if !pinned {
			continue // 該槽皆由推導參數涵蓋：無字面路由要求
		}
		for _, v := range values {
			if !routed[v] {
				return false // enum 放寬出未路由的值
			}
		}
	}
	return true
}

// templateCoversWithSlots matches template vs documented per-segment and
// reports the literal values the derivation pins at documented-enum slots.
func templateCoversWithSlots(template, documented string, op oadOperation) (bool, map[string][]string) {
	tSegs := pathSegments(template)
	dSegs := pathSegments(documented)
	if len(tSegs) != len(dSegs) {
		return false, nil
	}
	enums := parameterEnums(op)
	slots := map[string][]string{}
	for i := range tSegs {
		ok, lit, name := segmentMatchDetail(tSegs[i], dSegs[i], enums)
		if !ok {
			return false, nil
		}
		if lit != "" && name != "" {
			slots[name] = append(slots[name], lit)
		}
	}
	return true, slots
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

// composeTailValid rejects garbage CutSuffix compositions (nested-call
// parse artifacts) shared by both dispatch scanners.
func composeTailValid(base, tail string) bool {
	return tail != "/" && tail != base && !strings.Contains(tail, strings.TrimSuffix(base, "/"))
}

// parseSeg splits a segment into (paramName, literalTail) where a leading
// `{...}` counts as the param part ("{mode}.vtt" → ("mode", ".vtt")).
func parseSeg(seg string) (name, tail string, ok bool) {
	open := strings.Index(seg, "{")
	if open < 0 {
		return "", "", false
	}
	close := strings.Index(seg[open:], "}")
	if close < 0 {
		return "", "", false
	}
	return seg[open+1 : open+close], seg[open+close+1:], true
}

// segmentMatchDetail accepts: equal literals; derived param (with exact tail
// equality) over anything; documented param over a derived literal only via
// its enum (dotted params additionally need exact tail equality). It reports
// the routed literal and parameter name when the derivation pins the slot.
func segmentMatchDetail(tSeg, dSeg string, enums map[string][]string) (ok bool, literal, paramName string) {
	tName, tTail, tIsParam := parseSeg(tSeg)
	dName, dTail, dIsParam := parseSeg(dSeg)
	if tIsParam {
		if tName == "uuid36" {
			// objectIDParam 同界：36 位 hex 連字元。
			if dIsParam {
				if dTail != tTail {
					return false, "", ""
				}
				return true, "", ""
			}
			if tTail != "" && !strings.HasSuffix(dSeg, tTail) {
				return false, "", ""
			}
			stem := strings.TrimSuffix(dSeg, tTail)
			matched, _ := regexp.MatchString("^[0-9a-fA-F-]{36}$", stem)
			return matched, "", ""
		}
		if tName == "num" {
			// 數值槽標記（numericPath）：文件參數尾綴相等即可；字面須全數字。
			if dIsParam {
				if dTail != tTail {
					return false, "", ""
				}
				return true, "", ""
			}
			if tTail != "" && !strings.HasSuffix(dSeg, tTail) {
				return false, "", ""
			}
			stem := strings.TrimSuffix(dSeg, tTail)
			if matched, _ := regexp.MatchString("^[0-9]+$", stem); !matched {
				return false, "", "" // 拒 +/− 號（numericPath 為純位數）
			}
			_, err := strconv.ParseInt(stem, 10, 64)
			return err == nil, "", ""
		}
		if strings.HasPrefix(tName, "hex") {
			// stem 約束標記（{hexN}）：文件段若是參數，尾綴須嚴格相等；
			// 若是字面，stem 必須符合 N 位 hex。
			if dIsParam {
				if dTail != tTail {
					return false, "", ""
				}
				return true, "", ""
			}
			if tTail != "" && !strings.HasSuffix(dSeg, tTail) {
				return false, "", ""
			}
			stem := strings.TrimSuffix(dSeg, tTail)
			n, _ := strconv.Atoi(strings.TrimPrefix(tName, "hex"))
			matched, _ := regexp.MatchString(fmt.Sprintf("^[0-9a-f]{%d}$", n), stem)
			return matched, "", ""
		}
		if tTail == "" {
			return true, "", "" // 衍生裸參數：涵蓋任意段
		}
		if dIsParam {
			if dTail != tTail {
				return false, "", ""
			}
			return true, "", ""
		}
		if !strings.HasSuffix(dSeg, tTail) {
			return false, "", ""
		}
		return true, "", ""
	}
	if !dIsParam {
		if tSeg != dSeg {
			return false, "", ""
		}
		return true, tSeg, dNameOr(dSeg)
	}
	if dTail != "" && !strings.HasSuffix(tSeg, dTail) {
		return false, "", ""
	}
	stem := strings.TrimSuffix(tSeg, dTail)
	values, has := enums[dName]
	if !has {
		return false, "", "" // 文件參數無 enum：不得覆蓋推導字面
	}
	for _, v := range values {
		if v == stem {
			return true, stem, dName
		}
	}
	return false, "", ""
}

// dNameOr reports the param name of a documented segment ("" when literal).
func dNameOr(seg string) string {
	if name, _, ok := parseSeg(seg); ok {
		return name
	}
	return ""
}

// segmentMatches is the boolean face of segmentMatchDetail.
func segmentMatches(tSeg, dSeg string, enums map[string][]string) bool {
	ok, _, _ := segmentMatchDetail(tSeg, dSeg, enums)
	return ok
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
// (b)'s reverse half: every counter-example from code review rounds 3-4 must
// be detected, and real endpoints must pass (regression pin).
func TestLinkageGateDetectsFictionalEndpoints(t *testing.T) {
	derived := deriveRoutes(t)
	fictional := []oadOperation{
		{method: "GET", path: "/api/videos/{videoId}/chapters/{chapterId}", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/lexicon/{termId}", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/s/{token}/teleport", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/api/config", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/folders/{folderId}/logs", raw: map[string]any{"parameters": []any{}}},
		// 第 4 輪反例：
		{method: "GET", path: "/api/teleport", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/teleport", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/api/admin/model-limits", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/admin/jobs/{jobId}/retry", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/s/{token}/videos/{videoId}/watch", raw: map[string]any{"parameters": []any{}}},
		// 第 5 輪反例：
		{method: "GET", path: "/api/admin/megas4/migrate", raw: map[string]any{"parameters": []any{}}},
		// 第 16 輪反例（cancel 中間槽／sessions 槽）：
		{method: "POST", path: "/api/chat/generations/teleport/cancel", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/api/user/sessions/teleport", raw: map[string]any{"parameters": []any{}}},
		// 第 15 輪反例（符號界／chat UUID 界）：
		{method: "DELETE", path: "/api/videos/{videoId}/notes/-5", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/chat/generations/teleport", raw: map[string]any{"parameters": []any{}}},
		// 第 14 輪反例（admin 尾段誤組合／int64 上界）：
		{method: "GET", path: "/api/admin/services/test-transcription", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/api/videos/{videoId}/notes/12345678901234567890", raw: map[string]any{"parameters": []any{}}},
		// 第 13 輪反例（media 名稱槽／split 中間槽）：
		{method: "GET", path: "/media/{videoId}/playback/evil.mp4", raw: map[string]any{"parameters": []any{}}},
		{method: "POST", path: "/api/videos/{videoId}/translation-cues/teleport/split", raw: map[string]any{"parameters": []any{}}},
		// 第 12 輪反例（數值槽泛配字面／case 字面重複）：
		{method: "DELETE", path: "/api/videos/{videoId}/notes/teleport", raw: map[string]any{"parameters": []any{}}},
		{method: "PUT", path: "/api/videos/{videoId}/transcript/teleport", raw: map[string]any{"parameters": []any{}}},
		{method: "DELETE", path: "/api/videos/{videoId}/notes/notes", raw: map[string]any{"parameters": []any{}}},
		// 第 11 輪反例（守衛內淺層 join 泛配）：
		{method: "POST", path: "/api/videos/{videoId}/translation-cues/{cueId}", raw: map[string]any{"parameters": []any{}}},
		{method: "POST", path: "/api/videos/{videoId}/translation-previews/{previewId}", raw: map[string]any{"parameters": []any{}}},
		{method: "POST", path: "/api/videos/{videoId}/uploads/{uploadId}", raw: map[string]any{"parameters": []any{}}},
		// 第 10 輪反例（文件化幻影）：
		{method: "PUT", path: "/api/admin/megas4/migrate", raw: map[string]any{"parameters": []any{}}},
		// 第 9 輪反例：
		{method: "POST", path: "/api/chat/generations/{generationId}", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/chat/generations/{generationId}/cancel", raw: map[string]any{"parameters": []any{}}},
		// 第 8 輪反例：
		{method: "POST", path: "/api/jobs/{jobId}", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/s/{token}/playback/evil.mp4", raw: map[string]any{"parameters": []any{}}},
		// 第 7 輪反例：
		{method: "POST", path: "/s/{token}/videos/{videoId}/videos/{x}/watch", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/s/{token}/playback/{sourceId}.mp4.mp4", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/s/{token}/captions/{mode}.vtt", raw: map[string]any{
			"parameters": []any{map[string]any{
				"name": "mode", "schema": map[string]any{"enum": []any{"original", "translated", "bilingual", "sign"}},
			}},
		}},
		// 第 6 輪反例：
		{method: "GET", path: "/s/{token}/playback/{sourceId}", raw: map[string]any{"parameters": []any{}}},
		{method: "PUT", path: "/api/admin/megas4/migrate", raw: map[string]any{"parameters": []any{}}},
	}
	// dotted 參數的 enum 語意（第 5 輪 Standards 反例）。
	enums := map[string][]string{"mode": {"original", "translated", "bilingual"}}
	if segmentMatches("evil.vtt", "{mode}.vtt", enums) {
		t.Error("dotted 參數 enum 失活：evil.vtt 竟通過 {mode}.vtt")
	}
	if !segmentMatches("original.vtt", "{mode}.vtt", enums) {
		t.Error("dotted 參數 enum 誤殺：original.vtt 應通過 {mode}.vtt")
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
		{method: "PUT", path: "/api/admin/model-limits", raw: map[string]any{"parameters": []any{}}},
		{method: "GET", path: "/api/admin/jobs/{jobId}/logs", raw: map[string]any{"parameters": []any{}}},
	} {
		if !documentedCoveredByDerived(real, derived) {
			t.Errorf("真實端點 %s %s 未被推導涵蓋（誤報）", real.method, real.path)
		}
	}
}
