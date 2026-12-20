package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net/http"
	"time"

	"glimmer/internal/cfaccess"
	"glimmer/internal/db"
	"glimmer/internal/httpguard"
)

// The generic hardening (client IP, rate limiters, cross-origin guard, body and
// concurrency caps, password gate) lives in internal/httpguard, which is shared
// verbatim with Solis. These aliases keep the server package's own names.
type (
	rateLimiter       = httpguard.RateLimiter
	globalRateLimiter = httpguard.GlobalRateLimiter
)

var (
	newRateLimiter       = httpguard.NewRateLimiter
	newGlobalRateLimiter = httpguard.NewGlobalRateLimiter
	clientIP             = httpguard.ClientIP
	crossOriginGuard     = httpguard.CrossOriginGuard
	sessionKey           = httpguard.SessionKey
)

// sessionStore persists sessions in the database so logins survive a server
// restart. It is a thin wrapper around the DB with a periodic cleanup of
// expired rows.
type sessionStore struct {
	db  *db.DB
	ttl time.Duration
}

func newSessionStore(database *db.DB, ttl time.Duration) *sessionStore {
	s := &sessionStore{db: database, ttl: ttl}
	database.CleanupSessions() // purge anything already expired at startup
	go s.cleanup()
	return s
}

func (s *sessionStore) cleanup() {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		s.db.CleanupSessions()
	}
}

// Create starts a session for the user stored under userKey.
func (s *sessionStore) Create(userKey string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	if err := s.db.CreateSession(sessionKey(token), userKey, time.Now().Add(s.ttl)); err != nil {
		return "", err
	}
	return token, nil
}

// Lookup returns the user key of a live session.
func (s *sessionStore) Lookup(token string) (string, bool) {
	key, ok, err := s.db.SessionUser(sessionKey(token))
	return key, ok && err == nil
}

func (s *sessionStore) Valid(token string) bool {
	_, ok := s.Lookup(token)
	return ok
}

func (s *sessionStore) Delete(token string) {
	s.db.DeleteSession(sessionKey(token))
}

// sessionUser returns the user of the request's session cookie, or nil. A
// session whose user has since been removed from [[users]] is no session.
func (srv *Server) sessionUser(r *http.Request) *user {
	cookie, err := r.Cookie("session")
	if err != nil {
		return nil
	}
	key, ok := srv.sessions.Lookup(cookie.Value)
	if !ok {
		return nil
	}
	return srv.users().byStoredKey(key)
}

// requireAuth lets a signed-in user through, with the user in the request
// context (userFrom), and sends everyone else to the login page.
func (srv *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := srv.authenticate(w, r)
		if u == nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		next(w, withUser(r, u))
	}
}

// authenticate works out who is making the request. A valid Cloudflare
// Access token wins over the session cookie: if the browser's Access
// identity is now someone else (a shared computer), the old session is not
// used and a session for the new identity is started. An Access email that
// no user lists signs in nobody, even if the browser holds a session. A
// request without a usable Access token falls back to the session cookie.
func (srv *Server) authenticate(w http.ResponseWriter, r *http.Request) *user {
	sess := srv.sessionUser(r)
	if au, verified := srv.accessUser(r); verified {
		if au == nil {
			return nil
		}
		if sess == au {
			return sess
		}
		if srv.startSession(w, r, au) {
			log.Printf("login ok via cloudflare access as %q from %s", au.Name, srv.clientIP(r))
			return au
		}
		return nil
	}
	return sess
}

// accessUser checks the request's Cloudflare Access token (see
// [admin.cloudflare_access]). verified is false when there is no token or it
// does not verify; then u is nil too. When the token verifies, u is the user
// that email belongs to, or nil if it belongs to nobody.
func (srv *Server) accessUser(r *http.Request) (u *user, verified bool) {
	if srv.access == nil || r.Header.Get(cfaccess.Header) == "" {
		return nil, false
	}
	email, err := srv.access.Email(r)
	if err != nil {
		log.Printf("cloudflare access sign-in refused from %s: %v", srv.clientIP(r), err)
		return nil, false
	}
	u = srv.users().byEmail(email)
	if u == nil {
		log.Printf("cloudflare access sign-in refused from %s: %s is not a Glimmer user", srv.clientIP(r), email)
	}
	return u, true
}

// accessSignIn starts a session when Cloudflare Access sent a valid token
// for an email that belongs to a user. It reports whether one was created.
func (srv *Server) accessSignIn(w http.ResponseWriter, r *http.Request) bool {
	u, verified := srv.accessUser(r)
	if !verified || u == nil {
		return false
	}
	if !srv.startSession(w, r, u) {
		return false
	}
	log.Printf("login ok via cloudflare access as %q from %s", u.Name, srv.clientIP(r))
	return true
}

// startSession creates a session for u, sets the cookie, and adds it to r so
// the rest of this request sees it.
func (srv *Server) startSession(w http.ResponseWriter, r *http.Request, u *user) bool {
	token, err := srv.sessions.Create(u.Key)
	if err != nil {
		return false
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   srv.isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   srv.cfg.Admin.SessionHours * 3600,
	})
	r.AddCookie(&http.Cookie{Name: "session", Value: token})
	return true
}

// csrfToken returns the CSRF token for this session, creating one if needed.
// Uses a separate cookie (not HttpOnly so JS can read it, but SameSite=Lax
// already blocks cross-site POSTs for most cases). The token is also embedded
// in each form and verified server-side on every state-changing POST.
func (srv *Server) csrfToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie("csrf"); err == nil && len(c.Value) == 64 {
		return c.Value
	}
	b := make([]byte, 32)
	rand.Read(b)
	token := hex.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{
		Name:     "csrf",
		Value:    token,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
		Secure:   srv.isHTTPS(r),
		MaxAge:   86400,
	})
	return token
}

func verifyCSRF(r *http.Request) bool {
	cookie, err := r.Cookie("csrf")
	// Require a full-length token: an empty cookie must never "match" an
	// empty/missing form field.
	if err != nil || len(cookie.Value) != 64 {
		return false
	}
	formToken := r.FormValue("csrf_token")
	return subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(formToken)) == 1
}

func (srv *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !verifyCSRF(r) {
			http.Error(w, "Invalid CSRF token", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// clientIP returns the client IP for rate limiting and the request log, using
// the server's proxy settings.
func (srv *Server) clientIP(r *http.Request) string {
	hops := 0
	if srv.cfg.Server.TrustProxy {
		hops = srv.cfg.Server.ProxyHops
		if hops < 1 {
			hops = 1
		}
	}
	return clientIP(r, hops)
}

// checkPassword runs a bcrypt comparison through the shared concurrency gate.
// available is false when the gate is saturated; the caller should return 503
// rather than queueing more work.
func (srv *Server) checkPassword(hash, password string) (ok bool, available bool) {
	return srv.pwGate.Check(hash, password)
}
