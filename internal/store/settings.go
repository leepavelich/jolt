package store

import (
	"context"
	"time"
)

// AuthSettings is the sign-in method chosen in the app. Mode is "broker"
// (BrokerURL) or "direct" (ClientID and ClientSecret).
type AuthSettings struct {
	Mode         string
	BrokerURL    string
	ClientID     string
	ClientSecret string
}

const (
	keyAuthMode         = "auth.mode"
	keyAuthBrokerURL    = "auth.broker_url"
	keyAuthClientID     = "auth.client_id"
	keyAuthClientSecret = "auth.client_secret"
)

// GetAuthSettings returns the saved sign-in settings, or ErrNotFound.
func (q *Q) GetAuthSettings(ctx context.Context) (AuthSettings, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT key, value FROM settings WHERE key IN (?,?,?,?)`,
		keyAuthMode, keyAuthBrokerURL, keyAuthClientID, keyAuthClientSecret)
	if err != nil {
		return AuthSettings{}, err
	}
	defer rows.Close()
	var a AuthSettings
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return AuthSettings{}, err
		}
		switch k {
		case keyAuthMode:
			a.Mode = v
		case keyAuthBrokerURL:
			a.BrokerURL = v
		case keyAuthClientID:
			a.ClientID = v
		case keyAuthClientSecret:
			a.ClientSecret = v
		}
	}
	if err := rows.Err(); err != nil {
		return AuthSettings{}, err
	}
	if a.Mode == "" {
		return AuthSettings{}, ErrNotFound
	}
	return a, nil
}

// SaveAuthSettings replaces the saved sign-in settings.
func (s *Store) SaveAuthSettings(ctx context.Context, a AuthSettings) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return s.write(ctx, func(q *Q) error {
		if err := clearAuthSettings(ctx, q); err != nil {
			return err
		}
		for k, v := range map[string]string{keyAuthMode: a.Mode, keyAuthBrokerURL: a.BrokerURL, keyAuthClientID: a.ClientID, keyAuthClientSecret: a.ClientSecret} {
			if v == "" {
				continue
			}
			if _, err := q.q.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?,?,?)`, k, v, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClearAuthSettings forgets the saved sign-in settings.
func (s *Store) ClearAuthSettings(ctx context.Context) error {
	return s.write(ctx, func(q *Q) error { return clearAuthSettings(ctx, q) })
}

func clearAuthSettings(ctx context.Context, q *Q) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM settings WHERE key IN (?,?,?,?)`,
		keyAuthMode, keyAuthBrokerURL, keyAuthClientID, keyAuthClientSecret)
	return err
}
