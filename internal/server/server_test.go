package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/leepavelich/jolt/internal/auth"
	"github.com/leepavelich/jolt/internal/config"
	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
	jsync "github.com/leepavelich/jolt/internal/sync"
)

type env struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	mock   *jira.Mock
	s      *Server
}

func newEnv(t *testing.T, demo bool, static fstest.MapFS) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "jolt.db"))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := jsync.NewHub()
	engine := jsync.NewEngine(st, hub, time.Hour, log)
	s := &Server{Cfg: config.Config{BaseURL: "http://localhost:8080", ClientID: "cid", ClientSecret: "secret", SyncInterval: time.Hour},
		Store: st, Engine: engine, Hub: hub, Log: log, Auth: auth.NewManager(st, auth.NewOAuth("cid", "secret", "http://localhost:8080/auth/callback"))}
	if static != nil {
		s.Static = static
	}
	var mock *jira.Mock
	if demo {
		mock = jira.NewMock(jira.MockOptions{})
		s.Mock = mock
	}
	srv := httptest.NewServer(s.Handler())
	jar, _ := cookiejar.New(nil)
	e := &env{t: t, srv: srv, mock: mock, s: s,
		client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	t.Cleanup(func() {
		hub.Close()
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Shutdown(ctx)
		st.Close()
	})
	return e
}

func (e *env) do(method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: decoding %q: %v", method, path, data, err)
		}
	}
	return resp.StatusCode
}

func (e *env) login() {
	e.t.Helper()
	var ok map[string]bool
	if code := e.do("POST", "/auth/demo", nil, &ok); code != 200 || !ok["ok"] {
		e.t.Fatalf("demo login: %d %v", code, ok)
	}
}

type sseEvent struct {
	name string
	data string
}

func (e *env) events(boardID string) (<-chan sseEvent, func()) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events?boardId="+boardID, nil)
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		e.t.Fatalf("events: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	ch := make(chan sseEvent, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		var cur sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				cur.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			case line == "" && cur.name != "":
				ch <- cur
				cur = sseEvent{}
			}
		}
	}()
	return ch, func() { cancel(); resp.Body.Close() }
}

func waitFor(t *testing.T, ch <-chan sseEvent, name string, v any) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed waiting for %s", name)
			}
			if ev.name == name {
				if err := json.Unmarshal([]byte(ev.data), v); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-timeout:
			t.Fatalf("timed out waiting for %s", name)
		}
	}
}

func TestMeUnauthenticated(t *testing.T) {
	e := newEnv(t, true, nil)
	var raw map[string]any
	if code := e.do("GET", "/api/me", nil, &raw); code != 200 {
		t.Fatalf("code %d", code)
	}
	if raw["authenticated"] != false || raw["user"] != nil || raw["activeSiteId"] != "" || raw["demoMode"] != true ||
		raw["oauthConfigured"] != true || raw["callbackUrl"] != "http://localhost:8080/auth/callback" {
		t.Fatalf("me: %v", raw)
	}
	if sites, ok := raw["sites"].([]any); !ok || len(sites) != 0 {
		t.Fatalf("sites must be [] not null: %v", raw["sites"])
	}
	if scopes := raw["requiredScopes"].([]any); len(scopes) != len(auth.Scopes) || scopes[0] != "offline_access" {
		t.Fatalf("scopes: %v", scopes)
	}
	if code := e.do("GET", "/api/boards", nil, nil); code != 401 {
		t.Fatalf("boards without session: %d", code)
	}
}

func TestDemoDisabled(t *testing.T) {
	e := newEnv(t, false, nil)
	var body map[string]string
	if code := e.do("POST", "/auth/demo", nil, &body); code != 404 || !strings.Contains(body["error"], "--demo") {
		t.Fatalf("demo disabled: %d %v", code, body)
	}
}

func TestDemoFlowEndToEnd(t *testing.T) {
	e := newEnv(t, true, nil)
	e.login()

	var me meResponse
	e.do("GET", "/api/me", nil, &me)
	if !me.Authenticated || me.User.DisplayName != "Alex Rivera" || me.ActiveSiteID != jira.MockSiteID || len(me.Sites) != 1 {
		t.Fatalf("me: %+v", me)
	}
	var boards struct {
		Boards []map[string]any `json:"boards"`
	}
	if code := e.do("GET", "/api/boards", nil, &boards); code != 200 || len(boards.Boards) != 2 || boards.Boards[0]["projectKey"] != "CORE" {
		t.Fatalf("boards: %d %+v", code, boards)
	}
	var state jsync.State
	if code := e.do("GET", "/api/boards/1/state", nil, &state); code != 200 || len(state.Issues) != 24 {
		t.Fatalf("state: %d %d", code, len(state.Issues))
	}

	events, stop := e.events("1")
	defer stop()
	var status map[string]any
	waitFor(t, events, "sync.status", &status)
	if status["boardId"] != float64(1) || status["status"] != "idle" {
		t.Fatalf("initial status: %v", status)
	}

	var mut struct {
		MutationID string         `json:"mutationId"`
		Issue      map[string]any `json:"issue"`
	}
	code := e.do("POST", "/api/issues/CORE-143/transition", map[string]any{"boardId": 1, "targetStatusId": "10001", "targetStatusName": "In Review", "rankBeforeKey": "CORE-145", "rankAfterKey": ""}, &mut)
	if code != 200 || mut.Issue["statusName"] != "In Review" || !strings.HasPrefix(mut.MutationID, "mut_") {
		t.Fatalf("transition: %d %+v", code, mut)
	}
	var committed map[string]any
	waitFor(t, events, "mutation.committed", &committed)
	if committed["mutationId"] != mut.MutationID {
		t.Fatalf("committed: %v", committed)
	}

	// Rollback demo: needs-resolution straight to Done.
	e.do("POST", "/api/issues/CORE-147/transition", map[string]any{"boardId": 1, "targetStatusId": "10002"}, &mut)
	if mut.Issue["statusName"] != "Done" {
		t.Fatal("optimistic response must show the new status")
	}
	var failed struct {
		MutationID     string           `json:"mutationId"`
		Error          string           `json:"error"`
		RollbackIssues []map[string]any `json:"rollbackIssues"`
	}
	waitFor(t, events, "mutation.failed", &failed)
	if failed.MutationID != mut.MutationID || !strings.Contains(failed.Error, "Resolution field required") ||
		len(failed.RollbackIssues) != 1 || failed.RollbackIssues[0]["statusName"] != "In Progress" {
		t.Fatalf("failed: %+v", failed)
	}

	var patched struct {
		Issue map[string]any `json:"issue"`
	}
	code = e.do("PATCH", "/api/issues/CORE-142", map[string]any{"boardId": 1, "assigneeAccountId": nil, "storyPoints": nil, "priority": "Low", "labels": []string{"perf"}}, &patched)
	if code != 200 || patched.Issue["assignee"] != nil || patched.Issue["storyPoints"] != nil || patched.Issue["priority"] != "Low" {
		t.Fatalf("patch: %d %+v", code, patched)
	}
	waitFor(t, events, "mutation.committed", &committed)
	if remote, _ := e.mock.Issue("CORE-142"); remote.Assignee != nil || remote.StoryPoints != nil {
		t.Fatalf("explicit null must clear in Jira: %+v", remote)
	}

	var moved struct {
		MutationID string           `json:"mutationId"`
		Issues     []map[string]any `json:"issues"`
	}
	code = e.do("POST", "/api/issues/move-sprint", map[string]any{"boardId": 1, "issueKeys": []string{"CORE-153", "CORE-154"}, "sprintId": nil}, &moved)
	if code != 200 || len(moved.Issues) != 2 || moved.Issues[0]["sprintId"] != nil {
		t.Fatalf("move to backlog: %d %+v", code, moved)
	}

	var created struct {
		Issue map[string]any `json:"issue"`
	}
	code = e.do("POST", "/api/boards/1/issues", map[string]any{"summary": "Fix OAuth refresh race", "issueType": "Task", "priority": "Medium", "storyPoints": 2, "sprintId": 241, "labels": []string{"backend"}}, &created)
	if code != 201 || created.Issue["key"] != "CORE-166" || created.Issue["sprintId"] != float64(241) {
		t.Fatalf("create: %d %+v", code, created)
	}
	var createdEv map[string]any
	waitFor(t, events, "issue.created", &createdEv)

	var ts struct {
		Transitions []map[string]any `json:"transitions"`
	}
	if code := e.do("GET", "/api/issues/CORE-144/transitions", nil, &ts); code != 200 || len(ts.Transitions) != 3 || ts.Transitions[0]["toStatusCategory"] == "" {
		t.Fatalf("transitions: %d %+v", code, ts)
	}
	var comments struct {
		Comments []map[string]any `json:"comments"`
	}
	if code := e.do("GET", "/api/issues/CORE-144/comments", nil, &comments); code != 200 || len(comments.Comments) != 2 {
		t.Fatalf("comments: %d %+v", code, comments)
	}
	var comment struct {
		Comment map[string]any `json:"comment"`
	}
	if code := e.do("POST", "/api/issues/CORE-144/comments", map[string]string{"bodyMd": "Deploying now"}, &comment); code != 201 || comment.Comment["bodyMd"] != "Deploying now" {
		t.Fatalf("add comment: %d %+v", code, comment)
	}
	var ok map[string]bool
	if code := e.do("POST", "/api/boards/1/sync?wait=1", nil, &ok); code != 200 || !ok["ok"] {
		t.Fatalf("sync: %d", code)
	}

	if code := e.do("POST", "/auth/logout", nil, &ok); code != 200 {
		t.Fatal("logout")
	}
	if code := e.do("GET", "/api/boards", nil, nil); code != 401 {
		t.Fatal("session should be gone after logout")
	}
}

func TestPatchCostEstimate(t *testing.T) {
	e := newEnv(t, true, nil)
	e.login()
	var state struct {
		Board  map[string]any   `json:"board"`
		Issues []map[string]any `json:"issues"`
	}
	if code := e.do("GET", "/api/boards/1/state", nil, &state); code != 200 || state.Board["costEstimateField"] != "customfield_cost" {
		t.Fatalf("state board: %d %+v", code, state.Board)
	}
	for _, iss := range state.Issues {
		if iss["key"] == "CORE-142" && iss["costEstimate"] != float64(120) {
			t.Fatalf("seeded cost: %+v", iss["costEstimate"])
		}
	}
	events, stop := e.events("1")
	defer stop()
	var status map[string]any
	waitFor(t, events, "sync.status", &status)

	var patched struct {
		MutationID string         `json:"mutationId"`
		Issue      map[string]any `json:"issue"`
	}
	var committed map[string]any
	code := e.do("PATCH", "/api/issues/CORE-142", map[string]any{"boardId": 1, "costEstimate": 1250.5}, &patched)
	if code != 200 || patched.Issue["costEstimate"] != 1250.5 || patched.Issue["storyPoints"] != float64(5) {
		t.Fatalf("set cost: %d %+v", code, patched)
	}
	waitFor(t, events, "mutation.committed", &committed)
	if remote, _ := e.mock.Issue("CORE-142"); remote.CostEstimate == nil || *remote.CostEstimate != 1250.5 {
		t.Fatalf("cost not written to Jira: %+v", remote.CostEstimate)
	}

	code = e.do("PATCH", "/api/issues/CORE-142", map[string]any{"boardId": 1, "costEstimate": nil}, &patched)
	if code != 200 || patched.Issue["costEstimate"] != nil {
		t.Fatalf("clear cost: %d %+v", code, patched)
	}
	waitFor(t, events, "mutation.committed", &committed)
	if remote, _ := e.mock.Issue("CORE-142"); remote.CostEstimate != nil {
		t.Fatalf("explicit null must clear cost in Jira: %v", *remote.CostEstimate)
	}

	if code := e.do("PATCH", "/api/issues/CORE-142", map[string]any{"boardId": 1, "costEstimate": -5}, nil); code != 400 {
		t.Fatalf("negative cost: %d", code)
	}
	if code := e.do("PATCH", "/api/issues/CORE-142", map[string]any{"boardId": 1, "costEstimate": "lots"}, nil); code != 400 {
		t.Fatalf("non-numeric cost: %d", code)
	}

	e.mock.FailNext("update", &jira.APIError{Status: 400, Messages: []string{"Field cannot be set"}})
	code = e.do("PATCH", "/api/issues/CORE-143", map[string]any{"boardId": 1, "costEstimate": 999}, &patched)
	if code != 200 || patched.Issue["costEstimate"] != 999.0 {
		t.Fatalf("optimistic cost: %d %+v", code, patched)
	}
	var failed struct {
		RollbackIssues []map[string]any `json:"rollbackIssues"`
	}
	waitFor(t, events, "mutation.failed", &failed)
	if len(failed.RollbackIssues) != 1 || failed.RollbackIssues[0]["costEstimate"] != float64(70) {
		t.Fatalf("rollback must restore cost: %+v", failed.RollbackIssues)
	}
}

func TestErrorMapping(t *testing.T) {
	e := newEnv(t, true, nil)
	e.login()
	var body map[string]string
	if code := e.do("POST", "/api/issues/CORE-1/transition", map[string]any{"boardId": 1, "targetStatusId": "3"}, &body); code != 404 {
		t.Fatalf("unloaded board: %d %v", code, body)
	}
	e.do("GET", "/api/boards/1/state", nil, nil)
	cases := []struct {
		method, path string
		body         any
		want         int
	}{
		{"POST", "/api/issues/CORE-143/transition", map[string]any{"boardId": 1, "targetStatusId": "999"}, 400},
		{"POST", "/api/issues/NOPE-1/transition", map[string]any{"boardId": 1, "targetStatusId": "3"}, 404},
		{"POST", "/api/issues/CORE-143/rank", map[string]any{"boardId": 1}, 400},
		{"POST", "/api/issues/move-sprint", map[string]any{"boardId": 1, "issueKeys": []string{"CORE-143"}, "sprintId": 12345}, 400},
		{"PATCH", "/api/issues/CORE-143", map[string]any{"boardId": 1, "storyPoints": "lots"}, 400},
		{"PATCH", "/api/issues/CORE-143", map[string]any{"boardId": 1}, 400},
		{"POST", "/api/boards/abc/issues", map[string]any{"summary": "x"}, 400},
		{"POST", "/api/boards/1/issues", map[string]any{"summary": " "}, 400},
		{"GET", "/api/issues/NOPE-1/comments", nil, 404},
		{"POST", "/api/sites/select", map[string]any{"siteId": "other"}, 400},
		{"GET", "/api/nope", nil, 404},
		{"GET", "/api/events", nil, 400},
	}
	for _, c := range cases {
		var out map[string]any
		if code := e.do(c.method, c.path, c.body, &out); code != c.want || out["error"] == "" {
			t.Errorf("%s %s = %d %v, want %d", c.method, c.path, code, out, c.want)
		}
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/issues/CORE-143/transition", strings.NewReader("{bad"))
	resp, _ := e.client.Do(req)
	if resp.StatusCode != 400 {
		t.Fatalf("malformed JSON: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestCrossSiteWritesBlocked(t *testing.T) {
	e := newEnv(t, true, nil)
	for _, h := range []map[string]string{{"Origin": "http://evil.example"}, {"Sec-Fetch-Site": "cross-site"}} {
		req, _ := http.NewRequest("POST", e.srv.URL+"/auth/demo", nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Fatalf("%v: %d", h, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/auth/demo", nil)
	req.Header.Set("Origin", e.srv.URL)
	resp, _ := e.client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("same-origin write: %d", resp.StatusCode)
	}
}

func TestStaticAndSPAFallback(t *testing.T) {
	e := newEnv(t, false, fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	})
	get := func(path string) (int, string, http.Header) {
		resp, err := e.client.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	if code, body, _ := get("/"); code != 200 || body != "<html>app</html>" {
		t.Fatalf("/: %d %q", code, body)
	}
	if code, body, _ := get("/boards/1/backlog"); code != 200 || body != "<html>app</html>" {
		t.Fatalf("spa fallback: %d %q", code, body)
	}
	if code, _, h := get("/assets/app-1.js"); code != 200 || !strings.Contains(h.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %v", code, h)
	}
	if code, _, _ := get("/assets/missing.js"); code != 404 {
		t.Fatalf("missing asset should 404, got %d", code)
	}
	if code, _, _ := get("/api/nope"); code != 404 {
		t.Fatal("api 404")
	}

	empty := newEnv(t, false, fstest.MapFS{".gitkeep": {}})
	resp, _ := empty.client.Get(empty.srv.URL + "/")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "frontend has not been built") {
		t.Fatalf("placeholder: %d %s", resp.StatusCode, b)
	}
}

// fakeAtlassian serves the OAuth, resources, myself and agile endpoints.
func fakeAtlassian(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["code"] != "the-code" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "refresh_token": "rt-1", "expires_in": 3600})
	})
	mux.HandleFunc("GET /oauth/token/accessible-resources", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{{"id": "cloud-1", "name": "Acme", "url": "https://acme.atlassian.net", "scopes": []string{"read:jira-work"}}})
	})
	mux.HandleFunc("GET /ex/jira/cloud-1/rest/api/3/myself", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"accountId": "acc-1", "displayName": "Ada Lovelace", "emailAddress": "ada@example.com"})
	})
	mux.HandleFunc("GET /ex/jira/cloud-1/rest/agile/1.0/board", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"isLast": true, "values": []any{map[string]any{"id": 42, "name": "Eng", "type": "scrum",
			"location": map[string]any{"projectKey": "ENG", "projectName": "Engineering"}}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestOAuthLoginAndCallback(t *testing.T) {
	e := newEnv(t, false, nil)
	atl := fakeAtlassian(t)
	e.s.Auth.CurrentOAuth().Endpoints = auth.Endpoints{Authorize: "https://auth.atlassian.com/authorize", Token: atl.URL + "/oauth/token",
		Resources: atl.URL + "/oauth/token/accessible-resources", JiraAPI: atl.URL + "/ex/jira", Me: atl.URL + "/me"}
	e.s.NewClient = func(site model.Site, tokens jira.TokenSource) jira.Provider {
		c := jira.NewClient(site.ID, site.URL, tokens)
		c.BaseURL = atl.URL + "/ex/jira/" + site.ID
		return c
	}

	resp, err := e.client.Get(e.srv.URL + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	state := loc.Query().Get("state")
	if resp.StatusCode != 302 || loc.Host != "auth.atlassian.com" || len(state) < 32 {
		t.Fatalf("login redirect: %d %s", resp.StatusCode, loc)
	}
	var stateCookieSet bool
	for _, c := range resp.Cookies() {
		if c.Name == stateCookie && c.HttpOnly && c.SameSite == http.SameSiteLaxMode {
			stateCookieSet = true
		}
	}
	if !stateCookieSet {
		t.Fatal("state cookie must be HttpOnly + SameSite=Lax")
	}

	resp, _ = e.client.Get(e.srv.URL + "/auth/callback?code=the-code&state=wrong")
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatal("state mismatch must be rejected")
	}
	// The failed callback cleared the state cookie; start over.
	resp, _ = e.client.Get(e.srv.URL + "/auth/login")
	resp.Body.Close()
	loc, _ = url.Parse(resp.Header.Get("Location"))
	resp, _ = e.client.Get(e.srv.URL + "/auth/callback?code=the-code&state=" + url.QueryEscape(loc.Query().Get("state")))
	resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/" {
		t.Fatalf("callback: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			session = c
		}
	}
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Secure {
		t.Fatalf("session cookie: %+v", session)
	}
	var me meResponse
	e.do("GET", "/api/me", nil, &me)
	if !me.Authenticated || me.User.DisplayName != "Ada Lovelace" || me.ActiveSiteID != "cloud-1" || me.DemoMode {
		t.Fatalf("me: %+v", me)
	}
	var boards struct {
		Boards []map[string]any `json:"boards"`
	}
	if code := e.do("GET", "/api/boards", nil, &boards); code != 200 || len(boards.Boards) != 1 || boards.Boards[0]["projectKey"] != "ENG" {
		t.Fatalf("live boards: %d %+v", code, boards)
	}
}

func TestSecureCookieOnHTTPS(t *testing.T) {
	s := &Server{Cfg: config.Config{BaseURL: "https://jolt.example.com"}}
	rec := httptest.NewRecorder()
	s.setCookie(rec, sessionCookie, "v", "/", time.Hour)
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
		t.Fatal("https base URL must set Secure cookies")
	}
}
