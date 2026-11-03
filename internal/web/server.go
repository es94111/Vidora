// Package web serves the Vidora HTTP surface.
//
// The skeleton mirrors the observable behaviour of vidora/server.py for the
// endpoints it owns: /healthz, the HTML shells and /static/*. Every other path
// answers the same JSON error envelope the Python server uses, so a browser or
// test cannot tell the two backends apart for these routes.
package web

import (
	"bytes"
	"crypto/rand"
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
	"strings"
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
	"github.com/es94111/vidora/internal/pricing"
	"github.com/es94111/vidora/internal/quality"
	"github.com/es94111/vidora/internal/search"
	"github.com/es94111/vidora/internal/share"
	"github.com/es94111/vidora/internal/store"
	"github.com/es94111/vidora/internal/transport"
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
	// Version replaces __VIDORA_VERSION__ inside index.html.
	Version string
	// Revision replaces __VIDORA_APP_REVISION__ inside every HTML shell. When
	// empty it is derived from the static assets, like client_build().
	Revision string
	// BuildCommit is reported by /api/app-version and folded into Revision.
	BuildCommit string
	// DB is optional; when nil /healthz reports the database as disabled.
	DB *sql.DB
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
	// Environment is the deployment's settings map, which resolves the AI
	// provider when no managed service is configured. Nil reads os.Environ.
	Environment map[string]string
	// Logger receives request logs. A discard logger is used when nil.
	Logger *slog.Logger
}

// Server owns the routes and shared dependencies of the HTTP surface.
type Server struct {
	staticDir              string
	version                string
	revision               string
	build                  ClientBuild
	db                     *sql.DB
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
	usage                  *usage.Service
	uploads                *media.UploadRegistry
	importGuardOverride    *downloader.Guard
	environment            map[string]string
	aiAvailable            bool
	visionAvailable        bool
	transcriptionAvailable bool
	dataDir                string
	logger                 *slog.Logger
	mux                    *http.ServeMux
	handler                http.Handler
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

	server := &Server{
		staticDir:              resolved,
		version:                strings.TrimSpace(options.Version),
		revision:               strings.TrimSpace(options.Revision),
		db:                     options.DB,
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
		usage:                  options.Usage,
		uploads:                options.Uploads,
		importGuardOverride:    options.ImportGuard,
		environment:            options.Environment,
		aiAvailable:            options.AIAvailable,
		visionAvailable:        options.VisionAvailable,
		transcriptionAvailable: options.TranscriptionAvailable,
		dataDir:                options.DataDir,
		logger:                 logger,
		mux:                    http.NewServeMux(),
	}
	if server.version == "" {
		server.version = version.Version
	}
	build, err := ComputeClientBuild(resolved, server.version, strings.TrimSpace(options.BuildCommit))
	if err != nil {
		return nil, err
	}
	if server.revision == "" {
		server.revision = build.Revision
	}
	build.Revision = server.revision
	server.build = build
	server.registerJobs()
	server.routes()
	server.handler = server.withMiddleware(server.withTransport(server.withSecurityHeaders(server.mux)))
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
	s.get("/api/app-version", s.appVersion)
	s.get("/{$}", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, "home.html") })
	s.get("/workspace", s.workspacePage)
	s.get("/workspace/", s.workspacePage)
	s.get("/history", s.historyPage)
	s.get("/history/", s.historyPage)
	s.get("/login", s.loginPage)
	s.get("/login/", s.loginPage)
	s.get("/admin", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, "admin.html") })
	s.get("/admin/", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, "admin.html") })
	s.mux.HandleFunc("/api/admin/", s.adminAPI)
	s.mux.HandleFunc("/api/admin", s.adminAPI)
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
	s.servePage(w, r, "index.html")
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
	s.servePage(w, r, "history.html")
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	session, err := s.sessionOf(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	if !s.authEnabled() || session != nil {
		redirect(w, "/workspace")
		return
	}
	requestDeviceHints(w)
	s.servePage(w, r, "login.html")
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request, name string) {
	s.serveFile(w, r, filepath.Join(s.staticDir, name))
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	relative := strings.TrimPrefix(r.URL.Path, "/static/")
	if relative == "" {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	// path.Clean drops "." / ".." segments before they can reach the file system.
	clean := path.Clean("/" + relative)
	if clean == "/" {
		s.writeError(w, http.StatusNotFound, MessageStaticNotFound)
		return
	}
	// The two HTML shells carry the same access rules as their canonical paths.
	switch clean {
	case "/index.html":
		s.workspacePage(w, r)
		return
	case "/login.html":
		redirect(w, "/login")
		return
	}
	s.serveFile(w, r, filepath.Join(s.staticDir, filepath.FromSlash(strings.TrimPrefix(clean, "/"))))
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, candidate string) {
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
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
	body, err := os.ReadFile(resolved)
	if err != nil {
		s.logger.Error("讀取靜態檔案失敗", "path", resolved, "error", err)
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}

	extension := strings.ToLower(filepath.Ext(resolved))
	if extension == ".html" {
		body = bytes.ReplaceAll(body, []byte(revisionPlaceholder), []byte(s.revision))
		if info.Name() == "index.html" {
			body = bytes.ReplaceAll(body, []byte(versionPlaceholder), []byte(s.version))
		}
	}

	contentType := mime.TypeByExtension(extension)
	if contentType == "" {
		contentType = http.DetectContentType(body)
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
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.Header().Set("Cache-Control", cacheControl)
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

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			recovered := recover()
			if recovered != nil {
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				errorID := newErrorID()
				s.logger.Error("請求處理發生未預期錯誤",
					"method", r.Method,
					"path", r.URL.Path,
					"error_id", errorID,
					"panic", fmt.Sprint(recovered),
					"stack", string(debug.Stack()),
				)
				if !recorder.wroteHeader {
					writeJSON(recorder, http.StatusInternalServerError, map[string]any{
						"error":    MessageInternal,
						"error_id": errorID,
					})
				}
			}
			// Log the path only: query strings can carry share tokens.
			s.logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.statusCode(),
				"bytes", recorder.bytes,
				"duration", time.Since(started).Round(time.Microsecond).String(),
			)
		}()

		// ServeMux would answer /static/../x with a 307 before the handler runs.
		// Python resolves the path and answers 404, so reject it explicitly.
		if strings.HasPrefix(r.URL.Path, "/static/") && !canonicalPath(r.URL.Path) {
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
