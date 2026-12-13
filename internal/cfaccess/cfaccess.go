// Package cfaccess verifies the Cloudflare Access JWT that Cloudflare adds to
// requests for a path protected by an Access application
// (Cf-Access-Jwt-Assertion header). A valid token proves the visitor passed
// Access as one of the allowed emails, so the admin pages can sign them in
// without a second password prompt.
//
// The token is checked here, against the team's signing keys, so a forged
// header from someone who reaches the app directly gets nowhere: no trust in
// the reverse proxy is needed.
package cfaccess

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Header is the request header Cloudflare puts the Access JWT in.
const Header = "Cf-Access-Jwt-Assertion"

// Config is the [admin.cloudflare_access] section of config.toml.
type Config struct {
	// TeamDomain is the Zero Trust team domain, e.g. "myteam.cloudflareaccess.com".
	TeamDomain string `toml:"team_domain"`
	// AUD is the Application Audience (AUD) tag of the Access application
	// that protects /admin.
	AUD string `toml:"aud"`
	// Emails allowed to sign in this way. Required: an empty list disables it.
	Emails []string `toml:"emails"`
}

// Enabled reports whether all three settings are present.
func (c Config) Enabled() bool {
	return c.TeamDomain != "" && c.AUD != "" && len(c.Emails) > 0
}

// Verifier checks Access JWTs. The zero value is not usable; use New.
type Verifier struct {
	cfg    Config
	issuer string
	certs  string
	client *http.Client
	now    func() time.Time

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	fetched   time.Time
	lastTried time.Time
}

// New returns a Verifier, or nil when cfg is not Enabled.
func New(cfg Config) *Verifier {
	if !cfg.Enabled() {
		return nil
	}
	domain := strings.TrimSuffix(strings.TrimPrefix(cfg.TeamDomain, "https://"), "/")
	return &Verifier{
		cfg:    cfg,
		issuer: "https://" + domain,
		certs:  "https://" + domain + "/cdn-cgi/access/certs",
		client: &http.Client{Timeout: 5 * time.Second},
		now:    time.Now,
	}
}

// Email returns the verified email of the Access user who sent r, or an
// error. A nil Verifier always returns an error.
func (v *Verifier) Email(r *http.Request) (string, error) {
	if v == nil {
		return "", errors.New("cloudflare access login not configured")
	}
	token := r.Header.Get(Header)
	if token == "" {
		return "", errors.New("no access token")
	}
	return v.verify(r.Context(), token)
}

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type claims struct {
	Iss   string          `json:"iss"`
	Aud   json.RawMessage `json:"aud"`
	Exp   int64           `json:"exp"`
	Nbf   int64           `json:"nbf"`
	Email string          `json:"email"`
	Type  string          `json:"type"`
}

const leeway = 60 // seconds of clock skew allowed

func (v *Verifier) verify(ctx context.Context, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("malformed token")
	}
	var h header
	if err := decodePart(parts[0], &h); err != nil {
		return "", err
	}
	if h.Alg != "RS256" {
		return "", fmt.Errorf("unexpected alg %q", h.Alg)
	}
	key, err := v.key(ctx, h.Kid)
	if err != nil {
		return "", err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", errors.New("malformed signature")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return "", errors.New("bad signature")
	}

	var c claims
	if err := decodePart(parts[1], &c); err != nil {
		return "", err
	}
	now := v.now().Unix()
	switch {
	case c.Iss != v.issuer:
		return "", fmt.Errorf("unexpected issuer %q", c.Iss)
	case !audContains(c.Aud, v.cfg.AUD):
		return "", errors.New("token is for another application")
	case c.Exp == 0 || now > c.Exp+leeway:
		return "", errors.New("token expired")
	case c.Nbf != 0 && now+leeway < c.Nbf:
		return "", errors.New("token not yet valid")
	case c.Type != "" && c.Type != "app":
		return "", fmt.Errorf("unexpected token type %q", c.Type)
	}
	for _, allowed := range v.cfg.Emails {
		if c.Email != "" && strings.EqualFold(strings.TrimSpace(allowed), c.Email) {
			return c.Email, nil
		}
	}
	return "", fmt.Errorf("email %q is not allowed", c.Email)
}

func decodePart(p string, out any) error {
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return errors.New("malformed token")
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("malformed token")
	}
	return nil
}

func audContains(raw json.RawMessage, want string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == want
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, a := range many {
			if a == want {
				return true
			}
		}
	}
	return false
}

// key returns the signing key with this kid, refreshing the key set when it
// is older than an hour or the kid is unknown (at most once a minute).
func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok && v.now().Sub(v.fetched) < time.Hour {
		return k, nil
	}
	if v.now().Sub(v.lastTried) >= time.Minute || v.keys == nil {
		v.lastTried = v.now()
		if keys, err := v.fetch(ctx); err == nil {
			v.keys, v.fetched = keys, v.now()
		} else if v.keys == nil {
			return nil, err
		}
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("unknown signing key")
}

func (v *Verifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certs, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch access certs: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch access certs: HTTP %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("parse access certs: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return nil, errors.New("access certs: no RSA keys")
	}
	return keys, nil
}
