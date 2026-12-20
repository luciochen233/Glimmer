package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// OwnerKey is what the first user (the owner) is stored as: in links.created_by,
// pastes.owner, uploads.owner and sessions.user_id. It is the value every row
// had before Glimmer knew more than one user, so existing data needs no
// rewrite to belong to the owner. Other users are stored under their id.
const OwnerKey = "admin"

// ErrNotFound is returned by scoped writes that matched no row the caller owns.
// It is sql.ErrNoRows so callers can treat both the same way.
var ErrNotFound = sql.ErrNoRows

// linkScope returns the WHERE fragment that limits links to what owner may
// see. The owner ("admin") sees their own links plus the anonymous ones and
// those made by applications through the REST API (creator "api:<name>"),
// exactly what the admin saw before there were other users; everyone else
// sees only the links created under their own key. An application principal
// ("api:<name>") sees only its own.
func linkScope(owner string) (string, []any) {
	if owner == OwnerKey {
		return "(created_by IN ('admin', 'anonymous') OR created_by LIKE 'api:%')", nil
	}
	return "created_by = ?", []any{owner}
}

const linkCols = "id, slug, url, created_by, clicks, created_at"

type Paste struct {
	ID         int64
	Name       string
	Title      string
	Content    string
	Summary    string
	FirstImage string
	Format     string
	Owner      string
	Token      string // empty = disabled
	Hidden     bool   // return 404 instead of token prompt
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type Link struct {
	ID        int64
	Slug      string
	URL       string
	CreatedBy string
	Clicks    int64
	CreatedAt time.Time
}

type DB struct {
	conn *sql.DB
}

func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("creating db directory: %w", err)
	}

	conn, err := sql.Open("sqlite", path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}

	conn.SetMaxOpenConns(1)

	if err := migrate(conn); err != nil {
		conn.Close()
		return nil, err
	}

	return &DB{conn: conn}, nil
}

func migrate(conn *sql.DB) error {
	_, err := conn.Exec(`
		CREATE TABLE IF NOT EXISTS links (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			slug       TEXT NOT NULL UNIQUE,
			url        TEXT NOT NULL,
			created_by TEXT NOT NULL DEFAULT 'anonymous',
			clicks     INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE INDEX IF NOT EXISTS idx_links_slug ON links(slug);
		CREATE TABLE IF NOT EXISTS pastes (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT NOT NULL UNIQUE,
			title      TEXT NOT NULL DEFAULT '',
			content    TEXT NOT NULL DEFAULT '',
			format     TEXT NOT NULL DEFAULT 'markdown',
			token      TEXT,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS uploads (
			filename      TEXT PRIMARY KEY,
			original_name TEXT NOT NULL DEFAULT '',
			created_at    TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS sessions (
			token      TEXT PRIMARY KEY,
			expires_at TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
	`)
	if err != nil {
		return fmt.Errorf("running migrations: %w", err)
	}

	// Add columns if upgrading from older schema
	conn.Exec(`ALTER TABLE links ADD COLUMN created_by TEXT NOT NULL DEFAULT 'anonymous'`)
	conn.Exec(`ALTER TABLE links ADD COLUMN clicks INTEGER NOT NULL DEFAULT 0`)
	conn.Exec(`ALTER TABLE pastes ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0`)
	// summary + first_image let the admin paste grid render without loading
	// paste content (a real memory cliff on small hardware).
	conn.Exec(`ALTER TABLE pastes ADD COLUMN summary TEXT NOT NULL DEFAULT ''`)
	conn.Exec(`ALTER TABLE pastes ADD COLUMN first_image TEXT NOT NULL DEFAULT ''`)
	// width + height cache decoded image dimensions so the uploads admin page
	// does not have to re-decode every image header on each load.
	conn.Exec(`ALTER TABLE uploads ADD COLUMN width INTEGER NOT NULL DEFAULT 0`)
	conn.Exec(`ALTER TABLE uploads ADD COLUMN height INTEGER NOT NULL DEFAULT 0`)
	// Multi-user: pastes, uploads and sessions belong to a user. Rows from
	// before this column existed get the default, which is the owner's key.
	conn.Exec(`ALTER TABLE pastes ADD COLUMN owner TEXT NOT NULL DEFAULT 'admin'`)
	conn.Exec(`ALTER TABLE uploads ADD COLUMN owner TEXT NOT NULL DEFAULT 'admin'`)
	conn.Exec(`ALTER TABLE sessions ADD COLUMN user_id TEXT NOT NULL DEFAULT 'admin'`)

	// Indexes on the new columns can only be created once they exist.
	if _, err := conn.Exec(`
		CREATE INDEX IF NOT EXISTS idx_links_created_by ON links(created_by);
		CREATE INDEX IF NOT EXISTS idx_pastes_owner ON pastes(owner);
		CREATE INDEX IF NOT EXISTS idx_uploads_owner ON uploads(owner);
	`); err != nil {
		return fmt.Errorf("creating owner indexes: %w", err)
	}

	return nil
}

func (d *DB) Close() error {
	return d.conn.Close()
}

// Ping verifies the database connection is usable. Used by the health endpoint.
func (d *DB) Ping() error {
	var one int
	return d.conn.QueryRow("SELECT 1").Scan(&one)
}

func (d *DB) Create(slug, url, createdBy string) (*Link, error) {
	res, err := d.conn.Exec("INSERT INTO links (slug, url, created_by) VALUES (?, ?, ?)", slug, url, createdBy)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Link{ID: id, Slug: slug, URL: url, CreatedBy: createdBy, CreatedAt: time.Now()}, nil
}

// GetBySlug finds a link by slug in the global namespace. Only for the
// public redirect; anything acting for a user uses GetBySlugOwned.
func (d *DB) GetBySlug(slug string) (*Link, error) {
	row := d.conn.QueryRow("SELECT "+linkCols+" FROM links WHERE slug = ?", slug)
	return scanLink(row)
}

// GetBySlugOwned finds a link by slug among those owner may see. Someone
// else's link is sql.ErrNoRows, like a link that does not exist.
func (d *DB) GetBySlugOwned(owner, slug string) (*Link, error) {
	scope, args := linkScope(owner)
	row := d.conn.QueryRow("SELECT "+linkCols+" FROM links WHERE slug = ? AND "+scope, append([]any{slug}, args...)...)
	return scanLink(row)
}

// GetByID finds a link by id among those owner may see.
func (d *DB) GetByID(owner string, id int64) (*Link, error) {
	scope, args := linkScope(owner)
	row := d.conn.QueryRow("SELECT "+linkCols+" FROM links WHERE id = ? AND "+scope, append([]any{id}, args...)...)
	return scanLink(row)
}

func (d *DB) IncrementClicks(slug string) error {
	_, err := d.conn.Exec("UPDATE links SET clicks = clicks + 1 WHERE slug = ?", slug)
	return err
}

// TopLinks returns the most-clicked links of exactly one creator.
func (d *DB) TopLinks(createdBy string, limit int) ([]Link, error) {
	rows, err := d.conn.Query(
		"SELECT "+linkCols+" FROM links WHERE created_by = ? ORDER BY clicks DESC LIMIT ?",
		createdBy, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLinks(rows)
}

// List returns every link owner may see, newest first.
func (d *DB) List(owner string) ([]Link, error) {
	scope, args := linkScope(owner)
	rows, err := d.conn.Query("SELECT "+linkCols+" FROM links WHERE "+scope+" ORDER BY id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLinks(rows)
}

// ListByCreator returns the links of exactly one creator value. Callers must
// only pass a creator the principal may see.
func (d *DB) ListByCreator(createdBy string) ([]Link, error) {
	rows, err := d.conn.Query("SELECT "+linkCols+" FROM links WHERE created_by = ? ORDER BY id DESC", createdBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLinks(rows)
}

// ListRecentByCreator returns the most recent links by creator, capped at
// limit. Used by the admin dashboard to bound memory without losing the
// latest activity.
func (d *DB) ListRecentByCreator(createdBy string, limit int) ([]Link, error) {
	rows, err := d.conn.Query("SELECT "+linkCols+" FROM links WHERE created_by = ? ORDER BY id DESC LIMIT ?", createdBy, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLinks(rows)
}

// Update changes a link owner may see. ErrNotFound when there is none.
func (d *DB) Update(owner string, id int64, slug, url string) error {
	scope, args := linkScope(owner)
	res, err := d.conn.Exec("UPDATE links SET slug = ?, url = ? WHERE id = ? AND "+scope, append([]any{slug, url, id}, args...)...)
	return affected(res, err)
}

// Delete removes a link owner may see. ErrNotFound when there is none.
func (d *DB) Delete(owner string, id int64) error {
	scope, args := linkScope(owner)
	res, err := d.conn.Exec("DELETE FROM links WHERE id = ? AND "+scope, append([]any{id}, args...)...)
	return affected(res, err)
}

// GetByURL finds a link to url among those owner may see (deduplication).
func (d *DB) GetByURL(owner, url string) (*Link, error) {
	scope, args := linkScope(owner)
	row := d.conn.QueryRow("SELECT "+linkCols+" FROM links WHERE url = ? AND "+scope+" LIMIT 1", append([]any{url}, args...)...)
	return scanLink(row)
}

// GetByURLAndCreator finds a link to url created by one specific creator.
func (d *DB) GetByURLAndCreator(url, createdBy string) (*Link, error) {
	row := d.conn.QueryRow("SELECT "+linkCols+" FROM links WHERE url = ? AND created_by = ? LIMIT 1", url, createdBy)
	return scanLink(row)
}

// ListRecent returns the most recent links owner may see, capped at limit.
func (d *DB) ListRecent(owner string, limit int) ([]Link, error) {
	scope, args := linkScope(owner)
	rows, err := d.conn.Query("SELECT "+linkCols+" FROM links WHERE "+scope+" ORDER BY id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLinks(rows)
}

// ListRecentByAPIClients returns the most recent links created through the
// REST API by named applications (creator "api:<name>"), capped at limit.
// Owner-only: the caller must check that the principal is the owner.
func (d *DB) ListRecentByAPIClients(limit int) ([]Link, error) {
	rows, err := d.conn.Query("SELECT "+linkCols+" FROM links WHERE created_by LIKE 'api:%' ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLinks(rows)
}

// affected turns "no row matched" into ErrNotFound for scoped writes.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// IsNotFound reports whether err means "no such row (for this caller)".
func IsNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

func (d *DB) SlugExists(slug string) (bool, error) {
	var count int
	err := d.conn.QueryRow("SELECT COUNT(*) FROM links WHERE slug = ?", slug).Scan(&count)
	return count > 0, err
}

func scanLinks(rows *sql.Rows) ([]Link, error) {
	var links []Link
	for rows.Next() {
		var l Link
		var ts string
		if err := rows.Scan(&l.ID, &l.Slug, &l.URL, &l.CreatedBy, &l.Clicks, &ts); err != nil {
			return nil, err
		}
		l.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", ts)
		links = append(links, l)
	}
	return links, rows.Err()
}

// ---- Paste CRUD ----

const pasteCols = "id, name, title, content, format, owner, COALESCE(token,''), hidden, created_at, updated_at"

func (d *DB) CreatePaste(owner, name, title, content, summary, firstImage, format, token string, hidden bool) (*Paste, error) {
	var tokenVal interface{}
	if token != "" {
		tokenVal = token
	}
	hiddenVal := 0
	if hidden {
		hiddenVal = 1
	}
	res, err := d.conn.Exec(
		"INSERT INTO pastes (owner, name, title, content, summary, first_image, format, token, hidden) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		owner, name, title, content, summary, firstImage, format, tokenVal, hiddenVal,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	now := time.Now()
	return &Paste{ID: id, Name: name, Title: title, Content: content, Summary: summary, FirstImage: firstImage, Format: format, Owner: owner, Token: token, Hidden: hidden, CreatedAt: now, UpdatedAt: now}, nil
}

// GetPasteByName finds a paste by name in the global namespace. Only for the
// public paste view (which checks the token); anything acting for a user
// uses GetPasteByNameOwned.
func (d *DB) GetPasteByName(name string) (*Paste, error) {
	row := d.conn.QueryRow("SELECT "+pasteCols+" FROM pastes WHERE name = ? COLLATE NOCASE", name)
	return scanPaste(row)
}

// GetPasteByNameOwned finds one of owner's pastes by name.
func (d *DB) GetPasteByNameOwned(owner, name string) (*Paste, error) {
	row := d.conn.QueryRow("SELECT "+pasteCols+" FROM pastes WHERE name = ? COLLATE NOCASE AND owner = ?", name, owner)
	return scanPaste(row)
}

// GetPasteByID finds one of owner's pastes by id.
func (d *DB) GetPasteByID(owner string, id int64) (*Paste, error) {
	row := d.conn.QueryRow("SELECT "+pasteCols+" FROM pastes WHERE id = ? AND owner = ?", id, owner)
	return scanPaste(row)
}

// ListPastes returns owner's pastes with content, most recently updated first.
func (d *DB) ListPastes(owner string) ([]Paste, error) {
	rows, err := d.conn.Query("SELECT "+pasteCols+" FROM pastes WHERE owner = ? ORDER BY updated_at DESC", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pastes []Paste
	for rows.Next() {
		var p Paste
		var hidden int
		var created, updated string
		if err := rows.Scan(&p.ID, &p.Name, &p.Title, &p.Content, &p.Format, &p.Owner, &p.Token, &hidden, &created, &updated); err != nil {
			return nil, err
		}
		p.Hidden = hidden != 0
		p.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", created)
		p.UpdatedAt, _ = time.Parse("2006-01-02 15:04:05", updated)
		pastes = append(pastes, p)
	}
	return pastes, rows.Err()
}

// UpdatePaste changes one of owner's pastes. ErrNotFound when there is none.
func (d *DB) UpdatePaste(owner string, id int64, name, title, content, summary, firstImage, format, token string, hidden bool) error {
	var tokenVal interface{}
	if token != "" {
		tokenVal = token
	}
	hiddenVal := 0
	if hidden {
		hiddenVal = 1
	}
	res, err := d.conn.Exec(
		"UPDATE pastes SET name=?, title=?, content=?, summary=?, first_image=?, format=?, token=?, hidden=?, updated_at=datetime('now') WHERE id=? AND owner=?",
		name, title, content, summary, firstImage, format, tokenVal, hiddenVal, id, owner,
	)
	return affected(res, err)
}

// DeletePaste removes one of owner's pastes. ErrNotFound when there is none.
func (d *DB) DeletePaste(owner string, id int64) error {
	res, err := d.conn.Exec("DELETE FROM pastes WHERE id = ? AND owner = ?", id, owner)
	return affected(res, err)
}

// PasteNameExists checks the global paste namespace (names are shared by all
// users, since /bin/<name> is one public URL space).
func (d *DB) PasteNameExists(name string) (bool, error) {
	var count int
	err := d.conn.QueryRow("SELECT COUNT(*) FROM pastes WHERE name = ? COLLATE NOCASE", name).Scan(&count)
	return count > 0, err
}

// ListPasteSummaries returns owner's paste rows WITHOUT content — summary and
// first_image stand in for it on the grid. Omitting content is what keeps the
// admin paste page cheap to load. Ordered by most-recently-updated, paginated.
func (d *DB) ListPasteSummaries(owner string, limit, offset int) ([]Paste, error) {
	rows, err := d.conn.Query(
		"SELECT id, name, title, COALESCE(summary,''), COALESCE(first_image,''), format, owner, COALESCE(token,''), hidden, created_at, updated_at FROM pastes WHERE owner = ? ORDER BY updated_at DESC LIMIT ? OFFSET ?",
		owner, limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pastes []Paste
	for rows.Next() {
		var p Paste
		var hidden int
		var created, updated string
		if err := rows.Scan(&p.ID, &p.Name, &p.Title, &p.Summary, &p.FirstImage, &p.Format, &p.Owner, &p.Token, &hidden, &created, &updated); err != nil {
			return nil, err
		}
		p.Hidden = hidden != 0
		p.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", created)
		p.UpdatedAt, _ = time.Parse("2006-01-02 15:04:05", updated)
		pastes = append(pastes, p)
	}
	return pastes, rows.Err()
}

// PasteSummariesMissing returns id+content for pastes that predate the
// summary/first_image columns, for one-time backfill on startup.
func (d *DB) PasteSummariesMissing() ([]Paste, error) {
	rows, err := d.conn.Query("SELECT id, content FROM pastes WHERE summary = '' AND content != ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Paste
	for rows.Next() {
		var p Paste
		if err := rows.Scan(&p.ID, &p.Content); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPasteSummaryAndImage fills the summary + first_image columns for a paste.
func (d *DB) SetPasteSummaryAndImage(id int64, summary, firstImage string) error {
	_, err := d.conn.Exec("UPDATE pastes SET summary = ?, first_image = ? WHERE id = ?", summary, firstImage, id)
	return err
}

func scanPaste(row *sql.Row) (*Paste, error) {
	var p Paste
	var hidden int
	var created, updated string
	if err := row.Scan(&p.ID, &p.Name, &p.Title, &p.Content, &p.Format, &p.Owner, &p.Token, &hidden, &created, &updated); err != nil {
		return nil, err
	}
	p.Hidden = hidden != 0
	p.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", created)
	p.UpdatedAt, _ = time.Parse("2006-01-02 15:04:05", updated)
	return &p, nil
}

// ---- Sessions (persisted so logins survive a server restart) ----

// CreateSession stores a session token for a user with an absolute expiry.
// Times are stored in UTC to match SQLite's datetime('now'), which is also UTC.
func (d *DB) CreateSession(token, userID string, expiresAt time.Time) error {
	_, err := d.conn.Exec(
		"INSERT OR REPLACE INTO sessions (token, user_id, expires_at) VALUES (?, ?, ?)",
		token, userID, expiresAt.UTC().Format("2006-01-02 15:04:05"),
	)
	return err
}

// SessionUser returns the user a token belongs to, if it exists and has not
// expired. Sessions from before users existed belong to the owner.
func (d *DB) SessionUser(token string) (string, bool, error) {
	var userID string
	err := d.conn.QueryRow(
		"SELECT user_id FROM sessions WHERE token = ? AND expires_at > datetime('now')",
		token,
	).Scan(&userID)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return userID, true, nil
}

// SessionValid reports whether a token exists and has not expired.
func (d *DB) SessionValid(token string) (bool, error) {
	_, ok, err := d.SessionUser(token)
	return ok, err
}

func (d *DB) DeleteSession(token string) error {
	_, err := d.conn.Exec("DELETE FROM sessions WHERE token = ?", token)
	return err
}

// CleanupSessions removes expired sessions.
func (d *DB) CleanupSessions() error {
	_, err := d.conn.Exec("DELETE FROM sessions WHERE expires_at <= datetime('now')")
	return err
}

// ---- Upload metadata ----

// RecordUpload stores who uploaded a file and its original name.
func (d *DB) RecordUpload(owner, filename, originalName string) error {
	_, err := d.conn.Exec(
		"INSERT OR REPLACE INTO uploads (filename, original_name, owner) VALUES (?, ?, ?)",
		filename, originalName, owner,
	)
	return err
}

// GetUploadName returns a file's original name for the public download
// header (global: /uploads/* is one public namespace).
func (d *DB) GetUploadName(filename string) (string, error) {
	var name string
	err := d.conn.QueryRow("SELECT original_name FROM uploads WHERE filename = ?", filename).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}

// UploadMeta bundles the cached metadata the uploads pages need for one
// file, so they can render without re-decoding image headers.
type UploadMeta struct {
	OriginalName string
	Width        int
	Height       int
	Owner        string
}

// UploadIndex is every uploads row, by filename. Files in the upload
// directory without a row predate upload records; they belong to the owner.
type UploadIndex map[string]UploadMeta

// Owns reports whether owner may see and change the upload filename.
func (ix UploadIndex) Owns(owner, filename string) bool {
	if m, ok := ix[filename]; ok {
		return m.Owner == owner
	}
	return owner == OwnerKey
}

// ListUploadMeta returns every uploads row. Use UploadIndex.Owns to filter a
// directory listing down to what one user may see.
func (d *DB) ListUploadMeta() (UploadIndex, error) {
	rows, err := d.conn.Query("SELECT filename, original_name, width, height, owner FROM uploads")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(UploadIndex)
	for rows.Next() {
		var f string
		var m UploadMeta
		if err := rows.Scan(&f, &m.OriginalName, &m.Width, &m.Height, &m.Owner); err != nil {
			return nil, err
		}
		out[f] = m
	}
	return out, rows.Err()
}

// UploadOwnedBy reports whether owner may see and change filename: its row
// names owner, or there is no row and owner is the owner.
func (d *DB) UploadOwnedBy(owner, filename string) (bool, error) {
	var rowOwner string
	err := d.conn.QueryRow("SELECT owner FROM uploads WHERE filename = ?", filename).Scan(&rowOwner)
	if err == sql.ErrNoRows {
		return owner == OwnerKey, nil
	}
	if err != nil {
		return false, err
	}
	return rowOwner == owner, nil
}

// SetUploadDims caches decoded image dimensions for an upload. Callers check
// ownership first.
func (d *DB) SetUploadDims(filename string, width, height int) error {
	_, err := d.conn.Exec("UPDATE uploads SET width = ?, height = ? WHERE filename = ?", width, height, filename)
	return err
}

// DeleteUpload removes owner's row for filename (if any).
func (d *DB) DeleteUpload(owner, filename string) error {
	_, err := d.conn.Exec("DELETE FROM uploads WHERE filename = ? AND owner = ?", filename, owner)
	return err
}

func scanLink(row *sql.Row) (*Link, error) {
	var l Link
	var ts string
	if err := row.Scan(&l.ID, &l.Slug, &l.URL, &l.CreatedBy, &l.Clicks, &ts); err != nil {
		return nil, err
	}
	l.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", ts)
	return &l, nil
}
