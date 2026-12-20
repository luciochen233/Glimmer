package server

import (
	"context"
	"net/http"
	"strings"

	"glimmer/internal/cfaccess"
	"glimmer/internal/config"
	"glimmer/internal/db"
)

// user is someone who signs in to Glimmer. Every link, paste and upload
// belongs to exactly one user (Key); a user never sees another user's.
type user struct {
	// Key is what the user's rows are stored under: db.OwnerKey ("admin") for
	// the owner, the configured id for everyone else.
	Key string
	// Name is shown in the page chrome.
	Name string
	// Owner is the first [[users]] entry (or the implicit single user): it
	// owns everything from before users existed and is the only one who sees
	// the request log, anonymous links and links made by applications.
	Owner  bool
	emails []string
	mcpKey string
}

// creator is the links.created_by value for links this user creates.
func (u *user) creator() string { return u.Key }

// userDirectory is the configured users, resolved once.
type userDirectory struct {
	// configured is false when there is no [[users]] section: then the owner
	// is the only user and every allowed Access email signs in as them.
	configured bool
	list       []*user
	byKey      map[string]*user
}

func newUserDirectory(cfg *config.Config) *userDirectory {
	d := &userDirectory{byKey: map[string]*user{}}
	if len(cfg.Users) == 0 {
		name := cfg.Admin.Username
		if name == "" {
			name = "admin"
		}
		owner := &user{Key: db.OwnerKey, Name: name, Owner: true}
		d.list = []*user{owner}
		d.byKey[owner.Key] = owner
		return d
	}
	d.configured = true
	for i, uc := range cfg.Users {
		u := &user{Key: uc.ID, Name: uc.Name, emails: uc.AllEmails(), mcpKey: uc.MCPAPIKey}
		if i == 0 {
			u.Key, u.Owner = db.OwnerKey, true
		}
		if u.Name == "" {
			u.Name = uc.ID
		}
		d.list = append(d.list, u)
		d.byKey[u.Key] = u
	}
	return d
}

// owner returns the first user.
func (d *userDirectory) owner() *user { return d.list[0] }

// byStoredKey returns the user a session or row key belongs to, or nil when
// that user is no longer configured.
func (d *userDirectory) byStoredKey(key string) *user { return d.byKey[key] }

// byEmail maps a verified Cloudflare Access email to a user. Without a
// [[users]] section every email Access let through is the owner (as before
// users existed); with one, an email that no user lists is nobody (nil).
func (d *userDirectory) byEmail(email string) *user {
	if !d.configured {
		return d.owner()
	}
	email = strings.TrimSpace(email)
	for _, u := range d.list {
		for _, e := range u.emails {
			if strings.EqualFold(e, email) {
				return u
			}
		}
	}
	return nil
}

// byMCPKey returns the user whose personal MCP key this is. Every key is
// compared in constant time so timing does not reveal which one matched.
func (d *userDirectory) byMCPKey(token string) *user {
	var found *user
	for _, u := range d.list {
		if u.mcpKey != "" && constantTimeEqual(token, u.mcpKey) && found == nil {
			found = u
		}
	}
	return found
}

// allEmails is every email any user lists.
func (d *userDirectory) allEmails() []string {
	var out []string
	for _, u := range d.list {
		out = append(out, u.emails...)
	}
	return out
}

// users returns the server's user directory, built on first use.
func (s *Server) users() *userDirectory {
	s.usersOnce.Do(func() { s.userDir = newUserDirectory(s.cfg) })
	return s.userDir
}

// accessConfigFor fills an Access section's email allowlist from [[users]]
// when it is left empty, so the users list alone decides who gets in. When
// the section names emails they stay an extra gate in front of the users.
func accessConfigFor(c cfaccess.Config, dir *userDirectory) cfaccess.Config {
	if len(c.Emails) == 0 && dir.configured {
		c.Emails = dir.allEmails()
	}
	return c
}

type userCtxKey struct{}

func withUser(r *http.Request, u *user) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), userCtxKey{}, u))
}

// userFrom returns the signed-in user requireAuth put in the context.
func userFrom(r *http.Request) *user {
	u, _ := r.Context().Value(userCtxKey{}).(*user)
	return u
}

// requireOwner wraps an owner-only route: anyone else gets 403.
func (s *Server) requireOwner(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := userFrom(r); u == nil || !u.Owner {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}
