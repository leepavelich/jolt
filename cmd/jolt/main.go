// Command jolt serves a fast local Jira board backed by a SQLite cache.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/leepavelich/jolt/internal/auth"
	"github.com/leepavelich/jolt/internal/config"
	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/server"
	"github.com/leepavelich/jolt/internal/store"
	jsync "github.com/leepavelich/jolt/internal/sync"
	"github.com/leepavelich/jolt/web"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "jolt:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if os.Getenv("JOLT_DEBUG") != "" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("opening database %s: %w", cfg.DBPath, err)
	}
	defer st.Close()
	if n, err := st.DeleteSessionsOlderThan(context.Background(), time.Now().Add(-90*24*time.Hour)); err == nil && n > 0 {
		log.Info("pruned idle sessions", "count", n)
	}

	oauth, err := auth.Resolve(context.Background(), cfg, st)
	if err != nil {
		return fmt.Errorf("loading sign-in settings: %w", err)
	}
	authMode := config.AuthModeNone
	if oauth != nil {
		authMode = oauth.Mode()
	}
	hub := jsync.NewHub()
	engine := jsync.NewEngine(st, hub, cfg.SyncInterval, log)
	if err := engine.Start(context.Background()); err != nil {
		return err
	}

	var mock *jira.Mock
	if cfg.Demo {
		mock = jira.NewMock(jira.MockOptions{WriteLatency: 150 * time.Millisecond, ReadLatency: 40 * time.Millisecond, ActivityInterval: 45 * time.Second})
		defer mock.Close()
	}
	static, err := web.DistFS()
	if err != nil {
		return err
	}
	if _, err := fs.Stat(static, "index.html"); err != nil {
		log.Warn("frontend not built; serving a placeholder page (run `make build`)")
	}

	srv := &server.Server{Cfg: cfg, Store: st, Auth: auth.NewManager(st, oauth), Engine: engine, Hub: hub, Mock: mock, Log: log, Static: static}
	httpSrv := &http.Server{Addr: cfg.Addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	httpSrv.RegisterOnShutdown(hub.Close)

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	log.Info("jolt listening", "addr", "http://"+ln.Addr().String(), "baseURL", cfg.BaseURL, "db", cfg.DBPath,
		"auth", authMode, "demo", cfg.Demo, "syncInterval", cfg.SyncInterval)
	if oauth == nil && !cfg.Demo {
		log.Warn("no sign-in method configured and demo mode off: choose one on the setup screen, set JOLT_AUTH_BROKER_URL or ATLASSIAN_CLIENT_ID/SECRET, or try --demo")
	}
	if authMode == config.AuthModeBroker && !cfg.LoopbackCallback() {
		log.Warn("auth brokers only redirect to http://localhost or http://127.0.0.1 callbacks; sign-in will fail", "callback", cfg.CallbackURL())
	}

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.Serve(ln) }()
	if cfg.Open {
		go openBrowser(cfg.BaseURL)
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-sigCtx.Done():
	}
	stop()
	log.Info("shutting down: draining in-flight Jira writes")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Warn("http shutdown", "err", err)
	}
	if err := engine.Shutdown(ctx); err != nil {
		log.Warn("engine shutdown", "err", err)
	}
	log.Info("bye")
	return nil
}

func openBrowser(u string) {
	time.Sleep(300 * time.Millisecond)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}
