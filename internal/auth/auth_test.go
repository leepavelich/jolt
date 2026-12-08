package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
)

// fakeAtlassian issues rotating refresh tokens: each refresh token works once.
type fakeAtlassian struct {
	mu        sync.Mutex
	valid     map[string]bool
	gen       int
	refreshes atomic.Int32
	delay     time.Duration
	srv       *httptest.Server
}

func newFakeAtlassian(t *testing.T) *fakeAtlassian {
	f := &fakeAtlassian{valid: map[string]bool{"rt-0": true}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["client_id"] != "cid" || body["client_secret"] != "secret" {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"error": "access_denied"})
			return
		}
		switch body["grant_type"] {
		case "authorization_code":
			if body["code"] != "good-code" || body["redirect_uri"] != "http://localhost:8080/auth/callback" {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "at-0", "refresh_token": "rt-0", "expires_in": 3600})
		case "refresh_token":
			f.refreshes.Add(1)
			time.Sleep(f.delay)
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.valid[body["refresh_token"]] {
				w.WriteHeader(403)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "Unknown or invalid refresh token."})
				return
			}
			delete(f.valid, body["refresh_token"])
			f.gen++
			next := fmt.Sprintf("rt-%d", f.gen)
			f.valid[next] = true
			json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("at-%d", f.gen), "refresh_token": next, "expires_in": 3600})
		}
	})
	mux.HandleFunc("GET /oauth/token/accessible-resources", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-0" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "cloud-1", "name": "Acme", "url": "https://acme.atlassian.net/", "scopes": []string{"read:jira-work"}},
			{"id": "conf-1", "name": "Wiki", "url": "https://acme.atlassian.net/wiki", "scopes": []string{"read:confluence-content.all"}},
		})
	})
	mux.HandleFunc("GET /ex/jira/{cloud}/rest/api/3/myself", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("cloud") == "broken" {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"accountId": "acc-1", "displayName": "Ada", "emailAddress": "ada@example.com",
			"avatarUrls": map[string]string{"48x48": "https://avatar/48"}})
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"account_id": "acc-1", "name": "Ada (me)", "email": "ada@example.com"})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAtlassian) oauth() *OAuth {
	o := NewOAuth("cid", "secret", "http://localhost:8080/auth/callback")
	o.Endpoints = Endpoints{
		Authorize: "https://auth.atlassian.com/authorize",
		Token:     f.srv.URL + "/oauth/token",
		Resources: f.srv.URL + "/oauth/token/accessible-resources",
		JiraAPI:   f.srv.URL + "/ex/jira",
		Me:        f.srv.URL + "/me",
	}
	return o
}

func newManager(t *testing.T, f *fakeAtlassian) *Manager {
	st, err := store.Open(filepath.Join(t.TempDir(), "jolt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return NewManager(st, f.oauth())
}

func TestAuthorizeURL(t *testing.T) {
	u, err := url.Parse(NewOAuth("cid", "secret", "http://localhost:8080/auth/callback").AuthorizeURL("st8"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "auth.atlassian.com" || u.Path != "/authorize" || q.Get("audience") != "api.atlassian.com" || q.Get("response_type") != "code" ||
		q.Get("prompt") != "consent" || q.Get("state") != "st8" || q.Get("client_id") != "cid" || q.Get("redirect_uri") != "http://localhost:8080/auth/callback" {
		t.Fatalf("authorize url: %s", u)
	}
	if q.Get("scope") != strings.Join(Scopes, " ") || !strings.Contains(q.Get("scope"), "offline_access") {
		t.Fatalf("scopes: %s", q.Get("scope"))
	}
}

func TestExchangeResourcesAndMe(t *testing.T) {
	f := newFakeAtlassian(t)
	o := f.oauth()
	ctx := context.Background()
	tok, err := o.Exchange(ctx, "good-code")
	if err != nil || tok.AccessToken != "at-0" || tok.RefreshToken != "rt-0" || time.Until(tok.ExpiresAt) < 59*time.Minute {
		t.Fatalf("exchange: %+v %v", tok, err)
	}
	if _, err := o.Exchange(ctx, "bad"); !errors.Is(err, jira.ErrReauth) {
		t.Fatalf("bad code: %v", err)
	}
	sites, err := o.AccessibleResources(ctx, tok.AccessToken)
	if err != nil || len(sites) != 1 || sites[0].ID != "cloud-1" || sites[0].URL != "https://acme.atlassian.net" {
		t.Fatalf("sites: %+v %v", sites, err)
	}
	me, err := o.Me(ctx, tok.AccessToken, "cloud-1")
	if err != nil || me.DisplayName != "Ada" || me.AvatarURL != "https://avatar/48" {
		t.Fatalf("me: %+v %v", me, err)
	}
	me, err = o.Me(ctx, tok.AccessToken, "broken")
	if err != nil || me.DisplayName != "Ada (me)" {
		t.Fatalf("me fallback: %+v %v", me, err)
	}
}

func createExpiredSession(t *testing.T, m *Manager) string {
	t.Helper()
	cookie, err := m.CreateSession(context.Background(), store.Session{
		User: &model.User{AccountID: "acc-1"}, Sites: []model.Site{{ID: "cloud-1"}}, ActiveSiteID: "cloud-1",
		AccessToken: "at-0", RefreshToken: "rt-0", TokenExpiresAt: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	return SessionKey(cookie)
}

func TestConcurrentTokenCallsRefreshOnce(t *testing.T) {
	f := newFakeAtlassian(t)
	f.delay = 20 * time.Millisecond
	m := newManager(t, f)
	id := createExpiredSession(t, m)

	var wg sync.WaitGroup
	tokens := make([]string, 50)
	errs := make([]error, 50)
	for i := range 50 {
		wg.Go(func() {
			// Separate lookups must still share one token source.
			tokens[i], errs[i] = m.Tokens(id).Token(context.Background())
		})
	}
	wg.Wait()
	for i := range 50 {
		if errs[i] != nil || tokens[i] != "at-1" {
			t.Fatalf("caller %d: token %q err %v", i, tokens[i], errs[i])
		}
	}
	if n := f.refreshes.Load(); n != 1 {
		t.Fatalf("refreshed %d times, want exactly 1 (rotating tokens would be invalidated)", n)
	}
	sess, _ := m.Store.GetSession(context.Background(), id)
	if sess.AccessToken != "at-1" || sess.RefreshToken != "rt-1" || time.Until(sess.TokenExpiresAt) < 59*time.Minute {
		t.Fatalf("rotated tokens not persisted: %+v", sess)
	}
}

func TestRefreshAfter401SkipsWhenAlreadyRotated(t *testing.T) {
	f := newFakeAtlassian(t)
	m := newManager(t, f)
	id := createExpiredSession(t, m)
	ts := m.Tokens(id)
	ctx := context.Background()

	fresh, err := ts.Token(ctx)
	if err != nil || fresh != "at-1" {
		t.Fatalf("first refresh: %s %v", fresh, err)
	}
	// A request that was in flight with the old token gets a 401: it must
	// receive the already-rotated token, not spend rt-1.
	got, err := ts.Refresh(ctx, "at-0")
	if err != nil || got != "at-1" || f.refreshes.Load() != 1 {
		t.Fatalf("stale 401 refresh: %s %v refreshes=%d", got, err, f.refreshes.Load())
	}
	// A 401 on the current token forces a real refresh with the rotated token.
	got, err = ts.Refresh(ctx, "at-1")
	if err != nil || got != "at-2" || f.refreshes.Load() != 2 {
		t.Fatalf("forced refresh: %s %v refreshes=%d", got, err, f.refreshes.Load())
	}
	sess, _ := m.Store.GetSession(ctx, id)
	if sess.RefreshToken != "rt-2" {
		t.Fatalf("refresh token not rotated in DB: %s", sess.RefreshToken)
	}
}

func TestRefreshSurvivesCallerCancellation(t *testing.T) {
	f := newFakeAtlassian(t)
	f.delay = 50 * time.Millisecond
	m := newManager(t, f)
	id := createExpiredSession(t, m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	m.Tokens(id).Token(ctx)
	sess, _ := m.Store.GetSession(context.Background(), id)
	if sess.RefreshToken != "rt-1" {
		t.Fatalf("a cancelled request must not lose the rotated refresh token, got %q", sess.RefreshToken)
	}
}

func TestInvalidRefreshTokenNeedsReauth(t *testing.T) {
	f := newFakeAtlassian(t)
	m := newManager(t, f)
	cookie, _ := m.CreateSession(context.Background(), store.Session{AccessToken: "x", RefreshToken: "revoked", TokenExpiresAt: time.Now()})
	if _, err := m.Tokens(SessionKey(cookie)).Token(context.Background()); !errors.Is(err, jira.ErrReauth) {
		t.Fatalf("want ErrReauth, got %v", err)
	}
	if _, err := m.Tokens("no-such-session").Token(context.Background()); !errors.Is(err, jira.ErrReauth) {
		t.Fatalf("missing session: %v", err)
	}
}

func TestSessionCookieIsHashedAtRest(t *testing.T) {
	f := newFakeAtlassian(t)
	m := newManager(t, f)
	cookie, err := m.CreateDemoSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Store.GetSession(context.Background(), cookie); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("raw cookie value must not be the database key")
	}
	sess, err := m.Lookup(context.Background(), cookie)
	if err != nil || !sess.IsDemo || sess.ActiveSiteID != jira.MockSiteID {
		t.Fatalf("lookup: %+v %v", sess, err)
	}
	if err := m.Logout(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Lookup(context.Background(), cookie); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("logout must delete the session")
	}
}
