// Package server exposes the CONTRACT.md JSON API, the SSE stream and the
// embedded frontend.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/leepavelich/jolt/internal/auth"
	"github.com/leepavelich/jolt/internal/config"
	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
	jsync "github.com/leepavelich/jolt/internal/sync"
)

const (
	sessionCookie = "jolt_session"
	stateCookie   = "jolt_oauth_state"
	sessionMaxAge = 90 * 24 * time.Hour
	pingInterval  = 15 * time.Second
)

type Server struct {
	Cfg    config.Config
	Store  *store.Store
	Auth   *auth.Manager
	Engine *jsync.Engine
	Hub    *jsync.Hub
	// Mock backs demo sessions; nil unless demo mode is enabled.
	Mock *jira.Mock
	Log  *slog.Logger
	// Static is the built frontend (web.DistFS()); may be nil or empty.
	Static fs.FS
	// NewClient builds live providers (overridable in tests).
	NewClient func(site model.Site, tokens jira.TokenSource) jira.Provider

	clientsMu gosync.Mutex
	clients   map[string]jira.Provider
}

// Handler builds the HTTP handler with all routes.
func (s *Server) Handler() http.Handler {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.NewClient == nil {
		s.NewClient = func(site model.Site, tokens jira.TokenSource) jira.Provider {
			return jira.NewClient(site.ID, site.URL, tokens)
		}
	}
	s.clients = map[string]jira.Provider{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("POST /api/auth/config", s.handleAuthConfig)
	mux.HandleFunc("GET /auth/login", s.handleLogin)
	mux.HandleFunc("GET /auth/callback", s.handleCallback)
	mux.HandleFunc("POST /auth/demo", s.handleDemo)
	mux.HandleFunc("POST /auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/sites/select", s.handleSelectSite)
	mux.HandleFunc("GET /api/boards", s.withJira(s.handleBoards))
	mux.HandleFunc("GET /api/boards/{boardId}/state", s.withJira(s.handleBoardState))
	mux.HandleFunc("POST /api/boards/{boardId}/sync", s.withJira(s.handleBoardSync))
	mux.HandleFunc("POST /api/boards/{boardId}/issues", s.withJira(s.handleCreateIssue))
	mux.HandleFunc("POST /api/issues/move-sprint", s.withJira(s.handleMoveSprint))
	mux.HandleFunc("POST /api/issues/{key}/transition", s.withJira(s.handleTransition))
	mux.HandleFunc("POST /api/issues/{key}/rank", s.withJira(s.handleRank))
	mux.HandleFunc("PATCH /api/issues/{key}", s.withJira(s.handlePatchIssue))
	mux.HandleFunc("GET /api/issues/{key}/transitions", s.withJira(s.handleTransitions))
	mux.HandleFunc("GET /api/issues/{key}/comments", s.withJira(s.handleComments))
	mux.HandleFunc("POST /api/issues/{key}/comments", s.withJira(s.handleAddComment))
	mux.HandleFunc("GET /api/events", s.withJira(s.handleEvents))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such API endpoint: "+r.Method+" "+r.URL.Path)
	})
	mux.Handle("/", s.staticHandler())
	return s.guard(mux)
}

// guard rejects cross-origin writes (cookies are SameSite=Lax, but other
// localhost ports count as same-site) and logs requests.
func (s *Server) guard(next http.Handler) http.Handler {
	base, _ := url.Parse(s.Cfg.BaseURL)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				writeError(w, http.StatusForbidden, "cross-site request blocked")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || (u.Host != r.Host && (base == nil || u.Host != base.Host)) {
					writeError(w, http.StatusForbidden, "cross-origin request blocked")
					return
				}
			}
			r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		}
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/events" {
			s.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start))
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeErr maps domain errors to HTTP statuses.
func (s *Server) writeErr(w http.ResponseWriter, err error) {
	var apiErr *jira.APIError
	var maxBytes *http.MaxBytesError
	switch {
	case errors.Is(err, jsync.ErrInvalid):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), jsync.ErrInvalid.Error()+": "))
	case errors.As(err, &maxBytes):
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
	case errors.Is(err, jira.ErrReauth):
		writeError(w, http.StatusUnauthorized, jira.ErrReauth.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, jsync.ErrShuttingDown):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, context.Canceled):
		writeError(w, 499, "request cancelled")
	case errors.As(err, &apiErr):
		status := http.StatusBadGateway
		if apiErr.Status == 400 || apiErr.Status == 403 || apiErr.Status == 404 {
			status = apiErr.Status
		}
		writeError(w, status, "Jira: "+apiErr.Error())
	default:
		s.Log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			return err
		}
		return fmt.Errorf("%w: malformed JSON body: %v", jsync.ErrInvalid, err)
	}
	return nil
}

func (s *Server) setCookie(w http.ResponseWriter, name, value, path string, maxAge time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: path, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Cfg.SecureCookies()}
	if maxAge < 0 {
		c.MaxAge = -1
	} else {
		c.MaxAge = int(maxAge.Seconds())
	}
	http.SetCookie(w, c)
}

// session returns the caller's session, or ErrNotFound when signed out.
func (s *Server) session(r *http.Request) (store.Session, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.Session{}, store.ErrNotFound
	}
	sess, err := s.Auth.Lookup(r.Context(), c.Value)
	if err != nil {
		return store.Session{}, err
	}
	if sess.IsDemo && s.Mock == nil {
		return store.Session{}, store.ErrNotFound
	}
	return sess, nil
}

func (s *Server) provider(sess store.Session, site model.Site) jira.Provider {
	if sess.IsDemo {
		return s.Mock
	}
	key := sess.ID + "|" + site.ID
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	p, ok := s.clients[key]
	if !ok {
		p = s.NewClient(site, s.Auth.Tokens(sess.ID))
		s.clients[key] = p
	}
	return p
}

func (s *Server) forgetClients(sessionID string) {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	for k := range s.clients {
		if strings.HasPrefix(k, sessionID+"|") {
			delete(s.clients, k)
		}
	}
}

type jiraHandler func(w http.ResponseWriter, r *http.Request, sess store.Session, js jsync.Session)

// withJira requires a signed-in session with an active site.
func (s *Server) withJira(h jiraHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, err := s.session(r)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "not signed in")
			return
		}
		if err != nil {
			s.writeErr(w, err)
			return
		}
		site, ok := sess.ActiveSite()
		if !ok {
			writeError(w, http.StatusConflict, "no Jira site selected")
			return
		}
		h(w, r, sess, jsync.Session{SiteID: site.ID, Provider: s.provider(sess, site)})
	}
}

type meResponse struct {
	Authenticated    bool         `json:"authenticated"`
	OAuthConfigured  bool         `json:"oauthConfigured"`
	AuthMode         string       `json:"authMode"`
	AuthBrokerURL    string       `json:"authBrokerUrl"`
	CanConfigureAuth bool         `json:"canConfigureAuth"`
	DemoMode         bool         `json:"demoMode"`
	CallbackURL      string       `json:"callbackUrl"`
	RequiredScopes   []string     `json:"requiredScopes"`
	User             *model.User  `json:"user"`
	Sites            []model.Site `json:"sites"`
	ActiveSiteID     string       `json:"activeSiteId"`
}

func (s *Server) me(r *http.Request) (meResponse, error) {
	resp := meResponse{
		AuthMode: config.AuthModeNone, CanConfigureAuth: !s.Cfg.LockAuthConfig, DemoMode: s.Mock != nil,
		CallbackURL: s.Cfg.CallbackURL(), RequiredScopes: auth.Scopes, Sites: []model.Site{},
	}
	if oauth := s.Auth.CurrentOAuth(); oauth != nil {
		resp.AuthMode, resp.AuthBrokerURL = oauth.Mode(), oauth.BrokerURL
	}
	resp.OAuthConfigured = resp.AuthMode != config.AuthModeNone
	sess, err := s.session(r)
	if errors.Is(err, store.ErrNotFound) {
		return resp, nil
	}
	if err != nil {
		return meResponse{}, err
	}
	resp.Authenticated, resp.User, resp.ActiveSiteID = true, sess.User, sess.ActiveSiteID
	if sess.Sites != nil {
		resp.Sites = sess.Sites
	}
	return resp, nil
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	resp, err := s.me(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAuthConfig chooses the sign-in method from the app. The choice is
// saved in SQLite and takes effect immediately.
func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.LockAuthConfig {
		writeError(w, http.StatusForbidden, "sign-in settings are locked (JOLT_LOCK_AUTH_CONFIG)")
		return
	}
	var body struct {
		Mode         string `json:"mode"`
		BrokerURL    string `json:"brokerUrl"`
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
	}
	if err := decode(r, &body); err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	var settings store.AuthSettings
	switch strings.TrimSpace(body.Mode) {
	case config.AuthModeBroker:
		u, err := config.ValidateBrokerURL(body.BrokerURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if !s.Cfg.LoopbackCallback() {
			writeError(w, http.StatusBadRequest, "an auth broker only redirects to http://localhost:<port> or http://127.0.0.1:<port>, but Jolt's callback is "+s.Cfg.CallbackURL())
			return
		}
		settings = store.AuthSettings{Mode: config.AuthModeBroker, BrokerURL: u}
	case config.AuthModeDirect:
		settings = store.AuthSettings{Mode: config.AuthModeDirect, ClientID: strings.TrimSpace(body.ClientID), ClientSecret: strings.TrimSpace(body.ClientSecret)}
		if settings.ClientID == "" || settings.ClientSecret == "" {
			writeError(w, http.StatusBadRequest, "clientId and clientSecret are required")
			return
		}
	case "clear":
		if err := s.Store.ClearAuthSettings(ctx); err != nil {
			s.writeErr(w, err)
			return
		}
		s.Auth.SetOAuth(auth.FromConfig(s.Cfg))
	default:
		writeError(w, http.StatusBadRequest, `mode must be "broker", "direct" or "clear"`)
		return
	}
	if settings.Mode != "" {
		if err := s.Store.SaveAuthSettings(ctx, settings); err != nil {
			s.writeErr(w, err)
			return
		}
		s.Auth.SetOAuth(auth.FromSettings(settings, s.Cfg.CallbackURL()))
	}
	s.Log.Info("sign-in settings changed", "mode", body.Mode)
	s.handleMe(w, r)
}

func (s *Server) redirectError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/?error="+url.QueryEscape(msg), http.StatusFound)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	oauth := s.Auth.CurrentOAuth()
	if oauth == nil {
		s.redirectError(w, r, "Atlassian sign-in is not configured: choose a sign-in method in Jolt, or set JOLT_AUTH_BROKER_URL or ATLASSIAN_CLIENT_ID and ATLASSIAN_CLIENT_SECRET")
		return
	}
	state := auth.RandomToken(32)
	verifier, challenge := auth.GeneratePKCE()
	s.setCookie(w, stateCookie, state+"."+verifier, "/auth", 10*time.Minute)
	http.Redirect(w, r, oauth.AuthorizeURLWithPKCE(state, challenge), http.StatusFound)
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.setCookie(w, stateCookie, "", "/auth", -1)
	if e := q.Get("error"); e != "" {
		s.redirectError(w, r, "Atlassian sign-in failed: "+strings.TrimSpace(e+" "+q.Get("error_description")))
		return
	}
	c, err := r.Cookie(stateCookie)
	var state, verifier string
	if err == nil {
		state, verifier, _ = strings.Cut(c.Value, ".")
	}
	if state == "" || verifier == "" || q.Get("state") == "" || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 {
		s.redirectError(w, r, "Sign-in expired or was started in another browser. Please try again.")
		return
	}
	oauth := s.Auth.CurrentOAuth()
	if oauth == nil {
		s.redirectError(w, r, "Atlassian sign-in is not configured")
		return
	}
	ctx := r.Context()
	tok, err := oauth.ExchangeWithVerifier(ctx, q.Get("code"), verifier)
	if err != nil {
		s.Log.Warn("oauth exchange failed", "err", err)
		s.redirectError(w, r, "Could not complete Atlassian sign-in: "+err.Error())
		return
	}
	sites, err := oauth.AccessibleResources(ctx, tok.AccessToken)
	if err != nil {
		s.redirectError(w, r, "Could not list your Jira sites: "+err.Error())
		return
	}
	if len(sites) == 0 {
		s.redirectError(w, r, "This Atlassian account has no Jira sites that granted Jolt access.")
		return
	}
	user, err := oauth.Me(ctx, tok.AccessToken, sites[0].ID)
	if err != nil {
		s.redirectError(w, r, "Could not load your Atlassian profile: "+err.Error())
		return
	}
	cookie, err := s.Auth.CreateSession(ctx, store.Session{
		User: &user, Sites: sites, ActiveSiteID: sites[0].ID,
		AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken, TokenExpiresAt: tok.ExpiresAt,
	})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.setCookie(w, sessionCookie, cookie, "/", sessionMaxAge)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleDemo(w http.ResponseWriter, r *http.Request) {
	if s.Mock == nil {
		writeError(w, http.StatusNotFound, "demo mode is disabled; start jolt with --demo or JOLT_DEMO=1")
		return
	}
	cookie, err := s.Auth.CreateDemoSession(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.setCookie(w, sessionCookie, cookie, "/", sessionMaxAge)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		id := auth.SessionKey(c.Value)
		s.forgetClients(id)
		if err := s.Auth.Logout(r.Context(), id); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	s.setCookie(w, sessionCookie, "", "/", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSelectSite(w http.ResponseWriter, r *http.Request) {
	sess, err := s.session(r)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var body struct {
		SiteID string `json:"siteId"`
	}
	if err := decode(r, &body); err != nil {
		s.writeErr(w, err)
		return
	}
	sess.ActiveSiteID = body.SiteID
	site, ok := sess.ActiveSite()
	if !ok {
		writeError(w, http.StatusBadRequest, "siteId is not one of your Jira sites")
		return
	}
	if err := s.Store.SetActiveSite(r.Context(), sess.ID, site.ID); err != nil {
		s.writeErr(w, err)
		return
	}
	js := jsync.Session{SiteID: site.ID, Provider: s.provider(sess, site)}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := s.Engine.RefreshBoards(ctx, js); err != nil {
			s.Log.Debug("board refresh after site switch failed", "err", err)
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "activeSiteId": site.ID})
}

func (s *Server) handleBoards(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	boards, err := s.Engine.Boards(r.Context(), js)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"boards": boards})
}

func boardIDParam(r *http.Request, raw string) (int, error) {
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: invalid boardId %q", jsync.ErrInvalid, raw)
	}
	return id, nil
}

func truthy(v string) bool { b, _ := strconv.ParseBool(v); return b }

func (s *Server) handleBoardState(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	id, err := boardIDParam(r, r.PathValue("boardId"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	state, err := s.Engine.BoardState(r.Context(), js, id, truthy(r.URL.Query().Get("refresh")))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleBoardSync(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	id, err := boardIDParam(r, r.PathValue("boardId"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Engine.Activate(js, id)
	if truthy(r.URL.Query().Get("wait")) {
		if err := s.Engine.Sync(r.Context(), js, id, true); err != nil {
			s.writeErr(w, err)
			return
		}
	} else {
		s.Engine.SyncAsync(js, id, true)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type mutationResponse struct {
	MutationID string       `json:"mutationId"`
	Issue      *model.Issue `json:"issue,omitempty"`
}

func (s *Server) handleTransition(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	var req jsync.TransitionRequest
	if err := decode(r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	id, iss, err := s.Engine.Transition(r.Context(), js, r.PathValue("key"), req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mutationResponse{MutationID: id, Issue: &iss})
}

func (s *Server) handleRank(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	var req jsync.RankRequest
	if err := decode(r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	id, iss, err := s.Engine.Rank(r.Context(), js, r.PathValue("key"), req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mutationResponse{MutationID: id, Issue: &iss})
}

func (s *Server) handleMoveSprint(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	var req jsync.MoveSprintRequest
	if err := decode(r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	id, issues, err := s.Engine.MoveSprint(r.Context(), js, req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mutationId": id, "issues": issues})
}

// parsePatch reads a partial update where explicit null clears a field.
func parsePatch(r *http.Request) (int, jira.IssueUpdate, error) {
	var raw map[string]json.RawMessage
	if err := decode(r, &raw); err != nil {
		return 0, jira.IssueUpdate{}, err
	}
	var upd jira.IssueUpdate
	var boardID int
	bad := func(field string, err error) error {
		return fmt.Errorf("%w: invalid %s: %v", jsync.ErrInvalid, field, err)
	}
	isNull := func(b json.RawMessage) bool { return strings.TrimSpace(string(b)) == "null" }
	for k, v := range raw {
		switch k {
		case "boardId":
			if err := json.Unmarshal(v, &boardID); err != nil {
				return 0, upd, bad(k, err)
			}
		case "summary":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return 0, upd, bad(k, err)
			}
			upd.Summary = &s
		case "descriptionMd":
			var s *string
			if err := json.Unmarshal(v, &s); err != nil {
				return 0, upd, bad(k, err)
			}
			if s == nil {
				s = new(string)
			}
			upd.DescriptionMD = s
		case "assigneeAccountId":
			upd.AssigneeSet = true
			if !isNull(v) {
				var s string
				if err := json.Unmarshal(v, &s); err != nil {
					return 0, upd, bad(k, err)
				}
				if s != "" {
					upd.AssigneeAccountID = &s
				}
			}
		case "storyPoints":
			upd.StoryPointsSet = true
			if !isNull(v) {
				var f float64
				if err := json.Unmarshal(v, &f); err != nil {
					return 0, upd, bad(k, err)
				}
				upd.StoryPoints = &f
			}
		case "costEstimate":
			upd.CostEstimateSet = true
			if !isNull(v) {
				var f float64
				if err := json.Unmarshal(v, &f); err != nil {
					return 0, upd, bad(k, err)
				}
				upd.CostEstimate = &f
			}
		case "priority":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return 0, upd, bad(k, err)
			}
			if s != "" {
				upd.Priority = &s
			}
		case "labels":
			var labels []string
			if err := json.Unmarshal(v, &labels); err != nil {
				return 0, upd, bad(k, err)
			}
			clean := []string{}
			for _, l := range labels {
				l = strings.ReplaceAll(strings.TrimSpace(l), " ", "-")
				if l != "" {
					clean = append(clean, l)
				}
			}
			upd.Labels = &clean
		}
	}
	return boardID, upd, nil
}

func (s *Server) handlePatchIssue(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	boardID, upd, err := parsePatch(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	id, iss, err := s.Engine.Update(r.Context(), js, boardID, r.PathValue("key"), upd)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mutationResponse{MutationID: id, Issue: &iss})
}

func (s *Server) handleCreateIssue(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	id, err := boardIDParam(r, r.PathValue("boardId"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var in jira.CreateIssueInput
	if err := decode(r, &in); err != nil {
		s.writeErr(w, err)
		return
	}
	iss, err := s.Engine.CreateIssue(r.Context(), js, id, in)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"issue": iss})
}

func (s *Server) handleTransitions(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	ts, err := s.Engine.Transitions(r.Context(), js, r.PathValue("key"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if ts == nil {
		ts = []model.Transition{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"transitions": ts})
}

func (s *Server) handleComments(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	cs, err := js.Provider.ListComments(r.Context(), r.PathValue("key"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if cs == nil {
		cs = []model.Comment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": cs})
}

func (s *Server) handleAddComment(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	var body struct {
		BodyMD string `json:"bodyMd"`
	}
	if err := decode(r, &body); err != nil {
		s.writeErr(w, err)
		return
	}
	if strings.TrimSpace(body.BodyMD) == "" {
		writeError(w, http.StatusBadRequest, "bodyMd is required")
		return
	}
	c, err := js.Provider.AddComment(r.Context(), r.PathValue("key"), body.BodyMD)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"comment": c})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, _ store.Session, js jsync.Session) {
	boardID, err := boardIDParam(r, r.URL.Query().Get("boardId"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Time{})
	sub, unsubscribe := s.Hub.Subscribe(js.SiteID, boardID)
	defer unsubscribe()
	s.Engine.Activate(js, boardID)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	info := s.Engine.SyncInfo(r.Context(), js.SiteID, boardID)
	status, _ := json.Marshal(struct {
		BoardID int `json:"boardId"`
		model.SyncInfo
	}{boardID, info})
	if _, err := fmt.Fprintf(w, "retry: 2000\n\nevent: sync.status\ndata: %s\n\n", status); err != nil {
		return
	}
	rc.Flush()

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, ev.Data); err != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			s.Engine.Activate(js, boardID)
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
