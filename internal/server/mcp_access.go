package server

import (
	"net/http"

	"glimmer/internal/cfaccess"
)

// accessChecker is what the MCP endpoint needs from a Cloudflare Access
// verifier: the verified, allowed email behind a request, or an error.
type accessChecker interface {
	Email(r *http.Request) (string, error)
}

// newAccessChecker returns a verifier for cfg, or nil when cfg is incomplete.
func newAccessChecker(cfg cfaccess.Config) accessChecker {
	if v := cfaccess.New(cfg); v != nil {
		return v
	}
	return nil
}
