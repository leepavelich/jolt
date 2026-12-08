// Package config loads Jolt settings from .env files, the environment and flags
// (flags win over the environment, which wins over .env files and defaults).
package config

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ClientID     string
	ClientSecret string
	Addr         string
	BaseURL      string
	DBPath       string
	SyncInterval time.Duration
	Demo         bool
	Open         bool
}

// OAuthConfigured reports whether Atlassian OAuth credentials are present.
func (c Config) OAuthConfigured() bool { return c.ClientID != "" && c.ClientSecret != "" }

// CallbackURL is the OAuth redirect URI registered with Atlassian.
func (c Config) CallbackURL() string { return strings.TrimRight(c.BaseURL, "/") + "/auth/callback" }

// SecureCookies is true when Jolt is served over HTTPS.
func (c Config) SecureCookies() bool { return strings.HasPrefix(c.BaseURL, "https://") }

// Load reads .env files, then the environment, then args.
func Load(args []string) (Config, error) {
	home, _ := os.UserHomeDir()
	for _, p := range []string{".env", filepath.Join(home, ".config", "jolt", ".env")} {
		if err := LoadDotEnv(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("reading %s: %w", p, err)
		}
	}
	return parse(args, os.Getenv, home)
}

func parse(args []string, getenv func(string) string, home string) (Config, error) {
	envOr := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	envBool := func(keys ...string) bool {
		for _, k := range keys {
			if b, err := strconv.ParseBool(strings.TrimSpace(getenv(k))); err == nil && b {
				return true
			}
		}
		return false
	}
	interval, err := time.ParseDuration(envOr("JOLT_SYNC_INTERVAL", "20s"))
	if err != nil {
		return Config{}, fmt.Errorf("JOLT_SYNC_INTERVAL: %w", err)
	}

	cfg := Config{
		ClientID:     getenv("ATLASSIAN_CLIENT_ID"),
		ClientSecret: getenv("ATLASSIAN_CLIENT_SECRET"),
	}
	fs := flag.NewFlagSet("jolt", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.Addr, "addr", envOr("JOLT_ADDR", "127.0.0.1:8080"), "listen address")
	fs.StringVar(&cfg.BaseURL, "base-url", envOr("JOLT_BASE_URL", "http://localhost:8080"), "public base URL (OAuth callback)")
	fs.StringVar(&cfg.DBPath, "db", envOr("JOLT_DB_PATH", "~/.config/jolt/jolt.db"), "SQLite database path")
	fs.DurationVar(&cfg.SyncInterval, "sync-interval", interval, "background sync interval")
	fs.BoolVar(&cfg.Demo, "demo", envBool("JOLT_DEMO", "JOLT_ALLOW_DEMO"), "enable demo mode backed by an in-memory Jira")
	fs.BoolVar(&cfg.Open, "open", envBool("JOLT_OPEN"), "open the browser on start")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(os.Stderr)
			fs.PrintDefaults()
		}
		return Config{}, err
	}
	if cfg.SyncInterval < time.Second {
		return Config{}, fmt.Errorf("sync interval %s is too short (minimum 1s)", cfg.SyncInterval)
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.DBPath != ":memory:" {
		cfg.DBPath = expandHome(cfg.DBPath, home)
		if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
			return Config{}, fmt.Errorf("creating database directory: %w", err)
		}
	}
	return cfg, nil
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// LoadDotEnv sets variables from a KEY=VALUE file without overriding variables
// that are already set.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	vals, err := parseDotEnv(f)
	if err != nil {
		return err
	}
	for k, v := range vals {
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
	return nil
}

func parseDotEnv(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch {
		case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
			if uq, err := strconv.Unquote(v); err == nil {
				v = uq
			} else {
				v = v[1 : len(v)-1]
			}
		case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
			v = v[1 : len(v)-1]
		default:
			if i := strings.Index(v, " #"); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
		}
		out[k] = v
	}
	return out, sc.Err()
}
