package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"glimmer/internal/cfaccess"
	"glimmer/internal/config"
	"glimmer/internal/db"

	"golang.org/x/crypto/bcrypt"
)

// fakeAccessEmails stands in for the Access verifier: each token value is
// one verified email; anything else fails verification.
type fakeAccessEmails map[string]string

func (f fakeAccessEmails) Email(r *http.Request) (string, error) {
	if e, ok := f[r.Header.Get(cfaccess.Header)]; ok {
		return e, nil
	}
	return "", errors.New("bad token")
}

var signInTokens = fakeAccessEmails{
	"tok-a":       isoEmailA,
	"tok-a-upper": strings.ToUpper(isoEmailA),
	"tok-b":       isoEmailB,
	"tok-x":       "stranger@example.com",
}

// whoAmI runs requireAuth and reports the user the handler saw (nil if it
// did not run) and the response.
func whoAmI(s *Server, req *http.Request) (*user, *httptest.ResponseRecorder) {
	var got *user
	rec := httptest.NewRecorder()
	s.requireAuth(func(w http.ResponseWriter, r *http.Request) { got = userFrom(r) })(rec, req)
	return got, rec
}

func accessReq(token string, cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest("GET", "/admin", nil)
	if token != "" {
		req.Header.Set(cfaccess.Header, token)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func TestSignInMapping(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	s := webTestServer(t, func(cfg *config.Config) {
		usersConfig(cfg)
		cfg.Admin.PasswordHash = string(hash)
	})
	s.access = signInTokens
	s.mcpAccess = signInTokens

	t.Run("access email picks the user", func(t *testing.T) {
		for token, want := range map[string]string{"tok-a": db.OwnerKey, "tok-a-upper": db.OwnerKey, "tok-b": "shu"} {
			u, rec := whoAmI(s, accessReq(token, nil))
			if u == nil || u.Key != want {
				t.Fatalf("%s: got %+v, want %s", token, u, want)
			}
			// The new session cookie is that user's.
			var c *http.Cookie
			for _, ck := range rec.Result().Cookies() {
				if ck.Name == "session" {
					c = ck
				}
			}
			if c == nil {
				t.Fatalf("%s: no session cookie", token)
			}
			if su := s.sessionUser(accessReq("", c)); su == nil || su.Key != want {
				t.Fatalf("%s: session is %+v", token, su)
			}
		}
	})

	t.Run("unknown email refused", func(t *testing.T) {
		if u, rec := whoAmI(s, accessReq("tok-x", nil)); u != nil || rec.Code != http.StatusSeeOther {
			t.Fatalf("stranger let in: %+v %d", u, rec.Code)
		}
		// ...even when the browser still holds the owner's session.
		owner := &http.Cookie{Name: "session", Value: mustSession(t, s, db.OwnerKey)}
		if u, _ := whoAmI(s, accessReq("tok-x", owner)); u != nil {
			t.Fatalf("stranger rode the owner's session: %+v", u)
		}
		// And the login page does not sign them in.
		rec := httptest.NewRecorder()
		s.handleLoginPage(rec, accessReq("tok-x", nil))
		for _, c := range rec.Result().Cookies() {
			if c.Name == "session" {
				t.Fatal("login page gave a stranger a session")
			}
		}
	})

	t.Run("changed access identity replaces the session", func(t *testing.T) {
		owner := &http.Cookie{Name: "session", Value: mustSession(t, s, db.OwnerKey)}
		if u, _ := whoAmI(s, accessReq("tok-b", owner)); u == nil || u.Key != "shu" {
			t.Fatalf("B's Access identity with A's cookie acted as %+v", u)
		}
		// An unverifiable token falls back to the session.
		if u, _ := whoAmI(s, accessReq("forged", owner)); u == nil || u.Key != db.OwnerKey {
			t.Fatalf("forged token with A's cookie: %+v", u)
		}
	})

	t.Run("password is the owner", func(t *testing.T) {
		form := url.Values{"username": {"admin"}, "password": {"pw"}}
		req := httptest.NewRequest("POST", "/admin/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.handleLogin(rec, req)
		var c *http.Cookie
		for _, ck := range rec.Result().Cookies() {
			if ck.Name == "session" {
				c = ck
			}
		}
		if c == nil {
			t.Fatalf("no session: %d", rec.Code)
		}
		if u := s.sessionUser(accessReq("", c)); u == nil || !u.Owner || u.Key != db.OwnerKey {
			t.Fatalf("password session is %+v", u)
		}
	})

	mcp := func(t *testing.T, setup func(*http.Request)) *user {
		t.Helper()
		req := httptest.NewRequest("POST", "/mcp", nil)
		setup(req)
		if u := s.mcpAPIKeyAuth(req); u != nil {
			return u
		}
		if u := s.mcpAccessAuth(req); u != nil {
			return u
		}
		if ok, _ := s.mcpBasicAuth(req); ok {
			return s.users().owner()
		}
		return nil
	}
	t.Run("mcp principals", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(*http.Request)
			want  string // "" = refused
		}{
			{"shared key", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+isoSharedKey) }, db.OwnerKey},
			{"shared key in X-API-Key", func(r *http.Request) { r.Header.Set("X-API-Key", isoSharedKey) }, db.OwnerKey},
			{"personal key", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+isoKeyB) }, "shu"},
			{"personal key in X-API-Key", func(r *http.Request) { r.Header.Set("X-API-Key", isoKeyB) }, "shu"},
			{"app key is not an MCP key", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+isoSolisKey) }, ""},
			{"access A", func(r *http.Request) { r.Header.Set(cfaccess.Header, "tok-a") }, db.OwnerKey},
			{"access B", func(r *http.Request) { r.Header.Set(cfaccess.Header, "tok-b") }, "shu"},
			{"access stranger", func(r *http.Request) { r.Header.Set(cfaccess.Header, "tok-x") }, ""},
			{"basic auth", func(r *http.Request) { r.SetBasicAuth("admin", "pw") }, db.OwnerKey},
			{"wrong basic auth", func(r *http.Request) { r.SetBasicAuth("admin", "nope") }, ""},
		}
		for _, c := range cases {
			u := mcp(t, c.setup)
			got := ""
			if u != nil {
				got = u.Key
			}
			if got != c.want {
				t.Errorf("%s: got %q, want %q", c.name, got, c.want)
			}
		}
	})

	t.Run("mcp stranger gets 401", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set(cfaccess.Header, "tok-x")
		rec := httptest.NewRecorder()
		s.handleMCP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})
}

func mustSession(t *testing.T, s *Server, key string) string {
	t.Helper()
	token, err := s.sessions.Create(key)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// Without [[users]] nothing changes: every email Access lets through, the
// password and the MCP key are the one (owner) user.
func TestNoUsersSectionIsSingleUser(t *testing.T) {
	s := webTestServer(t, nil)
	s.access = signInTokens
	for _, token := range []string{"tok-a", "tok-b", "tok-x"} {
		if u, _ := whoAmI(s, accessReq(token, nil)); u == nil || !u.Owner || u.Key != db.OwnerKey {
			t.Fatalf("%s: got %+v", token, u)
		}
	}
	if u := s.users().owner(); u.Name != "admin" {
		t.Fatalf("owner name should default to the admin username, got %q", u.Name)
	}
}

// A session whose user was removed from [[users]] signs nobody in, and a
// session stored before users existed is the owner's.
func TestSessionUserMustStillExist(t *testing.T) {
	s := webTestServer(t, usersConfig)
	gone := &http.Cookie{Name: "session", Value: mustSession(t, s, "someone-removed")}
	if u, _ := whoAmI(s, accessReq("", gone)); u != nil {
		t.Fatalf("removed user still signed in: %+v", u)
	}
	legacy := &http.Cookie{Name: "session", Value: mustSession(t, s, db.OwnerKey)}
	if u, _ := whoAmI(s, accessReq("", legacy)); u == nil || !u.Owner {
		t.Fatalf("owner session: %+v", u)
	}
}

// With [[users]] and an Access section without emails, the users' emails
// become the allowlist; with emails set they stay an extra gate.
func TestAccessAllowlistFromUsers(t *testing.T) {
	cfg := &config.Config{}
	usersConfig(cfg)
	dir := newUserDirectory(cfg)
	base := cfaccess.Config{TeamDomain: "t.cloudflareaccess.com", AUD: "aud"}
	if got := accessConfigFor(base, dir); len(got.Emails) != 2 || !got.Enabled() {
		t.Fatalf("emails from users: %+v", got)
	}
	gate := base
	gate.Emails = []string{isoEmailA}
	if got := accessConfigFor(gate, dir); len(got.Emails) != 1 || got.Emails[0] != isoEmailA {
		t.Fatalf("configured emails must stay the gate: %+v", got)
	}
	if got := accessConfigFor(base, newUserDirectory(&config.Config{})); got.Enabled() {
		t.Fatal("without users an empty email list still disables Access sign-in")
	}
}

// Owner-only chrome: B's pages do not link to the request log.
func TestOwnerOnlyChrome(t *testing.T) {
	w := newIsoWorld(t)
	a := w.do("GET", "/admin/bin", w.cookieA, nil).Body.String()
	b := w.do("GET", "/admin/bin", w.cookieB, nil).Body.String()
	if !strings.Contains(a, `href="/admin/log"`) || strings.Contains(b, `href="/admin/log"`) {
		t.Fatal("the Log link must show for the owner only")
	}
	if !strings.Contains(a, "Signed in as <strong>Lucio</strong>") || !strings.Contains(b, "Signed in as <strong>Shu</strong>") {
		t.Fatal("sidebar does not say who is signed in")
	}
	// The browser-side link history is keyed per user.
	if !strings.Contains(w.do("GET", "/", w.cookieB, nil).Body.String(), `<meta name="glimmer-user" content="shu">`) {
		t.Fatal("B's home page does not name her history key")
	}
}
