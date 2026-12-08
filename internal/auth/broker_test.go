package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leepavelich/jolt/internal/config"
	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/store"
)

const callback = "http://localhost:8080/auth/callback"

// fakeBroker mimics broker/: it never sees a client secret, checks PKCE on
// code exchange and rotates refresh tokens.
type fakeBroker struct {
	mu        sync.Mutex
	challenge string
	valid     map[string]bool
	gen       int
	bodies    []map[string]string
	refreshes atomic.Int32
	srv       *httptest.Server
}

func newFakeBroker(t *testing.T) *fakeBroker {
	b := &fakeBroker{valid: map[string]bool{"rt-0": true}}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/token" {
			w.WriteHeader(404)
			return
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.bodies = append(b.bodies, body)
		if _, leaked := body["client_secret"]; leaked {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_request", "error_description": "client_secret sent to broker"})
			return
		}
		switch body["grant_type"] {
		case "authorization_code":
			sum := sha256.Sum256([]byte(body["code_verifier"]))
			if body["code"] != "broker-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != b.challenge {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "PKCE verification failed."})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "at-0", "refresh_token": "rt-0", "expires_in": 3600})
		case "refresh_token":
			b.refreshes.Add(1)
			if !b.valid[body["refresh_token"]] {
				w.WriteHeader(403)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			delete(b.valid, body["refresh_token"])
			b.gen++
			next := fmt.Sprintf("rt-%d", b.gen)
			b.valid[next] = true
			json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("at-%d", b.gen), "refresh_token": next, "expires_in": 3600})
		default:
			w.WriteHeader(400)
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func TestGeneratePKCE(t *testing.T) {
	v1, c1 := GeneratePKCE()
	v2, _ := GeneratePKCE()
	if len(v1) != 43 || len(c1) != 43 || v1 == v2 {
		t.Fatalf("verifier %q challenge %q", v1, c1)
	}
	sum := sha256.Sum256([]byte(v1))
	if c1 != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Fatal("challenge is not base64url(SHA-256(verifier))")
	}
	// RFC 7636 appendix B.
	if got := pkceChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("rfc vector: %s", got)
	}
}

func TestAuthorizeURLWithPKCE(t *testing.T) {
	o := NewBrokerOAuth("https://broker.example.com/", callback)
	if o.Mode() != config.AuthModeBroker || o.BrokerURL != "https://broker.example.com" || o.Endpoints.Resources != AtlassianEndpoints.Resources {
		t.Fatalf("broker client: %+v", o)
	}
	u, _ := url.Parse(o.AuthorizeURLWithPKCE("st8", "chal"))
	q := u.Query()
	if u.Host != "broker.example.com" || u.Path != "/login" || q.Get("redirect_uri") != callback || q.Get("code_challenge") != "chal" ||
		q.Get("state") != "st8" || q.Has("client_id") || len(q) != 3 {
		t.Fatalf("broker authorize url: %s", u)
	}

	d := NewOAuth("cid", "secret", callback)
	if d.Mode() != config.AuthModeDirect || d.AuthorizeURLWithPKCE("st8", "chal") != d.AuthorizeURL("st8") {
		t.Fatal("direct mode must use the plain Atlassian consent URL")
	}
}

func TestBrokerExchangeAndRefresh(t *testing.T) {
	b := newFakeBroker(t)
	o := NewBrokerOAuth(b.srv.URL, callback)
	verifier, challenge := GeneratePKCE()
	b.challenge = challenge
	ctx := context.Background()

	if _, err := o.ExchangeWithVerifier(ctx, "broker-code", "wrong-verifier"); !errors.Is(err, jira.ErrReauth) {
		t.Fatalf("wrong verifier: %v", err)
	}
	tok, err := o.ExchangeWithVerifier(ctx, "broker-code", verifier)
	if err != nil || tok.AccessToken != "at-0" || tok.RefreshToken != "rt-0" {
		t.Fatalf("exchange: %+v %v", tok, err)
	}
	tok, err = o.Refresh(ctx, tok.RefreshToken)
	if err != nil || tok.AccessToken != "at-1" || tok.RefreshToken != "rt-1" {
		t.Fatalf("refresh: %+v %v", tok, err)
	}
	if _, err := o.Refresh(ctx, "rt-0"); !errors.Is(err, jira.ErrReauth) {
		t.Fatalf("spent refresh token: %v", err)
	}
	want := []map[string]string{
		{"grant_type": "authorization_code", "code": "broker-code", "code_verifier": "wrong-verifier"},
		{"grant_type": "authorization_code", "code": "broker-code", "code_verifier": verifier},
		{"grant_type": "refresh_token", "refresh_token": "rt-0"},
		{"grant_type": "refresh_token", "refresh_token": "rt-0"},
	}
	if fmt.Sprint(b.bodies) != fmt.Sprint(want) {
		t.Fatalf("broker request bodies:\n got %v\nwant %v", b.bodies, want)
	}
}

func TestSetOAuthHotSwapsRefresh(t *testing.T) {
	b := newFakeBroker(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "jolt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := NewManager(st, nil)
	cookie, _ := m.CreateSession(context.Background(), store.Session{AccessToken: "at-0", RefreshToken: "rt-0", TokenExpiresAt: time.Now().Add(-time.Minute)})
	id := SessionKey(cookie)
	if _, err := m.Tokens(id).Token(context.Background()); !errors.Is(err, jira.ErrReauth) {
		t.Fatalf("no client configured: %v", err)
	}

	broker := NewBrokerOAuth(b.srv.URL, callback)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			m.SetOAuth(broker)
			_ = m.CurrentOAuth().Mode()
		})
		wg.Go(func() { m.Tokens(id).Token(context.Background()) })
	}
	wg.Wait()
	if m.CurrentOAuth() != broker {
		t.Fatal("SetOAuth did not take effect")
	}
	tok, err := m.Tokens(id).Token(context.Background())
	if err != nil || tok != "at-1" || b.refreshes.Load() != 1 {
		t.Fatalf("refresh through hot-swapped broker: %q %v refreshes=%d", tok, err, b.refreshes.Load())
	}
	m.SetOAuth(nil)
	if m.CurrentOAuth() != nil {
		t.Fatal("SetOAuth(nil) must clear the client")
	}
}

func TestResolvePrefersExplicitConfigThenSavedSettings(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "jolt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	none := config.Config{BaseURL: "http://localhost:8080"}

	if o, err := Resolve(ctx, none, st); err != nil || o != nil {
		t.Fatalf("nothing configured: %+v %v", o, err)
	}
	if err := st.SaveAuthSettings(ctx, store.AuthSettings{Mode: "broker", BrokerURL: "https://saved.example.com"}); err != nil {
		t.Fatal(err)
	}
	o, err := Resolve(ctx, none, st)
	if err != nil || o.Mode() != config.AuthModeBroker || o.BrokerURL != "https://saved.example.com" || o.RedirectURL != callback {
		t.Fatalf("saved broker: %+v %v", o, err)
	}
	explicit := config.Config{BaseURL: "http://localhost:8080", ClientID: "cid", ClientSecret: "secret"}
	o, err = Resolve(ctx, explicit, st)
	if err != nil || o.Mode() != config.AuthModeDirect || o.ClientID != "cid" {
		t.Fatalf("env credentials must win over saved settings: %+v %v", o, err)
	}
	if FromSettings(store.AuthSettings{Mode: "direct", ClientID: "cid"}, callback) != nil {
		t.Fatal("direct settings without a secret must not build a client")
	}
}
