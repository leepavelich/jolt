package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

type Session struct {
	ID             string
	User           *model.User
	Sites          []model.Site
	ActiveSiteID   string
	AccessToken    string
	RefreshToken   string
	TokenExpiresAt time.Time
	IsDemo         bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ActiveSite returns the selected site, if any.
func (s Session) ActiveSite() (model.Site, bool) {
	for _, site := range s.Sites {
		if site.ID == s.ActiveSiteID {
			return site, true
		}
	}
	return model.Site{}, false
}

func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	user, _ := json.Marshal(sess.User)
	sites := sess.Sites
	if sites == nil {
		sites = []model.Site{}
	}
	sitesJSON, _ := json.Marshal(sites)
	now := nowMS()
	return s.write(ctx, func(q *Q) error {
		_, err := q.q.ExecContext(ctx, `INSERT INTO sessions
			(id, user_json, sites_json, active_site_id, access_token, refresh_token, token_expires_at, is_demo, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?)`,
			sess.ID, string(user), string(sitesJSON), sess.ActiveSiteID, sess.AccessToken, sess.RefreshToken,
			timeMS(sess.TokenExpiresAt), boolInt(sess.IsDemo), now, now)
		return err
	})
}

func (q *Q) GetSession(ctx context.Context, id string) (Session, error) {
	var (
		sess                Session
		userJSON, sitesJSON string
		exp, created, upd   int64
		demo                int
	)
	err := q.q.QueryRowContext(ctx, `SELECT id, user_json, sites_json, active_site_id, access_token, refresh_token,
		token_expires_at, is_demo, created_at, updated_at FROM sessions WHERE id = ?`, id).
		Scan(&sess.ID, &userJSON, &sitesJSON, &sess.ActiveSiteID, &sess.AccessToken, &sess.RefreshToken, &exp, &demo, &created, &upd)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if err := json.Unmarshal([]byte(userJSON), &sess.User); err != nil {
		return Session{}, err
	}
	if err := json.Unmarshal([]byte(sitesJSON), &sess.Sites); err != nil {
		return Session{}, err
	}
	sess.TokenExpiresAt = msTime(exp)
	sess.IsDemo = demo == 1
	sess.CreatedAt = msTime(created)
	sess.UpdatedAt = msTime(upd)
	return sess, nil
}

// UpdateSessionTokens atomically persists a rotated token set.
func (s *Store) UpdateSessionTokens(ctx context.Context, id, access, refresh string, expiresAt time.Time) error {
	return s.write(ctx, func(q *Q) error {
		res, err := q.q.ExecContext(ctx, `UPDATE sessions SET access_token = ?, refresh_token = ?, token_expires_at = ?, updated_at = ?
			WHERE id = ?`, access, refresh, timeMS(expiresAt), nowMS(), id)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

func (s *Store) SetActiveSite(ctx context.Context, id, siteID string) error {
	return s.write(ctx, func(q *Q) error {
		res, err := q.q.ExecContext(ctx, `UPDATE sessions SET active_site_id = ?, updated_at = ? WHERE id = ?`, siteID, nowMS(), id)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	return s.write(ctx, func(q *Q) error {
		_, err := q.q.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
		return err
	})
}

// DeleteSessionsOlderThan prunes sessions idle since before cutoff.
func (s *Store) DeleteSessionsOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	var n int64
	err := s.write(ctx, func(q *Q) error {
		res, err := q.q.ExecContext(ctx, `DELETE FROM sessions WHERE updated_at < ?`, timeMS(cutoff))
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}

func requireRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
