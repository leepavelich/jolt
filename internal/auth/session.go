package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
)

// RandomToken returns n random bytes, base64url-encoded.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// SessionKey is the database id for a cookie token. Only the hash is stored
// so a copied database file cannot be replayed as a cookie.
func SessionKey(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:])
}

// Manager owns sessions and their token sources.
type Manager struct {
	Store *store.Store
	// Skew refreshes tokens this long before they expire.
	Skew time.Duration

	oauthMu sync.RWMutex
	oauth   *OAuth

	mu      sync.Mutex
	sources map[string]*SessionTokens
}

func NewManager(st *store.Store, oauth *OAuth) *Manager {
	return &Manager{Store: st, oauth: oauth, Skew: time.Minute, sources: map[string]*SessionTokens{}}
}

// CurrentOAuth is the active sign-in client, or nil when none is configured.
// Callers must not modify it; SetOAuth swaps in a new one.
func (m *Manager) CurrentOAuth() *OAuth {
	m.oauthMu.RLock()
	defer m.oauthMu.RUnlock()
	return m.oauth
}

// SetOAuth replaces the sign-in client; new logins and token refreshes use
// it immediately.
func (m *Manager) SetOAuth(o *OAuth) {
	m.oauthMu.Lock()
	defer m.oauthMu.Unlock()
	m.oauth = o
}

// CreateSession persists a session and returns the cookie token for it.
func (m *Manager) CreateSession(ctx context.Context, sess store.Session) (string, error) {
	cookie := RandomToken(32)
	sess.ID = SessionKey(cookie)
	if err := m.Store.CreateSession(ctx, sess); err != nil {
		return "", err
	}
	return cookie, nil
}

// CreateDemoSession starts a session backed by the in-memory demo Jira.
func (m *Manager) CreateDemoSession(ctx context.Context) (string, error) {
	user := jira.MockUser
	return m.CreateSession(ctx, store.Session{User: &user, Sites: []model.Site{jira.MockSite}, ActiveSiteID: jira.MockSiteID, IsDemo: true})
}

// Lookup resolves a cookie token to its session.
func (m *Manager) Lookup(ctx context.Context, cookie string) (store.Session, error) {
	if cookie == "" {
		return store.Session{}, store.ErrNotFound
	}
	return m.Store.GetSession(ctx, SessionKey(cookie))
}

// Logout deletes the session and forgets its token source.
func (m *Manager) Logout(ctx context.Context, sessionID string) error {
	m.mu.Lock()
	delete(m.sources, sessionID)
	m.mu.Unlock()
	return m.Store.DeleteSession(ctx, sessionID)
}

// Tokens returns the single shared token source for a session, so every
// concurrent Jira call for that session serializes refreshes on one mutex.
func (m *Manager) Tokens(sessionID string) *SessionTokens {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts, ok := m.sources[sessionID]
	if !ok {
		ts = &SessionTokens{m: m, id: sessionID}
		m.sources[sessionID] = ts
	}
	return ts
}

// SessionTokens implements jira.TokenSource for one session. Atlassian
// rotates refresh tokens on every use, so refreshes are serialized and the
// rotated set is persisted before any caller sees the new access token.
type SessionTokens struct {
	m  *Manager
	id string
	mu sync.Mutex
}

func (t *SessionTokens) fresh(sess store.Session) bool {
	return sess.AccessToken != "" && time.Now().Add(t.m.Skew).Before(sess.TokenExpiresAt)
}

func (t *SessionTokens) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	sess, err := t.m.Store.GetSession(ctx, t.id)
	if err != nil {
		return "", sessionErr(err)
	}
	if t.fresh(sess) {
		return sess.AccessToken, nil
	}
	return t.refreshLocked(ctx, sess)
}

// Refresh is called after Jira rejected token with 401. If another caller
// already rotated the token, the newer one is returned without refreshing.
func (t *SessionTokens) Refresh(ctx context.Context, rejected string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	sess, err := t.m.Store.GetSession(ctx, t.id)
	if err != nil {
		return "", sessionErr(err)
	}
	if sess.AccessToken != rejected && t.fresh(sess) {
		return sess.AccessToken, nil
	}
	return t.refreshLocked(ctx, sess)
}

func (t *SessionTokens) refreshLocked(ctx context.Context, sess store.Session) (string, error) {
	oauth := t.m.CurrentOAuth()
	if oauth == nil {
		return "", jira.ErrReauth
	}
	// Once Atlassian accepts the refresh token it is spent, so neither the
	// exchange nor the save may be abandoned when the caller's request ends.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	tok, err := oauth.Refresh(rctx, sess.RefreshToken)
	if err != nil {
		return "", err
	}
	if err := t.m.Store.UpdateSessionTokens(rctx, t.id, tok.AccessToken, tok.RefreshToken, tok.ExpiresAt); err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

func sessionErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return jira.ErrReauth
	}
	return err
}

var _ jira.TokenSource = (*SessionTokens)(nil)
