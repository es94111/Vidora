// Package web serves the Vidora HTTP surface.
//
// The skeleton mirrors the observable behaviour of vidora/server.py for the
// endpoints it owns: /healthz, the HTML shells and /static/*. Every other path
// answers the same JSON error envelope the Python server uses, so a browser or
// test cannot tell the two backends apart for these routes.
package web

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/es94111/vidora/internal/account"
	"github.com/es94111/vidora/internal/activity"
	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/alerts"
	"github.com/es94111/vidora/internal/archive"
	"github.com/es94111/vidora/internal/auth"
	"github.com/es94111/vidora/internal/costs"
	"github.com/es94111/vidora/internal/downloader"
	"github.com/es94111/vidora/internal/gdrive"
	"github.com/es94111/vidora/internal/geoip"
	"github.com/es94111/vidora/internal/jobs"
	"github.com/es94111/vidora/internal/media"
	"github.com/es94111/vidora/internal/megas4"
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/push"
	"github.com/es94111/vidora/internal/quality"
	"github.com/es94111/vidora/internal/readingvoice"
	"github.com/es94111/vidora/internal/resticcontrol"
	"github.com/es94111/vidora/internal/search"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
	"github.com/es94111/vidora/internal/tunnel"
	"github.com/es94111/vidora/internal/usage"
	"github.com/es94111/vidora/internal/version"
)

// Error messages kept byte-identical to vidora/server.py.
const (
	MessageNotFound         = "找不到這個路徑。"
	MessageStaticNotFound   = "找不到這個檔案。"
	MessageMethodNotAllowed = "不支援的 HTTP 方法。"
	MessageInternal         = "系統發生未預期錯誤，請稍後再試；若問題持續，請將錯誤代碼提供給管理員。"
)

// Placeholders that the release pipeline replaces inside the static shells.
const (
	versionPlaceholder  = "__VIDORA_VERSION__"
	revisionPlaceholder = "__VIDORA_APP_REVISION__"
)

// Options configures a Server.
type Options struct {
	// StaticDir is the directory holding the HTML shells and compiled assets.
	StaticDir string
	// FrontendPages is the comma-separated VIDORA_FRONTEND_PAGES selection: the
	// pages whose routes send the Vue shells instead of the legacy HTML. When
	// empty the VIDORA_FRONTEND_PAGES environment variable is read; an empty
	// selection keeps every page on the legacy shells. Unknown values fail the
	// startup.
	FrontendPages string
	// Version replaces __VIDORA_VERSION__ inside index.html.
	Version string
	// Revision replaces __VIDORA_APP_REVISION__ inside every HTML shell. When
	// empty it is derived from the static assets, like client_build().
	Revision string
	// BuildCommit is reported by /api/app-version and folded into Revision.
	BuildCommit string
	// DB is optional; when nil /healthz reports the database as disabled.
	DB *sql.DB
	// ReadinessDB optionally isolates readiness queries from the application pool.
	ReadinessDB *sql.DB
	// Policy is the canonical-origin transport policy. When nil it is read from
	// the environment, so a misconfigured deployment fails at startup.
	Policy *transport.Policy
	// LoginLimits and RateLimits are optional; nil disables that throttle.
	LoginLimits *auth.LoginLimits
	RateLimits  *auth.RateLimits
	// Sessions authenticates the admin console. When nil the console answers
	// 401, matching a deployment without Google sign-in.
	Sessions *auth.Manager
	// Admin is the management service behind /api/admin/*.
	Admin *admin.Service
	// Costs, Quality, Alerts and Pricing back the analytics and settings routes.
	Costs   *costs.Service
	Quality *quality.Service
	Alerts  *alerts.Service
	Pricing *pricing.Service
	// Backups, Shares, Search and Activity back the PR-11d admin routes. A nil
	// service answers 503 like an unwired database.
	Backups  *archive.Service
	Restic   *resticcontrol.Client
	Shares   *share.Service
	Search   *search.Service
	Activity *activity.Service
	// Jobs submits a retried processing job. Until the pipeline is ported it may
	// stay nil and the retry route only reports the queued row.
	Jobs *jobs.Service
	// Store is the owner-scoped data layer behind the application routes.
	Store *store.Store
	// Media stores the originals; Playback and Storyboards cache the derived
	// artifacts. /media/* and the playback routes need them.
	Media       media.Storage
	Playback    *media.PlaybackCache
	Storyboards *media.StoryboardCache
	// SignIn exchanges Google codes and issues session cookies.
	SignIn *auth.SignIn
	// States keeps one-time OAuth state and Turnstile nonces.
	States *auth.StateStore
	// Turnstile verifies the login challenge. Nil skips verification, which only
	// a deployment without Turnstile reaches.
	Turnstile *auth.Verifier
	// LoginActivity and GeoIP back the signed-in device and sign-in history
	// views.
	LoginActivity *account.ActivityStore
	GeoIP         *geoip.Locator
	// GDrive backs the Google Drive backup and its admin routes. Nil disables
	// them, which only a deployment without a database reaches.
	GDrive *gdrive.Service
	// MegaS4 backs the MEGA S4 storage settings and its admin routes. Nil
	// disables them, which only a deployment without a database reaches.
	MegaS4 *megas4.Service
	// Tunnel backs the Cloudflare Tunnel settings and its admin routes.
	// Nil disables them, which only a deployment without a database
	// reaches. The supervisor itself is wired in main.go, not here: the
	// web layer only reads and edits the settings the supervisor acts on.
	Tunnel *tunnel.Service
	// AIAvailable, VisionAvailable and TranscriptionAvailable describe the
	// configured providers; /api/config publishes them.
	AIAvailable            bool
	VisionAvailable        bool
	TranscriptionAvailable bool
	// DataDir holds the temporary audio sample during a transcription test and
	// the in-flight chunks of a resumable upload.
	DataDir string
	// Uploads tracks resumable chunked uploads. Nil disables the chunked
	// protocol, which only a deployment without a data directory reaches.
	Uploads *media.UploadRegistry
	// ImportGuard decides which URLs the importer may fetch. Nil builds one
	// per request, which is fine for a single-process deployment.
	ImportGuard *downloader.Guard
	// Usage records every AI request: quota, cost and the activity row. Nil
	// skips accounting, which only a deployment without a database reaches.
	Usage *usage.Service
	// Push tells the owner's iPhones that a transcription finished. Nil means
	// APNs is not configured: /api/config reports push_available=false and the
	// app never registers.
	Push *push.Notifier
	// Environment is the deployment's settings map, which resolves the AI
	// provider when no managed service is configured. Nil reads os.Environ.
	Environment map[string]string
	// Logger receives request logs. A discard logger is used when nil.
	Logger *slog.Logger
}

// Server owns the routes and shared dependencies of the HTTP surface.
type Server struct {
	staticDir              string
	frontend               frontendPages
	version                string
	revision               string
	build                  ClientBuild
	db                     *sql.DB
	readinessDB            *sql.DB
	policy                 transport.Policy
	loginLimits            *auth.LoginLimits
	rateLimits             *auth.RateLimits
	sessions               *auth.Manager
	admin                  *admin.Service
	costs                  *costs.Service
	quality                *quality.Service
	alerts                 *alerts.Service
	pricing                *pricing.Service
	backups                *archive.Service
	restic                 *resticcontrol.Client
	shares                 *share.Service
	search                 *search.Service
	activity               *activity.Service
	jobs                   *jobs.Service
	store                  *store.Store
	storage                media.Storage
	playback               *media.PlaybackCache
	storyboards            *media.StoryboardCache
	signIn                 *auth.SignIn
	states                 *auth.StateStore
	turnstile              *auth.Verifier
	loginActivity          *account.ActivityStore
	geoip                  *geoip.Locator
	gdrive                 *gdrive.Service
	megas4                 *megas4.Service
	tunnel                 *tunnel.Service
	usage                  *usage.Service
	push                   *push.Notifier
	pushPending            sync.WaitGroup
	uploads                *media.UploadRegistry
	importGuardOverride    *downloader.Guard
	environment            map[string]string
	readingSpeech          readingSpeechProvider
	aiAvailable            bool
	visionAvailable        bool
	transcriptionAvailable bool
	dataDir                string
	logger                 *slog.Logger
	mux                    *http.ServeMux
	handler                http.Handler
	assetMu                sync.Mutex
	assets                 map[string]*cachedAsset
	clientEventsMu         sync.Mutex
	clientEvents           map[string][]time.Time
	immutableAssets        map[string]struct{}
	apiAccess              *apiAccess

	askPromptLearningActive atomic.Bool
	readingSpeechActive     atomic.Bool
	pendingDeletionsActive  atomic.Bool
}

// New validates the options and builds the router.
func New(options Options) (*Server, error) {
	root, err := filepath.Abs(options.StaticDir)
	if err != nil {
		return nil, fmt.Errorf("無法解析靜態檔案目錄 %q：%w", options.StaticDir, err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("找不到靜態檔案目錄 %q：%w", root, err)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("靜態檔案路徑 %q 不是目錄", resolved)
	}

	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	frontendSetting := strings.TrimSpace(options.FrontendPages)
	if frontendSetting == "" {
		frontendSetting = strings.TrimSpace(os.Getenv("VIDORA_FRONTEND_PAGES"))
	}
	frontend, err := parseFrontendPages(frontendSetting)
	if err != nil {
		return nil, err
	}

	policy := transport.Policy{}
	if options.Policy != nil {
		policy = *options.Policy
	} else {
		loaded, err := transport.FromEnv()
		if err != nil {
			return nil, err
		}
		policy = loaded
	}

	getenv := os.Getenv
	if options.Environment != nil {
		getenv = func(name string) string { return options.Environment[name] }
	}
	server := &Server{
		staticDir:              resolved,
		frontend:               frontend,
		version:                strings.TrimSpace(options.Version),
		revision:               strings.TrimSpace(options.Revision),
		db:                     options.DB,
		readinessDB:            options.ReadinessDB,
		policy:                 policy,
		loginLimits:            options.LoginLimits,
		rateLimits:             options.RateLimits,
		sessions:               options.Sessions,
		admin:                  options.Admin,
		costs:                  options.Costs,
		quality:                options.Quality,
		alerts:                 options.Alerts,
		pricing:                options.Pricing,
		backups:                options.Backups,
		restic:                 options.Restic,
		shares:                 options.Shares,
		search:                 options.Search,
		activity:               options.Activity,
		jobs:                   options.Jobs,
		store:                  options.Store,
		storage:                options.Media,
		playback:               options.Playback,
		storyboards:            options.Storyboards,
		signIn:                 options.SignIn,
		states:                 options.States,
		turnstile:              options.Turnstile,
		loginActivity:          options.LoginActivity,
		geoip:                  options.GeoIP,
		gdrive:                 options.GDrive,
		megas4:                 options.MegaS4,
		tunnel:                 options.Tunnel,
		usage:                  options.Usage,
		push:                   options.Push,
		uploads:                options.Uploads,
		importGuardOverride:    options.ImportGuard,
		environment:            options.Environment,
		readingSpeech:          readingvoice.New(getenv, options.Admin),
		aiAvailable:            options.AIAvailable,
		visionAvailable:        options.VisionAvailable,
		transcriptionAvailable: options.TranscriptionAvailable,
		dataDir:                options.DataDir,
		logger:                 logger,
		mux:                    http.NewServeMux(),
		assets:                 map[string]*cachedAsset{},
		apiAccess:              newAPIAccess(),
	}
	server.SetReadingSpeechActive(true)
	if server.version == "" {
		server.version = version.Version
	}
	build, vueFiles, err := computeClientBuild(resolved, server.version, strings.TrimSpace(options.BuildCommit), frontend.keys())
	if err != nil {
		return nil, err
	}
	if server.revision == "" {
		server.revision = build.Revision
	}
	build.Revision = server.revision
	server.build = build
	server.immutableAssets = immutableVueAssets(resolved, vueFiles)
	// Before the first response: selected pages need their complete Vue
	// artifact set, or the candidate must not boot at all.
	if err := checkVueArtifacts(resolved, frontend); err != nil {
		return nil, err
	}
	server.registerJobs()
	server.routes()
	// 拒收回應直接寫出、不會經過內層標頭 middleware，因此拒收路徑必須自己
	// 套用安全性標頭（setSecurityHeaders）；內層正常回應仍由 withSecurityHeaders
	// 覆蓋（它需要 withTransport 塞進 context 的 requestInfo）。
	server.handler = server.withMiddleware(server.withTransport(server.withSecurityHeaders(server.withUserActivity(server.mux))))
	return server, nil
}

// Handler returns the fully wrapped HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler }

// Close releases resources owned by the server.
func (s *Server) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Server) routes() {
	s.get("/healthz", s.healthz)
	s.get("/readyz", s.readyz)
	s.get("/api/app-version", s.appVersion)
	s.get("/openapi.yaml", s.openAPIDoc)
	s.get("/{$}", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, pageHome) })
	s.get("/workspace", s.workspacePage)
	s.get("/workspace/", s.workspacePage)
	s.get("/history", s.historyPage)
	s.get("/history/", s.historyPage)
	s.get("/login", s.loginPage)
	s.get("/login/", s.loginPage)
	s.get("/admin", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, pageAdmin) })
	s.get("/admin/", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, pageAdmin) })
	s.mux.HandleFunc("/api/admin/", s.adminAPI)
	s.mux.HandleFunc("/api/admin", s.adminAPI)
	s.get("/api/ask-prompt-reviews", s.askPromptReviewList)
	s.get("/api/ask-prompt-reviews/{round_id}", s.askPromptReviewDetail)
	s.mux.HandleFunc("PUT /api/ask-prompt-reviews/{round_id}/votes/{case_id}", s.askPromptReviewVote)
	s.mux.HandleFunc("GET /api/audio-backgrounds", s.apiAudioBackgrounds)
	s.mux.HandleFunc("HEAD /api/audio-backgrounds", s.apiAudioBackgrounds)
	s.mux.HandleFunc("POST /api/audio-backgrounds", s.apiAudioBackgrounds)
	s.mux.HandleFunc("GET /api/audio-backgrounds/{id}/image", s.apiAudioBackgroundImage)
	s.mux.HandleFunc("HEAD /api/audio-backgrounds/{id}/image", s.apiAudioBackgroundImage)
	s.mux.HandleFunc("PUT /api/videos/{videoId}/audio-background", s.apiSetAudioBackground)
	s.mux.HandleFunc("GET /api/videos/{videoId}/reading/speech/generations", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("HEAD /api/videos/{videoId}/reading/speech/generations", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("POST /api/videos/{videoId}/reading/speech/generations", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("DELETE /api/videos/{videoId}/reading/speech/generations", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("GET /api/videos/{videoId}/reading/speech/generations/{generationId}", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("HEAD /api/videos/{videoId}/reading/speech/generations/{generationId}", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("GET /api/videos/{videoId}/reading/speech/generations/{generationId}/parts/{part}", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("HEAD /api/videos/{videoId}/reading/speech/generations/{generationId}/parts/{part}", s.apiSavedReadingSpeech)
	s.mux.HandleFunc("POST /api/videos/{videoId}/reading/speech/generations/{generationId}/retry", s.apiSavedReadingSpeech)
	// /api/v1: bearer-only surface for AI tools (api_v1.go). Literal patterns
	// keep the OpenAPI linkage test able to derive every route.
	s.get("/api/v1/me", s.apiV1Me)
	s.get("/api/v1/videos", s.apiV1Read)
	s.get("/api/v1/videos/{videoId}", s.apiV1Read)
	s.get("/api/v1/videos/{videoId}/chapters", s.apiV1Read)
	s.get("/api/v1/videos/{videoId}/reading", s.apiV1Read)
	s.get("/api/v1/videos/{videoId}/notes", s.apiV1Read)
	s.get("/api/v1/videos/{videoId}/subtitle-revisions", s.apiV1Read)
	s.get("/api/v1/videos/{videoId}/job", s.apiV1Read)
	s.get("/api/v1/folders", s.apiV1Read)
	s.get("/api/v1/jobs", s.apiV1Read)
	s.get("/api/v1/jobs/{jobId}", s.apiV1Read)
	s.get("/api/v1/jobs/{jobId}/logs", s.apiV1Read)
	s.get("/api/v1/languages", s.apiV1Read)
	s.mux.HandleFunc("/api/v1/admin/", s.apiV1Admin)
	s.get("/.well-known/oauth-authorization-server", s.oauthServerMetadata)
	s.get("/.well-known/oauth-protected-resource", s.oauthResourceMetadata)
	s.get("/.well-known/oauth-protected-resource/mcp", s.oauthResourceMetadataMCP)
	s.mux.HandleFunc("POST /mcp", s.mcpEndpoint)
	s.mux.HandleFunc("GET /mcp", s.mcpEndpoint)
	s.mux.HandleFunc("DELETE /mcp", s.mcpEndpoint)
	s.mux.HandleFunc("POST /oauth/register", s.oauthRegister)
	s.mux.HandleFunc("GET /oauth/authorize", s.oauthAuthorize)
	s.mux.HandleFunc("POST /oauth/authorize", s.oauthAuthorizeDecision)
	s.mux.HandleFunc("POST /oauth/token", s.oauthToken)
	s.mux.HandleFunc("POST /oauth/revoke", s.oauthRevoke)
	s.mux.HandleFunc("GET /api/user/api-tokens", s.apiTokensList)
	s.mux.HandleFunc("POST /api/user/api-tokens", s.apiTokensCreate)
	s.mux.HandleFunc("DELETE /api/user/api-tokens/{tokenId}", s.apiTokensRevoke)
	s.mux.HandleFunc("GET /api/user/activity", s.apiUserActivity)
	s.mux.HandleFunc("GET /api/user/oauth-grants", s.oauthGrantsList)
	s.mux.HandleFunc("DELETE /api/user/oauth-grants/{clientId}", s.oauthGrantsRevoke)
	s.mux.HandleFunc("/api/v1/", s.apiV1Fallback)
	// The application surface. More specific patterns (the admin console and
	// /api/app-version) win the mux precedence rules, so these catch the rest.
	s.mux.HandleFunc("/api/", s.api)
	s.mux.HandleFunc("/auth/", s.authRoutes)
	s.mux.HandleFunc("/media/", s.mediaRoutes)
	s.mux.Handle("/s/", s.shareHeaders(http.HandlerFunc(s.publicShare)))
	s.get("/static/", s.static)
	s.mux.HandleFunc("/", s.notFound)
}

// get registers a GET route plus a JSON 405 answer for every other method.
func (s *Server) get(pattern string, handler http.HandlerFunc) {
	s.mux.HandleFunc("GET "+pattern, handler)
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": MessageMethodNotAllowed})
	})
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) appVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.build)
}

// workspacePage sends a signed-out visitor to the login page and a guest to the
// share history they are allowed to use.
func (s *Server) workspacePage(w http.ResponseWriter, r *http.Request) {
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if s.authEnabled() && session == nil {
		redirect(w, "/login")
		return
	}
	if session != nil && s.store != nil && account.Role(r.Context(), s.store, session.Email) == "guest" {
		redirect(w, "/history")
		return
	}
	s.servePage(w, r, pageWorkspace)
}

func (s *Server) historyPage(w http.ResponseWriter, r *http.Request) {
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if s.authEnabled() && session == nil {
		redirect(w, "/login")
		return
	}
	s.servePage(w, r, pageHistory)
}

const loginConfigPreload = `</api/auth/config>; rel=preload; as=fetch; crossorigin=anonymous`

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	// A pending iPhone app login keeps the page even for a signed-in browser,
	// so the app can complete its own Google sign-in.
	if !s.authEnabled() || (session != nil && pendingMobileChallenge(r) == "") {
		redirect(w, "/workspace")
		return
	}
	requestDeviceHints(w)
	if s.frontend.usesVue(pageLogin) {
		w.Header().Add("Link", loginConfigPreload)
	}
	s.servePage(w, r, pageLogin)
}

// servePage sends one page's HTML shell. The VIDORA_FRONTEND_PAGES switch only
// chooses the shell source per fixed page key — legacy static/<page>.html or
// the internal Vue shell under static/vue/pages/ — so authorization, headers
// and placeholder replacement behave identically for both engines.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request, page string) {
	name, ok := pageShells[page]
	if !ok {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	base := s.staticDir
	if s.frontend.usesVue(page) {
		base = filepath.Join(s.staticDir, vueDirName, vuePagesName)
	}
	s.serveFile(w, r, filepath.Join(base, name))
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	relative := strings.TrimPrefix(r.URL.Path, "/static/")
	if relative == "" {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	// Backslashes are data in URL paths but separators on Windows file APIs;
	// fold them to "/" first so path.Clean can drop traversal segments.
	clean := cleanStaticPath(relative)
	if clean == "/" {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	// The Vue shells under /static/vue/pages/ are internal building blocks:
	// sending one here would bypass the page routes' authorization and CSP.
	if internalVueShell(clean) {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	// The HTML shells carry the same access rules and the same page engine as
	// their canonical paths.
	switch clean {
	case "/index.html":
		s.workspacePage(w, r)
		return
	case "/login.html":
		redirect(w, "/login")
		return
	}
	if page, ok := staticShellPages[clean]; ok {
		s.servePage(w, r, page)
		return
	}
	s.serveFile(w, r, filepath.Join(s.staticDir, filepath.FromSlash(strings.TrimPrefix(clean, "/"))))
}

// cleanStaticPath folds backslashes to "/" (data in URL paths but separators
// on Windows file APIs) and lets path.Clean drop "." / ".." segments before
// they can reach the file system or the literal-path routing decisions.
func cleanStaticPath(relative string) string {
	return path.Clean("/" + strings.ReplaceAll(relative, "\\", "/"))
}

// internalVueShell reports whether a /static/ path targets the Vue shells (or
// anything else) below the internal static/vue/pages/ directory. The match is
// case-insensitive so a case-folding file system cannot be used to dodge it.
func internalVueShell(clean string) bool {
	relative := strings.ToLower(strings.TrimPrefix(clean, "/"))
	internal := vueDirName + "/" + vuePagesName
	return relative == internal || strings.HasPrefix(relative, internal+"/")
}

// cachedAsset is an in-memory copy of one static file: the served body plus a
// precompressed variant. It is refreshed whenever the file's size or mtime
// changes, so an edited file still shows up on the next request.
type cachedAsset struct {
	size     int64
	modTime  time.Time
	etag     string
	etagGzip string
	body     []byte
	gzipped  []byte // nil when the type is not worth compressing
}

// loadAsset reads a static file through the in-memory cache and keeps a gzip
// variant of compressible types ready, so repeat hits avoid both the disk read
// and the per-request compression.
func (s *Server) loadAsset(resolved string, info os.FileInfo) (*cachedAsset, error) {
	s.assetMu.Lock()
	defer s.assetMu.Unlock()
	if cached, ok := s.assets[resolved]; ok &&
		cached.size == info.Size() && cached.modTime.Equal(info.ModTime()) {
		return cached, nil
	}
	body, err := os.ReadFile(resolved)
	if err != nil {
		return nil, err
	}
	extension := strings.ToLower(filepath.Ext(resolved))
	if extension == ".html" {
		body = bytes.ReplaceAll(body, []byte(revisionPlaceholder), []byte(s.revision))
		if info.Name() == "index.html" {
			body = bytes.ReplaceAll(body, []byte(versionPlaceholder), []byte(s.version))
		}
	}
	asset := &cachedAsset{
		size:    info.Size(),
		modTime: info.ModTime(),
		etag:    contentETag(body),
		body:    body,
	}
	if compressibleExtension(extension) && len(body) > 512 {
		var compressed bytes.Buffer
		writer, err := gzip.NewWriterLevel(&compressed, gzip.BestCompression)
		if err != nil {
			return nil, err
		}
		if _, err := writer.Write(body); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		asset.gzipped = compressed.Bytes()
		// Each representation carries its own ETag so a revalidation can
		// never confirm one variant with the other's fingerprint.
		asset.etagGzip = contentETag(asset.gzipped)
	}
	s.assets[resolved] = asset
	return asset, nil
}

// contentETag fingerprints a served body for If-None-Match revalidation.
func contentETag(body []byte) string {
	digest := sha256.Sum256(body)
	return `"` + hex.EncodeToString(digest[:8]) + `"`
}

// compressibleExtension lists text types gzip shrinks meaningfully; media and
// already-compressed formats stay untouched.
func compressibleExtension(extension string) bool {
	switch extension {
	case ".html", ".css", ".js", ".mjs", ".json", ".svg", ".txt", ".map",
		".xml", ".webmanifest", ".vtt", ".srt", ".ass":
		return true
	}
	return false
}

// acceptsGzip reports whether the request allows a gzip-encoded response,
// honouring explicit q=0 rejection.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, parameters, _ := strings.Cut(strings.TrimSpace(part), ";")
		token := strings.TrimSpace(name)
		if !strings.EqualFold(token, "gzip") && token != "*" {
			continue
		}
		quality := 1.0
		for _, parameter := range strings.Split(parameters, ";") {
			name, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
			if !found || !strings.EqualFold(name, "q") {
				continue
			}
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				quality = parsed
			}
		}
		return quality > 0
	}
	return false
}

// matchesETag reports whether an If-None-Match header names the selected etag
// using the weak comparison RFC 9110 prescribes for If-None-Match.
func matchesETag(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, candidate string) {
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	// A case-folding file system must not let a differently-cased request path
	// resolve to a real file: the routing decisions above match on the literal
	// path, so a case-variant alias would otherwise bypass the page-engine
	// switch and the workspace login/guest redirects.
	rel, err := filepath.Rel(s.staticDir, candidate)
	if err != nil || !hasExactCase(s.staticDir, rel) {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	if !withinRoot(s.staticDir, resolved) {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	asset, err := s.loadAsset(resolved, info)
	if err != nil {
		s.logger.Error("讀取靜態檔案失敗", "path", resolved, "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}

	extension := strings.ToLower(filepath.Ext(resolved))
	contentType := mime.TypeByExtension(extension)
	if contentType == "" {
		contentType = http.DetectContentType(asset.body)
	}
	if mediaType, params, err := mime.ParseMediaType(contentType); err == nil {
		if _, ok := params["charset"]; !ok &&
			(strings.HasPrefix(mediaType, "text/") || mediaType == "application/javascript" || mediaType == "application/json") {
			contentType = mediaType + "; charset=utf-8"
		}
	}

	cacheControl := "no-cache"
	if extension == ".html" {
		cacheControl = "no-store"
	} else if _, immutable := s.immutableAssets[filepath.ToSlash(rel)]; immutable && resolved == candidate {
		cacheControl = "public, max-age=31536000, immutable"
	}
	body := asset.body
	etag := asset.etag
	useGzip := asset.gzipped != nil && acceptsGzip(r)
	if asset.gzipped != nil {
		w.Header().Add("Vary", "Accept-Encoding")
	}
	if useGzip {
		body = asset.gzipped
		etag = asset.etagGzip
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("ETag", etag)
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		// The body is unchanged; headers alone finish the revalidation.
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, http.StatusNotFound, MessageNotFound)
}

func (s *Server) writeError(w http.ResponseWriter, status int, message string) {
	payload := map[string]any{"error": message}
	if status >= http.StatusInternalServerError {
		// Operators can correlate the client-visible id with the server log.
		payload["error_id"] = newErrorID()
	}
	if status >= http.StatusInternalServerError {
		w.Header().Set("Cache-Control", "no-store")
	}
	writeJSON(w, status, payload)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		body = []byte(`{"error":"系統發生未預期錯誤，請稍後再試；若問題持續，請將錯誤代碼提供給管理員。"}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// compressJSON gzip-compresses application/json responses when the client
// accepts gzip. The decision is made at WriteHeader, after the JSON envelope
// writer has set Content-Type; every other content type streams through
// untouched so media ranges and websocket upgrades keep their bytes.
type compressJSON struct {
	http.ResponseWriter
	acceptsGzip bool
	gzipWriter  *gzip.Writer
	wroteHeader bool
}

func (c *compressJSON) WriteHeader(status int) {
	if c.wroteHeader {
		return
	}
	c.wroteHeader = true
	mediaType, _, _ := mime.ParseMediaType(c.Header().Get("Content-Type"))
	if mediaType == "application/json" {
		c.Header().Add("Vary", "Accept-Encoding")
		if status == http.StatusOK && c.acceptsGzip && c.Header().Get("Content-Encoding") == "" {
			// The compressed length differs from writeJSON's; chunked
			// transfer sizes the response instead.
			c.Header().Del("Content-Length")
			c.Header().Set("Content-Encoding", "gzip")
			c.gzipWriter = gzip.NewWriter(c.ResponseWriter)
		}
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *compressJSON) Write(body []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	if c.gzipWriter != nil {
		if _, err := c.gzipWriter.Write(body); err != nil {
			return 0, err
		}
		return len(body), nil
	}
	return c.ResponseWriter.Write(body)
}

// Close flushes a pending gzip stream once the handler chain has returned.
func (c *compressJSON) Close() {
	if c.gzipWriter != nil {
		_ = c.gzipWriter.Close()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer, which is
// how websocket upgrades hijack the connection.
func (c *compressJSON) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		compressor := &compressJSON{ResponseWriter: w, acceptsGzip: acceptsGzip(r)}
		recorder := &statusRecorder{ResponseWriter: compressor}
		// Registered first so it runs last: the recovery below may still write
		// the JSON error envelope, which must reach the gzip stream before it
		// closes.
		defer compressor.Close()
		defer func() {
			recovered := recover()
			if recovered != nil {
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				errorID := newErrorID()
				s.logger.Error("請求處理發生未預期錯誤",
					"method", r.Method,
					"path", store.Redact(r.URL.Path),
					"error_id", errorID,
					"panic", fmt.Sprint(recovered),
					"stack", string(debug.Stack()),
				)
				if !recorder.wroteHeader {
					// 拒收回應直接寫出、不經過 withSecurityHeaders，必須自己
					// 套用安全性標頭（與 transport 拒收路徑一致）。
					setSecurityHeaders(recorder, r, s.policy.Secure(), s.streamOriginOf())
					writeJSON(recorder, http.StatusInternalServerError, map[string]any{
						"error":    MessageInternal,
						"error_id": errorID,
					})
				}
			}
			// Log the path only (query strings can carry share tokens) and
			// redacted: the /s/<token> segment is a share bearer credential.
			s.logger.Info("request",
				"method", r.Method,
				"path", store.Redact(r.URL.Path),
				"status", recorder.statusCode(),
				"bytes", recorder.bytes,
				"duration", time.Since(started).Round(time.Microsecond).String(),
			)
		}()

		// ServeMux would answer /static/../x with a 307 before the handler runs.
		// Python resolves the path and answers 404, so reject it explicitly.
		if strings.HasPrefix(r.URL.Path, "/static/") && !canonicalPath(r.URL.Path) {
			// 拒收回應直接寫出、不經過 withSecurityHeaders，必須自己套用
			// 安全性標頭（與 transport 拒收路徑一致）。
			setSecurityHeaders(recorder, r, s.policy.Secure(), s.streamOriginOf())
			writeJSON(recorder, http.StatusNotFound, map[string]any{"error": MessageStaticNotFound})
			return
		}
		next.ServeHTTP(recorder, r)
	})
}

// canonicalPath reports whether a URL path has no "." or ".." segments.
func canonicalPath(raw string) bool {
	cleaned := path.Clean(raw)
	return raw == cleaned || raw == cleaned+"/"
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) statusCode() int {
	if !r.wroteHeader {
		return http.StatusOK
	}
	return r.status
}

func (r *statusRecorder) Write(body []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	written, err := r.ResponseWriter.Write(body)
	r.bytes += written
	return written, err
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func withinRoot(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if relative == "." {
		return true
	}
	return !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && relative != ".."
}

func newErrorID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}
