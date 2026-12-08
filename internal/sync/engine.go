package sync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	gosync "sync"
	"time"

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
)

var (
	// ErrInvalid wraps request validation failures (HTTP 400).
	ErrInvalid = errors.New("invalid request")
	// ErrShuttingDown rejects new mutations during graceful shutdown.
	ErrShuttingDown = errors.New("server is shutting down")
)

// Session is the caller's site and Jira provider.
type Session struct {
	SiteID   string
	Provider jira.Provider
}

type boardKey struct {
	site  string
	board int
}

type boardState struct {
	key boardKey

	mu          gosync.Mutex
	provider    jira.Provider
	lastAccess  time.Time
	pending     int
	pendingKeys map[string]int
	seq         uint64
	needsSync   bool
	syncing     chan struct{}
	syncErr     error
	polling     bool
}

type Engine struct {
	Store *store.Store
	Hub   *Hub
	Log   *slog.Logger
	// Interval is the background delta poll period for active boards.
	Interval time.Duration
	// FullSyncEvery forces a full resync (catches deletions and rank moves).
	FullSyncEvery time.Duration
	// IdleTimeout stops polling a board nobody is watching.
	IdleTimeout time.Duration
	// MutationTimeout bounds each background Jira write.
	MutationTimeout time.Duration

	mu      gosync.Mutex
	boards  map[boardKey]*boardState
	queues  map[string]*siteQueue
	closing bool

	ctx        context.Context
	cancel     context.CancelFunc
	workCtx    context.Context
	workCancel context.CancelFunc
	pollers    gosync.WaitGroup
	workers    gosync.WaitGroup
}

func NewEngine(st *store.Store, hub *Hub, interval time.Duration, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	wctx, wcancel := context.WithCancel(context.Background())
	return &Engine{
		Store: st, Hub: hub, Log: log, Interval: interval,
		FullSyncEvery: 5 * time.Minute, IdleTimeout: 5 * time.Minute, MutationTimeout: 45 * time.Second,
		boards: map[boardKey]*boardState{}, queues: map[string]*siteQueue{},
		ctx: ctx, cancel: cancel, workCtx: wctx, workCancel: wcancel,
	}
}

// Start abandons writes left pending by a previous process; their boards
// fully resync on next access.
func (e *Engine) Start(ctx context.Context) error {
	refs, err := e.Store.AbandonPendingOutbox(ctx)
	if len(refs) > 0 {
		e.Log.Warn("abandoned pending Jira writes from previous run", "boards", len(refs))
	}
	return err
}

// Shutdown stops polling, refuses new mutations and drains queued writes
// until ctx expires.
func (e *Engine) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	e.closing = true
	e.mu.Unlock()
	e.cancel()
	done := make(chan struct{})
	go func() { e.workers.Wait(); close(done) }()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = fmt.Errorf("pending Jira writes not drained: %w", ctx.Err())
		e.workCancel()
		<-done
	}
	e.pollers.Wait()
	return err
}

func (e *Engine) state(site string, boardID int, prov jira.Provider) *boardState {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := boardKey{site, boardID}
	bs, ok := e.boards[k]
	if !ok {
		bs = &boardState{key: k, pendingKeys: map[string]int{}}
		e.boards[k] = bs
	}
	if prov != nil {
		bs.mu.Lock()
		bs.provider = prov
		bs.mu.Unlock()
	}
	return bs
}

func nowRFC(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// SyncInfo reports the board's current sync status.
func (e *Engine) SyncInfo(ctx context.Context, site string, boardID int) model.SyncInfo {
	bs := e.state(site, boardID, nil)
	st, _ := e.Store.GetSyncState(ctx, site, boardID)
	bs.mu.Lock()
	defer bs.mu.Unlock()
	info := model.SyncInfo{Status: "idle", LastSyncedAt: nowRFC(st.LastSyncedAt), PendingMutations: bs.pending, LastError: st.LastError}
	switch {
	case bs.syncing != nil || bs.pending > 0:
		info.Status = "syncing"
	case st.Status == "error":
		info.Status = "error"
	}
	return info
}

type syncStatusEvent struct {
	BoardID int `json:"boardId"`
	model.SyncInfo
}

func (e *Engine) publishStatus(site string, boardID int) {
	info := e.SyncInfo(context.Background(), site, boardID)
	e.Hub.Publish(site, boardID, "sync.status", syncStatusEvent{BoardID: boardID, SyncInfo: info})
}

type boardUpdatedEvent struct {
	BoardID int            `json:"boardId"`
	Issues  []model.Issue  `json:"issues"`
	Sprints []model.Sprint `json:"sprints"`
}

func (e *Engine) publishBoard(ctx context.Context, site string, boardID int) {
	issues, err := e.Store.ListIssues(ctx, site, boardID)
	if err != nil {
		return
	}
	sprints, err := e.Store.ListSprints(ctx, site, boardID)
	if err != nil {
		return
	}
	e.Hub.Publish(site, boardID, "board.updated", boardUpdatedEvent{BoardID: boardID, Issues: issues, Sprints: sprints})
}

// Activate marks a board as watched and makes sure it is being polled.
func (e *Engine) Activate(s Session, boardID int) {
	bs := e.state(s.SiteID, boardID, s.Provider)
	bs.mu.Lock()
	bs.lastAccess = time.Now()
	start := !bs.polling
	bs.polling = true
	bs.mu.Unlock()
	if !start {
		return
	}
	e.mu.Lock()
	closing := e.closing
	if !closing {
		e.pollers.Add(1)
	}
	e.mu.Unlock()
	if closing {
		return
	}
	go e.poll(bs)
}

func (e *Engine) poll(bs *boardState) {
	defer e.pollers.Done()
	t := time.NewTicker(e.Interval)
	defer t.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-t.C:
		}
		bs.mu.Lock()
		idle := time.Since(bs.lastAccess) > e.IdleTimeout && e.Hub.Count(bs.key.site, bs.key.board) == 0
		if idle {
			bs.polling = false
		}
		prov := bs.provider
		bs.mu.Unlock()
		if idle {
			return
		}
		if prov == nil {
			continue
		}
		if err := e.Sync(e.ctx, Session{SiteID: bs.key.site, Provider: prov}, bs.key.board, false); err != nil && !errors.Is(err, context.Canceled) {
			e.Log.Debug("background sync failed", "site", bs.key.site, "board", bs.key.board, "err", err)
		}
	}
}

// State is the single-shot hydration payload.
type State struct {
	Board      model.Board    `json:"board"`
	Sprints    []model.Sprint `json:"sprints"`
	Issues     []model.Issue  `json:"issues"`
	Users      []model.User   `json:"users"`
	IssueTypes []string       `json:"issueTypes"`
	Priorities []string       `json:"priorities"`
	Sync       model.SyncInfo `json:"sync"`
}

// BoardState returns cached state immediately, hydrating from Jira only on
// first load and refreshing in the background when stale or asked to.
func (e *Engine) BoardState(ctx context.Context, s Session, boardID int, refresh bool) (State, error) {
	e.Activate(s, boardID)
	board, meta, err := e.Store.GetBoard(ctx, s.SiteID, boardID)
	if errors.Is(err, store.ErrNotFound) {
		if err := e.Sync(ctx, s, boardID, true); err != nil {
			return State{}, err
		}
		board, meta, err = e.Store.GetBoard(ctx, s.SiteID, boardID)
	}
	if err != nil {
		return State{}, err
	}
	st, err := e.Store.GetSyncState(ctx, s.SiteID, boardID)
	if err != nil {
		return State{}, err
	}
	if refresh || st.LastFullSyncAt.IsZero() || time.Since(st.LastSyncedAt) > e.Interval {
		e.SyncAsync(s, boardID, refresh || st.LastFullSyncAt.IsZero())
	}
	out := State{Board: board, IssueTypes: meta.IssueTypes, Priorities: meta.Priorities}
	if out.Sprints, err = e.Store.ListSprints(ctx, s.SiteID, boardID); err != nil {
		return State{}, err
	}
	if out.Issues, err = e.Store.ListIssues(ctx, s.SiteID, boardID); err != nil {
		return State{}, err
	}
	if out.Users, err = e.Store.ListUsers(ctx, s.SiteID, boardID); err != nil {
		return State{}, err
	}
	out.Sync = e.SyncInfo(ctx, s.SiteID, boardID)
	return out, nil
}

// SyncAsync starts a sync in the background.
func (e *Engine) SyncAsync(s Session, boardID int, full bool) {
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		return
	}
	e.pollers.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.pollers.Done()
		if err := e.Sync(e.ctx, s, boardID, full); err != nil && !errors.Is(err, context.Canceled) {
			e.Log.Debug("sync failed", "board", boardID, "err", err)
		}
	}()
}

// Sync reconciles a board with Jira. Concurrent calls share one run. A full
// sync replaces the board; otherwise a delta of recently updated issues is
// merged (a full sync still runs when the last one is older than
// FullSyncEvery). Results fetched while local mutations are pending are
// discarded and the sync is retried once the queue drains, so optimistic
// state never flickers back.
func (e *Engine) Sync(ctx context.Context, s Session, boardID int, full bool) error {
	bs := e.state(s.SiteID, boardID, s.Provider)
	bs.mu.Lock()
	if ch := bs.syncing; ch != nil {
		bs.mu.Unlock()
		select {
		case <-ch:
			bs.mu.Lock()
			err := bs.syncErr
			bs.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ch := make(chan struct{})
	bs.syncing = ch
	seq := bs.seq
	bs.mu.Unlock()

	st, err := e.Store.GetSyncState(ctx, s.SiteID, boardID)
	if err == nil {
		_, _, berr := e.Store.GetBoard(ctx, s.SiteID, boardID)
		full = full || st.LastFullSyncAt.IsZero() || time.Since(st.LastFullSyncAt) > e.FullSyncEvery || errors.Is(berr, store.ErrNotFound)
	}
	if full {
		e.publishStatus(s.SiteID, boardID)
	}
	var changed bool
	if err == nil {
		if full {
			changed, err = e.fullSync(ctx, s, bs, seq)
		} else {
			changed, err = e.deltaSync(ctx, s, bs, seq, st.LastSyncedAt)
		}
	}
	prevErr := st.LastError
	if err != nil && !errors.Is(err, context.Canceled) {
		msg := err.Error()
		if errors.Is(err, jira.ErrReauth) {
			msg = jira.ErrReauth.Error()
		}
		e.Store.UpdateSyncState(context.WithoutCancel(ctx), s.SiteID, boardID, func(st *store.SyncState) {
			st.Status, st.LastError = "error", msg
		})
	}

	bs.mu.Lock()
	bs.syncing = nil
	bs.syncErr = err
	close(ch)
	bs.mu.Unlock()

	if changed {
		e.publishBoard(context.WithoutCancel(ctx), s.SiteID, boardID)
	}
	if full || changed || err != nil || prevErr != "" {
		e.publishStatus(s.SiteID, boardID)
	}
	return err
}

// commitIfQuiet runs write under the board lock unless local mutations were
// enqueued since the sync started.
func (e *Engine) commitIfQuiet(ctx context.Context, bs *boardState, seq uint64, write func(q *store.Q) (bool, error)) (bool, error) {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if bs.seq != seq || bs.pending > 0 {
		bs.needsSync = true
		return false, nil
	}
	changed := false
	err := e.Store.InTx(ctx, func(q *store.Q) error {
		var err error
		changed, err = write(q)
		return err
	})
	return changed, err
}

func (e *Engine) fullSync(ctx context.Context, s Session, bs *boardState, seq uint64) (bool, error) {
	p := s.Provider
	board, err := p.GetBoard(ctx, bs.key.board)
	if err != nil {
		return false, err
	}
	meta, err := p.BoardMeta(ctx, board)
	if err != nil {
		return false, err
	}
	sprints, err := p.ListSprints(ctx, board)
	if err != nil {
		return false, err
	}
	issues, err := p.ListBoardIssues(ctx, board, sprints)
	if err != nil {
		return false, err
	}
	users, err := p.ListAssignableUsers(ctx, board)
	if err != nil {
		return false, err
	}
	for i := range issues {
		issues[i].BoardID = board.ID
	}
	return e.commitIfQuiet(ctx, bs, seq, func(q *store.Q) (bool, error) {
		before, err := q.ListIssues(ctx, s.SiteID, board.ID)
		if err != nil {
			return false, err
		}
		beforeSprints, err := q.ListSprints(ctx, s.SiteID, board.ID)
		if err != nil {
			return false, err
		}
		if err := q.SaveBoardConfig(ctx, s.SiteID, board, store.BoardMeta{IssueTypes: meta.IssueTypes, Priorities: meta.Priorities}); err != nil {
			return false, err
		}
		if err := q.ReplaceSprints(ctx, s.SiteID, board.ID, sprints); err != nil {
			return false, err
		}
		if err := q.ReplaceBoardIssues(ctx, s.SiteID, board.ID, issues); err != nil {
			return false, err
		}
		if err := q.ReplaceUsers(ctx, s.SiteID, board.ID, users); err != nil {
			return false, err
		}
		now := time.Now().UTC()
		if err := q.PutSyncState(ctx, s.SiteID, board.ID, store.SyncState{Status: "idle", LastSyncedAt: now, LastFullSyncAt: now}); err != nil {
			return false, err
		}
		after, err := q.ListIssues(ctx, s.SiteID, board.ID)
		if err != nil {
			return false, err
		}
		return !jsonEqual(before, after) || !jsonEqual(beforeSprints, sprintsOrEmpty(sprints)), nil
	})
}

func sprintsOrEmpty(s []model.Sprint) []model.Sprint {
	if s == nil {
		return []model.Sprint{}
	}
	return s
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// onBoard reports whether a fetched issue belongs in the board's cached view.
func onBoard(board model.Board, sprints []model.Sprint, iss model.Issue) bool {
	if _, ok := board.StatusByID(iss.StatusID); !ok {
		return false
	}
	if board.Type != "scrum" {
		return true
	}
	if iss.SprintID != nil {
		return slices.ContainsFunc(sprints, func(s model.Sprint) bool { return s.ID == *iss.SprintID })
	}
	last := board.Columns[len(board.Columns)-1]
	return !slices.ContainsFunc(last.Statuses, func(s model.Status) bool { return s.ID == iss.StatusID })
}

func (e *Engine) deltaSync(ctx context.Context, s Session, bs *boardState, seq uint64, since time.Time) (bool, error) {
	board, _, err := e.Store.GetBoard(ctx, s.SiteID, bs.key.board)
	if err != nil {
		return false, err
	}
	started := time.Now().UTC()
	sprints, err := s.Provider.ListSprints(ctx, board)
	if err != nil {
		return false, err
	}
	updated, err := s.Provider.ListUpdatedIssues(ctx, board, since.Add(-30*time.Second))
	if err != nil {
		return false, err
	}
	return e.commitIfQuiet(ctx, bs, seq, func(q *store.Q) (bool, error) {
		changed := false
		cached, err := q.ListSprints(ctx, s.SiteID, board.ID)
		if err != nil {
			return false, err
		}
		if !jsonEqual(cached, sprintsOrEmpty(sprints)) {
			if err := q.ReplaceSprints(ctx, s.SiteID, board.ID, sprints); err != nil {
				return false, err
			}
			changed = true
		}
		var keep []model.Issue
		var drop []string
		for _, iss := range updated {
			iss.BoardID = board.ID
			if onBoard(board, sprints, iss) {
				keep = append(keep, iss)
			} else if _, err := q.GetIssue(ctx, s.SiteID, board.ID, iss.Key); err == nil {
				drop = append(drop, iss.Key)
			}
		}
		if len(drop) > 0 {
			if err := q.DeleteIssues(ctx, s.SiteID, board.ID, drop); err != nil {
				return false, err
			}
			changed = true
		}
		up, err := q.UpsertIssues(ctx, s.SiteID, board.ID, keep)
		if err != nil {
			return false, err
		}
		st, err := q.GetSyncState(ctx, s.SiteID, board.ID)
		if err != nil {
			return false, err
		}
		st.Status, st.LastSyncedAt, st.LastError = "idle", started, ""
		return changed || up, q.PutSyncState(ctx, s.SiteID, board.ID, st)
	})
}

// Boards returns the cached board list, fetching it on first use and
// refreshing in the background when older than five minutes.
func (e *Engine) Boards(ctx context.Context, s Session) ([]model.BoardSummary, error) {
	boards, fetched, err := e.Store.ListBoards(ctx, s.SiteID)
	if err != nil {
		return nil, err
	}
	if fetched.IsZero() {
		return e.RefreshBoards(ctx, s)
	}
	if time.Since(fetched) > 5*time.Minute {
		go func() {
			ctx, cancel := context.WithTimeout(e.ctx, time.Minute)
			defer cancel()
			if _, err := e.RefreshBoards(ctx, s); err != nil {
				e.Log.Debug("board list refresh failed", "err", err)
			}
		}()
	}
	return boards, nil
}

func (e *Engine) RefreshBoards(ctx context.Context, s Session) ([]model.BoardSummary, error) {
	boards, err := s.Provider.ListBoards(ctx)
	if err != nil {
		return nil, err
	}
	if err := e.Store.ReplaceBoardList(ctx, s.SiteID, boards); err != nil {
		return nil, err
	}
	out, _, err := e.Store.ListBoards(ctx, s.SiteID)
	return out, err
}

func newMutationID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return fmt.Sprintf("mut_%012x%s", time.Now().UnixMilli(), hex.EncodeToString(b))
}
