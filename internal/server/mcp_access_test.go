package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"glimmer/internal/cfaccess"
	"glimmer/internal/config"
)

// fakeAccess stands in for the Cloudflare Access verifier: it accepts exactly
// one token value.
type fakeAccess struct{ good string }

func (f fakeAccess) Email(r *http.Request) (string, error) {
	if r.Header.Get(cfaccess.Header) == f.good {
		return "someone@example.com", nil
	}
	return "", errors.New("bad token")
}

func mcpAccessRequest(token, authorization string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if token != "" {
		req.Header.Set(cfaccess.Header, token)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func TestMCPAccessSignIn(t *testing.T) {
	cases := []struct {
		name          string
		configured    bool
		token         string
		authorization string
		want          int
	}{
		{"valid access token", true, "good", "", http.StatusOK},
		// an OAuth client also sends its own bearer token, which is not our key
		{"valid access token beside a foreign bearer", true, "good", "Bearer oauth-token", http.StatusOK},
		{"invalid access token", true, "forged", "", http.StatusUnauthorized},
		{"no token", true, "", "", http.StatusUnauthorized},
		{"access not configured", false, "good", "", http.StatusUnauthorized},
		{"api key still works", true, "", "Bearer test-key", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(&config.Config{
				Server: config.ServerConfig{BaseURL: "http://localhost:8888"},
				MCP:    config.MCPConfig{Enabled: true, APIKey: "test-key"},
			})
			if tc.configured {
				srv.mcpAccess = fakeAccess{good: "good"}
			}
			rec := httptest.NewRecorder()
			srv.handleMCP(rec, mcpAccessRequest(tc.token, tc.authorization))
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
