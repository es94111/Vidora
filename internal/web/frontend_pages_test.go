// Tests for the P1 "Go 資源整合" contract: the VIDORA_FRONTEND_PAGES switch,
// the startup artifact gate, the internal-shell 404, engine equivalence across
// every compatibility entry, and the /static/vue/ resource rules.
//
// Fixtures are generated per test under t.TempDir(): a fake static/vue MPA
// (shells, content-hashed chunks and a Vite manifest) alongside the legacy
// shells, so nothing depends on the frontend build having run.
package web

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/db"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
)

// frontendFixturePages exercises every legal VIDORA_FRONTEND_PAGES key.
var frontendFixturePages = []string{
	pageHome, pageLogin, pageShareLogin, pageHistory, pageWorkspace, pageShare, pageAdmin,
}

// fixtureFiles builds the fake legacy + Vue publish tree. Asset names carry
// content-hash-looking suffixes like the real Vite output.
func fixtureFiles() map[string]string {
	legacyScripts := map[string]string{
		pageHome: "home.js", pageLogin: "login.js", pageShareLogin: "login.js",
		pageHistory: "history.js", pageWorkspace: "app.js",
		pageShare: "share.js", pageAdmin: "admin.js",
	}
	files := map[string]string{}
	for _, page := range frontendFixturePages {
		name := pageShells[page]
		files[name] = "<!doctype html>\n<html data-engine=\"legacy\" data-page=\"" + page + "\">" +
			"<head><meta name=\"vidora-app-revision\" content=\"__VIDORA_APP_REVISION__\"></head>" +
			"<body>legacy " + page +
			"<script src=\"/static/" + legacyScripts[page] + "\"></script>" +
			"</body></html>"
		files["vue/pages/"+name] = "<!doctype html>\n<html data-engine=\"vue\" data-page=\"" + page + "\">" +
			"<head><meta charset=\"utf-8\">" +
			"<meta name=\"vidora-app-revision\" content=\"__VIDORA_APP_REVISION__\">" +
			"<link rel=\"stylesheet\" href=\"/static/vue/assets/" + page + "-c55.css\">" +
			"</head><body>vue " + page +
			"<script type=\"module\" src=\"/static/vue/assets/" + page + "-e91.js\"></script>" +
			"</body></html>"
		files["vue/assets/"+page+"-c55.css"] = "body{color:red}" + strings.Repeat("/* pad */", 80)
		files["vue/assets/"+page+"-e91.js"] = "console.log('" + page + "');"
	}
	// The workspace shell keeps the __VIDORA_VERSION__ contract of index.html.
	files["index.html"] = strings.Replace(files["index.html"], "<body>",
		"<body><span>v__VIDORA_VERSION__</span>", 1)
	files["vue/pages/index.html"] = strings.Replace(files["vue/pages/index.html"], "<body>",
		"<body><span>v__VIDORA_VERSION__</span>", 1)

	// home pulls in a shared chunk that lazy-loads a nested lazy chain.
	files["vue/assets/shared-5h4r3d.js"] = "export const shared = 1;"
	files["vue/assets/lazy-1a2y.js"] = "export const lazy = 1;"
	files["vue/assets/lazy-deep-8e3p.js"] = "export const lazyDeep = 1;"
	files["vue/pages/home.html"] = strings.Replace(files["vue/pages/home.html"], "</body>",
		"<link rel=\"modulepreload\" href=\"/static/vue/assets/shared-5h4r3d.js\"></body>", 1)

	manifest := map[string]map[string]any{}
	for _, page := range frontendFixturePages {
		name := pageShells[page]
		entry := map[string]any{
			"file":    "assets/" + page + "-e91.js",
			"src":     "src/entries/" + page + ".ts",
			"isEntry": true,
			"css":     []string{"assets/" + page + "-c55.css"},
			"imports": []string{},
			"assets":  []string{},
		}
		shell := map[string]any{
			"file":    "pages/" + name,
			"src":     "pages/" + name,
			"imports": []string{"src/entries/" + page + ".ts"},
		}
		manifest["pages/"+name] = shell
		manifest["src/entries/"+page+".ts"] = entry
	}
	home := manifest["src/entries/home.ts"]
	home["imports"] = []string{"src/shared.ts"}
	home["dynamicImports"] = []string{"src/lazy.ts"}
	manifest["src/shared.ts"] = map[string]any{
		"file":           "assets/shared-5h4r3d.js",
		"dynamicImports": []string{},
	}
	manifest["src/lazy.ts"] = map[string]any{
		"file":           "assets/lazy-1a2y.js",
		"dynamicImports": []string{"src/lazy-deep.ts"},
	}
	manifest["src/lazy-deep.ts"] = map[string]any{
		"file": "assets/lazy-deep-8e3p.js",
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		panic(err)
	}
	files["vue/.vite/manifest.json"] = string(encoded)
	return files
}

// writeFixture writes the fixture tree into root. reverse changes the creation
// order, which is the only traversal-order knob a file system gives a test.
func writeFixture(t *testing.T, root string, files map[string]string, reverse bool) {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	if reverse {
		for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
			names[i], names[j] = names[j], names[i]
		}
	}
	for _, name := range names {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(files[name]), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

// frontendFixture is a full static tree plus the database-backed services the
// share and login flows need, so engine equivalence can be compared on the
// real dispatch paths.
type frontendFixture struct {
	t       *testing.T
	root    string
	store   *store.Store
	shares  *share.Service
	session *auth.Manager
	media   media.Storage
	token   string // an allowlisted (Google-required) share token
}

func newFrontendFixture(t *testing.T) *frontendFixture {
	t.Helper()
	// Keep the switch deterministic even if the developer machine exported one.
	t.Setenv("VIDORA_FRONTEND_PAGES", "")
	t.Setenv("VIDORA_SESSION_SECRET", strings.Repeat("s", 40))
	t.Setenv("VIDORA_GOOGLE_CLIENT_ID", "client")
	t.Setenv("VIDORA_GOOGLE_CLIENT_SECRET", "test-secret")
	t.Setenv("VIDORA_GOOGLE_REDIRECT_URI", "http://localhost/auth/callback")
	t.Setenv("VIDORA_AUTH_ALLOWED_EMAILS", "owner@example.com")

	root := t.TempDir()
	writeFixture(t, root, fixtureFiles(), false)

	data := t.TempDir()
	key, err := hex.DecodeString(strings.Repeat("2f", 32))
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(data, "vidora.sqlite3"), key, db.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := store.Apply(ctx, handle); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database := store.New(handle)
	shares := share.New(database)
	originals, err := media.NewLocalStorage(filepath.Join(data, "media"))
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	manager := auth.NewManager(database,
		auth.WithConfig(func() auth.Config {
			return auth.Config{
				ClientID:      "client",
				SessionSecret: strings.Repeat("s", 40),
				AllowedEmails: map[string]bool{"owner@example.com": true},
			}
		}),
		auth.WithClock(func() time.Time { return now }, func() time.Time { return now }),
		auth.WithAllow(func(context.Context, string, map[string]bool) (bool, error) { return true, nil }),
	)

	// One Google-required share for the share-login entry.
	video, err := database.CreateVideo(ctx, "分享影片", nil, nil, "owner@example.com", "")
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	videoID, _ := video["id"].(string)
	if _, _, err := database.ReplaceMedia(ctx, videoID, "clip.mp4", "owner@example.com/clip.mp4", "video/mp4"); err != nil {
		t.Fatalf("replace media: %v", err)
	}
	created, err := shares.Create(ctx, share.VideoScope(videoID), "owner@example.com",
		map[string]any{"allowed_emails": []string{"viewer@example.com"}})
	if err != nil {
		t.Fatalf("create share: %v", err)
	}
	path, _ := created["path"].(string)
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] != "s" {
		t.Fatalf("unexpected share path %q", path)
	}

	return &frontendFixture{
		t: t, root: root, store: database, shares: shares,
		session: manager, media: originals, token: parts[1],
	}
}

// server builds one Server over the fixture with the given page selection and
// shared services.
func (f *frontendFixture) server(setting string) *Server {
	f.t.Helper()
	server, err := New(Options{
		StaticDir:     f.root,
		Version:       "9.9.9",
		BuildCommit:   "abc",
		FrontendPages: setting,
		Policy:        &transport.Policy{},
		Store:         f.store,
		Shares:        f.shares,
		Sessions:      f.session,
		Media:         f.media,
	})
	if err != nil {
		f.t.Fatalf("New(pages=%q): %v", setting, err)
	}
	f.t.Cleanup(func() { _ = server.Close() })
	return server
}

func (f *frontendFixture) cookie() map[string]string {
	f.t.Helper()
	token := f.session.CreateSession(context.Background(), "owner@example.com", "subject-owner", "go-test", "127.0.0.1")
	return map[string]string{auth.CookieName: token}
}

// call issues one request against a fixture server.
func call(t *testing.T, server *Server, method, target string, cookies map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, nil)
	req.Host = "localhost"
	req.RemoteAddr = "127.0.0.1:43210"
	for name, value := range cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	server.Handler().ServeHTTP(recorder, req)
	return recorder
}

// ---------------------------------------------------------------------------
// B11：開關空／部分／全開／未知鍵
// ---------------------------------------------------------------------------

func TestFrontendPagesSwitchSelectsEngineB11(t *testing.T) {
	fixture := newFrontendFixture(t)
	allOn := strings.Join(frontendFixturePages, ",")

	cases := []struct {
		name    string
		setting string
		target  string
		cookie  bool
		engine  string
	}{
		{"empty-serves-legacy-everywhere", "", "/workspace", true, "legacy"},
		{"empty-serves-legacy-home", "", "/", false, "legacy"},
		{"partial-home-on", "home,history", "/", false, "vue"},
		{"partial-history-on", "home,history", "/history", true, "vue"},
		{"partial-workspace-stays-legacy", "home,history", "/workspace", true, "legacy"},
		{"full-workspace-on", allOn, "/workspace", true, "vue"},
		{"full-admin-on", allOn, "/admin", false, "vue"},
		{"full-login-on", allOn, "/login", false, "vue"},
		{"full-share-on", allOn, "/s/" + fixture.token + "/", false, "vue"},
		{"full-share-login-on", allOn, "/s/" + fixture.token + "/login", false, "vue"},
		{"full-history-on", allOn, "/history", true, "vue"},
		{"full-home-legacy-when-partial", "workspace", "/", false, "legacy"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := fixture.server(testCase.setting)
			cookies := map[string]string{}
			if testCase.cookie {
				cookies = fixture.cookie()
			}
			recorder := call(t, server, http.MethodGet, testCase.target, cookies)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body.String())
			}
			body := recorder.Body.String()
			if !strings.Contains(body, `data-engine="`+testCase.engine+`"`) {
				t.Fatalf("engine marker missing (%s): %s", testCase.engine, body)
			}
		})
	}
}

func TestFrontendPagesUnknownKeyFailsStartupB11(t *testing.T) {
	fixture := newFrontendFixture(t)
	_, err := New(Options{
		StaticDir:     fixture.root,
		FrontendPages: "home,foo,bar",
		Policy:        &transport.Policy{},
	})
	if err == nil {
		t.Fatal("unknown VIDORA_FRONTEND_PAGES values must fail the startup")
	}
	message := err.Error()
	for _, value := range []string{"foo", "bar", "VIDORA_FRONTEND_PAGES"} {
		if !strings.Contains(message, value) {
			t.Fatalf("error %q must name %q", message, value)
		}
	}
	for _, page := range frontendFixturePages {
		if !strings.Contains(message, page) {
			t.Fatalf("error %q must list the legal value %q", message, page)
		}
	}

	// The environment variable is read when the option is not set.
	t.Setenv("VIDORA_FRONTEND_PAGES", "bogus")
	if _, err := New(Options{StaticDir: fixture.root, Policy: &transport.Policy{}}); err == nil {
		t.Fatal("a bad VIDORA_FRONTEND_PAGES in the environment must fail the startup")
	}
}

func TestFrontendPagesCanonicalSettingB11(t *testing.T) {
	fixture := newFrontendFixture(t)
	// Whitespace, repetition and ordering do not change the selection identity.
	a, err := ComputeClientBuild(fixture.root, "9.9.9", "abc", "home", "history")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	b, err := ComputeClientBuild(fixture.root, "9.9.9", "abc", "history", "home", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	if a.Revision != b.Revision {
		t.Fatalf("selection order changed the revision: %q vs %q", a.Revision, b.Revision)
	}
	if _, err := parseFrontendPages(" home , , home ,, "); err != nil {
		t.Fatalf("parseFrontendPages: %v", err)
	}
}

func TestSwitchDoesNotChangeAuthorizationB11(t *testing.T) {
	fixture := newFrontendFixture(t)
	for _, setting := range []string{"", strings.Join(frontendFixturePages, ",")} {
		server := fixture.server(setting)

		anonymous := call(t, server, http.MethodGet, "/workspace", nil)
		if anonymous.Code != http.StatusFound || anonymous.Header().Get("Location") != "/login" {
			t.Fatalf("pages=%q anonymous workspace = %d %q", setting, anonymous.Code, anonymous.Header().Get("Location"))
		}
		signedIn := call(t, server, http.MethodGet, "/workspace", fixture.cookie())
		if signedIn.Code != http.StatusOK {
			t.Fatalf("pages=%q signed-in workspace = %d", setting, signedIn.Code)
		}
		signedInLogin := call(t, server, http.MethodGet, "/login", fixture.cookie())
		if signedInLogin.Code != http.StatusFound || signedInLogin.Header().Get("Location") != "/workspace" {
			t.Fatalf("pages=%q signed-in login = %d %q", setting, signedInLogin.Code, signedInLogin.Header().Get("Location"))
		}
	}
}

// ---------------------------------------------------------------------------
// B07：缺少必要 chunk → 啟動失敗
// ---------------------------------------------------------------------------

func TestVueArtifactsMissingChunkFailsStartupB07(t *testing.T) {
	fixture := newFrontendFixture(t)
	missing := filepath.Join(fixture.root, "vue", "assets", "shared-5h4r3d.js")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	_, err := New(Options{
		StaticDir:     fixture.root,
		FrontendPages: "home",
		Policy:        &transport.Policy{},
	})
	if err == nil {
		t.Fatal("a missing manifest-reachable chunk must fail the startup")
	}
	if !strings.Contains(err.Error(), "vue/assets/shared-5h4r3d.js") {
		t.Fatalf("error must list the missing file: %v", err)
	}

	// A missing shell is reported the same way.
	if err := os.Remove(filepath.Join(fixture.root, "vue", "pages", "index.html")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{
		StaticDir:     fixture.root,
		FrontendPages: "workspace",
		Policy:        &transport.Policy{},
	}); err == nil || !strings.Contains(err.Error(), "vue/pages/index.html") {
		t.Fatalf("missing shell must be listed, got %v", err)
	}

	// A missing manifest fails when its pages are selected…
	if err := os.Remove(filepath.Join(fixture.root, "vue", ".vite", "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{
		StaticDir:     fixture.root,
		FrontendPages: "share",
		Policy:        &transport.Policy{},
	}); err == nil || !strings.Contains(err.Error(), "vue/.vite/manifest.json") {
		t.Fatalf("missing manifest must be listed, got %v", err)
	}

	// …but a legacy-only boot never depends on the Vue build being complete.
	if _, err := New(Options{StaticDir: fixture.root, Policy: &transport.Policy{}}); err != nil {
		t.Fatalf("legacy-only startup must tolerate incomplete Vue artifacts: %v", err)
	}
}

// ---------------------------------------------------------------------------
// B05／R06：內部 shell 404、路徑穿越、symlink escape、非法 manifest 引用
// ---------------------------------------------------------------------------

func TestInternalVueShellsAnswerNotFoundB05R06(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server(strings.Join(frontendFixturePages, ","))
	targets := []string{
		"/static/vue/pages/home.html",
		"/static/vue/pages/index.html",
		"/static/vue/pages/share-login.html",
		"/static/vue/Pages/home.html",
		"/static/vue/pages/",
	}
	for _, target := range targets {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			recorder := call(t, server, method, target, nil)
			if recorder.Code != http.StatusNotFound {
				t.Fatalf("%s %s status = %d, want 404", method, target, recorder.Code)
			}
			if body := recorder.Body.String(); strings.Contains(body, "data-engine") {
				t.Fatalf("%s %s leaked a shell: %s", method, target, body)
			}
		}
	}
	// The packed assets themselves stay on the normal static policy.
	asset := call(t, server, http.MethodGet, "/static/vue/assets/home-e91.js", nil)
	if asset.Code != http.StatusOK {
		t.Fatalf("packed asset status = %d", asset.Code)
	}
}

func TestVuePathsRejectTraversalAndSymlinkEscapeR06(t *testing.T) {
	fixture := newFrontendFixture(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(fixture.root, "vue", "assets", "escape.js")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	server := fixture.server("")

	for _, target := range []string{
		"/static/vue/pages/../../../secret.txt",
		"/static/vue/assets/../../secret.txt",
		"/static/vue/assets/escape.js",
	} {
		recorder := call(t, server, http.MethodGet, target, nil)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", target, recorder.Code)
		}
		if strings.Contains(recorder.Body.String(), "top-secret") {
			t.Fatalf("%s leaked file contents", target)
		}
	}
}

// A case-folding file system must not let a differently-cased alias (or a
// backslash path) slip past the literal-path routing: that would bypass the
// page-engine switch and the workspace login/guest redirects (plan 4.3).
func TestCaseFoldedAliasCannotBypassEngineSwitchR06(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server("workspace")
	for _, target := range []string{
		"/static/INDEX.HTML",
		"/static/Home.html",
		"/static/vue\\pages\\home.html",
		"/static/vue%5Cpages%5Cindex.html",
	} {
		recorder := call(t, server, http.MethodGet, target, fixture.cookie())
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", target, recorder.Code)
		}
		if body := recorder.Body.String(); strings.Contains(body, "data-engine") {
			t.Fatalf("%s leaked a shell: %s", target, body)
		}
	}
	// The canonical alias keeps the workspace engine and its authorization.
	alias := call(t, server, http.MethodGet, "/static/index.html", fixture.cookie())
	if alias.Code != http.StatusOK {
		t.Fatalf("canonical alias status = %d", alias.Code)
	}
	if body := alias.Body.String(); !strings.Contains(body, `data-engine="vue"`) {
		t.Fatalf("canonical alias must serve the Vue shell, got: %s", body)
	}
}

// The path helpers behind the alias-bypass closure assert directly, so the
// contract is pinned on every runner regardless of file-system case rules:
// the HTTP-level cases below discriminate mainly on case-folding (or, for
// backslash spellings, Windows) hosts.
func TestStaticPathNormalizationIsExactR06(t *testing.T) {
	if got := cleanStaticPath("vue\\pages\\home.html"); got != "/vue/pages/home.html" {
		t.Fatalf("cleanStaticPath folds backslashes = %q", got)
	}
	if got := cleanStaticPath("vue/pages/..\\..\\secret.txt"); got != "/secret.txt" {
		t.Fatalf("cleanStaticPath folds traversal = %q", got)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "home.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasExactCase(root, "home.html") {
		t.Fatal("hasExactCase must accept the exact spelling")
	}
	for _, spelled := range []string{"HOME.HTML", "Home.html", "missing.html"} {
		if hasExactCase(root, spelled) {
			t.Fatalf("hasExactCase(%q) must be false on every file system", spelled)
		}
	}
}

func TestManifestIllegalReferencesRejectedR06(t *testing.T) {
	t.Setenv("VIDORA_FRONTEND_PAGES", "")
	original := fixtureFiles()["vue/.vite/manifest.json"]
	cases := map[string]string{
		"dangling-import": strings.Replace(original,
			`"src/lazy-deep.ts"`, `"src/not-in-manifest.ts"`, 1),
		"escaping-path": strings.Replace(original,
			`"assets/lazy-deep-8e3p.js"`, `"../outside/evil.js"`, 1),
		"absolute-path": strings.Replace(original,
			`"assets/lazy-deep-8e3p.js"`, `"/etc/passwd"`, 1),
	}
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			files := fixtureFiles()
			files["vue/.vite/manifest.json"] = manifest
			writeFixture(t, root, files, false)

			// The selected-pages gate refuses it…
			if _, err := New(Options{
				StaticDir:     root,
				FrontendPages: "home",
				Policy:        &transport.Policy{},
			}); err == nil {
				t.Fatal("illegal manifest reference must fail the startup")
			}
			// …and the fingerprint refuses it too: 非法 manifest 引用一律拒絕.
			if _, err := ComputeClientBuild(root, "9.9.9", "abc", "home"); err == nil {
				t.Fatal("ComputeClientBuild must reject an illegal manifest")
			}
			if _, err := New(Options{StaticDir: root, Policy: &transport.Policy{}}); err == nil {
				t.Fatal("an illegal manifest is refused even for a legacy-only boot")
			}
		})
	}
}

func TestVueArtifactReferencesResolveB05(t *testing.T) {
	t.Setenv("VIDORA_FRONTEND_PAGES", "")
	root := t.TempDir()
	writeFixture(t, root, fixtureFiles(), false)
	build, err := loadVueBuild(root)
	if err != nil {
		t.Fatalf("loadVueBuild: %v", err)
	}
	if build == nil {
		t.Fatal("fixture must produce a Vue build")
	}
	for _, shell := range build.shells {
		files, err := build.shellRequiredFiles(shell)
		if err != nil {
			t.Fatalf("shellRequiredFiles(%s): %v", shell, err)
		}
		for _, rel := range files {
			full := filepath.Join(root, filepath.FromSlash(rel))
			resolved, exists, err := resolveStaticFile(root, full)
			if err != nil || !exists {
				t.Fatalf("reference %q of %s must exist inside the root (exists=%v, err=%v)", rel, shell, exists, err)
			}
			info, err := os.Stat(resolved)
			if err != nil || !info.Mode().IsRegular() {
				t.Fatalf("reference %q of %s must be a regular file", rel, shell)
			}
		}
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(shell)))
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"@vite/client", "/@fs/", ".ts\"", "http://", "https://"} {
			if strings.Contains(string(body), forbidden) {
				t.Fatalf("shell %s contains a development address %q", shell, forbidden)
			}
		}
	}
	// Nothing selected → nothing to check; nothing missing → nil.
	pages, err := parseFrontendPages(strings.Join(frontendFixturePages, ","))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkVueArtifacts(root, pages); err != nil {
		t.Fatalf("complete artifacts must pass the gate: %v", err)
	}
}

// ---------------------------------------------------------------------------
// R01：兩引擎各入口、alias、尾斜線、HEAD 等價
// ---------------------------------------------------------------------------

func TestEntriesMatchAcrossEnginesR01(t *testing.T) {
	fixture := newFrontendFixture(t)
	legacy := fixture.server("")
	vue := fixture.server(strings.Join(frontendFixturePages, ","))

	targets := []string{
		"/",
		"/workspace",
		"/workspace/",
		"/history",
		"/history/",
		"/login",
		"/login/",
		"/admin",
		"/admin/",
		"/static/home.html",
		"/static/index.html",
		"/static/login.html",
		"/static/history.html",
		"/static/share.html",
		"/static/share-login.html",
		"/static/admin.html",
		"/s/" + fixture.token,
		"/s/" + fixture.token + "/",
		"/s/" + fixture.token + "/login",
		"/s/" + fixture.token + "/login/",
	}
	for _, target := range targets {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, withCookie := range []bool{false, true} {
				cookies := map[string]string(nil)
				if withCookie {
					cookies = fixture.cookie()
				}
				old := call(t, legacy, method, target, cookies)
				fresh := call(t, vue, method, target, cookies)
				label := method + " " + target
				if withCookie {
					label += " (session)"
				}
				if old.Code != fresh.Code {
					t.Fatalf("%s status: legacy=%d vue=%d", label, old.Code, fresh.Code)
				}
				if old.Header().Get("Location") != fresh.Header().Get("Location") {
					t.Fatalf("%s location: legacy=%q vue=%q", label,
						old.Header().Get("Location"), fresh.Header().Get("Location"))
				}
				for _, header := range []string{
					"Content-Type", "Cache-Control", "Content-Security-Policy",
					"Referrer-Policy", "X-Robots-Tag", "X-Content-Type-Options",
					"Accept-CH",
				} {
					if old.Header().Get(header) != fresh.Header().Get(header) {
						t.Fatalf("%s header %s: legacy=%q vue=%q", label, header,
							old.Header().Get(header), fresh.Header().Get(header))
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// R02：不存在的 API／media／share 路徑保留原格式
// ---------------------------------------------------------------------------

func TestUnknownApiAndMediaKeepTheirEnvelopesR02(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server(strings.Join(frontendFixturePages, ","))

	cases := []struct {
		method string
		target string
		status int
	}{
		{http.MethodGet, "/api/does-not-exist", http.StatusNotFound},
		{http.MethodPost, "/api/does-not-exist", http.StatusNotFound},
		{http.MethodGet, "/media/does-not-exist", http.StatusNotFound},
		{http.MethodGet, "/media/", http.StatusNotFound},
		{http.MethodGet, "/s/" + fixture.token + "/nonsense", http.StatusNotFound},
		{http.MethodGet, "/s/too-short", http.StatusNotFound},
	}
	for _, testCase := range cases {
		// The API surface authenticates before it routes, so an unknown API
		// path still needs the caller's session to reach its 404 envelope.
		cookies := map[string]string(nil)
		if strings.HasPrefix(testCase.target, "/api/") {
			cookies = fixture.cookie()
		}
		recorder := call(t, server, testCase.method, testCase.target, cookies)
		if recorder.Code != testCase.status {
			t.Fatalf("%s %s status = %d, want %d", testCase.method, testCase.target, recorder.Code, testCase.status)
		}
		if contentType := recorder.Header().Get("Content-Type"); !strings.Contains(contentType, "application/json") {
			t.Fatalf("%s %s content-type = %q", testCase.method, testCase.target, contentType)
		}
		payload := map[string]any{}
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s %s body is not the JSON envelope: %q", testCase.method, testCase.target, recorder.Body.String())
		}
		if message, _ := payload["error"].(string); message == "" {
			t.Fatalf("%s %s envelope = %v", testCase.method, testCase.target, payload)
		}
		if strings.Contains(recorder.Body.String(), "data-engine") {
			t.Fatalf("%s %s returned an SPA shell", testCase.method, testCase.target)
		}
	}
}

// ---------------------------------------------------------------------------
// R03：HTML no-store、資源 no-cache、gzip／ETag／304／Vary
// ---------------------------------------------------------------------------

func TestVueShellAndAssetCacheContractR03(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server("home")

	page := call(t, server, http.MethodGet, "/", nil)
	if page.Code != http.StatusOK {
		t.Fatalf("page status = %d", page.Code)
	}
	if got := page.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("html cache-control = %q", got)
	}

	css := call(t, server, http.MethodGet, "/static/vue/assets/home-c55.css", nil)
	if css.Code != http.StatusOK {
		t.Fatalf("asset status = %d", css.Code)
	}
	if got := css.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("asset cache-control = %q", got)
	}
	etag := css.Header().Get("ETag")
	if etag == "" {
		t.Fatal("asset has no ETag")
	}
	plain := assetRequest(t, server, "/static/vue/assets/home-c55.css", map[string]string{"If-None-Match": etag})
	if plain.Code != http.StatusNotModified {
		t.Fatalf("revalidation status = %d", plain.Code)
	}
	compressed := assetRequest(t, server, "/static/vue/assets/home-c55.css", map[string]string{"Accept-Encoding": "gzip"})
	if compressed.Code != http.StatusOK || compressed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip response = %d %q", compressed.Code, compressed.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(compressed.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("vary = %q", compressed.Header().Get("Vary"))
	}
	gzipETag := compressed.Header().Get("ETag")
	if gzipETag == etag {
		t.Fatal("gzip and identity representations share one ETag")
	}
	revalidated := assetRequest(t, server, "/static/vue/assets/home-c55.css", map[string]string{
		"Accept-Encoding": "gzip",
		"If-None-Match":   gzipETag,
	})
	if revalidated.Code != http.StatusNotModified {
		t.Fatalf("gzip revalidation status = %d", revalidated.Code)
	}
	head := call(t, server, http.MethodHead, "/static/vue/assets/home-c55.css", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD asset = %d %q", head.Code, head.Body.String())
	}
}

func TestOnlyPublishedHashedVueAssetsAreImmutable(t *testing.T) {
	fixture := newFrontendFixture(t)
	const asset = "vue/assets/home-Bp9L_q8Z.css"
	const shellOnly = "vue/assets/runtime-settings.js"
	const orphan = "vue/assets/orphan-Bp9L_q8Z.js"
	const legacy = "legacy-Bp9L_q8Z.js"
	shell := filepath.Join(fixture.root, "vue", "pages", "home.html")
	body, err := os.ReadFile(shell)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(vueManifestRel)))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, fixture.root, map[string]string{
		"vue/pages/home.html": strings.Replace(strings.ReplaceAll(string(body), "vue/assets/home-c55.css", asset), "</body>",
			`<script src="/static/`+shellOnly+`"></script></body>`, 1),
		vueManifestRel: strings.ReplaceAll(string(manifest), "assets/home-c55.css", strings.TrimPrefix(asset, "vue/")),
		asset:          strings.Repeat("body{color:red}\n", 80),
		shellOnly:      "window.runtimeSettings = {};",
		orphan:         "export const old = 1;",
		legacy:         "console.log('legacy');",
	}, false)
	server := fixture.server("home")
	const immutable = "public, max-age=31536000, immutable"
	for _, tc := range []struct{ method, path, cache string }{
		{http.MethodGet, "/", "no-store"},
		{http.MethodGet, "/api/app-version", "no-store"},
		{http.MethodGet, "/static/" + asset, immutable},
		{http.MethodHead, "/static/" + asset, immutable},
		{http.MethodGet, "/static/" + shellOnly, "no-cache"},
		{http.MethodGet, "/static/" + orphan, "no-cache"},
		{http.MethodGet, "/static/" + legacy, "no-cache"},
	} {
		rec := call(t, server, tc.method, tc.path, nil)
		if got := rec.Header().Get("Cache-Control"); rec.Code != http.StatusOK || got != tc.cache {
			t.Errorf("%s %s = %d, Cache-Control %q; want 200 and %q", tc.method, tc.path, rec.Code, got, tc.cache)
		}
	}
	gzip := assetRequest(t, server, "/static/"+asset, map[string]string{"Accept-Encoding": "gzip"})
	vary, etag := gzip.Header().Get("Vary"), gzip.Header().Get("ETag")
	if gzip.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(vary, "Accept-Encoding") || etag == "" {
		t.Fatalf("gzip asset headers: %v", gzip.Header())
	}
	validated := assetRequest(t, server, "/static/"+asset, map[string]string{
		"Accept-Encoding": "gzip", "If-None-Match": etag,
	})
	if validated.Code != http.StatusNotModified || validated.Header().Get("Cache-Control") != immutable {
		t.Fatalf("conditional gzip response = %d %v", validated.Code, validated.Header())
	}
}

func TestVueAuthPreloadsOnlyReadBootstrapEndpoints(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server("login,share,share-login")
	for _, tc := range []struct{ path, link string }{
		{"/login", `</api/auth/config>; rel=preload; as=fetch; crossorigin=anonymous`},
		{"/s/" + fixture.token + "/login", `</api/auth/config>; rel=preload; as=fetch; crossorigin=anonymous`},
		{"/s/" + fixture.token + "/", `<./info>; rel=preload; as=fetch; crossorigin=anonymous`},
		{"/static/share.html", ""},
		{"/static/share-login.html", ""},
		{"/s/" + fixture.token + "/info", ""},
		{"/api/auth/config", ""},
	} {
		r := call(t, server, http.MethodGet, tc.path, nil)
		if r.Code != http.StatusOK || r.Header().Get("Cache-Control") != "no-store" || r.Header().Get("Link") != tc.link {
			t.Errorf("%s = %d, Cache-Control %q, Link %q", tc.path, r.Code, r.Header().Get("Cache-Control"), r.Header().Get("Link"))
		}
	}
}

// ---------------------------------------------------------------------------
// R04：固定 version／commit 只變 lazy chunk → revision 改變
// ---------------------------------------------------------------------------

func TestRevisionChangesWithNestedLazyChunkR04(t *testing.T) {
	fixture := newFrontendFixture(t)
	before, err := ComputeClientBuild(fixture.root, "1.2.3", "abc", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	lazyDeep := filepath.Join(fixture.root, "vue", "assets", "lazy-deep-8e3p.js")
	if err := os.WriteFile(lazyDeep, []byte("export const lazyDeep = 2;"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := ComputeClientBuild(fixture.root, "1.2.3", "abc", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	if before.Revision == after.Revision {
		t.Fatal("changing a nested lazy chunk must change the revision")
	}

	// The live responses carry a 64-hex revision and no placeholder residue.
	server := fixture.server(strings.Join(frontendFixturePages, ","))
	version := call(t, server, http.MethodGet, "/api/app-version", nil)
	payload := map[string]any{}
	if err := json.Unmarshal(version.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	revision, _ := payload["revision"].(string)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(revision) {
		t.Fatalf("revision = %q, want 64 hex digits", revision)
	}
	for _, target := range []string{"/", "/workspace", "/admin", "/s/" + fixture.token + "/"} {
		cookies := map[string]string{}
		if target == "/workspace" {
			cookies = fixture.cookie()
		}
		body := call(t, server, http.MethodGet, target, cookies).Body.String()
		for _, placeholder := range []string{versionPlaceholder, revisionPlaceholder} {
			if strings.Contains(body, placeholder) {
				t.Fatalf("%s still contains %s: %s", target, placeholder, body)
			}
		}
	}
	workspace := call(t, server, http.MethodGet, "/workspace", fixture.cookie()).Body.String()
	if !strings.Contains(workspace, "v9.9.9") {
		t.Fatalf("workspace lost __VIDORA_VERSION__ replacement: %s", workspace)
	}
}

// ---------------------------------------------------------------------------
// R05：遍歷順序穩定、歷史 chunk 清理不改變當版身分
// ---------------------------------------------------------------------------

func TestRevisionStableAcrossWalkOrderAndHistoryCleanupR05(t *testing.T) {
	t.Setenv("VIDORA_FRONTEND_PAGES", "")
	forward := t.TempDir()
	reverse := t.TempDir()
	files := fixtureFiles()
	writeFixture(t, forward, files, false)
	writeFixture(t, reverse, files, true)

	a, err := ComputeClientBuild(forward, "1.2.3", "abc", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	b, err := ComputeClientBuild(reverse, "1.2.3", "abc", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	if a.Revision != b.Revision {
		t.Fatalf("traversal order changed the revision: %q vs %q", a.Revision, b.Revision)
	}

	// A hashed chunk left behind by an older build is not part of the current
	// version's identity; cleaning it up must not report a new frontend.
	history := filepath.Join(forward, "vue", "assets", "lazy-deep-01d0.js")
	if err := os.WriteFile(history, []byte("export const stale = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	withHistory, err := ComputeClientBuild(forward, "1.2.3", "abc", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	if err := os.Remove(history); err != nil {
		t.Fatal(err)
	}
	cleaned, err := ComputeClientBuild(forward, "1.2.3", "abc", "home")
	if err != nil {
		t.Fatalf("ComputeClientBuild: %v", err)
	}
	if withHistory.Revision != cleaned.Revision || cleaned.Revision != a.Revision {
		t.Fatalf("historical chunk changed the identity: %q %q %q",
			a.Revision, withHistory.Revision, cleaned.Revision)
	}
}

// ---------------------------------------------------------------------------
// R07：/api/app-version 欄位、格式、no-store
// ---------------------------------------------------------------------------

func TestAppVersionContractUnchangedR07(t *testing.T) {
	fixture := newFrontendFixture(t)
	legacy := fixture.server("")
	vue := fixture.server(strings.Join(frontendFixturePages, ","))

	var shapes []map[string]any
	for label, server := range map[string]*Server{"legacy": legacy, "vue": vue} {
		recorder := call(t, server, http.MethodGet, "/api/app-version", nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d", label, recorder.Code)
		}
		if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s cache-control = %q", label, got)
		}
		if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("%s content-type = %q", label, got)
		}
		payload := map[string]any{}
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s decode: %v", label, err)
		}
		if len(payload) != 3 {
			t.Fatalf("%s payload = %v", label, payload)
		}
		if payload["version"] != "9.9.9" || payload["build_commit"] != "abc" {
			t.Fatalf("%s payload = %v", label, payload)
		}
		shapes = append(shapes, payload)
	}
	if len(shapes[0]) != len(shapes[1]) {
		t.Fatalf("payload shapes differ: %v vs %v", shapes[0], shapes[1])
	}
}

// ---------------------------------------------------------------------------
// R08：只改頁面選擇設定並重啟 → 新回應選對引擎
// ---------------------------------------------------------------------------

func TestPageSwitchRestartSelectsEngineR08(t *testing.T) {
	fixture := newFrontendFixture(t)

	before := fixture.server("")
	first := call(t, before, http.MethodGet, "/", nil).Body.String()
	if !strings.Contains(first, `data-engine="legacy"`) {
		t.Fatalf("first boot serves the wrong engine: %s", first)
	}

	// The same artifacts, a new process: only VIDORA_FRONTEND_PAGES changed.
	after := fixture.server("home")
	second := call(t, after, http.MethodGet, "/", nil).Body.String()
	if !strings.Contains(second, `data-engine="vue"`) {
		t.Fatalf("second boot serves the wrong engine: %s", second)
	}
	// The revision moves with the setting, so the version notice can tell the
	// switch apart without any client-visible flag.
	if before.build.Revision == after.build.Revision {
		t.Fatal("the page switch must be visible in the revision")
	}
}

// ---------------------------------------------------------------------------
// X05 預防：shell 內資源 URL 必須是 /static/vue/ 絕對前綴
// ---------------------------------------------------------------------------

func TestVueShellsUseAbsoluteAssetURLsX05(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server(strings.Join(frontendFixturePages, ","))

	urlPattern := regexp.MustCompile(`(?i)(?:src|href)="([^"]+)"`)
	for _, target := range []string{"/workspace", "/s/" + fixture.token + "/"} {
		cookies := map[string]string{}
		if target == "/workspace" {
			cookies = fixture.cookie()
		}
		recorder := call(t, server, http.MethodGet, target, cookies)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d", target, recorder.Code)
		}
		body := recorder.Body.String()
		matches := urlPattern.FindAllStringSubmatch(body, -1)
		if len(matches) == 0 {
			t.Fatalf("%s shell has no asset URLs: %s", target, body)
		}
		for _, match := range matches {
			url := match[1]
			if !strings.HasPrefix(url, "/static/vue/") {
				t.Fatalf("%s asset URL %q must use the /static/vue/ prefix", target, url)
			}
			if strings.Contains(url, "/s/") {
				t.Fatalf("%s asset URL %q resolved against the share path", target, url)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// 單一回應只載入一套頁面控制器（X14 預防）
// ---------------------------------------------------------------------------

func TestSinglePageControllerPerResponseX14(t *testing.T) {
	t.Setenv("VIDORA_FRONTEND_PAGES", "")
	files := fixtureFiles()
	files["vue/pages/home.html"] = strings.Replace(files["vue/pages/home.html"], "</body>",
		`<script src="/static/app.js"></script></body>`, 1)
	root := t.TempDir()
	writeFixture(t, root, files, false)

	if _, err := New(Options{
		StaticDir:     root,
		FrontendPages: "home",
		Policy:        &transport.Policy{},
	}); err == nil || !strings.Contains(err.Error(), "/static/app.js") {
		t.Fatalf("a Vue shell loading a legacy page controller must fail the startup, got %v", err)
	}

	// The legacy shell keeps its own controller and stays servable as-is.
	server, err := New(Options{StaticDir: root, Policy: &transport.Policy{}})
	if err != nil {
		t.Fatalf("legacy-only startup must keep the legacy shells as they are: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	body := call(t, server, http.MethodGet, "/", nil).Body.String()
	if !strings.Contains(body, "/static/home.js") || !strings.Contains(body, `data-engine="legacy"`) {
		t.Fatalf("legacy home changed: %s", body)
	}
}

// ---------------------------------------------------------------------------
// 開關不得開公開 query 切換，且 revision 與設定一致
// ---------------------------------------------------------------------------

func TestNoQueryParameterEngineSwitch(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server("")
	for _, target := range []string{
		"/?vidora_frontend=vue",
		"/?frontend_pages=admin",
		"/workspace?__VIDORA_FRONTEND_PAGES=home",
	} {
		cookies := map[string]string{}
		if strings.HasPrefix(target, "/workspace") {
			cookies = fixture.cookie()
		}
		recorder := call(t, server, http.MethodGet, target, cookies)
		if !strings.Contains(recorder.Body.String(), `data-engine="legacy"`) {
			t.Fatalf("%s changed the engine via query: %s", target, recorder.Body.String())
		}
	}
}

func TestLocalYouTubeOnlyInSignedInWorkspace(t *testing.T) {
	fixture := newFrontendFixture(t)
	server := fixture.server("workspace")
	const local = "http://127.0.0.1:17643/v1/"
	for _, test := range []struct {
		path            string
		cookie, allowed bool
	}{
		{"/workspace", true, true}, {"/workspace", false, false}, {"/login", false, false}, {"/history", true, false}, {"/api/config", true, false},
	} {
		var headers map[string]string
		if test.cookie {
			headers = fixture.cookie()
		}
		res := call(t, server, http.MethodGet, test.path, headers)
		policy := res.Header().Get("Content-Security-Policy")
		if strings.Contains(policy, local) != test.allowed {
			t.Errorf("%s signed in=%v policy=%s", test.path, test.cookie, policy)
		}
	}
}
