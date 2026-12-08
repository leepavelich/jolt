package sync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
	"github.com/leepavelich/jolt/internal/store"
)

// gated holds every Jira write until the test opens the gate.
type gated struct {
	*jira.Mock
	gate chan struct{}
	once gosync.Once
}

func (g *gated) open() { g.once.Do(func() { close(g.gate) }) }

func (g *gated) wait(ctx context.Context) error {
	select {
	case <-g.gate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *gated) TransitionIssue(ctx context.Context, key, id string) error {
	if err := g.wait(ctx); err != nil {
		return err
	}
	return g.Mock.TransitionIssue(ctx, key, id)
}

func (g *gated) RankIssues(ctx context.Context, b model.Board, keys []string, before, after string) error {
	if err := g.wait(ctx); err != nil {
		return err
	}
	return g.Mock.RankIssues(ctx, b, keys, before, after)
}

func (g *gated) MoveIssuesToSprint(ctx context.Context, id int, keys []string) error {
	if err := g.wait(ctx); err != nil {
		return err
	}
	return g.Mock.MoveIssuesToSprint(ctx, id, keys)
}

func (g *gated) MoveIssuesToBacklog(ctx context.Context, keys []string) error {
	if err := g.wait(ctx); err != nil {
		return err
	}
	return g.Mock.MoveIssuesToBacklog(ctx, keys)
}

func (g *gated) UpdateIssue(ctx context.Context, b model.Board, key string, u jira.IssueUpdate) error {
	if err := g.wait(ctx); err != nil {
		return err
	}
	return g.Mock.UpdateIssue(ctx, b, key, u)
}

type harness struct {
	e    *Engine
	mock *jira.Mock
	g    *gated
	s    Session
	sub  *Subscriber
}

const site = jira.MockSiteID

func newHarness(t *testing.T) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "jolt.db"))
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub()
	e := NewEngine(st, hub, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.MutationTimeout = 10 * time.Second
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := jira.NewMock(jira.MockOptions{})
	g := &gated{Mock: m, gate: make(chan struct{})}
	h := &harness{e: e, mock: m, g: g, s: Session{SiteID: site, Provider: g}}
	if _, err := e.BoardState(context.Background(), h.s, 1, false); err != nil {
		t.Fatal(err)
	}
	h.sub, _ = hub.Subscribe(site, 1)
	t.Cleanup(func() {
		g.open()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e.Shutdown(ctx)
		st.Close()
	})
	return h
}

// next waits for the named event, skipping others.
func (h *harness) next(t *testing.T, name string, v any) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-h.sub.C:
			if !ok {
				t.Fatalf("subscriber closed waiting for %s", name)
			}
			if ev.Name != name {
				continue
			}
			if err := json.Unmarshal(ev.Data, v); err != nil {
				t.Fatal(err)
			}
			return
		case <-timeout:
			t.Fatalf("timed out waiting for %s", name)
		}
	}
}

func (h *harness) issue(t *testing.T, key string) model.Issue {
	t.Helper()
	iss, err := h.e.Store.GetIssue(context.Background(), site, 1, key)
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

func (h *harness) order(t *testing.T) []string {
	t.Helper()
	o, err := h.e.Store.RankOrder(context.Background(), site, 1)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestHydrateBoardState(t *testing.T) {
	h := newHarness(t)
	st, err := h.e.BoardState(context.Background(), h.s, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Board.Name != "Core Platform" || len(st.Board.Columns) != 4 || len(st.Sprints) != 2 || len(st.Issues) != 24 ||
		len(st.Users) != 7 || len(st.IssueTypes) == 0 || len(st.Priorities) != 5 || st.Sync.Status != "idle" || st.Sync.LastSyncedAt == "" {
		t.Fatalf("state: board=%s cols=%d sprints=%d issues=%d users=%d sync=%+v", st.Board.Name, len(st.Board.Columns), len(st.Sprints), len(st.Issues), len(st.Users), st.Sync)
	}
	for i, iss := range st.Issues {
		if iss.RankIndex != i {
			t.Fatalf("issues must be ordered by dense rankIndex: %d at %d", iss.RankIndex, i)
		}
	}
	b, _ := json.Marshal(st)
	for _, want := range []string{`"estimationField":"customfield_10016"`, `"sprintId":null`, `"storyPoints":null`, `"assignee":null`, `"issueTypes":[`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("state JSON missing %s", want)
		}
	}
}

func TestOptimisticTransitionCommits(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	start := time.Now()
	id, iss, err := h.e.Transition(ctx, h.s, "CORE-143", TransitionRequest{BoardID: 1, TargetStatusID: "3", RankBeforeKey: "CORE-142"})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Fatalf("optimistic apply took %s; it must not wait for Jira", d)
	}
	if !strings.HasPrefix(id, "mut_") || iss.StatusID != "3" || iss.StatusName != "In Progress" || iss.RankIndex != 0 {
		t.Fatalf("optimistic issue: %s %+v", id, iss)
	}
	if got := h.issue(t, "CORE-143"); got.StatusID != "3" {
		t.Fatal("SQLite not updated optimistically")
	}
	if info := h.e.SyncInfo(ctx, site, 1); info.PendingMutations != 1 || info.Status != "syncing" {
		t.Fatalf("pending info: %+v", info)
	}
	if remote, _ := h.mock.Issue("CORE-143"); remote.StatusID != "10000" {
		t.Fatal("Jira must not be written before the gate opens")
	}

	h.g.open()
	var ev mutationCommittedEvent
	h.next(t, "mutation.committed", &ev)
	if ev.MutationID != id || ev.BoardID != 1 || !reflect.DeepEqual(ev.IssueKeys, []string{"CORE-143"}) {
		t.Fatalf("committed event: %+v", ev)
	}
	if remote, _ := h.mock.Issue("CORE-143"); remote.StatusID != "3" {
		t.Fatal("Jira not transitioned")
	}
	var status syncStatusEvent
	h.next(t, "sync.status", &status)
	if status.PendingMutations != 0 || status.Status != "idle" {
		t.Fatalf("status after commit: %+v", status)
	}
	if h.order(t)[0] != "CORE-143" {
		t.Fatal("rank lost after commit reconcile")
	}
	if st, _, _ := h.e.Store.OutboxStatus(ctx, id); st != "committed" {
		t.Fatalf("outbox status %s", st)
	}
}

func TestFailedTransitionRollsBack(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	before := h.issue(t, "CORE-147")
	orderBefore := h.order(t)

	id, iss, err := h.e.Transition(ctx, h.s, "CORE-147", TransitionRequest{BoardID: 1, TargetStatusName: "Done", RankAfterKey: "CORE-165"})
	if err != nil {
		t.Fatal(err)
	}
	if iss.StatusName != "Done" || h.order(t)[len(orderBefore)-1] != "CORE-147" {
		t.Fatal("optimistic move not applied")
	}
	h.g.open()
	var ev mutationFailedEvent
	h.next(t, "mutation.failed", &ev)
	if ev.MutationID != id || !strings.HasPrefix(ev.Error, "Jira rejected transition: Resolution field required") {
		t.Fatalf("failed event: %+v", ev)
	}
	var rolled *model.Issue
	for i := range ev.RollbackIssues {
		if ev.RollbackIssues[i].Key == "CORE-147" {
			rolled = &ev.RollbackIssues[i]
		}
	}
	if rolled == nil || rolled.StatusID != before.StatusID || rolled.RankIndex != before.RankIndex {
		t.Fatalf("rollback issue: %+v", rolled)
	}
	if len(ev.RollbackIssues) < 2 {
		t.Fatal("issues whose rankIndex shifted back must be included in rollbackIssues")
	}
	if got := h.issue(t, "CORE-147"); !model.SameContent(got, before) || got.RankIndex != before.RankIndex {
		t.Fatalf("SQLite not restored:\n%+v\n%+v", got, before)
	}
	if !reflect.DeepEqual(h.order(t), orderBefore) {
		t.Fatal("rank order not restored")
	}
	if st, msg, _ := h.e.Store.OutboxStatus(ctx, id); st != "failed" || msg == "" {
		t.Fatalf("outbox: %s %s", st, msg)
	}
}

func TestFailureCascadesToDependentMutations(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	before := h.issue(t, "CORE-147")
	id1, _, err := h.e.Transition(ctx, h.s, "CORE-147", TransitionRequest{BoardID: 1, TargetStatusID: "10002"})
	if err != nil {
		t.Fatal(err)
	}
	newSummary := "Edited after the doomed move"
	id2, _, err := h.e.Update(ctx, h.s, 1, "CORE-147", jira.IssueUpdate{Summary: &newSummary})
	if err != nil {
		t.Fatal(err)
	}
	other := "Independent edit"
	id3, _, err := h.e.Update(ctx, h.s, 1, "CORE-142", jira.IssueUpdate{Summary: &other})
	if err != nil {
		t.Fatal(err)
	}
	h.g.open()

	failed := map[string]mutationFailedEvent{}
	for len(failed) < 2 {
		var ev mutationFailedEvent
		h.next(t, "mutation.failed", &ev)
		failed[ev.MutationID] = ev
	}
	if !strings.HasPrefix(failed[id2].Error, "Cancelled because an earlier change to CORE-147 failed") {
		t.Fatalf("dependent error: %q", failed[id2].Error)
	}
	if _, ok := failed[id1]; !ok {
		t.Fatal("first mutation should fail")
	}
	var ok mutationCommittedEvent
	h.next(t, "mutation.committed", &ok)
	if ok.MutationID != id3 {
		t.Fatalf("independent mutation should commit, got %s", ok.MutationID)
	}
	if got := h.issue(t, "CORE-147"); got.Summary != before.Summary || got.StatusID != before.StatusID {
		t.Fatalf("CORE-147 not fully unwound: %+v", got)
	}
	if remote, _ := h.mock.Issue("CORE-147"); remote.Summary != before.Summary {
		t.Fatal("cancelled mutation must never reach Jira")
	}
	if remote, _ := h.mock.Issue("CORE-142"); remote.Summary != other {
		t.Fatal("independent update not written")
	}
}

func TestRankRollbackRestoresOrder(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	orderBefore := h.order(t)
	h.mock.FailNext("rank", &jira.APIError{Status: 400, Messages: []string{"Issue is in a closed sprint"}})
	if _, _, err := h.e.Rank(ctx, h.s, "CORE-165", RankRequest{BoardID: 1, RankBeforeKey: orderBefore[0]}); err != nil {
		t.Fatal(err)
	}
	if h.order(t)[0] != "CORE-165" {
		t.Fatal("optimistic rank not applied")
	}
	h.g.open()
	var ev mutationFailedEvent
	h.next(t, "mutation.failed", &ev)
	if ev.Error != "Jira rejected rank change: Issue is in a closed sprint" {
		t.Fatalf("error: %q", ev.Error)
	}
	if !reflect.DeepEqual(h.order(t), orderBefore) {
		t.Fatalf("order not restored:\n%v\n%v", h.order(t), orderBefore)
	}
	if len(ev.RollbackIssues) != len(orderBefore) {
		t.Fatalf("moving the last issue to the top shifts every issue; rollback has %d of %d", len(ev.RollbackIssues), len(orderBefore))
	}
}

func TestUpdateFailureRestoresFields(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	before := h.issue(t, "CORE-142")
	h.mock.FailNext("update", &jira.APIError{Status: 400, Messages: []string{"Field 'customfield_10016' cannot be set."}})
	_, iss, err := h.e.Update(ctx, h.s, 1, "CORE-142", jira.IssueUpdate{StoryPointsSet: true, AssigneeSet: true, Labels: &[]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if iss.StoryPoints != nil || iss.Assignee != nil || len(iss.Labels) != 0 {
		t.Fatalf("optimistic clear: %+v", iss)
	}
	h.g.open()
	var ev mutationFailedEvent
	h.next(t, "mutation.failed", &ev)
	if got := h.issue(t, "CORE-142"); *got.StoryPoints != *before.StoryPoints || got.Assignee.AccountID != before.Assignee.AccountID || len(got.Labels) != 2 {
		t.Fatalf("not restored: %+v", got)
	}
	if ev.RollbackIssues[0].Key != "CORE-142" || *ev.RollbackIssues[0].StoryPoints != 5 {
		t.Fatalf("rollback payload: %+v", ev.RollbackIssues)
	}
}

func TestMoveSprintAndBacklog(t *testing.T) {
	h := newHarness(t)
	h.g.open()
	ctx := context.Background()
	sprint := 251
	_, issues, err := h.e.MoveSprint(ctx, h.s, MoveSprintRequest{BoardID: 1, IssueKeys: []string{"CORE-159", "CORE-160"}, SprintID: &sprint})
	if err != nil || len(issues) != 2 || *issues[0].SprintID != 251 {
		t.Fatalf("move: %+v %v", issues, err)
	}
	var ev mutationCommittedEvent
	h.next(t, "mutation.committed", &ev)
	if remote, _ := h.mock.Issue("CORE-160"); remote.SprintID == nil || *remote.SprintID != 251 {
		t.Fatal("sprint not set in Jira")
	}
	_, issues, err = h.e.MoveSprint(ctx, h.s, MoveSprintRequest{BoardID: 1, IssueKeys: []string{"CORE-160"}})
	if err != nil || issues[0].SprintID != nil {
		t.Fatalf("backlog move: %+v %v", issues, err)
	}
	h.next(t, "mutation.committed", &ev)
	if remote, _ := h.mock.Issue("CORE-160"); remote.SprintID != nil {
		t.Fatal("not moved to backlog in Jira")
	}
	bad := 999
	if _, _, err := h.e.MoveSprint(ctx, h.s, MoveSprintRequest{BoardID: 1, IssueKeys: []string{"CORE-160"}, SprintID: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown sprint: %v", err)
	}
	if _, _, err := h.e.MoveSprint(ctx, h.s, MoveSprintRequest{BoardID: 1, IssueKeys: []string{"NOPE-1"}}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
}

func TestValidation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, _, err := h.e.Transition(ctx, h.s, "CORE-143", TransitionRequest{BoardID: 1, TargetStatusID: "nope"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad status: %v", err)
	}
	if _, _, err := h.e.Rank(ctx, h.s, "CORE-143", RankRequest{BoardID: 1, RankBeforeKey: "NOPE-9"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad rank target: %v", err)
	}
	if _, _, err := h.e.Transition(ctx, h.s, "CORE-143", TransitionRequest{BoardID: 42, TargetStatusID: "3"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unloaded board: %v", err)
	}
	empty := " "
	if _, _, err := h.e.Update(ctx, h.s, 1, "CORE-143", jira.IssueUpdate{Summary: &empty}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty summary: %v", err)
	}
	if info := h.e.SyncInfo(ctx, site, 1); info.PendingMutations != 0 {
		t.Fatal("rejected requests must not leave pending mutations")
	}
}

func TestDeltaSyncBroadcastsExternalChanges(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.mock.Touch("CORE-150", func(i *model.Issue) { i.Summary = "Renamed in Jira by a teammate" })
	if err := h.e.Sync(ctx, h.s, 1, false); err != nil {
		t.Fatal(err)
	}
	var ev boardUpdatedEvent
	h.next(t, "board.updated", &ev)
	found := false
	for _, iss := range ev.Issues {
		found = found || (iss.Key == "CORE-150" && iss.Summary == "Renamed in Jira by a teammate")
	}
	if !found || len(ev.Sprints) != 2 || len(ev.Issues) != 24 {
		t.Fatalf("board.updated: found=%v sprints=%d issues=%d", found, len(ev.Sprints), len(ev.Issues))
	}
	// An issue moved to Done in the backlog leaves the scrum backlog view.
	h.mock.Touch("CORE-159", func(i *model.Issue) { i.StatusID, i.StatusName, i.StatusCategory = "10002", "Done", "done" })
	h.e.Sync(ctx, h.s, 1, false)
	if _, err := h.e.Store.GetIssue(ctx, site, 1, "CORE-159"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("done backlog issue should drop off the board")
	}
}

func TestSyncDeferredWhileMutationsPending(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, _, err := h.e.Transition(ctx, h.s, "CORE-143", TransitionRequest{BoardID: 1, TargetStatusID: "3"}); err != nil {
		t.Fatal(err)
	}
	h.mock.Touch("CORE-150", func(i *model.Issue) { i.Summary = "External edit" })
	if err := h.e.Sync(ctx, h.s, 1, true); err != nil {
		t.Fatal(err)
	}
	if got := h.issue(t, "CORE-143"); got.StatusID != "3" {
		t.Fatal("a sync while a mutation is pending must not clobber optimistic state")
	}
	if got := h.issue(t, "CORE-150"); got.Summary == "External edit" {
		t.Fatal("sync results should be deferred until the queue drains")
	}
	h.g.open()
	var ev boardUpdatedEvent
	h.next(t, "board.updated", &ev)
	if got := h.issue(t, "CORE-150"); got.Summary != "External edit" {
		t.Fatal("deferred sync did not run after the queue drained")
	}
}

func TestCreateIssueBroadcasts(t *testing.T) {
	h := newHarness(t)
	sprint := 241
	iss, err := h.e.CreateIssue(context.Background(), h.s, 1, jira.CreateIssueInput{Summary: "Fix OAuth refresh race", SprintID: &sprint, Labels: []string{"backend"}})
	if err != nil || iss.Key != "CORE-166" || *iss.SprintID != 241 || iss.RankIndex != 24 {
		t.Fatalf("create: %+v %v", iss, err)
	}
	var ev issueEvent
	h.next(t, "issue.created", &ev)
	if ev.Issue.Key != "CORE-166" {
		t.Fatalf("event: %+v", ev)
	}
}

func TestShutdownDrainsQueue(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "jolt.db"))
	defer st.Close()
	e := NewEngine(st, NewHub(), time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m := jira.NewMock(jira.MockOptions{WriteLatency: 30 * time.Millisecond})
	s := Session{SiteID: site, Provider: m}
	ctx := context.Background()
	if _, err := e.BoardState(ctx, s, 1, false); err != nil {
		t.Fatal(err)
	}
	keys := []string{"CORE-159", "CORE-160", "CORE-161"}
	for _, k := range keys {
		if _, _, err := e.Transition(ctx, s, k, TransitionRequest{BoardID: 1, TargetStatusID: "3"}); err != nil {
			t.Fatal(err)
		}
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := e.Shutdown(sctx); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if iss, _ := m.Issue(k); iss.StatusID != "3" {
			t.Fatalf("%s not written before shutdown completed", k)
		}
	}
	if _, _, err := e.Transition(ctx, s, "CORE-162", TransitionRequest{BoardID: 1, TargetStatusID: "3"}); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("new mutations after shutdown: %v", err)
	}
}

func TestHubDropsSlowSubscriber(t *testing.T) {
	h := NewHub()
	h.buffer = 2
	slow, _ := h.Subscribe("s", 1)
	fast, unsub := h.Subscribe("s", 1)
	other, _ := h.Subscribe("s", 2)
	for i := range 3 {
		h.Publish("s", 1, "x", i)
		<-fast.C
	}
	if _, ok := <-slow.C; !ok {
		t.Fatal("expected buffered events first")
	}
	<-slow.C
	if _, ok := <-slow.C; ok {
		t.Fatal("slow subscriber should be disconnected")
	}
	if h.Count("s", 1) != 1 || len(other.C) != 0 {
		t.Fatal("topic isolation / count")
	}
	unsub()
	unsub()
	h.Close()
	if _, ok := <-other.C; ok {
		t.Fatal("close must disconnect everyone")
	}
}
