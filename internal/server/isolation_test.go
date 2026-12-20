package server

// Isolation between users: user B ("shu") must not be able to see, list,
// change, delete, resize or fetch by id/slug/name/filename anything that
// belongs to user A (the owner), through any signed-in route or MCP tool.
//
// TestIsolationCoversEveryRoute fails when a route is added to routes()
// without a case here (or a reason it needs none), and
// TestIsolationCoversEveryMCPTool does the same for MCP tools.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"glimmer/internal/config"
	"glimmer/internal/db"
)

const (
	isoSharedKey = "shared-mcp-key-0123456789abcdef"
	isoKeyB      = "shu-personal-key-0123456789abcdef"
	isoSolisKey  = "solis-app-key-0123456789abcdef"
	isoCSRF      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	isoEmailA    = "owner@example.com"
	isoEmailB    = "shu@example.com"
)

// isoWorld is a server with two users and data for each.
type isoWorld struct {
	s   *Server
	h   http.Handler
	dir string

	// A (the owner)
	aLink, anonLink, appLink db.Link
	aPaste                   *db.Paste
	aFile, aLegacyFile       string // recorded upload, file on disk without a row
	aFileBytes               []byte

	// B
	bLink  db.Link
	bPaste *db.Paste
	bFile  string

	cookieA, cookieB *http.Cookie
}

// usersConfig is the [[users]] list the isolation tests use.
func usersConfig(cfg *config.Config) {
	cfg.Users = []config.UserConfig{
		{ID: "lucio", Name: "Lucio", Email: isoEmailA},
		{ID: "shu", Name: "Shu", Email: isoEmailB, MCPAPIKey: isoKeyB},
	}
	cfg.MCP = config.MCPConfig{Enabled: true, APIKey: isoSharedKey}
	cfg.API.Keys = []config.APIKey{{Name: "solis", Key: isoSolisKey}}
}

func sizedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newIsoWorld(t *testing.T) *isoWorld {
	t.Helper()
	s := webTestServer(t, usersConfig)
	s.reqlog = newRequestLog(10)
	w := &isoWorld{s: s, h: s.routes(), dir: s.cfg.Upload.Dir}

	mustLink := func(sl, u, by string) db.Link {
		l, err := s.db.Create(sl, u, by)
		if err != nil {
			t.Fatal(err)
		}
		return *l
	}
	w.aLink = mustLink("alink", "https://a.example/private", db.OwnerKey)
	w.anonLink = mustLink("anonlink", "https://anon.example/x", "anonymous")
	w.appLink = mustLink("applink", "https://solis.example/s/1", "api:solis")
	w.bLink = mustLink("blink", "https://b.example/mine", "shu")

	var err error
	if w.aPaste, err = s.db.CreatePaste(db.OwnerKey, "apaste", "A secret", "A's body", "A's body", "", "text", "atoken123", false); err != nil {
		t.Fatal(err)
	}
	if w.bPaste, err = s.db.CreatePaste("shu", "bpaste", "B", "B's body", "B's body", "", "text", "", false); err != nil {
		t.Fatal(err)
	}

	w.aFile = strings.Repeat("a", 32) + ".png"
	w.aLegacyFile = strings.Repeat("c", 32) + ".png"
	w.bFile = strings.Repeat("b", 32) + ".png"
	w.aFileBytes = sizedPNG(t, 200, 150)
	for name, owner := range map[string]string{w.aFile: db.OwnerKey, w.bFile: "shu"} {
		writeUploadFile(t, s, name, w.aFileBytes)
		if err := s.db.RecordUpload(owner, name, "orig-"+name[:1]+".png"); err != nil {
			t.Fatal(err)
		}
	}
	writeUploadFile(t, s, w.aLegacyFile, w.aFileBytes) // no row: predates upload records

	w.cookieA = w.session(t, db.OwnerKey)
	w.cookieB = w.session(t, "shu")
	return w
}

func (w *isoWorld) session(t *testing.T, key string) *http.Cookie {
	t.Helper()
	token, err := w.s.sessions.Create(key)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "session", Value: token}
}

// do sends a request through the real route table as the holder of cookie.
func (w *isoWorld) do(method, target string, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		form.Set("csrf_token", isoCSRF)
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.AddCookie(&http.Cookie{Name: "csrf", Value: isoCSRF})
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	return rec
}

// upload posts a multipart file to an upload route as the holder of cookie.
func (w *isoWorld) upload(t *testing.T, target, filename string, content []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("csrf_token", isoCSRF)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(content)
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, target, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: "csrf", Value: isoCSRF})
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	return rec
}

// assertAUnchanged checks that every one of A's things is exactly as seeded.
func (w *isoWorld) assertAUnchanged(t *testing.T) {
	t.Helper()
	for _, want := range []db.Link{w.aLink, w.anonLink, w.appLink} {
		got, err := w.s.db.GetByID(db.OwnerKey, want.ID)
		if err != nil || got.Slug != want.Slug || got.URL != want.URL || got.CreatedBy != want.CreatedBy {
			t.Fatalf("A's link %q changed or vanished: %+v %v", want.Slug, got, err)
		}
	}
	p, err := w.s.db.GetPasteByID(db.OwnerKey, w.aPaste.ID)
	if err != nil || p.Name != "apaste" || p.Content != "A's body" || p.Token != "atoken123" || p.Owner != db.OwnerKey {
		t.Fatalf("A's paste changed or vanished: %+v %v", p, err)
	}
	for _, f := range []string{w.aFile, w.aLegacyFile} {
		b, err := os.ReadFile(filepath.Join(w.dir, f))
		if err != nil || !bytes.Equal(b, w.aFileBytes) {
			t.Fatalf("A's upload %s changed or vanished: %v", f, err)
		}
		if owned, _ := w.s.db.UploadOwnedBy(db.OwnerKey, f); !owned {
			t.Fatalf("A's upload %s no longer A's", f)
		}
	}
	if m, _ := w.s.db.ListUploadMeta(); m[w.aFile].OriginalName != "orig-a.png" {
		t.Fatalf("A's upload row changed: %+v", m[w.aFile])
	}
}

// aSecrets are strings that must never appear in a page or answer for B.
func (w *isoWorld) aSecrets() []string {
	return []string{
		"alink", "anonlink", "applink", "a.example/private", "anon.example", "solis.example",
		"apaste", "A secret", "A's body", "atoken123",
		w.aFile, w.aLegacyFile, "orig-a.png",
	}
}

func (w *isoWorld) assertNoASecrets(t *testing.T, what, body string) {
	t.Helper()
	for _, secret := range w.aSecrets() {
		if strings.Contains(body, secret) {
			t.Fatalf("%s shows A's %q to B", what, secret)
		}
	}
}

// routeCase is one signed-in route exercised as B against A's data.
type routeCase func(t *testing.T, w *isoWorld)

// isolationRouteCases has a case for every route that acts for a signed-in
// user. Each runs against a fresh world.
func isolationRouteCases() map[string]routeCase {
	id := func(n int64) string { return strconv.FormatInt(n, 10) }
	const missingID = "987654"
	return map[string]routeCase{
		"GET /{$}": func(t *testing.T, w *isoWorld) {
			// The ?slug= result card is only shown for the caller's own slug.
			rec := w.do("GET", "/?slug=alink", w.cookieB, nil)
			if rec.Code != 200 {
				t.Fatalf("got %d", rec.Code)
			}
			w.assertNoASecrets(t, "/?slug=alink", rec.Body.String())
			if !strings.Contains(w.do("GET", "/?slug=blink", w.cookieB, nil).Body.String(), "b.example/mine") {
				t.Fatal("B's own result card is missing")
			}
		},
		"POST /shorten": func(t *testing.T, w *isoWorld) {
			// Dedup must not hand B A's slug for the same URL.
			rec := w.do("POST", "/shorten", w.cookieB, url.Values{"url": {w.aLink.URL}})
			loc := rec.Header().Get("Location")
			if rec.Code != 303 || loc == "/?slug=alink" || !strings.HasPrefix(loc, "/?slug=") {
				t.Fatalf("dedup leaked A's link: %d %q", rec.Code, loc)
			}
			l, err := w.s.db.GetBySlugOwned("shu", strings.TrimPrefix(loc, "/?slug="))
			if err != nil || l.CreatedBy != "shu" {
				t.Fatalf("B's new link is not B's: %+v %v", l, err)
			}
			// A taken custom slug is only reported as taken.
			rec = w.do("POST", "/shorten", w.cookieB, url.Values{"url": {"https://evil.example"}, "slug": {"alink"}})
			if !strings.Contains(rec.Body.String(), "already taken") {
				t.Fatalf("taken slug not reported: %d", rec.Code)
			}
			w.assertNoASecrets(t, "shorten error", strings.ReplaceAll(rec.Body.String(), `&#34;alink&#34;`, ""))
		},
		"POST /admin/logout": func(t *testing.T, w *isoWorld) {
			rec := w.do("POST", "/admin/logout", w.cookieB, url.Values{})
			if rec.Code != 303 {
				t.Fatalf("got %d", rec.Code)
			}
			if w.s.sessions.Valid(w.cookieB.Value) || !w.s.sessions.Valid(w.cookieA.Value) {
				t.Fatal("logout must end B's session and only B's")
			}
		},
		"GET /admin": func(t *testing.T, w *isoWorld) {
			rec := w.do("GET", "/admin", w.cookieB, nil)
			body := rec.Body.String()
			if rec.Code != 200 || !strings.Contains(body, "/blink") {
				t.Fatalf("B's dashboard: %d, own link missing", rec.Code)
			}
			w.assertNoASecrets(t, "/admin", body)
			for _, ownerOnly := range []string{"Anonymous Links", "App Links", `href="/admin/log"`} {
				if strings.Contains(body, ownerOnly) {
					t.Fatalf("B's dashboard shows owner-only %q", ownerOnly)
				}
			}
			if !strings.Contains(body, "Signed in as <strong>Shu</strong>") {
				t.Fatal("dashboard does not say who is signed in")
			}
		},
		"GET /admin/edit/{id}": func(t *testing.T, w *isoWorld) {
			for _, l := range []db.Link{w.aLink, w.anonLink, w.appLink} {
				if rec := w.do("GET", "/admin/edit/"+id(l.ID), w.cookieB, nil); rec.Code != 404 {
					t.Fatalf("edit page of A's %s: got %d", l.Slug, rec.Code)
				} else {
					w.assertNoASecrets(t, "edit page", rec.Body.String())
				}
			}
			if w.do("GET", "/admin/edit/"+missingID, w.cookieB, nil).Code != 404 {
				t.Fatal("missing id should be 404 too")
			}
		},
		"POST /admin/edit/{id}": func(t *testing.T, w *isoWorld) {
			for _, l := range []db.Link{w.aLink, w.anonLink, w.appLink} {
				rec := w.do("POST", "/admin/edit/"+id(l.ID), w.cookieB, url.Values{"slug": {"hijack"}, "url": {"https://evil.example"}})
				if rec.Code != 404 {
					t.Fatalf("saving A's %s: got %d", l.Slug, rec.Code)
				}
			}
		},
		"POST /admin/delete/{id}": func(t *testing.T, w *isoWorld) {
			missing := w.do("POST", "/admin/delete/"+missingID, w.cookieB, url.Values{})
			for _, l := range []db.Link{w.aLink, w.anonLink, w.appLink} {
				rec := w.do("POST", "/admin/delete/"+id(l.ID), w.cookieB, url.Values{})
				if rec.Code != missing.Code || rec.Header().Get("Location") != missing.Header().Get("Location") {
					t.Fatalf("deleting A's %s differs from a missing id: %d", l.Slug, rec.Code)
				}
			}
		},
		"GET /admin/qr/{slug}": func(t *testing.T, w *isoWorld) {
			for _, sl := range []string{"alink", "anonlink", "applink", "nosuchslug"} {
				if rec := w.do("GET", "/admin/qr/"+sl, w.cookieB, nil); rec.Code != 404 {
					t.Fatalf("QR of %s: got %d", sl, rec.Code)
				}
			}
			if w.do("GET", "/admin/qr/blink", w.cookieB, nil).Code != 200 {
				t.Fatal("QR of B's own link should work")
			}
		},
		"GET /admin/bin": func(t *testing.T, w *isoWorld) {
			rec := w.do("GET", "/admin/bin", w.cookieB, nil)
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "bpaste") {
				t.Fatalf("B's pastes: %d", rec.Code)
			}
			w.assertNoASecrets(t, "/admin/bin", rec.Body.String())
		},
		"GET /admin/bin/new": func(t *testing.T, w *isoWorld) {
			rec := w.do("GET", "/admin/bin/new", w.cookieB, nil)
			if rec.Code != 200 {
				t.Fatalf("got %d", rec.Code)
			}
			w.assertNoASecrets(t, "/admin/bin/new", rec.Body.String())
		},
		"POST /admin/bin/new": func(t *testing.T, w *isoWorld) {
			for _, name := range []string{"apaste", "APASTE"} {
				rec := w.do("POST", "/admin/bin/new", w.cookieB, url.Values{"name": {name}, "content": {"overwrite"}})
				if !strings.Contains(rec.Body.String(), "already taken") {
					t.Fatalf("taken paste name %s not reported: %d", name, rec.Code)
				}
			}
			w.do("POST", "/admin/bin/new", w.cookieB, url.Values{"name": {"bnew"}, "content": {"x"}})
			if p, err := w.s.db.GetPasteByNameOwned("shu", "bnew"); err != nil || p.Owner != "shu" {
				t.Fatalf("B's new paste is not B's: %+v %v", p, err)
			}
		},
		"GET /admin/bin/edit/{id}": func(t *testing.T, w *isoWorld) {
			if rec := w.do("GET", "/admin/bin/edit/"+id(w.aPaste.ID), w.cookieB, nil); rec.Code != 404 {
				t.Fatalf("got %d", rec.Code)
			} else {
				w.assertNoASecrets(t, "paste edit page", rec.Body.String())
			}
		},
		"POST /admin/bin/edit/{id}": func(t *testing.T, w *isoWorld) {
			rec := w.do("POST", "/admin/bin/edit/"+id(w.aPaste.ID), w.cookieB, url.Values{"name": {"apaste"}, "content": {"pwned"}, "token_action": {"disable"}})
			if rec.Code != 404 {
				t.Fatalf("got %d", rec.Code)
			}
			// Renaming B's own paste to A's name (any case) is "taken".
			rec = w.do("POST", "/admin/bin/edit/"+id(w.bPaste.ID), w.cookieB, url.Values{"name": {"APaste"}, "content": {"x"}})
			if !strings.Contains(rec.Body.String(), "already taken") {
				t.Fatalf("rename onto A's name not refused: %d", rec.Code)
			}
		},
		"POST /admin/bin/delete/{id}": func(t *testing.T, w *isoWorld) {
			missing := w.do("POST", "/admin/bin/delete/"+missingID, w.cookieB, url.Values{})
			rec := w.do("POST", "/admin/bin/delete/"+id(w.aPaste.ID), w.cookieB, url.Values{})
			if rec.Code != missing.Code || rec.Header().Get("Location") != missing.Header().Get("Location") {
				t.Fatalf("deleting A's paste differs from a missing id: %d", rec.Code)
			}
		},
		"GET /admin/bin/qr/{name}": func(t *testing.T, w *isoWorld) {
			for _, target := range []string{"/admin/bin/qr/apaste", "/admin/bin/qr/apaste?full=1", "/admin/bin/qr/nosuch"} {
				if rec := w.do("GET", target, w.cookieB, nil); rec.Code != 404 {
					t.Fatalf("%s: got %d", target, rec.Code)
				}
			}
			if w.do("GET", "/admin/bin/qr/bpaste", w.cookieB, nil).Code != 200 {
				t.Fatal("QR of B's own paste should work")
			}
		},
		"POST /admin/upload": func(t *testing.T, w *isoWorld) {
			rec := w.upload(t, "/admin/upload", "photo.png", sizedPNG(t, 20, 20), w.cookieB)
			w.assertNewUploadIsBs(t, rec)
		},
		"POST /admin/upload-file": func(t *testing.T, w *isoWorld) {
			rec := w.upload(t, "/admin/upload-file", "notes.txt", []byte("hello"), w.cookieB)
			w.assertNewUploadIsBs(t, rec)
		},
		"GET /admin/uploads": func(t *testing.T, w *isoWorld) {
			rec := w.do("GET", "/admin/uploads", w.cookieB, nil)
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), w.bFile) {
				t.Fatalf("B's uploads: %d", rec.Code)
			}
			w.assertNoASecrets(t, "/admin/uploads", rec.Body.String())
		},
		"POST /admin/uploads/delete/{filename}": func(t *testing.T, w *isoWorld) {
			missing := w.do("POST", "/admin/uploads/delete/"+strings.Repeat("d", 32)+".png", w.cookieB, url.Values{})
			for _, f := range []string{w.aFile, w.aLegacyFile} {
				rec := w.do("POST", "/admin/uploads/delete/"+f, w.cookieB, url.Values{})
				if rec.Code != missing.Code || rec.Header().Get("Location") != missing.Header().Get("Location") {
					t.Fatalf("deleting A's %s differs from a missing file: %d", f, rec.Code)
				}
			}
		},
		"POST /admin/uploads/resize/{filename}": func(t *testing.T, w *isoWorld) {
			missing := w.do("POST", "/admin/uploads/resize/"+strings.Repeat("d", 32)+".png", w.cookieB, url.Values{"max_dim": {"64"}})
			for _, f := range []string{w.aFile, w.aLegacyFile} {
				rec := w.do("POST", "/admin/uploads/resize/"+f, w.cookieB, url.Values{"max_dim": {"64"}})
				if rec.Code != 404 || rec.Body.String() != missing.Body.String() {
					t.Fatalf("resizing A's %s: %d %s", f, rec.Code, rec.Body.String())
				}
			}
			if rec := w.do("POST", "/admin/uploads/resize/"+w.bFile, w.cookieB, url.Values{"max_dim": {"64"}}); rec.Code != 200 {
				t.Fatalf("B resizing her own file: %d %s", rec.Code, rec.Body.String())
			}
		},
		"GET /admin/log": func(t *testing.T, w *isoWorld) {
			if rec := w.do("GET", "/admin/log", w.cookieB, nil); rec.Code != 403 {
				t.Fatalf("B on the request log: got %d", rec.Code)
			}
			if rec := w.do("GET", "/admin/log", w.cookieA, nil); rec.Code != 200 {
				t.Fatalf("owner on the request log: got %d", rec.Code)
			}
		},
	}
}

func (w *isoWorld) assertNewUploadIsBs(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	name := strings.TrimPrefix(out["url"], "/uploads/")
	if owned, _ := w.s.db.UploadOwnedBy("shu", name); !owned {
		t.Fatalf("B's upload %q is not B's", name)
	}
	if owned, _ := w.s.db.UploadOwnedBy(db.OwnerKey, name); owned {
		t.Fatalf("B's upload %q also counts as A's", name)
	}
	if strings.Contains(w.do("GET", "/admin/uploads", w.cookieA, nil).Body.String(), name) {
		t.Fatalf("A's upload page lists B's %q", name)
	}
}

// publicRoutes need no signed-in user, or are covered by their own suites,
// and so have no case above.
var publicRoutes = map[string]string{
	"GET /static/":                  "embedded assets",
	"GET /uploads/thumb/{filename}": "public, one global namespace (TestPublicURLsWorkForEveryone)",
	"GET /uploads/":                 "public, one global namespace (TestPublicURLsWorkForEveryone)",
	"GET /healthz":                  "no data",
	"GET /admin/login":              "sign-in (TestSignInMapping)",
	"POST /admin/login":             "sign-in (TestSignInMapping)",
	"POST /mcp":                     "every tool: TestIsolationMCPTools",
	"GET /mcp":                      "405 only",
	"DELETE /mcp":                   "405 only",
	"POST /api/links":               "principal-scoped REST API (TestAPIAdminKeyDoesNotReachOtherUsers, api_apps_test)",
	"GET /api/links":                "principal-scoped REST API",
	"GET /api/links/{slug}":         "principal-scoped REST API",
	"PATCH /api/links/{slug}":       "principal-scoped REST API",
	"DELETE /api/links/{slug}":      "principal-scoped REST API",
	"GET /bin/{name}":               "public paste view by name+token (TestPublicURLsWorkForEveryone)",
	"GET /bin/{name}/{token}":       "public paste view by name+token",
	"GET /{slug}":                   "public redirect",
}

func TestIsolationCoversEveryRoute(t *testing.T) {
	w := newIsoWorld(t)
	cases := isolationRouteCases()
	var missing, stale []string
	seen := map[string]bool{}
	for _, p := range w.s.patterns {
		seen[p] = true
		_, isCase := cases[p]
		_, isPublic := publicRoutes[p]
		if isCase == isPublic {
			missing = append(missing, p)
		}
	}
	for p := range cases {
		if !seen[p] {
			stale = append(stale, p)
		}
	}
	for p := range publicRoutes {
		if !seen[p] {
			stale = append(stale, p)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Fatalf("routes with no isolation case (or listed twice): %v", missing)
	}
	if len(stale) > 0 {
		t.Fatalf("cases for routes that no longer exist: %v", stale)
	}
	if got, want := len(cases)+len(publicRoutes), len(w.s.patterns); got != want {
		t.Fatalf("%d cases+public for %d routes", got, want)
	}
	if len(cases) != 21 {
		t.Fatalf("expected 21 signed-in route cases, have %d: update this count deliberately", len(cases))
	}
}

func TestIsolationRoutes(t *testing.T) {
	for pattern, run := range isolationRouteCases() {
		t.Run(pattern, func(t *testing.T) {
			w := newIsoWorld(t)
			run(t, w)
			w.assertAUnchanged(t)
			// A's own dashboard still lists A's things and none of B's.
			body := w.do("GET", "/admin", w.cookieA, nil).Body.String()
			for _, s := range []string{"/alink", "/anonlink", "/applink"} {
				if !strings.Contains(body, s) {
					t.Fatalf("A's dashboard lost %s", s)
				}
			}
			if strings.Contains(body, "/blink") || strings.Contains(body, "b.example/mine") {
				t.Fatal("A's dashboard shows B's link")
			}
		})
	}
}

// ---- MCP ----

// mcpCall sends one tools/call over HTTP with a bearer key.
func (w *isoWorld) mcpCall(t *testing.T, key, tool string, args map[string]any) (text string, isError bool) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%s: HTTP %d %s", tool, rec.Code, rec.Body.String())
	}
	var resp struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
		Error *mcpError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Error != nil || len(resp.Result.Content) == 0 {
		t.Fatalf("%s: bad response %s", tool, rec.Body.String())
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

// refusedForB calls a tool with B's personal key and expects a refusal that says
// nothing about A's data.
func (w *isoWorld) refusedForB(t *testing.T, tool string, args map[string]any, want string) {
	t.Helper()
	text, isErr := w.mcpCall(t, isoKeyB, tool, args)
	if !isErr || !strings.Contains(text, want) {
		t.Fatalf("%s %v as B: want error %q, got %v %q", tool, args, want, isErr, text)
	}
	// A "taken" error may echo back the name B herself sent; nothing else.
	for _, v := range args {
		if str, ok := v.(string); ok {
			text = strings.ReplaceAll(text, strconv.Quote(strings.ToLower(str)), "")
			text = strings.ReplaceAll(text, strconv.Quote(str), "")
		}
	}
	w.assertNoASecrets(t, tool, text)
}

func isolationMCPCases() map[string]routeCase {
	return map[string]routeCase{
		"list_links": func(t *testing.T, w *isoWorld) {
			text, isErr := w.mcpCall(t, isoKeyB, "list_links", map[string]any{})
			if isErr || !strings.Contains(text, "blink") {
				t.Fatalf("B's list: %v %s", isErr, text)
			}
			w.assertNoASecrets(t, "list_links", text)
			w.refusedForB(t, "list_links", map[string]any{"created_by": "admin"}, "created_by")
			w.refusedForB(t, "list_links", map[string]any{"created_by": "anonymous"}, "created_by")
			if text, _ := w.mcpCall(t, isoKeyB, "list_links", map[string]any{"created_by": "shu"}); !strings.Contains(text, "blink") {
				t.Fatalf("B filtering by her own id: %s", text)
			}
		},
		"get_link": func(t *testing.T, w *isoWorld) {
			for _, l := range []db.Link{w.aLink, w.anonLink, w.appLink} {
				w.refusedForB(t, "get_link", map[string]any{"id": l.ID}, "link not found")
				w.refusedForB(t, "get_link", map[string]any{"slug": l.Slug}, "link not found")
			}
		},
		"create_link": func(t *testing.T, w *isoWorld) {
			text, isErr := w.mcpCall(t, isoKeyB, "create_link", map[string]any{"url": "https://b.example/2", "slug": "bnew", "created_by": "anonymous"})
			if isErr || !strings.Contains(text, `"created_by": "shu"`) {
				t.Fatalf("B must create as herself: %s", text)
			}
			w.refusedForB(t, "create_link", map[string]any{"url": "https://evil.example", "slug": "alink"}, "already taken")
		},
		"update_link": func(t *testing.T, w *isoWorld) {
			for _, l := range []db.Link{w.aLink, w.anonLink, w.appLink} {
				w.refusedForB(t, "update_link", map[string]any{"id": l.ID, "url": "https://evil.example"}, "link not found")
			}
			w.refusedForB(t, "update_link", map[string]any{"id": w.bLink.ID, "slug": "alink"}, "already taken")
		},
		"delete_link": func(t *testing.T, w *isoWorld) {
			for _, l := range []db.Link{w.aLink, w.anonLink, w.appLink} {
				w.refusedForB(t, "delete_link", map[string]any{"id": l.ID}, "link not found")
			}
		},
		"list_pastes": func(t *testing.T, w *isoWorld) {
			text, isErr := w.mcpCall(t, isoKeyB, "list_pastes", map[string]any{"include_content": true})
			if isErr || !strings.Contains(text, "bpaste") {
				t.Fatalf("B's pastes: %s", text)
			}
			w.assertNoASecrets(t, "list_pastes", text)
		},
		"get_paste": func(t *testing.T, w *isoWorld) {
			w.refusedForB(t, "get_paste", map[string]any{"id": w.aPaste.ID}, "paste not found")
			w.refusedForB(t, "get_paste", map[string]any{"name": "apaste"}, "paste not found")
			w.refusedForB(t, "get_paste", map[string]any{"name": "APASTE"}, "paste not found")
		},
		"create_paste": func(t *testing.T, w *isoWorld) {
			w.refusedForB(t, "create_paste", map[string]any{"name": "apaste", "content": "x"}, "already taken")
			if text, isErr := w.mcpCall(t, isoKeyB, "create_paste", map[string]any{"name": "bnew", "content": "x"}); isErr {
				t.Fatal(text)
			}
			if p, err := w.s.db.GetPasteByNameOwned("shu", "bnew"); err != nil || p.Owner != "shu" {
				t.Fatalf("B's new paste is not B's: %v", err)
			}
		},
		"update_paste": func(t *testing.T, w *isoWorld) {
			w.refusedForB(t, "update_paste", map[string]any{"id": w.aPaste.ID, "content": "pwned", "token": nil}, "paste not found")
			w.refusedForB(t, "update_paste", map[string]any{"id": w.bPaste.ID, "name": "APaste"}, "already taken")
		},
		"delete_paste": func(t *testing.T, w *isoWorld) {
			w.refusedForB(t, "delete_paste", map[string]any{"id": w.aPaste.ID}, "paste not found")
		},
		"list_uploads": func(t *testing.T, w *isoWorld) {
			text, isErr := w.mcpCall(t, isoKeyB, "list_uploads", map[string]any{})
			if isErr || !strings.Contains(text, w.bFile) {
				t.Fatalf("B's uploads: %s", text)
			}
			w.assertNoASecrets(t, "list_uploads", text)
		},
		"delete_upload": func(t *testing.T, w *isoWorld) {
			for _, f := range []string{w.aFile, w.aLegacyFile, strings.Repeat("d", 32) + ".png"} {
				w.refusedForB(t, "delete_upload", map[string]any{"filename": f}, "upload not found")
			}
		},
	}
}

func TestIsolationCoversEveryMCPTool(t *testing.T) {
	cases := isolationMCPCases()
	listed := map[string]bool{}
	for _, tool := range mcpTools() {
		listed[tool["name"].(string)] = true
	}
	if len(listed) != len(mcpToolNames) {
		t.Fatalf("tools/list has %d tools, dispatcher %d", len(listed), len(mcpToolNames))
	}
	for _, name := range mcpToolNames {
		if !listed[name] {
			t.Fatalf("dispatcher tool %q is not in tools/list", name)
		}
		if cases[name] == nil {
			t.Fatalf("MCP tool %q has no isolation case", name)
		}
	}
	if len(cases) != len(mcpToolNames) || len(cases) != 12 {
		t.Fatalf("%d cases for %d tools", len(cases), len(mcpToolNames))
	}
}

func TestIsolationMCPTools(t *testing.T) {
	for tool, run := range isolationMCPCases() {
		t.Run(tool, func(t *testing.T) {
			w := newIsoWorld(t)
			run(t, w)
			w.assertAUnchanged(t)
			// The owner's view (shared key) never includes B's things.
			for _, list := range []string{"list_links", "list_pastes", "list_uploads"} {
				text, _ := w.mcpCall(t, isoSharedKey, list, map[string]any{})
				for _, b := range []string{"blink", "bpaste", w.bFile} {
					if strings.Contains(text, b) {
						t.Fatalf("owner's %s shows B's %s", list, b)
					}
				}
			}
		})
	}
}

// ---- Public URLs stay global ----

func TestPublicURLsWorkForEveryone(t *testing.T) {
	w := newIsoWorld(t)
	for _, c := range []*http.Cookie{nil, w.cookieA, w.cookieB} {
		who := "visitor"
		if c != nil {
			who = c.Value[:6]
		}
		if rec := w.do("GET", "/alink", c, nil); rec.Code != 301 || rec.Header().Get("Location") != w.aLink.URL {
			t.Fatalf("%s: redirect of A's link: %d", who, rec.Code)
		}
		if rec := w.do("GET", "/blink", c, nil); rec.Code != 301 {
			t.Fatalf("%s: redirect of B's link: %d", who, rec.Code)
		}
		if rec := w.do("GET", "/bin/apaste/atoken123", c, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "A&#39;s body") {
			t.Fatalf("%s: A's paste by name+token: %d", who, rec.Code)
		}
		if rec := w.do("GET", "/bin/apaste", c, nil); rec.Code != 403 {
			t.Fatalf("%s: A's paste without token: %d", who, rec.Code)
		}
		for _, f := range []string{w.aFile, w.aLegacyFile, w.bFile} {
			if rec := w.do("GET", "/uploads/"+f, c, nil); rec.Code != 200 {
				t.Fatalf("%s: /uploads/%s: %d", who, f, rec.Code)
			}
		}
	}
}

// ---- REST API ----

func TestAPIAdminKeyDoesNotReachOtherUsers(t *testing.T) {
	w := newIsoWorld(t)
	code, out := apiCall(t, w.h, "GET", "/api/links", isoSharedKey, "")
	listing := fmt.Sprint(out)
	if code != 200 || !strings.Contains(listing, "alink") || !strings.Contains(listing, "applink") || !strings.Contains(listing, "anonlink") {
		t.Fatalf("admin key listing lost the owner's links: %d %s", code, listing)
	}
	if strings.Contains(listing, "blink") {
		t.Fatal("admin key lists B's link")
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/links/blink", ""},
		{"PATCH", "/api/links/blink", `{"url":"https://evil.example"}`},
		{"DELETE", "/api/links/blink", ""},
	} {
		if code, _ := apiCall(t, w.h, c.method, c.path, isoSharedKey, c.body); code != 404 {
			t.Fatalf("admin key %s %s: %d", c.method, c.path, code)
		}
	}
	// Dedup with the admin key never returns B's link.
	code, out = apiCall(t, w.h, "POST", "/api/links", isoSharedKey, `{"url":"https://b.example/mine"}`)
	if code != 201 || out["slug"] == "blink" {
		t.Fatalf("admin key dedup handed out B's link: %d %v", code, out)
	}
	// The application key still sees exactly its own links.
	code, out = apiCall(t, w.h, "GET", "/api/links", isoSolisKey, "")
	if listing := fmt.Sprint(out); code != 200 || !strings.Contains(listing, "applink") || strings.Contains(listing, "alink ") || strings.Contains(listing, "blink") {
		t.Fatalf("solis key listing: %d %s", code, listing)
	}
	// B's personal MCP key is not a REST key.
	if code, _ := apiCall(t, w.h, "GET", "/api/links", isoKeyB, ""); code != 401 {
		t.Fatalf("B's MCP key on the REST API: %d", code)
	}
	if l, err := w.s.db.GetBySlug("blink"); err != nil || l.URL != "https://b.example/mine" {
		t.Fatal("B's link changed")
	}
}
