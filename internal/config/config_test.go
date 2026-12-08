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

func TestAuthModeAndBrokerPrecedence(t *testing.T) {
	saved := DefaultAuthBrokerURL
	t.Cleanup(func() { DefaultAuthBrokerURL = saved })
	DefaultAuthBrokerURL = "https://default-broker.example.com"
	parseEnv := func(env map[string]string, args ...string) Config {
		t.Helper()
		cfg, err := parse(append(args, "--db", ":memory:"), func(k string) string { return env[k] }, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	cfg := parseEnv(nil)
	if cfg.AuthMode() != AuthModeBroker || cfg.AuthBrokerURL != DefaultAuthBrokerURL || cfg.ExplicitAuth() || !cfg.OAuthConfigured() {
		t.Fatalf("build-time default broker: %+v", cfg)
	}
	cfg = parseEnv(map[string]string{"ATLASSIAN_CLIENT_ID": "cid", "ATLASSIAN_CLIENT_SECRET": "secret"})
	if cfg.AuthMode() != AuthModeDirect || cfg.AuthBrokerURL != "" || !cfg.ExplicitAuth() {
		t.Fatalf("explicit client credentials must beat the default broker: %+v", cfg)
	}
	cfg = parseEnv(map[string]string{"ATLASSIAN_CLIENT_ID": "cid", "ATLASSIAN_CLIENT_SECRET": "secret", "JOLT_AUTH_BROKER_URL": "https://env.example.com/"},
		"--auth-broker-url", "https://flag.example.com/")
	if cfg.AuthMode() != AuthModeBroker || cfg.AuthBrokerURL != "https://flag.example.com" || !cfg.ExplicitAuth() {
		t.Fatalf("explicit broker flag: %+v", cfg)
	}
	cfg = parseEnv(map[string]string{"JOLT_LOCK_AUTH_CONFIG": "true"})
	if !cfg.LockAuthConfig {
		t.Fatal("JOLT_LOCK_AUTH_CONFIG not read")
	}

	DefaultAuthBrokerURL = ""
	cfg = parseEnv(map[string]string{"ATLASSIAN_CLIENT_ID": "cid"})
	if cfg.AuthMode() != AuthModeNone || cfg.OAuthConfigured() || cfg.ExplicitAuth() || cfg.LockAuthConfig {
		t.Fatalf("no sign-in method: %+v", cfg)
	}
	if _, err := parse([]string{"--db", ":memory:"}, func(k string) string {
		return map[string]string{"JOLT_AUTH_BROKER_URL": "http://broker.example.com"}[k]
	}, t.TempDir()); err == nil {
		t.Fatal("plain-http remote broker must be rejected")
	}
}

func TestValidateBrokerURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://broker.example.com/":       "https://broker.example.com",
		" https://broker.example.com/jolt ": "https://broker.example.com/jolt",
		"http://localhost:8787":             "http://localhost:8787",
		"http://127.0.0.1:8787/":            "http://127.0.0.1:8787",
	} {
		if got, err := ValidateBrokerURL(raw); err != nil || got != want {
			t.Errorf("%q: got %q %v, want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "broker.example.com", "http://broker.example.com", "ftp://broker.example.com",
		"https://user:pw@broker.example.com", "https://broker.example.com?x=1", "https://broker.example.com#x", "javascript:alert(1)"} {
		if got, err := ValidateBrokerURL(raw); err == nil {
			t.Errorf("%q: accepted as %q", raw, got)
		}
	}
}

func TestLoopbackCallback(t *testing.T) {
	for base, want := range map[string]bool{
		"http://localhost:8080":    true,
		"http://127.0.0.1:9000":    true,
		"http://localhost":         false,
		"https://localhost:8080":   false,
		"http://jolt.example:8080": false,
	} {
		if got := (Config{BaseURL: base}).LoopbackCallback(); got != want {
			t.Errorf("%s: %v, want %v", base, got, want)
		}
	}
}
