package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leepavelich/jolt/internal/model"
)

// ErrBadRankTarget means a rankBefore/rankAfter key is not on the board or is
// one of the issues being moved.
var ErrBadRankTarget = errors.New("rank target is not on this board")

const issueCols = `key, sprint_id, rank_index, cost_estimate, data`

func scanIssue(sc interface{ Scan(...any) error }, boardID int) (model.Issue, error) {
	var (
		key    string
		sprint sql.NullInt64
		idx    int
		cost   sql.NullFloat64
		data   string
		iss    model.Issue
	)
	if err := sc.Scan(&key, &sprint, &idx, &cost, &data); err != nil {
		return iss, err
	}
	if err := json.Unmarshal([]byte(data), &iss); err != nil {
		return iss, fmt.Errorf("decoding issue %s: %w", key, err)
	}
	iss.Key, iss.BoardID, iss.RankIndex = key, boardID, idx
	iss.SprintID = nil
	if sprint.Valid {
		iss.SprintID = model.IntPtr(int(sprint.Int64))
	}
	iss.CostEstimate = nil
	if cost.Valid {
		iss.CostEstimate = model.FloatPtr(cost.Float64)
	}
	if iss.Labels == nil {
		iss.Labels = []string{}
	}
	return iss, nil
}

// ListIssues returns all cached issues for a board ordered by rank.
func (q *Q) ListIssues(ctx context.Context, siteID string, boardID int) ([]model.Issue, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT `+issueCols+` FROM issues WHERE site_id = ? AND board_id = ? ORDER BY rank_index, key`,
		siteID, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Issue{}
	for rows.Next() {
		iss, err := scanIssue(rows, boardID)
		if err != nil {
			return nil, err
		}
		out = append(out, iss)
	}
	return out, rows.Err()
}

func (q *Q) GetIssue(ctx context.Context, siteID string, boardID int, key string) (model.Issue, error) {
	iss, err := scanIssue(q.q.QueryRowContext(ctx, `SELECT `+issueCols+` FROM issues WHERE site_id = ? AND board_id = ? AND key = ?`,
		siteID, boardID, key), boardID)
	if errors.Is(err, sql.ErrNoRows) {
		return iss, ErrNotFound
	}
	return iss, err
}

// GetIssues returns the issues for keys in the order given.
func (q *Q) GetIssues(ctx context.Context, siteID string, boardID int, keys []string) ([]model.Issue, error) {
	out := make([]model.Issue, 0, len(keys))
	for _, k := range keys {
		iss, err := q.GetIssue(ctx, siteID, boardID, k)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		out = append(out, iss)
	}
	return out, nil
}

// FindIssue looks an issue up by key on any cached board of the site.
func (q *Q) FindIssue(ctx context.Context, siteID, key string) (model.Issue, error) {
	var boardID int
	err := q.q.QueryRowContext(ctx, `SELECT board_id FROM issues WHERE site_id = ? AND key = ? LIMIT 1`, siteID, key).Scan(&boardID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Issue{}, ErrNotFound
	}
	if err != nil {
		return model.Issue{}, err
	}
	return q.GetIssue(ctx, siteID, boardID, key)
}

func sprintArg(id *int) any {
	if id == nil {
		return nil
	}
	return *id
}

func floatArg(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func encodeIssue(iss model.Issue) (string, error) {
	iss.RankIndex = 0
	b, err := json.Marshal(iss)
	return string(b), err
}

// SaveIssue writes an issue's content, keeping its rank index. A new issue is
// appended at the end of the board.
func (q *Q) SaveIssue(ctx context.Context, siteID string, iss model.Issue) error {
	data, err := encodeIssue(iss)
	if err != nil {
		return err
	}
	_, err = q.q.ExecContext(ctx, `INSERT INTO issues (site_id, board_id, key, id, sprint_id, rank_index, rank, status_id, updated_at, cost_estimate, data)
		VALUES (?1, ?2, ?3, ?4, ?5, (SELECT COALESCE(MAX(rank_index) + 1, 0) FROM issues WHERE site_id = ?1 AND board_id = ?2), ?6, ?7, ?8, ?9, ?10)
		ON CONFLICT (site_id, board_id, key) DO UPDATE SET id = excluded.id, sprint_id = excluded.sprint_id, rank = excluded.rank,
			status_id = excluded.status_id, updated_at = excluded.updated_at, cost_estimate = excluded.cost_estimate, data = excluded.data`,
		siteID, iss.BoardID, iss.Key, iss.ID, sprintArg(iss.SprintID), iss.Rank, iss.StatusID, iss.UpdatedAt, floatArg(iss.CostEstimate), data)
	return err
}

// ReplaceBoardIssues replaces the board's issue set with issues, assigning
// rank indexes in the given order (callers pass Jira rank order).
func (q *Q) ReplaceBoardIssues(ctx context.Context, siteID string, boardID int, issues []model.Issue) error {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM issues WHERE site_id = ? AND board_id = ?`, siteID, boardID); err != nil {
		return err
	}
	for i, iss := range issues {
		iss.BoardID = boardID
		data, err := encodeIssue(iss)
		if err != nil {
			return err
		}
		if _, err := q.q.ExecContext(ctx, `INSERT OR REPLACE INTO issues (site_id, board_id, key, id, sprint_id, rank_index, rank, status_id, updated_at, cost_estimate, data)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`, siteID, boardID, iss.Key, iss.ID, sprintArg(iss.SprintID), i, iss.Rank, iss.StatusID, iss.UpdatedAt, floatArg(iss.CostEstimate), data); err != nil {
			return err
		}
	}
	return nil
}

// UpsertIssues merges fetched issues into the board. Issues whose content is
// unchanged are skipped. When a new issue arrives or a rank string changes the
// board is re-sorted by Jira rank. It returns whether anything changed.
func (q *Q) UpsertIssues(ctx context.Context, siteID string, boardID int, issues []model.Issue) (bool, error) {
	changed, resort := false, false
	for _, iss := range issues {
		iss.BoardID = boardID
		cur, err := q.GetIssue(ctx, siteID, boardID, iss.Key)
		switch {
		case errors.Is(err, ErrNotFound):
			resort = true
		case err != nil:
			return false, err
		default:
			iss.RankIndex = cur.RankIndex
			if model.SameContent(cur, iss) {
				continue
			}
			if cur.Rank != iss.Rank {
				resort = true
			}
		}
		if err := q.SaveIssue(ctx, siteID, iss); err != nil {
			return false, err
		}
		changed = true
	}
	if resort {
		if err := q.ResortByRank(ctx, siteID, boardID); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// DeleteIssues removes issues from a board's cache.
func (q *Q) DeleteIssues(ctx context.Context, siteID string, boardID int, keys []string) error {
	for _, k := range keys {
		if _, err := q.q.ExecContext(ctx, `DELETE FROM issues WHERE site_id = ? AND board_id = ? AND key = ?`, siteID, boardID, k); err != nil {
			return err
		}
	}
	return nil
}

// ResortByRank reassigns dense rank indexes ordered by the Jira rank string,
// breaking ties with the current index.
func (q *Q) ResortByRank(ctx context.Context, siteID string, boardID int) error {
	rows, err := q.q.QueryContext(ctx, `SELECT key FROM issues WHERE site_id = ? AND board_id = ?
		ORDER BY rank = '', rank, rank_index, key`, siteID, boardID)
	if err != nil {
		return err
	}
	var order []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		order = append(order, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return q.writeOrder(ctx, siteID, boardID, order, nil)
}

// RankOrder returns the board's issue keys in rank order.
func (q *Q) RankOrder(ctx context.Context, siteID string, boardID int) ([]string, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT key FROM issues WHERE site_id = ? AND board_id = ? ORDER BY rank_index, key`, siteID, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// RankIssues moves keys (keeping their given order) directly before
// beforeKey or after afterKey and densely re-indexes the board. It returns the
// keys whose rank index changed.
func (q *Q) RankIssues(ctx context.Context, siteID string, boardID int, keys []string, beforeKey, afterKey string) ([]string, error) {
	order, err := q.RankOrder(ctx, siteID, boardID)
	if err != nil {
		return nil, err
	}
	next, err := Reorder(order, keys, beforeKey, afterKey)
	if err != nil {
		return nil, err
	}
	var changed []string
	err = q.writeOrder(ctx, siteID, boardID, next, func(k string, oldIdx, newIdx int) { changed = append(changed, k) })
	return changed, err
}

// PlaceAfter moves key directly after predecessor, or to the front of the
// board when predecessor is empty or no longer present.
func (q *Q) PlaceAfter(ctx context.Context, siteID string, boardID int, key, predecessor string) ([]string, error) {
	order, err := q.RankOrder(ctx, siteID, boardID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(order, key) {
		return nil, nil
	}
	rest := slices.DeleteFunc(slices.Clone(order), func(k string) bool { return k == key })
	pos := 0
	if predecessor != "" {
		if i := slices.Index(rest, predecessor); i >= 0 {
			pos = i + 1
		}
	}
	next := slices.Insert(rest, pos, key)
	var changed []string
	err = q.writeOrder(ctx, siteID, boardID, next, func(k string, _, _ int) { changed = append(changed, k) })
	return changed, err
}

// Predecessors maps each key to the key immediately before it in rank order
// ("" when first), for rank rollbacks.
func (q *Q) Predecessors(ctx context.Context, siteID string, boardID int, keys []string) (map[string]string, []string, error) {
	order, err := q.RankOrder(ctx, siteID, boardID)
	if err != nil {
		return nil, nil, err
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	preds := map[string]string{}
	var inOrder []string
	for i, k := range order {
		if !want[k] {
			continue
		}
		inOrder = append(inOrder, k)
		if i > 0 {
			preds[k] = order[i-1]
		} else {
			preds[k] = ""
		}
	}
	return preds, inOrder, nil
}

// Reorder returns order with keys moved before beforeKey or after afterKey.
// With neither target the order is unchanged.
func Reorder(order, keys []string, beforeKey, afterKey string) ([]string, error) {
	if beforeKey == "" && afterKey == "" {
		return order, nil
	}
	moving := map[string]bool{}
	for _, k := range keys {
		moving[k] = true
	}
	target := beforeKey
	if target == "" {
		target = afterKey
	}
	if moving[target] {
		return nil, fmt.Errorf("%w: %s is being moved", ErrBadRankTarget, target)
	}
	present := map[string]bool{}
	for _, k := range order {
		present[k] = true
	}
	for _, k := range keys {
		if !present[k] {
			return nil, fmt.Errorf("%s: %w", k, ErrNotFound)
		}
	}
	rest := make([]string, 0, len(order))
	for _, k := range order {
		if !moving[k] {
			rest = append(rest, k)
		}
	}
	pos := slices.Index(rest, target)
	if pos < 0 {
		return nil, fmt.Errorf("%w: %s", ErrBadRankTarget, target)
	}
	if beforeKey == "" {
		pos++
	}
	out := make([]string, 0, len(order))
	out = append(out, rest[:pos]...)
	out = append(out, keys...)
	return append(out, rest[pos:]...), nil
}

// writeOrder persists dense indexes for order in one statement, touching only
// rows whose index changed.
func (q *Q) writeOrder(ctx context.Context, siteID string, boardID int, order []string, onChange func(string, int, int)) error {
	cur := map[string]int{}
	rows, err := q.q.QueryContext(ctx, `SELECT key, rank_index FROM issues WHERE site_id = ? AND board_id = ?`, siteID, boardID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			k string
			i int
		)
		if err := rows.Scan(&k, &i); err != nil {
			rows.Close()
			return err
		}
		cur[k] = i
	}
	rows.Close()
	updates := map[string]int{}
	for i, k := range order {
		if old, ok := cur[k]; ok && old != i {
			updates[k] = i
			if onChange != nil {
				onChange(k, old, i)
			}
		}
	}
	if len(updates) == 0 {
		return nil
	}
	payload, _ := json.Marshal(updates)
	_, err = q.q.ExecContext(ctx, `UPDATE issues SET rank_index = j.value FROM json_each(?) AS j
		WHERE issues.site_id = ? AND issues.board_id = ? AND issues.key = j.key`, string(payload), siteID, boardID)
	return err
}

// KeysOnBoard filters keys to those cached on the board.
func (q *Q) KeysOnBoard(ctx context.Context, siteID string, boardID int, keys []string) ([]string, error) {
	var missing []string
	for _, k := range keys {
		var one int
		err := q.q.QueryRowContext(ctx, `SELECT 1 FROM issues WHERE site_id = ? AND board_id = ? AND key = ?`, siteID, boardID, k).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			missing = append(missing, k)
		} else if err != nil {
			return nil, err
		}
	}
	if len(missing) > 0 {
		return missing, fmt.Errorf("issues not on board %d: %s: %w", boardID, strings.Join(missing, ", "), ErrNotFound)
	}
	return nil, nil
}
