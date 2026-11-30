// The Vue frontend rollout switch and its published artifact contract.
//
// VIDORA_FRONTEND_PAGES selects, per fixed page key, which HTML shell the Go
// routes send: the legacy static/<page>.html or the Vue shell under
// static/vue/pages/. The switch only picks the shell; session handling, guest
// redirects, share authorization and every API handler stay byte-identical.
//
// The Vue build publishes to static/vue/ as an MPA: static/vue/pages/*.html
// shells, content-hashed assets under static/vue/assets/, and a Vite manifest
// at static/vue/.vite/manifest.json whose entries map source keys to output
// files plus their import graph (file / imports / dynamicImports / css /
// assets). The manifest drives the startup completeness check and the client
// build fingerprint; it is never assembled from user input.
package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Fixed page keys accepted by VIDORA_FRONTEND_PAGES.
const (
	pageHome       = "home"
	pageLogin      = "login"
	pageShareLogin = "share-login"
	pageHistory    = "history"
	pageWorkspace  = "workspace"
	pageShare      = "share"
	pageAdmin      = "admin"
)

// vueDirName / vuePagesName locate the published Vue output inside the static
// root. The shells under vue/pages are internal building blocks: only the
// canonical page routes may send them.
const (
	vueDirName     = "vue"
	vuePagesName   = "pages"
	vueManifestRel = "vue/.vite/manifest.json"
)

// Vite emits public assets with an eight-character content hash. Membership in
// its manifest distinguishes generated assets from arbitrary shell references.
var hashedVueAssetName = regexp.MustCompile(`-[A-Za-z0-9_-]{8}\.[A-Za-z0-9]+$`)

func immutableVueAssets(root string, files []clientFile) map[string]struct{} {
	assets := make(map[string]struct{})
	for _, file := range files {
		if file.manifestAsset && strings.HasPrefix(file.name, vueDirName+"/assets/") && hashedVueAssetName.MatchString(path.Base(file.name)) &&
			filepath.Join(root, filepath.FromSlash(file.name)) == file.resolved {
			assets[file.name] = struct{}{}
		}
	}
	return assets
}

// pageShells maps each fixed page key to its fixed shell file name. The table
// is a whitelist: no route ever builds a file name from request input.
var pageShells = map[string]string{
	pageHome:       "home.html",
	pageLogin:      "login.html",
	pageShareLogin: "share-login.html",
	pageHistory:    "history.html",
	pageWorkspace:  "index.html",
	pageShare:      "share.html",
	pageAdmin:      "admin.html",
}

// pageOrder is the canonical listing used in error messages and in the
// fingerprint's page-selection input, so the setting hashes the same way no
// matter how the environment spelled it.
var pageOrder = []string{
	pageHome, pageLogin, pageShareLogin, pageHistory, pageWorkspace, pageShare, pageAdmin,
}

// staticShellPages maps the legacy shell paths under /static/ back to their
// page key, so every compatibility entry of a page selects the same engine as
// the page's canonical route.
var staticShellPages = func() map[string]string {
	table := make(map[string]string, len(pageShells))
	for page, name := range pageShells {
		table["/"+name] = page
	}
	return table
}()

// frontendPages is the parsed VIDORA_FRONTEND_PAGES selection.
type frontendPages struct {
	enabled map[string]bool
	setting string
}

// usesVue reports whether the page serves its Vue shell.
func (p frontendPages) usesVue(page string) bool { return p.enabled[page] }

// any reports whether at least one page moved to the Vue shells.
func (p frontendPages) any() bool { return len(p.enabled) > 0 }

// keys returns the selected page keys in canonical order.
func (p frontendPages) keys() []string {
	var keys []string
	for _, page := range pageOrder {
		if p.enabled[page] {
			keys = append(keys, page)
		}
	}
	return keys
}

// parseFrontendPages validates a comma-separated page selection. An empty
// (or unset) value keeps every page on the legacy shells; an unknown value
// fails the startup with both the offending and the legal values listed.
func parseFrontendPages(raw string) (frontendPages, error) {
	canonical, err := canonicalPageSelection(strings.Split(raw, ","))
	if err != nil {
		return frontendPages{}, err
	}
	pages := frontendPages{enabled: map[string]bool{}, setting: canonical}
	for _, page := range strings.Split(canonical, ",") {
		if page != "" {
			pages.enabled[page] = true
		}
	}
	return pages, nil
}

// canonicalPageSelection validates, de-duplicates and orders page keys, then
// joins them into the stable setting string the fingerprint folds in.
func canonicalPageSelection(tokens []string) (string, error) {
	enabled := map[string]bool{}
	var invalid []string
	seenInvalid := map[string]bool{}
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if _, ok := pageShells[token]; !ok {
			if !seenInvalid[token] {
				seenInvalid[token] = true
				invalid = append(invalid, token)
			}
			continue
		}
		enabled[token] = true
	}
	if len(invalid) > 0 {
		sort.Strings(invalid)
		return "", fmt.Errorf("VIDORA_FRONTEND_PAGES 包含不支援的頁面：%s；合法值：%s",
			strings.Join(invalid, "、"), strings.Join(pageOrder, "、"))
	}
	var keys []string
	for _, page := range pageOrder {
		if enabled[page] {
			keys = append(keys, page)
		}
	}
	return strings.Join(keys, ","), nil
}

// vueChunk mirrors one Vite manifest entry: the emitted file plus the graph of
// statically imported and lazy (dynamic) chunks, styles and related assets.
type vueChunk struct {
	File           string   `json:"file"`
	Src            string   `json:"src"`
	Imports        []string `json:"imports"`
	DynamicImports []string `json:"dynamicImports"`
	CSS            []string `json:"css"`
	Assets         []string `json:"assets"`
}

// vueBuild is the parsed Vue publish output: the shell files plus the manifest.
type vueBuild struct {
	staticDir string
	manifest  map[string]vueChunk
	// shells are the internal HTML shells (vue/pages/*.html) as stable paths
	// relative to the static root, sorted.
	shells []string
}

// chunkPaths lists every file a manifest entry names.
func chunkPaths(chunk vueChunk) []string {
	paths := make([]string, 0, 1+len(chunk.CSS)+len(chunk.Assets))
	if chunk.File != "" {
		paths = append(paths, chunk.File)
	}
	paths = append(paths, chunk.CSS...)
	paths = append(paths, chunk.Assets...)
	return paths
}

// chunkRefs lists every manifest key an entry references.
func chunkRefs(chunk vueChunk) []string {
	refs := make([]string, 0, len(chunk.Imports)+len(chunk.DynamicImports))
	refs = append(refs, chunk.Imports...)
	refs = append(refs, chunk.DynamicImports...)
	return refs
}

// normalVueRel normalises an artifact reference to a safe path below the Vue
// output root. Absolute paths, backslashes and traversal are rejected outright.
func normalVueRel(value string) (string, error) {
	if value == "" || strings.ContainsRune(value, 0) ||
		strings.Contains(value, `\`) || strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("不安全的產物路徑 %q", value)
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("不安全的產物路徑 %q", value)
	}
	return clean, nil
}

// hasExactCase reports whether every element of rel below root is spelled
// exactly like an on-disk entry. On case-insensitive file systems a request
// path that differs only in case still resolves through the OS, which would
// let it slip past the literal-path routing decisions; matching platforms at
// the file-resolution layer keeps one behavior everywhere.
func hasExactCase(root, rel string) bool {
	current := root
	for _, segment := range strings.Split(filepath.ToSlash(rel), "/") {
		if segment == "" || segment == "." {
			continue
		}
		entries, err := os.ReadDir(current)
		if err != nil {
			return false
		}
		found := false
		for _, entry := range entries {
			if entry.Name() == segment {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		current = filepath.Join(current, segment)
	}
	return true
}

// resolveStaticFile resolves one artifact below the static root. It refuses
// symlinks that escape the root and reports plain absences as missing.
func resolveStaticFile(staticDir, full string) (resolved string, exists bool, err error) {
	if rel, relErr := filepath.Rel(staticDir, full); relErr != nil ||
		!hasExactCase(staticDir, rel) {
		return "", false, nil
	}
	root, err := filepath.EvalSymlinks(staticDir)
	if err != nil {
		return "", false, err
	}
	resolved, err = filepath.EvalSymlinks(full)
	if err == nil {
		if !withinRoot(root, resolved) {
			return "", false, fmt.Errorf("路徑經符號連結逃出靜態根目錄：%s", full)
		}
		return resolved, true, nil
	}
	if !os.IsNotExist(err) {
		return "", false, err
	}
	// The leaf is missing; walk up to the closest existing ancestor so a
	// symlinked directory cannot smuggle the lookup outside the root.
	parent := filepath.Dir(full)
	for {
		ancestor, ancestorErr := filepath.EvalSymlinks(parent)
		if ancestorErr == nil {
			if !withinRoot(root, ancestor) {
				return "", false, fmt.Errorf("路徑經符號連結逃出靜態根目錄：%s", full)
			}
			return "", false, nil
		}
		if !os.IsNotExist(ancestorErr) {
			return "", false, ancestorErr
		}
		next := filepath.Dir(parent)
		if next == parent {
			return "", false, nil
		}
		parent = next
	}
}

// vueShellAssetRef captures absolute /static/vue/ asset URLs inside a shell.
var vueShellAssetRef = regexp.MustCompile(`["'](/static/vue/[^"']+)["']`)

// vueShellStaticRef captures every absolute /static/ URL inside a shell.
var vueShellStaticRef = regexp.MustCompile(`["'](/static/[^"']+)["']`)

// legacyPageControllers are the legacy whole-page scripts. A Vue shell must
// never load one: exactly one page controller may own a response. Shared
// engine scripts under /static/ that the transition whitelists are unaffected.
var legacyPageControllers = map[string]bool{
	"app.js": true, "admin.js": true, "share.js": true,
	"home.js": true, "login.js": true, "history.js": true,
}

// legacyControllerRef returns the first /static/ URL whose base name is one of
// the legacy page controllers, so a mixed-engine shell is refused at startup.
func legacyControllerRef(body []byte) string {
	for _, match := range vueShellStaticRef.FindAllStringSubmatch(string(body), -1) {
		value := match[1]
		if cut := strings.IndexAny(value, "?#"); cut >= 0 {
			value = value[:cut]
		}
		if legacyPageControllers[path.Base(value)] {
			return match[1]
		}
	}
	return ""
}

// vueShellRefs extracts the shell's own asset references as safe paths below
// the Vue root. Traversal in a shell reference is refused.
func vueShellRefs(body []byte) ([]string, error) {
	seen := map[string]bool{}
	var refs []string
	for _, match := range vueShellAssetRef.FindAllStringSubmatch(string(body), -1) {
		value := match[1]
		if cut := strings.IndexAny(value, "?#"); cut >= 0 {
			value = value[:cut]
		}
		rel, err := normalVueRel(strings.TrimPrefix(value, "/static/vue/"))
		if err != nil {
			return nil, err
		}
		if !seen[rel] {
			seen[rel] = true
			refs = append(refs, rel)
		}
	}
	sort.Strings(refs)
	return refs, nil
}

// vueShellFiles lists the internal HTML shells under vue/pages, sorted and
// limited to regular files that stay inside the static root.
func vueShellFiles(staticDir string) ([]string, error) {
	pagesDir := filepath.Join(staticDir, vueDirName, vuePagesName)
	var shells []string
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, entry := range entries {
			full := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				if err := walk(full); err != nil {
					return err
				}
				continue
			}
			if !strings.EqualFold(filepath.Ext(entry.Name()), ".html") {
				continue
			}
			resolved, exists, err := resolveStaticFile(staticDir, full)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			info, err := os.Stat(resolved)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			rel, err := filepath.Rel(staticDir, full)
			if err != nil {
				return err
			}
			shells = append(shells, filepath.ToSlash(rel))
		}
		return nil
	}
	if err := walk(pagesDir); err != nil {
		return nil, err
	}
	sort.Strings(shells)
	return shells, nil
}

// loadVueBuild parses the published Vue output. A missing static/vue or a
// missing manifest simply means "no Vue build"; a manifest that exists but
// references missing entries or unsafe paths is always refused.
func loadVueBuild(staticDir string) (*vueBuild, error) {
	root := filepath.Join(staticDir, vueDirName)
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("Vue 產物路徑 %q 不是目錄", root)
	}
	shells, err := vueShellFiles(staticDir)
	if err != nil {
		return nil, err
	}
	build := &vueBuild{staticDir: staticDir, manifest: map[string]vueChunk{}, shells: shells}

	raw, err := os.ReadFile(filepath.Join(root, ".vite", "manifest.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return build, nil
		}
		return nil, err
	}
	var manifest map[string]vueChunk
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("%s 無法解析：%w", vueManifestRel, err)
	}
	var problems []string
	for key, chunk := range manifest {
		for _, ref := range chunkRefs(chunk) {
			if _, ok := manifest[ref]; !ok {
				problems = append(problems, fmt.Sprintf("manifest 項目 %q 引用不存在的項目 %q", key, ref))
			}
		}
		for _, rel := range chunkPaths(chunk) {
			if _, err := normalVueRel(rel); err != nil {
				problems = append(problems, fmt.Sprintf("manifest 項目 %q：%v", key, err))
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("manifest 引用非法：%s", strings.Join(problems, "；"))
	}
	build.manifest = manifest
	return build, nil
}

// pageEntryKeys finds the manifest entries a shell loads: the entry keyed by
// the shell's own source path plus every entry whose emitted file the shell
// references directly. Matching covers both manifest key conventions (pages
// HTML keys and src/entries/*.ts keys) without trusting user input.
func (b *vueBuild) pageEntryKeys(shellName string, refs []string) []string {
	refSet := map[string]bool{}
	for _, ref := range refs {
		refSet[ref] = true
	}
	var keys []string
	for key, chunk := range b.manifest {
		if strings.HasSuffix(key, ".html") && path.Base(key) == shellName {
			keys = append(keys, key)
			continue
		}
		if chunk.File != "" {
			if rel, err := normalVueRel(chunk.File); err == nil && refSet[rel] {
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// reachableFrom walks the manifest graph from the given entries and returns
// the sorted, de-duplicated artifact paths (relative to the static root) the
// current build needs: entries, shared chunks, lazy chunks, styles and assets.
func (b *vueBuild) reachableFrom(start []string) ([]string, error) {
	visited := map[string]bool{}
	files := map[string]bool{}
	var queue []string
	for _, key := range start {
		if _, ok := b.manifest[key]; ok && !visited[key] {
			visited[key] = true
			queue = append(queue, key)
		}
	}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		chunk := b.manifest[key]
		for _, rel := range chunkPaths(chunk) {
			clean, err := normalVueRel(rel)
			if err != nil {
				return nil, err
			}
			files[vueDirName+"/"+clean] = true
		}
		for _, ref := range chunkRefs(chunk) {
			if _, ok := b.manifest[ref]; !ok {
				return nil, fmt.Errorf("manifest 項目 %q 引用不存在的項目 %q", key, ref)
			}
			if !visited[ref] {
				visited[ref] = true
				queue = append(queue, ref)
			}
		}
	}
	return sortedKeys(files), nil
}

// shellRequiredFiles returns everything one shell needs on disk: the shell
// itself, its direct asset references and its manifest-reachable chunk graph.
func (b *vueBuild) shellRequiredFiles(shell string) ([]string, error) {
	required := map[string]bool{shell: true}
	body, err := os.ReadFile(filepath.Join(b.staticDir, filepath.FromSlash(shell)))
	if err != nil {
		return nil, err
	}
	refs, err := vueShellRefs(body)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		required[vueDirName+"/"+ref] = true
	}
	start := b.pageEntryKeys(path.Base(shell), refs)
	if len(start) == 0 {
		// A selected page whose shell loads nothing the manifest knows about
		// means the manifest does not describe this build completely.
		return nil, errVueEntryMissing
	}
	reachable, err := b.reachableFrom(start)
	if err != nil {
		return nil, err
	}
	for _, rel := range reachable {
		required[rel] = true
	}
	return sortedKeys(required), nil
}

// errVueEntryMissing marks a shell with no manifest entry of its own.
var errVueEntryMissing = fmt.Errorf("manifest 未記錄此頁面的進入點")

// checkVueArtifacts is the startup completeness gate (B07): when pages moved to
// the Vue shells, every selected shell, the manifest and every file those
// shells reach must exist before the server starts answering. With an empty
// selection the check is skipped entirely, so a legacy-only boot never depends
// on a Vue build being present.
func checkVueArtifacts(staticDir string, pages frontendPages) error {
	if !pages.any() {
		return nil
	}
	var problems []string
	build, err := loadVueBuild(staticDir)
	if err != nil {
		return fmt.Errorf("Vue 產物檢查失敗：%w", err)
	}
	if build == nil {
		build = &vueBuild{staticDir: staticDir, manifest: map[string]vueChunk{}}
	}
	if len(build.manifest) == 0 {
		problems = append(problems, "缺漏檔案 "+vueManifestRel)
	}
	shellBody := map[string]string{}
	for _, shell := range build.shells {
		shellBody[path.Base(shell)] = shell
	}
	required := map[string]bool{}
	for _, page := range pages.keys() {
		name := pageShells[page]
		shell, ok := shellBody[name]
		if !ok {
			problems = append(problems, "缺漏檔案 "+vueDirName+"/"+vuePagesName+"/"+name)
			continue
		}
		if body, err := os.ReadFile(filepath.Join(staticDir, filepath.FromSlash(shell))); err == nil {
			// One response loads one page controller: a Vue shell that pulls in
			// a legacy whole-page script would double-initialize the page.
			if controller := legacyControllerRef(body); controller != "" {
				problems = append(problems,
					fmt.Sprintf("頁面 %q 的 Vue shell 不得載入舊頁面腳本 %s", page, controller))
			}
		}
		files, err := build.shellRequiredFiles(shell)
		if err == errVueEntryMissing {
			problems = append(problems, fmt.Sprintf("manifest 未記錄頁面 %q 的進入點", page))
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("頁面 %q：%v", page, err))
			continue
		}
		for _, rel := range files {
			required[rel] = true
		}
	}
	for _, rel := range sortedKeys(required) {
		full := filepath.Join(staticDir, filepath.FromSlash(rel))
		resolved, exists, err := resolveStaticFile(staticDir, full)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if !exists {
			problems = append(problems, "缺漏檔案 "+rel)
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if !info.Mode().IsRegular() {
			problems = append(problems, "產物不是一般檔案："+rel)
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("VIDORA_FRONTEND_PAGES=%s 選用頁面的 Vue 產物不完整：%s",
			pages.setting, strings.Join(problems, "；"))
	}
	return nil
}

// vueFingerprintFiles lists the current-version Vue artifacts for the client
// build fingerprint: the raw shells (placeholders included), everything the
// manifest reaches, and the shells' own asset references. Historical chunks
// left over from earlier builds are not in this set, so cleaning them up never
// changes the current version's identity. Missing files are skipped here —
// completeness is the startup gate's job — but escaping symlinks are refused.
func vueFingerprintFiles(staticDir string) ([]clientFile, error) {
	build, err := loadVueBuild(staticDir)
	if err != nil {
		return nil, err
	}
	if build == nil {
		return nil, nil
	}
	// A true value means this file came from the manifest graph.
	required := map[string]bool{}
	start := make([]string, 0, len(build.manifest))
	for key := range build.manifest {
		start = append(start, key)
	}
	sort.Strings(start)
	reachable, err := build.reachableFrom(start)
	if err != nil {
		return nil, err
	}
	for _, rel := range reachable {
		required[rel] = true
	}
	for _, shell := range build.shells {
		if _, exists := required[shell]; !exists {
			required[shell] = false
		}
		body, err := os.ReadFile(filepath.Join(staticDir, filepath.FromSlash(shell)))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		refs, err := vueShellRefs(body)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			rel := vueDirName + "/" + ref
			if _, exists := required[rel]; !exists {
				required[rel] = false
			}
		}
	}
	var files []clientFile
	for _, rel := range sortedKeys(required) {
		full := filepath.Join(staticDir, filepath.FromSlash(rel))
		resolved, exists, err := resolveStaticFile(staticDir, full)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		files = append(files, clientFile{name: rel, resolved: resolved, manifestAsset: required[rel]})
	}
	return files, nil
}

// sortedKeys returns the map's keys in sorted order.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
