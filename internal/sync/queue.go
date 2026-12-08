package sync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	gosync "sync"

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
)

// Mutation is one optimistic local change plus the Jira write that makes it
// real.
type Mutation struct {
	ID      string
	SiteID  string
	BoardID int
	Kind    string
	Keys    []string
	Ranked  bool
	Payload any

	provider jira.Provider
	board    model.Board
	run      func(ctx context.Context, p jira.Provider, board model.Board) error

	before    map[string]model.Issue
	preds     map[string]string
	predOrder []string
}

type siteQueue struct {
	mu      gosync.Mutex
	items   []*Mutation
	running bool
}

type mutationCommittedEvent struct {
	MutationID string   `json:"mutationId"`
	BoardID    int      `json:"boardId"`
	IssueKeys  []string `json:"issueKeys"`
}

type mutationFailedEvent struct {
	MutationID     string        `json:"mutationId"`
	BoardID        int           `json:"boardId"`
	IssueKeys      []string      `json:"issueKeys"`
	Error          string        `json:"error"`
	RollbackIssues []model.Issue `json:"rollbackIssues"`
}

type issueEvent struct {
	BoardID int         `json:"boardId"`
	Issue   model.Issue `json:"issue"`
}

// enqueue snapshots the affected issues, applies the optimistic change in the
// same SQLite transaction, logs the mutation in the outbox and queues the Jira
// write. It returns the issues as they now look locally.
func (e *Engine) enqueue(ctx context.Context, s Session, m *Mutation, apply func(q *store.Q) error) ([]model.Issue, error) {
	e.mu.Lock()
	closing := e.closing
	e.mu.Unlock()
	if closing {
		return nil, ErrShuttingDown
	}
	m.ID, m.SiteID, m.provider = newMutationID(), s.SiteID, s.Provider
	bs := e.state(s.SiteID, m.BoardID, s.Provider)

	bs.mu.Lock()
	var out []model.Issue
	err := e.Store.InTx(ctx, func(q *store.Q) error {
		before, err := q.GetIssues(ctx, s.SiteID, m.BoardID, m.Keys)
		if err != nil {
			return err
		}
		m.before = map[string]model.Issue{}
		for _, iss := range before {
			m.before[iss.Key] = iss.Clone()
		}
		if m.Ranked {
			if m.preds, m.predOrder, err = q.Predecessors(ctx, s.SiteID, m.BoardID, m.Keys); err != nil {
				return err
			}
		}
		if err := apply(q); err != nil {
			return err
		}
		if out, err = q.GetIssues(ctx, s.SiteID, m.BoardID, m.Keys); err != nil {
			return err
		}
		return q.InsertOutbox(ctx, store.OutboxEntry{ID: m.ID, SiteID: s.SiteID, BoardID: m.BoardID, Kind: m.Kind, IssueKeys: m.Keys, Payload: m.Payload})
	})
	if err == nil {
		bs.seq++
		bs.pending++
		for _, k := range m.Keys {
			bs.pendingKeys[k]++
		}
	}
	bs.mu.Unlock()
	if err != nil {
		return nil, err
	}

	e.mu.Lock()
	q, ok := e.queues[s.SiteID]
	if !ok {
		q = &siteQueue{}
		e.queues[s.SiteID] = q
	}
	q.mu.Lock()
	q.items = append(q.items, m)
	start := !q.running
	q.running = true
	q.mu.Unlock()
	if start {
		e.workers.Add(1)
	}
	e.mu.Unlock()
	if start {
		go e.work(q)
	}
	e.publishStatus(s.SiteID, m.BoardID)
	return out, nil
}

// work drains one site's queue in order; writes for a site never overlap.
func (e *Engine) work(q *siteQueue) {
	defer e.workers.Done()
	for {
		q.mu.Lock()
		if len(q.items) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		m := q.items[0]
		q.items = q.items[1:]
		q.mu.Unlock()
		e.process(q, m)
	}
}

func (e *Engine) process(q *siteQueue, m *Mutation) {
	ctx, cancel := context.WithTimeout(e.workCtx, e.MutationTimeout)
	defer cancel()
	err := m.run(ctx, m.provider, m.board)
	if err == nil {
		e.commit(ctx, m)
		return
	}
	e.Log.Info("Jira write failed, rolling back", "mutation", m.ID, "kind", m.Kind, "keys", m.Keys, "err", err)
	e.rollback(context.WithoutCancel(ctx), q, m, err)
}

func (e *Engine) release(bs *boardState, m *Mutation) {
	bs.pending--
	for _, k := range m.Keys {
		if bs.pendingKeys[k]--; bs.pendingKeys[k] <= 0 {
			delete(bs.pendingKeys, k)
		}
	}
}

// reconcile stores Jira's authoritative copy of keys that no later mutation
// is still changing, returning the issues that differed from the cache.
func (e *Engine) reconcile(ctx context.Context, bs *boardState, fetched []model.Issue) []model.Issue {
	var changed []model.Issue
	e.Store.InTx(ctx, func(q *store.Q) error {
		var fresh []model.Issue
		for _, iss := range fetched {
			if bs.pendingKeys[iss.Key] > 0 {
				continue
			}
			cur, err := q.GetIssue(ctx, bs.key.site, bs.key.board, iss.Key)
			if err != nil {
				continue
			}
			iss.BoardID = bs.key.board
			iss.RankIndex = cur.RankIndex
			if model.SameContent(cur, iss) {
				continue
			}
			fresh = append(fresh, iss)
		}
		if len(fresh) == 0 {
			return nil
		}
		if _, err := q.UpsertIssues(ctx, bs.key.site, bs.key.board, fresh); err != nil {
			return err
		}
		for _, iss := range fresh {
			if got, err := q.GetIssue(ctx, bs.key.site, bs.key.board, iss.Key); err == nil {
				changed = append(changed, got)
			}
		}
		return nil
	})
	return changed
}

func (e *Engine) commit(ctx context.Context, m *Mutation) {
	bctx := context.WithoutCancel(ctx)
	e.Store.SetOutboxStatus(bctx, m.ID, "committed", "")
	e.Store.InvalidateTransitions(bctx, m.SiteID, m.Keys)
	fetched, ferr := m.provider.GetIssues(ctx, m.board, m.Keys)

	bs := e.state(m.SiteID, m.BoardID, nil)
	bs.mu.Lock()
	e.release(bs, m)
	var changed []model.Issue
	if ferr == nil {
		changed = e.reconcile(bctx, bs, fetched)
	}
	resync := bs.pending == 0 && bs.needsSync
	if resync {
		bs.needsSync = false
	}
	prov := bs.provider
	bs.mu.Unlock()

	e.Hub.Publish(m.SiteID, m.BoardID, "mutation.committed", mutationCommittedEvent{MutationID: m.ID, BoardID: m.BoardID, IssueKeys: m.Keys})
	for _, iss := range changed {
		e.Hub.Publish(m.SiteID, m.BoardID, "issue.updated", issueEvent{BoardID: m.BoardID, Issue: iss})
	}
	e.publishStatus(m.SiteID, m.BoardID)
	if resync && prov != nil {
		e.SyncAsync(Session{SiteID: m.SiteID, Provider: prov}, m.BoardID, false)
	}
}

func overlaps(a, b []string) bool {
	for _, k := range a {
		if slices.Contains(b, k) {
			return true
		}
	}
	return false
}

// rollback restores the snapshot of a failed mutation. Later queued
// mutations on the same board that touch the same issues were built on the
// failed optimistic state, so they are cancelled and unwound too (newest
// first) before the failed one.
func (e *Engine) rollback(ctx context.Context, q *siteQueue, m *Mutation, cause error) {
	bs := e.state(m.SiteID, m.BoardID, nil)
	bs.mu.Lock()

	chain := []*Mutation{m}
	touched := slices.Clone(m.Keys)
	q.mu.Lock()
	kept := q.items[:0]
	for _, other := range q.items {
		if other.SiteID == m.SiteID && other.BoardID == m.BoardID && overlaps(other.Keys, touched) {
			chain = append(chain, other)
			touched = append(touched, other.Keys...)
			continue
		}
		kept = append(kept, other)
	}
	q.items = kept
	q.mu.Unlock()

	rollback := map[*Mutation][]model.Issue{}
	e.Store.InTx(ctx, func(tx *store.Q) error {
		rankBefore := map[string]int{}
		if order, err := tx.RankOrder(ctx, m.SiteID, m.BoardID); err == nil {
			for i, k := range order {
				rankBefore[k] = i
			}
		}
		for i := len(chain) - 1; i >= 0; i-- {
			c := chain[i]
			for _, k := range c.Keys {
				if prev, ok := c.before[k]; ok {
					if err := tx.SaveIssue(ctx, c.SiteID, prev); err != nil {
						return err
					}
				}
			}
			if c.Ranked {
				for _, k := range c.predOrder {
					if _, err := tx.PlaceAfter(ctx, c.SiteID, c.BoardID, k, c.preds[k]); err != nil {
						return err
					}
				}
			}
		}
		var shifted []string
		if order, err := tx.RankOrder(ctx, m.SiteID, m.BoardID); err == nil {
			for i, k := range order {
				if old, ok := rankBefore[k]; ok && old != i {
					shifted = append(shifted, k)
				}
			}
		}
		for i, c := range chain {
			keys := slices.Clone(c.Keys)
			if i == 0 {
				for _, k := range shifted {
					if !slices.Contains(keys, k) {
						keys = append(keys, k)
					}
				}
			}
			issues := []model.Issue{}
			for _, k := range keys {
				if iss, err := tx.GetIssue(ctx, c.SiteID, c.BoardID, k); err == nil {
					issues = append(issues, iss)
				}
			}
			rollback[c] = issues
		}
		return nil
	})
	for _, c := range chain {
		e.release(bs, c)
	}
	bs.seq++
	bs.mu.Unlock()

	msg := failureMessage(m.Kind, cause)
	for i, c := range chain {
		cmsg := msg
		if i > 0 {
			cmsg = fmt.Sprintf("Cancelled because an earlier change to %s failed: %s", joinKeys(m.Keys), msg)
		}
		e.Store.SetOutboxStatus(ctx, c.ID, "failed", cmsg)
		e.Hub.Publish(c.SiteID, c.BoardID, "mutation.failed", mutationFailedEvent{
			MutationID: c.ID, BoardID: c.BoardID, IssueKeys: c.Keys, Error: cmsg, RollbackIssues: rollback[c],
		})
	}
	e.publishStatus(m.SiteID, m.BoardID)

	// A failed bulk write may have partially landed in Jira; pull the
	// authoritative state of everything we touched.
	fctx, cancel := context.WithTimeout(ctx, e.MutationTimeout)
	defer cancel()
	if fetched, err := m.provider.GetIssues(fctx, m.board, touched); err == nil {
		bs.mu.Lock()
		changed := e.reconcile(ctx, bs, fetched)
		bs.mu.Unlock()
		for _, iss := range changed {
			e.Hub.Publish(m.SiteID, m.BoardID, "issue.updated", issueEvent{BoardID: m.BoardID, Issue: iss})
		}
	}
}

func joinKeys(keys []string) string {
	if len(keys) > 3 {
		return fmt.Sprintf("%s and %d more", joinKeys(keys[:3]), len(keys)-3)
	}
	out := ""
	for i, k := range keys {
		if i > 0 {
			out += ", "
		}
		out += k
	}
	return out
}

func failureMessage(kind string, err error) string {
	if errors.Is(err, jira.ErrReauth) {
		return jira.ErrReauth.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Jira did not respond in time; the change was rolled back"
	}
	verb := map[string]string{
		"transition": "transition", "rank": "rank change", "moveSprint": "sprint move", "update": "update",
	}[kind]
	if verb == "" {
		verb = "change"
	}
	return fmt.Sprintf("Jira rejected %s: %s", verb, err.Error())
}
