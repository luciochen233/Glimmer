package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"glimmer/internal/cfaccess"
)

type Config struct {
	Server   ServerConfig   `toml:"server"`
	Admin    AdminConfig    `toml:"admin"`
	MCP      MCPConfig      `toml:"mcp"`
	API      APIConfig      `toml:"api"`
	Database DatabaseConfig `toml:"database"`
	Slugs    SlugConfig     `toml:"slugs"`
	Upload   UploadConfig   `toml:"upload"`
	// Users lists the people who sign in to Glimmer. Each one has links,
	// pastes and uploads of their own and cannot see anyone else's. The first
	// entry is the owner: everything created before users existed is theirs,
	// and only they see the request log, anonymous links and links made by
	// applications. Leave it out for a single-user install.
	Users []UserConfig `toml:"users"`
}

// UserConfig is one [[users]] entry.
type UserConfig struct {
	// ID is a short, stable identifier (a-z, 0-9, '-', '_'). For everyone but
	// the owner it is what their links, pastes and uploads are stored under,
	// so never change it once the user has data. The owner's data is stored
	// under "admin" whatever their id is.
	ID string `toml:"id"`
	// Name is shown in the page chrome; defaults to ID.
	Name string `toml:"name"`
	// Email and Emails are the Cloudflare Access identities that sign in as
	// this user. Matched case-insensitively.
	Email  string   `toml:"email"`
	Emails []string `toml:"emails"`
	// MCPAPIKey is an optional personal key for POST /mcp. A request with it
	// acts as this user. The shared [mcp] api_key acts as the owner.
	MCPAPIKey string `toml:"mcp_api_key"`
}

// AllEmails returns Email and Emails together, trimmed, without blanks.
func (u UserConfig) AllEmails() []string {
	var out []string
	for _, e := range append([]string{u.Email}, u.Emails...) {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, e)
		}
	}
	return out
}

type ServerConfig struct {
	// Host is the address to listen on. Empty (the default) listens on all
	// interfaces; set it to 127.0.0.1 when a reverse proxy on the same machine
	// is the only thing that should reach the app.
	Host         string `toml:"host"`
	Port         int    `toml:"port"`
	BaseURL      string `toml:"base_url"`
	ReadTimeout  string `toml:"read_timeout"`
	WriteTimeout string `toml:"write_timeout"`
	// TrustProxy controls whether X-Forwarded-For / X-Real-Ip headers are
	// honoured for client IP detection. Only enable when the server sits
	// behind a trusted reverse proxy that sets these headers; otherwise a
	// client can spoof them to bypass rate limiting.
	TrustProxy bool `toml:"trust_proxy"`
	// ProxyHops is how many trusted proxies sit in front of the server when
	// TrustProxy is on (default 1). The client IP is taken that many entries
	// from the right of X-Forwarded-For; entries further left are
	// client-supplied and spoofable. Use 2 for e.g. Cloudflare -> nginx -> app.
	ProxyHops int `toml:"proxy_hops"`
	// MaxConcurrent caps the number of in-flight requests. Excess requests
	// get 503 instead of piling up and exhausting RAM/CPU on small hardware.
	MaxConcurrent int `toml:"max_concurrent"`
}

type AdminConfig struct {
	Username     string `toml:"username"`
	PasswordHash string `toml:"password_hash"`
	SessionHours int    `toml:"session_hours"`
	// CloudflareAccess, when set, signs a visitor in to /admin without the
	// password form if Cloudflare Access sent a valid token for an allowed
	// email. The password login keeps working.
	CloudflareAccess cfaccess.Config `toml:"cloudflare_access"`
}

type MCPConfig struct {
	Enabled bool   `toml:"enabled"`
	APIKey  string `toml:"api_key"`
	// CloudflareAccess, when set, also lets in a request that Cloudflare
	// Access has authenticated for the MCP application: this is how OAuth
	// clients (Access "Managed OAuth") sign in, without the API key. Use an
	// Access application of its own here, not the one that protects /admin.
	CloudflareAccess cfaccess.Config `toml:"cloudflare_access"`
}

// APIConfig lists the applications allowed to use the REST link API
// (/api/links). Each gets its own key, so one can be revoked without touching
// the others, and can only see and change the links it created itself. The
// [mcp] api_key remains the administrator's key: it reaches every link and
// the MCP endpoint.
type APIConfig struct {
	Keys []APIKey `toml:"keys"`
}

type APIKey struct {
	Name string `toml:"name"` // short identifier, recorded as the creator "api:<name>"
	Key  string `toml:"key"`  // long random secret
}

type DatabaseConfig struct {
	Path string `toml:"path"`
}

type SlugConfig struct {
	Length int `toml:"length"`
}

type UploadConfig struct {
	Dir     string `toml:"dir"`
	MaxSize int64  `toml:"max_size_mb"`
}

func (c *ServerConfig) ReadTimeoutDuration() time.Duration {
	d, err := time.ParseDuration(c.ReadTimeout)
	if err != nil {
		return 5 * time.Second
	}
	return d
}

func (c *ServerConfig) WriteTimeoutDuration() time.Duration {
	d, err := time.ParseDuration(c.WriteTimeout)
	if err != nil {
		return 10 * time.Second
	}
	return d
}

func validAPIKeyName(name string) bool {
	if len(name) == 0 || len(name) > 32 {
		return false
	}
	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func Load(path string) (*Config, error) {
	cfg := &Config{
		Server: ServerConfig{
			Port:          8080,
			BaseURL:       "http://localhost:8080",
			ReadTimeout:   "5s",
			WriteTimeout:  "10s",
			TrustProxy:    false,
			ProxyHops:     1,
			MaxConcurrent: 64,
		},
		Admin: AdminConfig{
			Username:     "admin",
			SessionHours: 24,
		},
		Database: DatabaseConfig{
			Path: "./data/urls.db",
		},
		Slugs: SlugConfig{
			Length: 7,
		},
		Upload: UploadConfig{
			Dir:     "./data/uploads",
			MaxSize: 50,
		},
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}

	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	if cfg.Admin.PasswordHash == "" {
		return nil, fmt.Errorf("admin.password_hash is required in config (generate one with: glimmer --hash-password \"your-password\")")
	}

	seen := map[string]bool{}
	for _, k := range cfg.API.Keys {
		if !validAPIKeyName(k.Name) {
			return nil, fmt.Errorf("api.keys: name %q must be 1-32 characters of a-z, 0-9, '-' or '_'", k.Name)
		}
		if seen[k.Name] {
			return nil, fmt.Errorf("api.keys: duplicate name %q", k.Name)
		}
		seen[k.Name] = true
		if len(k.Key) < 24 {
			return nil, fmt.Errorf("api.keys: key for %q is too short (use at least 24 random characters)", k.Name)
		}
		if k.Key == cfg.MCP.APIKey {
			return nil, fmt.Errorf("api.keys: key for %q must differ from mcp.api_key", k.Name)
		}
	}

	if err := validateUsers(cfg); err != nil {
		return nil, err
	}

	if cfg.Server.ProxyHops < 1 {
		cfg.Server.ProxyHops = 1
	}

	if cfg.Server.MaxConcurrent <= 0 {
		cfg.Server.MaxConcurrent = 64
	}

	return cfg, nil
}

// validateUsers checks the [[users]] list: ids that cannot be confused with
// the creator values Glimmer already stores ("admin", "anonymous", "api:..."),
// no email or key shared between two users, and personal MCP keys as long as
// application keys and different from every other key.
func validateUsers(cfg *Config) error {
	ids := map[string]bool{}
	emails := map[string]string{}
	keys := map[string]bool{}
	for i, u := range cfg.Users {
		owner := i == 0
		if !validAPIKeyName(u.ID) {
			return fmt.Errorf("users: id %q must be 1-32 characters of a-z, 0-9, '-' or '_'", u.ID)
		}
		if u.ID == "anonymous" || strings.HasPrefix(u.ID, "api:") || (!owner && u.ID == "admin") {
			return fmt.Errorf("users: id %q is reserved", u.ID)
		}
		if ids[u.ID] {
			return fmt.Errorf("users: duplicate id %q", u.ID)
		}
		ids[u.ID] = true
		all := u.AllEmails()
		if !owner && len(all) == 0 && u.MCPAPIKey == "" {
			return fmt.Errorf("users: %q has no email and no mcp_api_key, so cannot sign in", u.ID)
		}
		for _, e := range all {
			k := strings.ToLower(e)
			if other, dup := emails[k]; dup {
				return fmt.Errorf("users: email %q is listed for both %q and %q", e, other, u.ID)
			}
			emails[k] = u.ID
		}
		if u.MCPAPIKey != "" {
			if len(u.MCPAPIKey) < 24 {
				return fmt.Errorf("users: mcp_api_key for %q is too short (use at least 24 random characters)", u.ID)
			}
			if u.MCPAPIKey == cfg.MCP.APIKey || keys[u.MCPAPIKey] {
				return fmt.Errorf("users: mcp_api_key for %q must differ from mcp.api_key and every other key", u.ID)
			}
			for _, k := range cfg.API.Keys {
				if k.Key == u.MCPAPIKey {
					return fmt.Errorf("users: mcp_api_key for %q must differ from mcp.api_key and every other key", u.ID)
				}
			}
			keys[u.MCPAPIKey] = true
		}
	}
	return nil
}
