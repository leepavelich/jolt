package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

// BoardMeta holds per-board lookup lists rendered in the hydration payload.
type BoardMeta struct {
	IssueTypes []string `json:"issueTypes"`
	Priorities []string `json:"priorities"`
}

// ReplaceBoardList stores the site's board list, keeping cached configs.
func (s *Store) ReplaceBoardList(ctx context.Context, siteID string, boards []model.BoardSummary) error {
	return s.write(ctx, func(q *Q) error {
		if _, err := q.q.ExecContext(ctx, `UPDATE boards SET listed = 0 WHERE site_id = ?`, siteID); err != nil {
			return err
		}
		for i, b := range boards {
			if _, err := q.q.ExecContext(ctx, `INSERT INTO boards (site_id, id, name, type, project_key, project_name, position, listed)
				VALUES (?,?,?,?,?,?,?,1)
				ON CONFLICT (site_id, id) DO UPDATE SET name = excluded.name, type = excluded.type,
				project_key = excluded.project_key, project_name = excluded.project_name, position = excluded.position, listed = 1`,
				siteID, b.ID, b.Name, b.Type, b.ProjectKey, b.ProjectName, i); err != nil {
				return err
			}
		}
		return q.putSyncTime(ctx, siteID, 0)
	})
}

// ListBoards returns the cached board list and when it was last fetched.
func (q *Q) ListBoards(ctx context.Context, siteID string) ([]model.BoardSummary, time.Time, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id, name, type, project_key, project_name FROM boards
		WHERE site_id = ? AND listed = 1 ORDER BY position, name`, siteID)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()
	out := []model.BoardSummary{}
	for rows.Next() {
		var b model.BoardSummary
		if err := rows.Scan(&b.ID, &b.Name, &b.Type, &b.ProjectKey, &b.ProjectName); err != nil {
			return nil, time.Time{}, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, err
	}
	st, err := q.GetSyncState(ctx, siteID, 0)
	if err != nil {
		return nil, time.Time{}, err
	}
	return out, st.LastSyncedAt, nil
}

// SaveBoardConfig stores the board's columns, estimation and cost fields and meta lists.
func (q *Q) SaveBoardConfig(ctx context.Context, siteID string, b model.Board, meta BoardMeta) error {
	cols, _ := json.Marshal(b.Columns)
	metaJSON, _ := json.Marshal(meta)
	_, err := q.q.ExecContext(ctx, `INSERT INTO boards (site_id, id, name, type, project_key, project_name, listed,
			estimation_field, cost_estimate_field, filter_id, columns_json, meta_json, config_at)
		VALUES (?,?,?,?,?,?,0,?,?,?,?,?,?)
		ON CONFLICT (site_id, id) DO UPDATE SET name = excluded.name, type = excluded.type,
			project_key = excluded.project_key, project_name = excluded.project_name,
			estimation_field = excluded.estimation_field, cost_estimate_field = excluded.cost_estimate_field, filter_id = excluded.filter_id,
			columns_json = excluded.columns_json, meta_json = excluded.meta_json, config_at = excluded.config_at`,
		siteID, b.ID, b.Name, b.Type, b.ProjectKey, b.ProjectName, b.EstimationField, b.CostEstimateField, b.FilterID, string(cols), string(metaJSON), nowMS())
	return err
}

// GetBoard returns a board whose configuration has been fetched.
func (q *Q) GetBoard(ctx context.Context, siteID string, boardID int) (model.Board, BoardMeta, error) {
	var (
		b        model.Board
		cols     sql.NullString
		metaJSON string
		meta     BoardMeta
	)
	err := q.q.QueryRowContext(ctx, `SELECT id, name, type, project_key, project_name, estimation_field, cost_estimate_field, filter_id, columns_json, meta_json
		FROM boards WHERE site_id = ? AND id = ?`, siteID, boardID).
		Scan(&b.ID, &b.Name, &b.Type, &b.ProjectKey, &b.ProjectName, &b.EstimationField, &b.CostEstimateField, &b.FilterID, &cols, &metaJSON)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !cols.Valid) {
		return model.Board{}, BoardMeta{}, ErrNotFound
	}
	if err != nil {
		return model.Board{}, BoardMeta{}, err
	}
	if err := json.Unmarshal([]byte(cols.String), &b.Columns); err != nil {
		return model.Board{}, BoardMeta{}, err
	}
	if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil {
		return model.Board{}, BoardMeta{}, err
	}
	if meta.IssueTypes == nil {
		meta.IssueTypes = []string{}
	}
	if meta.Priorities == nil {
		meta.Priorities = []string{}
	}
	return b, meta, nil
}

// ReplaceSprints stores the board's active and future sprints in order.
func (q *Q) ReplaceSprints(ctx context.Context, siteID string, boardID int, sprints []model.Sprint) error {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM sprints WHERE site_id = ? AND board_id = ?`, siteID, boardID); err != nil {
		return err
	}
	for i, sp := range sprints {
		if _, err := q.q.ExecContext(ctx, `INSERT INTO sprints (site_id, board_id, id, name, state, start_date, end_date, goal, position)
			VALUES (?,?,?,?,?,?,?,?,?)`, siteID, boardID, sp.ID, sp.Name, sp.State, sp.StartDate, sp.EndDate, sp.Goal, i); err != nil {
			return err
		}
	}
	return nil
}

func (q *Q) ListSprints(ctx context.Context, siteID string, boardID int) ([]model.Sprint, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id, board_id, name, state, start_date, end_date, goal FROM sprints
		WHERE site_id = ? AND board_id = ? ORDER BY position, id`, siteID, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Sprint{}
	for rows.Next() {
		var sp model.Sprint
		if err := rows.Scan(&sp.ID, &sp.BoardID, &sp.Name, &sp.State, &sp.StartDate, &sp.EndDate, &sp.Goal); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

func (q *Q) GetSprint(ctx context.Context, siteID string, boardID, sprintID int) (model.Sprint, error) {
	var sp model.Sprint
	err := q.q.QueryRowContext(ctx, `SELECT id, board_id, name, state, start_date, end_date, goal FROM sprints
		WHERE site_id = ? AND board_id = ? AND id = ?`, siteID, boardID, sprintID).
		Scan(&sp.ID, &sp.BoardID, &sp.Name, &sp.State, &sp.StartDate, &sp.EndDate, &sp.Goal)
	if errors.Is(err, sql.ErrNoRows) {
		return sp, ErrNotFound
	}
	return sp, err
}

func (q *Q) ReplaceUsers(ctx context.Context, siteID string, boardID int, users []model.User) error {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM users WHERE site_id = ? AND board_id = ?`, siteID, boardID); err != nil {
		return err
	}
	for i, u := range users {
		data, _ := json.Marshal(u)
		if _, err := q.q.ExecContext(ctx, `INSERT OR REPLACE INTO users (site_id, board_id, account_id, position, data) VALUES (?,?,?,?,?)`,
			siteID, boardID, u.AccountID, i, string(data)); err != nil {
			return err
		}
	}
	return nil
}

func (q *Q) ListUsers(ctx context.Context, siteID string, boardID int) ([]model.User, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT data FROM users WHERE site_id = ? AND board_id = ? ORDER BY position`, siteID, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var u model.User
		if err := json.Unmarshal([]byte(data), &u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (q *Q) GetUser(ctx context.Context, siteID string, boardID int, accountID string) (model.User, error) {
	var data string
	err := q.q.QueryRowContext(ctx, `SELECT data FROM users WHERE site_id = ? AND board_id = ? AND account_id = ?`,
		siteID, boardID, accountID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return model.User{}, ErrNotFound
	}
	if err != nil {
		return model.User{}, err
	}
	var u model.User
	return u, json.Unmarshal([]byte(data), &u)
}

// CachedTransitions returns transitions cached for the issue while its status
// is unchanged and the entry is younger than maxAge.
func (q *Q) CachedTransitions(ctx context.Context, siteID, key, statusID string, maxAge time.Duration) ([]model.Transition, bool, error) {
	var (
		data    string
		fetched int64
	)
	err := q.q.QueryRowContext(ctx, `SELECT data, fetched_at FROM transitions_cache WHERE site_id = ? AND issue_key = ? AND status_id = ?`,
		siteID, key, statusID).Scan(&data, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if time.Since(msTime(fetched)) > maxAge {
		return nil, false, nil
	}
	var out []model.Transition
	if err := json.Unmarshal([]byte(data), &out); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func (s *Store) PutTransitions(ctx context.Context, siteID, key, statusID string, ts []model.Transition) error {
	if ts == nil {
		ts = []model.Transition{}
	}
	data, _ := json.Marshal(ts)
	return s.write(ctx, func(q *Q) error {
		_, err := q.q.ExecContext(ctx, `INSERT OR REPLACE INTO transitions_cache (site_id, issue_key, status_id, data, fetched_at) VALUES (?,?,?,?,?)`,
			siteID, key, statusID, string(data), nowMS())
		return err
	})
}

func (s *Store) InvalidateTransitions(ctx context.Context, siteID string, keys []string) error {
	return s.write(ctx, func(q *Q) error {
		for _, k := range keys {
			if _, err := q.q.ExecContext(ctx, `DELETE FROM transitions_cache WHERE site_id = ? AND issue_key = ?`, siteID, k); err != nil {
				return err
			}
		}
		return nil
	})
}
