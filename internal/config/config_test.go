package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseDefaultsEnvAndFlags(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"JOLT_SYNC_INTERVAL": "5s", "JOLT_DEMO": "1", "ATLASSIAN_CLIENT_ID": "cid"}
	cfg, err := parse([]string{"--addr", ":9999"}, func(k string) string { return env[k] }, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9999" || cfg.BaseURL != "http://localhost:8080" || cfg.SyncInterval != 5*time.Second || !cfg.Demo {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.DBPath != filepath.Join(home, ".config", "jolt", "jolt.db") {
		t.Fatalf("db path not expanded: %s", cfg.DBPath)
	}
	if cfg.OAuthConfigured() {
		t.Fatal("oauth should need both id and secret")
	}
	if cfg.SecureCookies() {
		t.Fatal("http base url must not set secure cookies")
	}
}

func TestFlagsOverrideEnv(t *testing.T) {
	env := map[string]string{"JOLT_BASE_URL": "http://env:1"}
	cfg, err := parse([]string{"--base-url", "https://jolt.example.com/", "--db", ":memory:"}, func(k string) string { return env[k] }, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://jolt.example.com" || !cfg.SecureCookies() || cfg.CallbackURL() != "https://jolt.example.com/auth/callback" {
		t.Fatalf("unexpected: %+v", cfg)
	}
}

func TestParseDotEnv(t *testing.T) {
	vals, err := parseDotEnv(strings.NewReader("# c\nexport A=1\nB=\"two words\"\nC='x' \nD=v # trailing\n\nbad line\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "x", "D": "v"}
	for k, v := range want {
		if vals[k] != v {
			t.Errorf("%s = %q, want %q", k, vals[k], v)
		}
	}
}
