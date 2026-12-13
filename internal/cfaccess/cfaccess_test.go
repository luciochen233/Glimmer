package cfaccess

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	team = "team.cloudflareaccess.com"
	aud  = "aud-123"
)

func testVerifier(t *testing.T) (*Verifier, *rsa.PrivateKey, *int) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fetches := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(ts.Close)
	v := New(Config{TeamDomain: team, AUD: aud, Emails: []string{"Me@Example.com"}})
	v.certs = ts.URL
	v.client = ts.Client()
	return v, key, &fetches
}

func sign(t *testing.T, key *rsa.PrivateKey, hdr, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	in := enc(hdr) + "." + enc(claims)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func goodClaims() map[string]any {
	return map[string]any{
		"iss": "https://" + team, "aud": []string{aud}, "email": "me@example.com", "type": "app",
		"exp": time.Now().Add(time.Hour).Unix(), "nbf": time.Now().Add(-time.Minute).Unix(),
	}
}

func req(token string) *http.Request {
	r := httptest.NewRequest("GET", "/admin", nil)
	if token != "" {
		r.Header.Set(Header, token)
	}
	return r
}

func TestValidToken(t *testing.T) {
	v, key, fetches := testVerifier(t)
	tok := sign(t, key, map[string]any{"alg": "RS256", "kid": "k1"}, goodClaims())
	for i := 0; i < 2; i++ {
		email, err := v.Email(req(tok))
		if err != nil || email != "me@example.com" {
			t.Fatalf("got %q, %v", email, err)
		}
	}
	if *fetches != 1 {
		t.Fatalf("key set fetched %d times, want 1", *fetches)
	}
}

func TestRejected(t *testing.T) {
	v, key, _ := testVerifier(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	hdr := map[string]any{"alg": "RS256", "kid": "k1"}
	with := func(k string, val any) map[string]any {
		c := goodClaims()
		if val == nil {
			delete(c, k)
		} else {
			c[k] = val
		}
		return c
	}
	cases := map[string]string{
		"no header":     "",
		"garbage":       "a.b.c",
		"wrong key":     sign(t, other, hdr, goodClaims()),
		"alg none":      sign(t, key, map[string]any{"alg": "none", "kid": "k1"}, goodClaims()),
		"unknown kid":   sign(t, key, map[string]any{"alg": "RS256", "kid": "k2"}, goodClaims()),
		"other aud":     sign(t, key, hdr, with("aud", []string{"aud-999"})),
		"other issuer":  sign(t, key, hdr, with("iss", "https://evil.cloudflareaccess.com")),
		"expired":       sign(t, key, hdr, with("exp", time.Now().Add(-time.Hour).Unix())),
		"no exp":        sign(t, key, hdr, with("exp", nil)),
		"future nbf":    sign(t, key, hdr, with("nbf", time.Now().Add(time.Hour).Unix())),
		"other email":   sign(t, key, hdr, with("email", "someone@example.com")),
		"no email":      sign(t, key, hdr, with("email", nil)),
		"service token": sign(t, key, hdr, with("type", "org")),
	}
	for name, tok := range cases {
		if email, err := v.Email(req(tok)); err == nil {
			t.Errorf("%s: accepted as %q", name, email)
		}
	}
	// a tampered payload must fail the signature check
	good := sign(t, key, hdr, goodClaims())
	parts := strings.Split(good, ".")
	evil, _ := json.Marshal(with("email", "me@example.com"))
	parts[1] = base64.RawURLEncoding.EncodeToString(append(evil, ' '))
	if _, err := v.Email(req(strings.Join(parts, "."))); err == nil {
		t.Error("tampered token accepted")
	}
}

func TestDisabled(t *testing.T) {
	if New(Config{TeamDomain: team, AUD: aud}) != nil {
		t.Fatal("verifier without emails should be nil")
	}
	var v *Verifier
	if _, err := v.Email(req("x")); err == nil {
		t.Fatal("nil verifier accepted a token")
	}
}
