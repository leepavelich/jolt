package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/leepavelich/jolt/internal/auth"
	"github.com/leepavelich/jolt/internal/config"
	"github.com/leepavelich/jolt/internal/store"
)

func TestBrokerLoginAndCallback(t *testing.T) {
	e := newEnv(t, false, nil)
	atl := fakeAtlassian(t)
	var gotVerifier string
	var gotBody map[string]string
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			w.WriteHeader(404)
			return
		}
		json.NewDecoder(r.Body).Decode(&gotBody)
		gotVerifier = gotBody["code_verifier"]
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "refresh_token": "rt-1", "expires_in": 3600})
	}))
	t.Cleanup(broker.Close)
	o := auth.NewBrokerOAuth(broker.URL, e.s.Cfg.CallbackURL())
	o.Endpoints.Resources, o.Endpoints.JiraAPI, o.Endpoints.Me = atl.URL+"/oauth/token/accessible-resources", atl.URL+"/ex/jira", atl.URL+"/me"
	e.s.Auth.SetOAuth(o)

	resp, err := e.client.Get(e.srv.URL + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	q := loc.Query()
	if resp.StatusCode != 302 || loc.Host != strings.TrimPrefix(broker.URL, "http://") || loc.Path != "/login" ||
		q.Get("redirect_uri") != "http://localhost:8080/auth/callback" || len(q.Get("code_challenge")) != 43 || q.Get("state") == "" {
		t.Fatalf("broker login redirect: %d %s", resp.StatusCode, loc)
	}
	for _, c := range resp.Cookies() {
		if c.Name == stateCookie && (!c.HttpOnly || !strings.HasPrefix(c.Value, q.Get("state")+".")) {
			t.Fatalf("state cookie must be HttpOnly and hold state.verifier: %+v", c)
		}
	}

	resp, _ = e.client.Get(e.srv.URL + "/auth/callback?code=broker-code&state=" + url.QueryEscape(q.Get("state")))
	resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/" {
		t.Fatalf("callback: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	sum := sha256.Sum256([]byte(gotVerifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") || gotBody["code"] != "broker-code" || gotBody["client_secret"] != "" {
		t.Fatalf("broker token request: %v", gotBody)
	}
	var me meResponse
	e.do("GET", "/api/me", nil, &me)
	if !me.Authenticated || me.AuthMode != "broker" || me.AuthBrokerURL != broker.URL || !me.OAuthConfigured {
		t.Fatalf("me: %+v", me)
	}
}

func TestCallbackRejectsStateCookieWithoutVerifier(t *testing.T) {
	e := newEnv(t, false, nil)
	u, _ := url.Parse(e.srv.URL)
	e.client.Jar.SetCookies(u, []*http.Cookie{{Name: stateCookie, Value: "only-state", Path: "/auth"}})
	resp, _ := e.client.Get(e.srv.URL + "/auth/callback?code=c&state=only-state")
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("a cookie without a PKCE verifier must be rejected: %s", resp.Header.Get("Location"))
	}
}

func TestAuthConfigHotReload(t *testing.T) {
	e := newEnv(t, false, nil)
	var me meResponse
	e.do("GET", "/api/me", nil, &me)
	if me.AuthMode != "direct" || !me.CanConfigureAuth || !me.OAuthConfigured || me.AuthBrokerURL != "" {
		t.Fatalf("initial me: %+v", me)
	}
	loginHost := func() string {
		resp, err := e.client.Get(e.srv.URL + "/auth/login")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		loc, _ := url.Parse(resp.Header.Get("Location"))
		return loc.Host + loc.Path + "?client_id=" + loc.Query().Get("client_id")
	}

	var errBody map[string]string
	for _, body := range []map[string]string{
		{"mode": "broker", "brokerUrl": "http://broker.example.com"},
		{"mode": "broker", "brokerUrl": "not a url"},
		{"mode": "direct", "clientId": "new-cid"},
		{"mode": "direct", "clientId": " ", "clientSecret": "s"},
		{"mode": "bogus"},
		{},
	} {
		if code := e.do("POST", "/api/auth/config", body, &errBody); code != 400 || errBody["error"] == "" {
			t.Fatalf("%v: %d %v", body, code, errBody)
		}
	}

	if code := e.do("POST", "/api/auth/config", map[string]string{"mode": "broker", "brokerUrl": "https://broker.example.com/"}, &me); code != 200 {
		t.Fatalf("save broker: %d", code)
	}
	if me.AuthMode != "broker" || me.AuthBrokerURL != "https://broker.example.com" || !me.OAuthConfigured || me.Authenticated {
		t.Fatalf("broker me: %+v", me)
	}
	if got := loginHost(); got != "broker.example.com/login?client_id=" {
		t.Fatalf("login must use the new broker immediately: %s", got)
	}
	saved, err := e.s.Store.GetAuthSettings(t.Context())
	if err != nil || saved != (store.AuthSettings{Mode: "broker", BrokerURL: "https://broker.example.com"}) {
		t.Fatalf("saved broker: %+v %v", saved, err)
	}

	var raw map[string]any
	if code := e.do("POST", "/api/auth/config", map[string]string{"mode": "direct", "clientId": "new-cid", "clientSecret": "new-secret"}, &raw); code != 200 {
		t.Fatalf("save direct: %d", code)
	}
	if raw["authMode"] != "direct" || raw["authBrokerUrl"] != "" {
		t.Fatalf("direct me: %v", raw)
	}
	if b, _ := json.Marshal(raw); strings.Contains(string(b), "new-secret") {
		t.Fatal("the client secret must never be returned")
	}
	if got := loginHost(); got != "auth.atlassian.com/authorize?client_id=new-cid" {
		t.Fatalf("login must use the new client id: %s", got)
	}

	if code := e.do("POST", "/api/auth/config", map[string]string{"mode": "clear"}, &me); code != 200 || me.AuthMode != "direct" {
		t.Fatalf("clear: %d %+v", code, me)
	}
	if got := loginHost(); got != "auth.atlassian.com/authorize?client_id=cid" {
		t.Fatalf("clear must revert to the environment's client: %s", got)
	}
	if _, err := e.s.Store.GetAuthSettings(t.Context()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("clear must delete saved settings: %v", err)
	}

	e.s.Cfg = config.Config{BaseURL: "http://localhost:8080"}
	if code := e.do("POST", "/api/auth/config", map[string]string{"mode": "clear"}, &me); code != 200 || me.AuthMode != "none" || me.OAuthConfigured {
		t.Fatalf("clear with no env credentials: %d %+v", code, me)
	}
}

func TestAuthConfigLockedAndGuarded(t *testing.T) {
	e := newEnv(t, false, nil)
	e.s.Cfg.LockAuthConfig = true
	var me meResponse
	e.do("GET", "/api/me", nil, &me)
	if me.CanConfigureAuth {
		t.Fatal("canConfigureAuth must be false when locked")
	}
	var errBody map[string]string
	if code := e.do("POST", "/api/auth/config", map[string]string{"mode": "broker", "brokerUrl": "https://broker.example.com"}, &errBody); code != 403 {
		t.Fatalf("locked: %d %v", code, errBody)
	}
	if e.s.Auth.CurrentOAuth().Mode() != "direct" {
		t.Fatal("a locked config must not change")
	}

	e.s.Cfg.LockAuthConfig = false
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/auth/config", strings.NewReader(`{"mode":"broker","brokerUrl":"https://evil.example.com"}`))
	req.Header.Set("Origin", "https://evil.example.com")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 || e.s.Auth.CurrentOAuth().Mode() != "direct" {
		t.Fatalf("cross-origin config change: %d", resp.StatusCode)
	}

	e.s.Cfg.BaseURL = "https://jolt.example.com"
	if code := e.do("POST", "/api/auth/config", map[string]string{"mode": "broker", "brokerUrl": "https://broker.example.com"}, &errBody); code != 400 ||
		!strings.Contains(errBody["error"], "localhost") {
		t.Fatalf("broker with a non-loopback callback: %d %v", code, errBody)
	}
}
