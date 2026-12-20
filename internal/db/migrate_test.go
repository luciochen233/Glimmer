package db

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// oldSchema is the schema as the last single-user release left it (the
// CREATE statements plus every column its ALTERs added).
const oldSchema = `
CREATE TABLE links (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	slug       TEXT NOT NULL UNIQUE,
	url        TEXT NOT NULL,
	created_by TEXT NOT NULL DEFAULT 'anonymous',
	clicks     INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_links_slug ON links(slug);
CREATE TABLE pastes (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL UNIQUE,
	title      TEXT NOT NULL DEFAULT '',
	content    TEXT NOT NULL DEFAULT '',
	format     TEXT NOT NULL DEFAULT 'markdown',
	token      TEXT,
	created_at TEXT NOT NULL DEFAULT (datetime('now')),
	updated_at TEXT NOT NULL DEFAULT (datetime('now')),
	hidden      INTEGER NOT NULL DEFAULT 0,
	summary     TEXT NOT NULL DEFAULT '',
	first_image TEXT NOT NULL DEFAULT ''
);
CREATE TABLE uploads (
	filename      TEXT PRIMARY KEY,
	original_name TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL DEFAULT (datetime('now')),
	width  INTEGER NOT NULL DEFAULT 0,
	height INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE sessions (
	token      TEXT PRIMARY KEY,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);
`

func TestMigrateFromSingleUserSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour).UTC().Format("2006-01-02 15:04:05")
	for _, stmt := range []string{
		oldSchema,
		`INSERT INTO links (slug, url, created_by, clicks) VALUES ('mine', 'https://a.example', 'admin', 7), ('anon', 'https://b.example', 'anonymous', 0), ('app', 'https://c.example', 'api:solis', 2)`,
		`INSERT INTO pastes (name, title, content, format, token, hidden, summary) VALUES ('notes', 'Notes', 'body', 'markdown', 'tok', 1, 'body')`,
		`INSERT INTO uploads (filename, original_name, width, height) VALUES ('` + "0123456789abcdef0123456789abcdef.png" + `', 'cat.png', 10, 20)`,
		`INSERT INTO sessions (token, expires_at) VALUES ('hashed-token', '` + future + `')`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	raw.Close()

	// Open twice: the migration must be idempotent.
	for i := 0; i < 2; i++ {
		d, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		checkMigrated(t, d)
		d.Close()
	}
}

func checkMigrated(t *testing.T, d *DB) {
	t.Helper()
	links, err := d.List(OwnerKey)
	if err != nil || len(links) != 3 {
		t.Fatalf("owner should see all 3 old links: %d %v", len(links), err)
	}
	if l, err := d.GetBySlugOwned(OwnerKey, "mine"); err != nil || l.Clicks != 7 || l.URL != "https://a.example" {
		t.Fatalf("old link: %+v %v", l, err)
	}
	if other, _ := d.List("shu"); len(other) != 0 {
		t.Fatalf("another user sees old links: %+v", other)
	}

	pastes, err := d.ListPastes(OwnerKey)
	if err != nil || len(pastes) != 1 {
		t.Fatalf("old paste: %v %v", pastes, err)
	}
	p := pastes[0]
	if p.Owner != OwnerKey || p.Name != "notes" || p.Token != "tok" || !p.Hidden || p.Content != "body" {
		t.Fatalf("old paste changed: %+v", p)
	}
	if other, _ := d.ListPastes("shu"); len(other) != 0 {
		t.Fatal("another user sees the old paste")
	}

	const f = "0123456789abcdef0123456789abcdef.png"
	if ok, _ := d.UploadOwnedBy(OwnerKey, f); !ok {
		t.Fatal("old upload is not the owner's")
	}
	if ok, _ := d.UploadOwnedBy("shu", f); ok {
		t.Fatal("old upload is another user's")
	}
	if m, _ := d.ListUploadMeta(); m[f].OriginalName != "cat.png" || m[f].Width != 10 || m[f].Owner != OwnerKey {
		t.Fatalf("old upload row: %+v", m[f])
	}

	user, ok, err := d.SessionUser("hashed-token")
	if err != nil || !ok || user != OwnerKey {
		t.Fatalf("old session should be the owner's: %q %v %v", user, ok, err)
	}
}

func TestScopedWritesReportNotFound(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	l, _ := d.Create("x", "https://x.example", OwnerKey)
	p, _ := d.CreatePaste(OwnerKey, "p", "", "c", "", "", "text", "", false)
	if err := d.Update("shu", l.ID, "y", "https://evil.example"); !IsNotFound(err) {
		t.Fatalf("update: %v", err)
	}
	if err := d.Delete("shu", l.ID); !IsNotFound(err) {
		t.Fatalf("delete: %v", err)
	}
	if err := d.UpdatePaste("shu", p.ID, "p", "", "evil", "", "", "text", "", false); !IsNotFound(err) {
		t.Fatalf("update paste: %v", err)
	}
	if err := d.DeletePaste("shu", p.ID); !IsNotFound(err) {
		t.Fatalf("delete paste: %v", err)
	}
	if _, err := d.GetByURL("shu", "https://x.example"); !IsNotFound(err) {
		t.Fatalf("dedup crossed users: %v", err)
	}
	if got, _ := d.GetBySlugOwned(OwnerKey, "x"); got == nil || got.URL != "https://x.example" {
		t.Fatal("owner's link changed")
	}
	// An application principal sees only its own links.
	d.Create("app", "https://app.example", "api:solis")
	if _, err := d.GetBySlugOwned("api:solis", "x"); !IsNotFound(err) {
		t.Fatal("app sees the owner's link")
	}
	if _, err := d.GetBySlugOwned("api:solis", "app"); err != nil {
		t.Fatal("app cannot see its own link")
	}
}
