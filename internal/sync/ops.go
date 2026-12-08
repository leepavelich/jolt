package sync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func (e *Engine) loadBoard(ctx context.Context, s Session, boardID int) (model.Board, error) {
	if boardID <= 0 {
		return model.Board{}, invalid("boardId is required")
	}
	board, _, err := e.Store.GetBoard(ctx, s.SiteID, boardID)
	if errors.Is(err, store.ErrNotFound) {
		return model.Board{}, fmt.Errorf("board %d is not loaded yet: %w", boardID, store.ErrNotFound)
	}
	return board, err
}

func rankErr(err error) error {
	if errors.Is(err, store.ErrBadRankTarget) {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return err
}

type TransitionRequest struct {
	BoardID          int    `json:"boardId"`
	TargetStatusID   string `json:"targetStatusId"`
	TargetStatusName string `json:"targetStatusName"`
	RankBeforeKey    string `json:"rankBeforeKey"`
	RankAfterKey     string `json:"rankAfterKey"`
}

// Transition moves an issue to a status (and optionally re-ranks it).
func (e *Engine) Transition(ctx context.Context, s Session, key string, req TransitionRequest) (string, model.Issue, error) {
	board, err := e.loadBoard(ctx, s, req.BoardID)
	if err != nil {
		return "", model.Issue{}, err
	}
	target, ok := board.StatusByID(req.TargetStatusID)
	if !ok && req.TargetStatusName != "" {
		target, ok = board.StatusByName(req.TargetStatusName)
	}
	if !ok {
		return "", model.Issue{}, invalid("status %q is not on board %d", firstNonEmpty(req.TargetStatusID, req.TargetStatusName), board.ID)
	}
	if req.RankBeforeKey == key || req.RankAfterKey == key {
		return "", model.Issue{}, invalid("an issue cannot be ranked relative to itself")
	}
	ranked := req.RankBeforeKey != "" || req.RankAfterKey != ""
	var fromStatus string
	m := &Mutation{BoardID: board.ID, Kind: "transition", Keys: []string{key}, Ranked: ranked, board: board, Payload: req}
	m.run = func(ctx context.Context, p jira.Provider, board model.Board) error {
		if fromStatus != target.ID {
			ts, err := p.GetTransitions(ctx, key)
			if err != nil {
				return err
			}
			t, ok := jira.FindTransition(ts, target.ID, target.Name)
			if !ok {
				return fmt.Errorf("no transition to %q is available for %s in this workflow", target.Name, key)
			}
			if err := p.TransitionIssue(ctx, key, t.ID); err != nil {
				return err
			}
		}
		if ranked {
			return p.RankIssues(ctx, board, []string{key}, req.RankBeforeKey, req.RankAfterKey)
		}
		return nil
	}
	issues, err := e.enqueue(ctx, s, m, func(q *store.Q) error {
		iss, err := q.GetIssue(ctx, s.SiteID, board.ID, key)
		if err != nil {
			return err
		}
		fromStatus = iss.StatusID
		iss.StatusID, iss.StatusName, iss.StatusCategory = target.ID, target.Name, target.Category
		iss.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if err := q.SaveIssue(ctx, s.SiteID, iss); err != nil {
			return err
		}
		if ranked {
			_, err = q.RankIssues(ctx, s.SiteID, board.ID, []string{key}, req.RankBeforeKey, req.RankAfterKey)
			return rankErr(err)
		}
		return nil
	})
	if err != nil {
		return "", model.Issue{}, err
	}
	return m.ID, issues[0], nil
}

type RankRequest struct {
	BoardID       int    `json:"boardId"`
	RankBeforeKey string `json:"rankBeforeKey"`
	RankAfterKey  string `json:"rankAfterKey"`
}

// Rank reorders an issue relative to another.
func (e *Engine) Rank(ctx context.Context, s Session, key string, req RankRequest) (string, model.Issue, error) {
	board, err := e.loadBoard(ctx, s, req.BoardID)
	if err != nil {
		return "", model.Issue{}, err
	}
	if req.RankBeforeKey == "" && req.RankAfterKey == "" {
		return "", model.Issue{}, invalid("rankBeforeKey or rankAfterKey is required")
	}
	if req.RankBeforeKey == key || req.RankAfterKey == key {
		return "", model.Issue{}, invalid("an issue cannot be ranked relative to itself")
	}
	m := &Mutation{BoardID: board.ID, Kind: "rank", Keys: []string{key}, Ranked: true, board: board, Payload: req}
	m.run = func(ctx context.Context, p jira.Provider, board model.Board) error {
		return p.RankIssues(ctx, board, []string{key}, req.RankBeforeKey, req.RankAfterKey)
	}
	issues, err := e.enqueue(ctx, s, m, func(q *store.Q) error {
		_, err := q.RankIssues(ctx, s.SiteID, board.ID, []string{key}, req.RankBeforeKey, req.RankAfterKey)
		return rankErr(err)
	})
	if err != nil {
		return "", model.Issue{}, err
	}
	return m.ID, issues[0], nil
}

type MoveSprintRequest struct {
	BoardID       int      `json:"boardId"`
	IssueKeys     []string `json:"issueKeys"`
	SprintID      *int     `json:"sprintId"`
	RankBeforeKey string   `json:"rankBeforeKey"`
	RankAfterKey  string   `json:"rankAfterKey"`
}

// MaxBulkKeys caps a single move-sprint request.
const MaxBulkKeys = 500

// MoveSprint moves issues into a sprint, or to the backlog when SprintID is nil.
func (e *Engine) MoveSprint(ctx context.Context, s Session, req MoveSprintRequest) (string, []model.Issue, error) {
	board, err := e.loadBoard(ctx, s, req.BoardID)
	if err != nil {
		return "", nil, err
	}
	keys := dedupeKeys(req.IssueKeys)
	if len(keys) == 0 {
		return "", nil, invalid("issueKeys is required")
	}
	if len(keys) > MaxBulkKeys {
		return "", nil, invalid("at most %d issues can be moved at once", MaxBulkKeys)
	}
	if slices.Contains(keys, req.RankBeforeKey) || slices.Contains(keys, req.RankAfterKey) {
		return "", nil, invalid("issues cannot be ranked relative to themselves")
	}
	if req.SprintID != nil {
		if _, err := e.Store.GetSprint(ctx, s.SiteID, board.ID, *req.SprintID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return "", nil, invalid("sprint %d is not an active or future sprint on board %d", *req.SprintID, board.ID)
			}
			return "", nil, err
		}
	}
	ranked := req.RankBeforeKey != "" || req.RankAfterKey != ""
	m := &Mutation{BoardID: board.ID, Kind: "moveSprint", Keys: keys, Ranked: ranked, board: board, Payload: req}
	m.run = func(ctx context.Context, p jira.Provider, board model.Board) error {
		var err error
		if req.SprintID != nil {
			err = p.MoveIssuesToSprint(ctx, *req.SprintID, keys)
		} else {
			err = p.MoveIssuesToBacklog(ctx, keys)
		}
		if err != nil || !ranked {
			return err
		}
		return p.RankIssues(ctx, board, keys, req.RankBeforeKey, req.RankAfterKey)
	}
	issues, err := e.enqueue(ctx, s, m, func(q *store.Q) error {
		if _, err := q.KeysOnBoard(ctx, s.SiteID, board.ID, keys); err != nil {
			return err
		}
		now := time.Now().UTC().Format(time.RFC3339)
		for _, k := range keys {
			iss, err := q.GetIssue(ctx, s.SiteID, board.ID, k)
			if err != nil {
				return err
			}
			iss.SprintID = nil
			if req.SprintID != nil {
				iss.SprintID = model.IntPtr(*req.SprintID)
			}
			iss.UpdatedAt = now
			if err := q.SaveIssue(ctx, s.SiteID, iss); err != nil {
				return err
			}
		}
		if ranked {
			_, err := q.RankIssues(ctx, s.SiteID, board.ID, keys, req.RankBeforeKey, req.RankAfterKey)
			return rankErr(err)
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return m.ID, issues, nil
}

// Update applies a partial field update.
func (e *Engine) Update(ctx context.Context, s Session, boardID int, key string, upd jira.IssueUpdate) (string, model.Issue, error) {
	board, err := e.loadBoard(ctx, s, boardID)
	if err != nil {
		return "", model.Issue{}, err
	}
	if upd.Empty() {
		return "", model.Issue{}, invalid("no fields to update")
	}
	if upd.Summary != nil {
		trimmed := strings.TrimSpace(*upd.Summary)
		if trimmed == "" {
			return "", model.Issue{}, invalid("summary cannot be empty")
		}
		upd.Summary = &trimmed
	}
	if upd.StoryPointsSet && board.EstimationField == "" {
		return "", model.Issue{}, invalid("board %q has no story points field", board.Name)
	}
	if upd.StoryPoints != nil && *upd.StoryPoints < 0 {
		return "", model.Issue{}, invalid("storyPoints cannot be negative")
	}
	if upd.CostEstimate != nil && *upd.CostEstimate < 0 {
		return "", model.Issue{}, invalid("costEstimate cannot be negative")
	}
	m := &Mutation{BoardID: board.ID, Kind: "update", Keys: []string{key}, board: board, Payload: upd}
	m.run = func(ctx context.Context, p jira.Provider, board model.Board) error {
		return p.UpdateIssue(ctx, board, key, upd)
	}
	issues, err := e.enqueue(ctx, s, m, func(q *store.Q) error {
		iss, err := q.GetIssue(ctx, s.SiteID, board.ID, key)
		if err != nil {
			return err
		}
		if upd.Summary != nil {
			iss.Summary = *upd.Summary
		}
		if upd.DescriptionMD != nil {
			iss.DescriptionMD = *upd.DescriptionMD
		}
		if upd.AssigneeSet {
			iss.Assignee = nil
			if upd.AssigneeAccountID != nil && *upd.AssigneeAccountID != "" {
				u, err := q.GetUser(ctx, s.SiteID, board.ID, *upd.AssigneeAccountID)
				if errors.Is(err, store.ErrNotFound) {
					u = model.User{AccountID: *upd.AssigneeAccountID}
				} else if err != nil {
					return err
				}
				iss.Assignee = &u
			}
		}
		if upd.StoryPointsSet {
			iss.StoryPoints = nil
			if upd.StoryPoints != nil {
				iss.StoryPoints = model.FloatPtr(*upd.StoryPoints)
			}
		}
		if upd.CostEstimateSet {
			iss.CostEstimate = nil
			if upd.CostEstimate != nil {
				iss.CostEstimate = model.FloatPtr(*upd.CostEstimate)
			}
		}
		if upd.Priority != nil {
			iss.Priority = *upd.Priority
		}
		if upd.Labels != nil {
			iss.Labels = append([]string{}, (*upd.Labels)...)
		}
		iss.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return q.SaveIssue(ctx, s.SiteID, iss)
	})
	if err != nil {
		return "", model.Issue{}, err
	}
	return m.ID, issues[0], nil
}

// CreateIssue creates synchronously in Jira so the real key comes back, then
// caches it and broadcasts issue.created.
func (e *Engine) CreateIssue(ctx context.Context, s Session, boardID int, in jira.CreateIssueInput) (model.Issue, error) {
	board, err := e.loadBoard(ctx, s, boardID)
	if err != nil {
		return model.Issue{}, err
	}
	in.Summary = strings.TrimSpace(in.Summary)
	if in.Summary == "" {
		return model.Issue{}, invalid("summary is required")
	}
	if in.IssueType == "" {
		in.IssueType = "Task"
	}
	if in.SprintID != nil {
		if _, err := e.Store.GetSprint(ctx, s.SiteID, board.ID, *in.SprintID); err != nil {
			return model.Issue{}, invalid("sprint %d is not on board %d", *in.SprintID, board.ID)
		}
	}
	e.mu.Lock()
	closing := e.closing
	e.mu.Unlock()
	if closing {
		return model.Issue{}, ErrShuttingDown
	}
	iss, err := s.Provider.CreateIssue(ctx, board, in)
	if err != nil && iss.Key == "" {
		return model.Issue{}, err
	}
	if err != nil {
		e.Log.Warn("issue created with follow-up error", "key", iss.Key, "err", err)
	}
	iss.BoardID = board.ID
	if iss.SprintID == nil && in.SprintID != nil && err == nil {
		iss.SprintID = model.IntPtr(*in.SprintID)
	}
	if iss.Labels == nil {
		iss.Labels = []string{}
	}
	bs := e.state(s.SiteID, board.ID, s.Provider)
	bs.mu.Lock()
	bs.seq++
	err = e.Store.InTx(ctx, func(q *store.Q) error {
		if err := q.SaveIssue(ctx, s.SiteID, iss); err != nil {
			return err
		}
		iss, err = q.GetIssue(ctx, s.SiteID, board.ID, iss.Key)
		return err
	})
	bs.mu.Unlock()
	if err != nil {
		return model.Issue{}, err
	}
	e.Hub.Publish(s.SiteID, board.ID, "issue.created", issueEvent{BoardID: board.ID, Issue: iss})
	return iss, nil
}

// Transitions lists workflow transitions, cached per issue while its status
// is unchanged.
func (e *Engine) Transitions(ctx context.Context, s Session, key string) ([]model.Transition, error) {
	status := ""
	if iss, err := e.Store.FindIssue(ctx, s.SiteID, key); err == nil {
		status = iss.StatusID
		if ts, ok, err := e.Store.CachedTransitions(ctx, s.SiteID, key, status, 5*time.Minute); err == nil && ok {
			return ts, nil
		}
	}
	ts, err := s.Provider.GetTransitions(ctx, key)
	if err != nil {
		return nil, err
	}
	if status != "" {
		e.Store.PutTransitions(ctx, s.SiteID, key, status, ts)
	}
	return ts, nil
}

func dedupeKeys(keys []string) []string {
	var out []string
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
