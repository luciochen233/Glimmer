package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadString(t *testing.T, body string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[admin]\npassword_hash = \"x\"\n"+body), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestAPIKeysAreValidated(t *testing.T) {
	good := "[[api.keys]]\nname = \"solis\"\nkey = \"0123456789abcdef01234567\"\n"
	cfg, err := loadString(t, good)
	if err != nil || len(cfg.API.Keys) != 1 || cfg.API.Keys[0].Name != "solis" {
		t.Fatalf("valid key rejected: %v %+v", err, cfg)
	}
	for name, body := range map[string]string{
		"short key":      "[[api.keys]]\nname = \"solis\"\nkey = \"short\"\n",
		"bad name":       "[[api.keys]]\nname = \"So Lis\"\nkey = \"0123456789abcdef01234567\"\n",
		"missing name":   "[[api.keys]]\nkey = \"0123456789abcdef01234567\"\n",
		"duplicate name": good + good,
		"same as mcp":    "[mcp]\napi_key = \"0123456789abcdef01234567\"\n" + good,
	} {
		if _, err := loadString(t, body); err == nil || !strings.Contains(err.Error(), "api.keys") {
			t.Errorf("%s: expected an api.keys error, got %v", name, err)
		}
	}
}

func TestUsersAreValidated(t *testing.T) {
	owner := "[[users]]\nid = \"lucio\"\nemail = \"a@example.com\"\n"
	second := "[[users]]\nid = \"shu\"\nemail = \"b@example.com\"\n"
	cfg, err := loadString(t, owner+second)
	if err != nil || len(cfg.Users) != 2 || cfg.Users[1].AllEmails()[0] != "b@example.com" {
		t.Fatalf("valid users rejected: %v %+v", err, cfg)
	}
	if _, err := loadString(t, "[[users]]\nid = \"admin\"\n"); err != nil {
		t.Fatalf("owner may be called admin and sign in by password only: %v", err)
	}
	key := "\nmcp_api_key = \"0123456789abcdef01234567\"\n"
	for name, body := range map[string]string{
		"second user called admin":  owner + "[[users]]\nid = \"admin\"\nemail = \"b@example.com\"\n",
		"anonymous":                 owner + "[[users]]\nid = \"anonymous\"\nemail = \"b@example.com\"\n",
		"api prefix":                owner + "[[users]]\nid = \"api:solis\"\nemail = \"b@example.com\"\n",
		"bad characters":            owner + "[[users]]\nid = \"Shu Wang\"\nemail = \"b@example.com\"\n",
		"duplicate id":              owner + owner,
		"shared email":              owner + "[[users]]\nid = \"shu\"\nemail = \"A@example.com\"\n",
		"no way to sign in":         owner + "[[users]]\nid = \"shu\"\n",
		"short personal key":        owner + second + "mcp_api_key = \"short\"\n",
		"personal key = shared key": "[mcp]\napi_key = \"0123456789abcdef01234567\"\n" + owner + second + key,
		"personal key = app key":    "[[api.keys]]\nname = \"solis\"\nkey = \"0123456789abcdef01234567\"\n" + owner + second + key,
		"two users, one key":        owner + key + second + key,
	} {
		if _, err := loadString(t, body); err == nil || !strings.Contains(err.Error(), "users") {
			t.Errorf("%s: expected a users error, got %v", name, err)
		}
	}
}
