package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"

	"glimmer/internal/config"
	"glimmer/internal/db"
	"glimmer/internal/httpguard"
)

type Server struct {
	cfg      *config.Config
	db       *db.DB
	sessions *sessionStore
	access   accessChecker // nil when [admin.cloudflare_access] is not configured
	// mcpAccess checks Access tokens on /mcp; nil when not configured.
	mcpAccess   accessChecker
	authLimiter *rateLimiter
	pwGate      *httpguard.PasswordGate
	reqlog      *requestLog
	// tokenLimiter throttles wrong paste-token guesses per IP. Separate from
	// authLimiter so a paste viewer cannot influence the login throttle.
	tokenLimiter *rateLimiter
	// thumbMu serialises thumbnail generation: a full image decode can cost
	// ~100 MB, so concurrent requests for uncached thumbnails must not stack.
	thumbMu sync.Mutex

	// The configured users; built on first use by users().
	usersOnce sync.Once
	userDir   *userDirectory
	// patterns lists every route registered on the mux, in order (routes()).
	patterns []string
}

func New(cfg *config.Config, database *db.DB) *Server {
	ttl := time.Duration(cfg.Admin.SessionHours) * time.Hour
	dir := newUserDirectory(cfg)
	s := &Server{
		cfg:         cfg,
		access:      newAccessChecker(accessConfigFor(cfg.Admin.CloudflareAccess, dir)),
		mcpAccess:   newAccessChecker(accessConfigFor(cfg.MCP.CloudflareAccess, dir)),
		db:          database,
		sessions:    newSessionStore(database, ttl),
		authLimiter: newRateLimiter(1 * time.Second),
		// At most NumCPU concurrent bcrypt operations, so password checks
		// cannot peg the CPU on small hardware.
		pwGate:       httpguard.NewPasswordGate(runtime.NumCPU()),
		reqlog:       newRequestLog(100),
		tokenLimiter: newRateLimiter(1 * time.Second),
		userDir:      dir,
	}
	s.usersOnce.Do(func() {}) // userDir is already built
	return s
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// SAMEORIGIN (not DENY) so the admin Pastes page can preview a paste in
		// an in-page iframe; cross-site framing is still blocked.
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// All assets are served from the same origin (CSS and JS are embedded),
		// so the app works fully offline and we can lock the origin down.
		// img-src allows data: and https: so uploaded/remote images and
		// favicons still render, and blob: so the client-side image compressor
		// (canvas) can load a selected file before upload. script-src is
		// 'self' only — all JS lives in /static/js/ files; do not add inline
		// <script> blocks or on*= attributes to templates, they will be
		// blocked. style-src keeps 'unsafe-inline' for the style="" attributes
		// throughout the templates (style injection is far lower risk than
		// script injection). object-src/base-uri are pinned to blunt
		// injection; frame-ancestors 'self' permits the same-origin paste
		// preview iframe while blocking cross-site clickjacking.
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; "+
				"img-src 'self' data: https: blob:; "+
				"style-src 'self' 'unsafe-inline'; "+
				"script-src 'self'; "+
				"object-src 'none'; "+
				"base-uri 'none'; "+
				"form-action 'self'; "+
				"frame-ancestors 'self'")
		next.ServeHTTP(w, r)
	})
}

// lowercasePath normalises the URL path to lowercase so that QR-code
// generated uppercase URLs (e.g. /BIN/TEST/TOKEN) resolve correctly. Static,
// admin and upload paths are excluded to avoid breaking file serving; keep
// these prefixes in the list if new case-sensitive routes are added.
func lowercasePath(next http.Handler) http.Handler {
	return httpguard.LowercasePath(next, "/static/", "/admin", "/uploads/")
}

// noDirFS serves files but never directory listings.
type noDirFS = httpguard.NoDirFS

// isUploadRoute matches the two upload endpoints exactly: they set their own
// (larger) body cap. A prefix match would also exempt /admin/uploads/*
// (delete, resize) from the ordinary cap.
func isUploadRoute(r *http.Request) bool {
	return r.URL.Path == "/admin/upload" || r.URL.Path == "/admin/upload-file"
}

// routes builds the mux. Every pattern goes through handle/handleH so the
// list in s.patterns is complete: the isolation tests check that every
// signed-in route has a case.
func (s *Server) routes() *http.ServeMux {
	s.patterns = nil
	mux := http.NewServeMux()

	// Static files
	staticSub, _ := fs.Sub(staticFS, "static")
	s.handleH(mux, "GET /static/", http.StripPrefix("/static/", http.FileServer(noDirFS{FS: http.FS(staticSub)})))

	// Uploaded files (public — appear in public pastes). Non-image files are
	// served as attachments to prevent same-origin XSS via HTML/SVG/JS uploads.
	// The more specific /uploads/thumb/ route wins for thumbnails.
	s.handle(mux, "GET /uploads/thumb/{filename}", s.handleThumb)
	s.handle(mux, "GET /uploads/", s.handleUploadsServe)

	// Public routes
	s.handle(mux, "GET /{$}", s.handleIndex)
	s.handle(mux, "GET /healthz", s.handleHealthz)
	// Creating a link needs a sign-in; visitors only get the readme at /.
	s.handle(mux, "POST /shorten", s.requireAuth(s.requireCSRF(s.handleShorten)))

	// Admin auth
	s.handle(mux, "GET /admin/login", s.handleLoginPage)
	s.handle(mux, "POST /admin/login", s.requireCSRF(s.handleLogin))
	s.handle(mux, "POST /admin/logout", s.requireAuth(s.requireCSRF(s.handleLogout)))

	// Admin routes (protected)
	s.handle(mux, "GET /admin", s.requireAuth(s.handleAdmin))
	s.handle(mux, "GET /admin/edit/{id}", s.requireAuth(s.handleAdminEdit))
	s.handle(mux, "POST /admin/edit/{id}", s.requireAuth(s.requireCSRF(s.handleAdminEditSave)))
	s.handle(mux, "POST /admin/delete/{id}", s.requireAuth(s.requireCSRF(s.handleAdminDelete)))
	s.handle(mux, "GET /admin/qr/{slug}", s.requireAuth(s.handleQR))

	// Pastebin admin routes (protected)
	s.handle(mux, "GET /admin/bin", s.requireAuth(s.handleAdminBin))
	s.handle(mux, "GET /admin/bin/new", s.requireAuth(s.handleAdminBinNew))
	s.handle(mux, "POST /admin/bin/new", s.requireAuth(s.requireCSRF(s.handleAdminBinCreate)))
	s.handle(mux, "GET /admin/bin/edit/{id}", s.requireAuth(s.handleAdminBinEdit))
	s.handle(mux, "POST /admin/bin/edit/{id}", s.requireAuth(s.requireCSRF(s.handleAdminBinSave)))
	s.handle(mux, "POST /admin/bin/delete/{id}", s.requireAuth(s.requireCSRF(s.handleAdminBinDelete)))
	s.handle(mux, "GET /admin/bin/qr/{name}", s.requireAuth(s.handleBinQR))
	s.handle(mux, "POST /admin/upload", s.requireAuth(s.handleUpload))
	s.handle(mux, "POST /admin/upload-file", s.requireAuth(s.handleFileUpload))
	s.handle(mux, "GET /admin/uploads", s.requireAuth(s.handleAdminUploads))
	s.handle(mux, "POST /admin/uploads/delete/{filename}", s.requireAuth(s.requireCSRF(s.handleAdminUploadDelete)))
	s.handle(mux, "POST /admin/uploads/resize/{filename}", s.requireAuth(s.handleAdminUploadResize))
	s.handle(mux, "GET /admin/log", s.requireAuth(s.requireOwner(s.handleAdminLog)))

	if s.cfg.MCP.Enabled {
		s.handle(mux, "POST /mcp", s.handleMCP)
		s.handle(mux, "GET /mcp", s.handleMCPMethodNotAllowed)
		s.handle(mux, "DELETE /mcp", s.handleMCPMethodNotAllowed)
	}

	// REST link API for agents and other applications. Registered only when at
	// least one key can authenticate (the [mcp] api_key or an [[api.keys]]
	// entry), so a server without keys never exposes it; visitors who don't
	// know the routes get a 404 like any other unknown path.
	if s.apiEnabled() {
		s.handle(mux, "POST /api/links", s.apiCreateLink)
		s.handle(mux, "GET /api/links", s.apiListLinks)
		s.handle(mux, "GET /api/links/{slug}", s.apiGetLink)
		s.handle(mux, "PATCH /api/links/{slug}", s.apiUpdateLink)
		s.handle(mux, "DELETE /api/links/{slug}", s.apiDeleteLink)
	}

	// Pastebin public routes (before catch-all)
	s.handle(mux, "GET /bin/{name}", s.handleBinView)
	s.handle(mux, "GET /bin/{name}/{token}", s.handleBinView)

	// Redirect catch-all (must be last)
	s.handle(mux, "GET /{slug}", s.handleRedirect)

	return mux
}

func (s *Server) handle(mux *http.ServeMux, pattern string, h http.HandlerFunc) {
	s.patterns = append(s.patterns, pattern)
	mux.HandleFunc(pattern, h)
}

func (s *Server) handleH(mux *http.ServeMux, pattern string, h http.Handler) {
	s.patterns = append(s.patterns, pattern)
	mux.Handle(pattern, h)
}

func (s *Server) Start() error {
	initTemplates()
	s.backfillPasteSummaries()

	// Ensure upload directory exists
	if err := os.MkdirAll(s.cfg.Upload.Dir, 0755); err != nil {
		return fmt.Errorf("creating upload directory: %w", err)
	}

	mux := s.routes()

	// Empty host = all interfaces. Behind a reverse proxy set server.host to
	// 127.0.0.1 so the app (and its trust in X-Forwarded-For) is only
	// reachable through the proxy.
	addr := net.JoinHostPort(s.cfg.Server.Host, strconv.Itoa(s.cfg.Server.Port))

	// Middleware chain (outermost first):
	//   limitConcurrency — cap in-flight requests (memory/CPU guard)
	//   limitBody        — cap body size for non-upload POSTs
	//   lowercasePath    — normalise case for QR URLs
	//   securityHeaders  — CSP + hardening headers
	//   logRequests      — in-RAM request log
	//   crossOriginGuard — reject cross-origin state-changing browser requests
	const maxBodyBytes = 1 << 20 // 1 MB for ordinary requests
	handler := httpguard.LimitConcurrency(s.cfg.Server.MaxConcurrent,
		httpguard.LimitBody(maxBodyBytes, isUploadRoute,
			lowercasePath(securityHeaders(
				s.logRequests(
					crossOriginGuard(s.cfg.Server.BaseURL, mux))))))

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadTimeout:       s.cfg.Server.ReadTimeoutDuration(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      s.cfg.Server.WriteTimeoutDuration(),
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16, // 64 KB
	}

	log.Printf("Starting server on %s (base URL: %s)", addr, s.cfg.Server.BaseURL)

	// Graceful shutdown: on SIGINT/SIGTERM stop accepting connections, let
	// in-flight requests drain (bounded), then return so deferred cleanup
	// (e.g. closing the SQLite DB) runs instead of being killed mid-write.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Printf("Shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return nil
	}
}
