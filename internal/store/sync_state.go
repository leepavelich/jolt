package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type SyncState struct {
	Status         string
	LastSyncedAt   time.Time
	LastFullSyncAt time.Time
	LastError      string
}

func (q *Q) GetSyncState(ctx context.Context, siteID string, boardID int) (SyncState, error) {
	var (
		st          SyncState
		last, lastF int64
	)
	err := q.q.QueryRowContext(ctx, `SELECT status, last_synced_at, last_full_sync_at, last_error FROM sync_state
		WHERE site_id = ? AND board_id = ?`, siteID, boardID).Scan(&st.Status, &last, &lastF, &st.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return SyncState{Status: "idle"}, nil
	}
	if err != nil {
		return st, err
	}
	st.LastSyncedAt, st.LastFullSyncAt = msTime(last), msTime(lastF)
	return st, nil
}

func (q *Q) PutSyncState(ctx context.Context, siteID string, boardID int, st SyncState) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO sync_state (site_id, board_id, status, last_synced_at, last_full_sync_at, last_error)
		VALUES (?,?,?,?,?,?) ON CONFLICT (site_id, board_id) DO UPDATE SET status = excluded.status,
		last_synced_at = excluded.last_synced_at, last_full_sync_at = excluded.last_full_sync_at, last_error = excluded.last_error`,
		siteID, boardID, st.Status, timeMS(st.LastSyncedAt), timeMS(st.LastFullSyncAt), st.LastError)
	return err
}

func (q *Q) putSyncTime(ctx context.Context, siteID string, boardID int) error {
	st, err := q.GetSyncState(ctx, siteID, boardID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	st.Status, st.LastSyncedAt, st.LastFullSyncAt, st.LastError = "idle", now, now, ""
	return q.PutSyncState(ctx, siteID, boardID, st)
}

// UpdateSyncState applies fn to the stored sync state in a write transaction.
func (s *Store) UpdateSyncState(ctx context.Context, siteID string, boardID int, fn func(*SyncState)) (SyncState, error) {
	var st SyncState
	err := s.write(ctx, func(q *Q) error {
		var err error
		st, err = q.GetSyncState(ctx, siteID, boardID)
		if err != nil {
			return err
		}
		fn(&st)
		return q.PutSyncState(ctx, siteID, boardID, st)
	})
	return st, err
}

// OutboxEntry is a logged pending Jira write.
type OutboxEntry struct {
	ID        string
	SiteID    string
	BoardID   int
	Kind      string
	IssueKeys []string
	Payload   any
}

func (q *Q) InsertOutbox(ctx context.Context, e OutboxEntry) error {
	keys, _ := json.Marshal(e.IssueKeys)
	payload, err := json.Marshal(e.Payload)
	if err != nil {
		return err
	}
	now := nowMS()
	_, err = q.q.ExecContext(ctx, `INSERT INTO outbox (id, site_id, board_id, kind, issue_keys, payload, status, created_at, updated_at)
		VALUES (?,?,?,?,?,?,'pending',?,?)`, e.ID, e.SiteID, e.BoardID, e.Kind, string(keys), string(payload), now, now)
	return err
}

func (s *Store) SetOutboxStatus(ctx context.Context, id, status, errMsg string) error {
	return s.write(ctx, func(q *Q) error { return q.SetOutboxStatus(ctx, id, status, errMsg) })
}

func (q *Q) SetOutboxStatus(ctx context.Context, id, status, errMsg string) error {
	_, err := q.q.ExecContext(ctx, `UPDATE outbox SET status = ?, error = ?, updated_at = ? WHERE id = ?`, status, errMsg, nowMS(), id)
	return err
}

func (q *Q) OutboxStatus(ctx context.Context, id string) (status, errMsg string, err error) {
	err = q.q.QueryRowContext(ctx, `SELECT status, error FROM outbox WHERE id = ?`, id).Scan(&status, &errMsg)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// BoardRef identifies a board within a site.
type BoardRef struct {
	SiteID  string
	BoardID int
}

// AbandonPendingOutbox marks writes left pending by a previous process as
// failed and forces a full resync of their boards (the optimistic state they
// left in the cache was never confirmed by Jira).
func (s *Store) AbandonPendingOutbox(ctx context.Context) ([]BoardRef, error) {
	var refs []BoardRef
	err := s.write(ctx, func(q *Q) error {
		rows, err := q.q.QueryContext(ctx, `SELECT DISTINCT site_id, board_id FROM outbox WHERE status = 'pending'`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r BoardRef
			if err := rows.Scan(&r.SiteID, &r.BoardID); err != nil {
				rows.Close()
				return err
			}
			refs = append(refs, r)
		}
		rows.Close()
		if _, err := q.q.ExecContext(ctx, `UPDATE outbox SET status = 'failed', error = 'abandoned: server restarted before the Jira write completed', updated_at = ?
			WHERE status = 'pending'`, nowMS()); err != nil {
			return err
		}
		for _, r := range refs {
			if _, err := q.q.ExecContext(ctx, `UPDATE sync_state SET last_full_sync_at = 0, last_synced_at = 0 WHERE site_id = ? AND board_id = ?`,
				r.SiteID, r.BoardID); err != nil {
				return err
			}
		}
		_, err = q.q.ExecContext(ctx, `DELETE FROM outbox WHERE status != 'pending' AND updated_at < ?`, timeMS(time.Now().Add(-7*24*time.Hour)))
		return err
	})
	return refs, err
}
