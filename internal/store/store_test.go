package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "jolt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

const site = "site-1"

func issue(key string, rank string, sprint *int) model.Issue {
	return model.Issue{ID: "id-" + key, Key: key, BoardID: 7, Summary: "Summary " + key, StatusID: "1", StatusName: "To Do",
		StatusCategory: "new", Rank: rank, SprintID: sprint}
}

func keys(issues []model.Issue) []string {
	out := []string{}
	for _, i := range issues {
		out = append(out, i.Key)
	}
	return out
}

func seedBoard(t *testing.T, s *Store, ks ...string) {
	t.Helper()
	var issues []model.Issue
	for i, k := range ks {
		issues = append(issues, issue(k, "0|"+string(rune('a'+i)), nil))
	}
	if err := s.InTx(context.Background(), func(q *Q) error { return q.ReplaceBoardIssues(context.Background(), site, 7, issues) }); err != nil {
		t.Fatal(err)
	}
}

func order(t *testing.T, s *Store) []string {
	t.Helper()
	got, err := s.RankOrder(context.Background(), site, 7)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPragmas(t *testing.T) {
	s := openTest(t)
	var mode string
	var timeout, fk int
	s.db.QueryRow("PRAGMA journal_mode").Scan(&mode)
	s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout)
	s.db.QueryRow("PRAGMA foreign_keys").Scan(&fk)
	if mode != "wal" || timeout != 5000 || fk != 1 {
		t.Fatalf("pragmas: journal=%s busy=%d fk=%d", mode, timeout, fk)
	}
}

func TestSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	exp := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	user := &model.User{AccountID: "a1", DisplayName: "Ada"}
	sess := Session{ID: "s1", User: user, Sites: []model.Site{{ID: "c1", Name: "One"}, {ID: "c2", Name: "Two"}}, ActiveSiteID: "c1",
		AccessToken: "at", RefreshToken: "rt", TokenExpiresAt: exp}
	if err := s.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.User.DisplayName != "Ada" || len(got.Sites) != 2 || !got.TokenExpiresAt.Equal(exp) || got.IsDemo {
		t.Fatalf("session round trip: %+v", got)
	}
	if site, ok := got.ActiveSite(); !ok || site.Name != "One" {
		t.Fatal("active site")
	}
	if err := s.UpdateSessionTokens(ctx, "s1", "at2", "rt2", exp.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetActiveSite(ctx, "s1", "c2"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSession(ctx, "s1")
	if got.AccessToken != "at2" || got.RefreshToken != "rt2" || got.ActiveSiteID != "c2" {
		t.Fatalf("update: %+v", got)
	}
	if err := s.UpdateSessionTokens(ctx, "missing", "a", "b", exp); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.DeleteSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, "s1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
}

func TestIssueJSONNullability(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	full := issue("A-1", "0|a", model.IntPtr(5))
	full.StoryPoints = model.FloatPtr(3)
	full.CostEstimate = model.FloatPtr(70.5)
	full.Assignee = &model.User{AccountID: "u1", DisplayName: "U"}
	full.Labels = []string{"x"}
	bare := issue("A-2", "0|b", nil)
	s.InTx(ctx, func(q *Q) error { return q.ReplaceBoardIssues(ctx, site, 7, []model.Issue{full, bare}) })

	got, err := s.ListIssues(ctx, site, 7)
	if err != nil {
		t.Fatal(err)
	}
	if *got[0].SprintID != 5 || *got[0].StoryPoints != 3 || *got[0].CostEstimate != 70.5 || got[0].Assignee.AccountID != "u1" || got[0].RankIndex != 0 {
		t.Fatalf("full issue: %+v", got[0])
	}
	b, _ := json.Marshal(got[1])
	for _, want := range []string{`"sprintId":null`, `"storyPoints":null`, `"costEstimate":null`, `"assignee":null`, `"reporter":null`, `"labels":[]`, `"rankIndex":1`, `"boardId":7`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("bare issue JSON missing %s: %s", want, b)
		}
	}
	if _, err := s.GetIssue(ctx, site, 7, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing issue should be ErrNotFound")
	}
	if f, err := s.FindIssue(ctx, site, "A-2"); err != nil || f.Key != "A-2" {
		t.Fatalf("FindIssue: %v", err)
	}
}

func TestRankIssues(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name          string
		keys          []string
		before, after string
		want          []string
	}{
		{"before first", []string{"E"}, "A", "", []string{"E", "A", "B", "C", "D"}},
		{"after last", []string{"A"}, "", "E", []string{"B", "C", "D", "E", "A"}},
		{"before middle", []string{"E"}, "C", "", []string{"A", "B", "E", "C", "D"}},
		{"after middle moving down", []string{"A"}, "", "C", []string{"B", "C", "A", "D", "E"}},
		{"multi keep given order", []string{"E", "B"}, "", "C", []string{"A", "C", "E", "B", "D"}},
		{"no target is a no-op", []string{"C"}, "", "", []string{"A", "B", "C", "D", "E"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			seedBoard(t, s, "A", "B", "C", "D", "E")
			var changed []string
			err := s.InTx(ctx, func(q *Q) error {
				var err error
				changed, err = q.RankIssues(ctx, site, 7, tc.keys, tc.before, tc.after)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := order(t, s); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
			issues, _ := s.ListIssues(ctx, site, 7)
			for i, iss := range issues {
				if iss.RankIndex != i {
					t.Fatalf("rank indexes not dense: %v", issues)
				}
			}
			for _, k := range changed {
				if !contains(tc.want, k) {
					t.Fatalf("unexpected changed key %s", k)
				}
			}
		})
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestRankErrors(t *testing.T) {
	s := openTest(t)
	seedBoard(t, s, "A", "B")
	ctx := context.Background()
	err := s.InTx(ctx, func(q *Q) error { _, err := q.RankIssues(ctx, site, 7, []string{"A"}, "Z", ""); return err })
	if !errors.Is(err, ErrBadRankTarget) {
		t.Fatalf("unknown target: %v", err)
	}
	err = s.InTx(ctx, func(q *Q) error { _, err := q.RankIssues(ctx, site, 7, []string{"A"}, "A", ""); return err })
	if !errors.Is(err, ErrBadRankTarget) {
		t.Fatalf("self target: %v", err)
	}
	err = s.InTx(ctx, func(q *Q) error { _, err := q.RankIssues(ctx, site, 7, []string{"Q"}, "A", ""); return err })
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
	if got := order(t, s); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("failed rank must not change order: %v", got)
	}
}

func TestPredecessorsAndPlaceAfterRestoreOrder(t *testing.T) {
	s := openTest(t)
	seedBoard(t, s, "A", "B", "C", "D", "E")
	ctx := context.Background()
	moved := []string{"B", "D"}
	var preds map[string]string
	var predOrder []string
	s.InTx(ctx, func(q *Q) error {
		var err error
		preds, predOrder, err = q.Predecessors(ctx, site, 7, moved)
		if err != nil {
			return err
		}
		_, err = q.RankIssues(ctx, site, 7, moved, "", "E")
		return err
	})
	if got := order(t, s); !reflect.DeepEqual(got, []string{"A", "C", "E", "B", "D"}) {
		t.Fatalf("after move: %v", got)
	}
	s.InTx(ctx, func(q *Q) error {
		for _, k := range predOrder {
			if _, err := q.PlaceAfter(ctx, site, 7, k, preds[k]); err != nil {
				return err
			}
		}
		return nil
	})
	if got := order(t, s); !reflect.DeepEqual(got, []string{"A", "B", "C", "D", "E"}) {
		t.Fatalf("restore: %v", got)
	}
	s.InTx(ctx, func(q *Q) error { _, err := q.PlaceAfter(ctx, site, 7, "C", ""); return err })
	if got := order(t, s); got[0] != "C" {
		t.Fatalf("place at front: %v", got)
	}
}

func TestUpsertIssuesResortsOnRankChange(t *testing.T) {
	s := openTest(t)
	seedBoard(t, s, "A", "B", "C")
	ctx := context.Background()
	var changed bool
	s.InTx(ctx, func(q *Q) error {
		var err error
		same, _ := q.GetIssue(ctx, site, 7, "A")
		changed, err = q.UpsertIssues(ctx, site, 7, []model.Issue{same})
		return err
	})
	if changed {
		t.Fatal("identical upsert must report no change")
	}
	moved := issue("A", "0|z", nil)
	newIss := issue("N", "0|b5", nil)
	s.InTx(ctx, func(q *Q) error {
		var err error
		changed, err = q.UpsertIssues(ctx, site, 7, []model.Issue{moved, newIss})
		return err
	})
	if !changed {
		t.Fatal("expected change")
	}
	if got := order(t, s); !reflect.DeepEqual(got, []string{"B", "N", "C", "A"}) {
		t.Fatalf("resorted order = %v", got)
	}
}

func TestSaveIssueKeepsRankAndAppendsNew(t *testing.T) {
	s := openTest(t)
	seedBoard(t, s, "A", "B")
	ctx := context.Background()
	a, _ := s.GetIssue(ctx, site, 7, "A")
	a.Summary = "changed"
	a.SprintID = model.IntPtr(9)
	s.InTx(ctx, func(q *Q) error {
		if err := q.SaveIssue(ctx, site, a); err != nil {
			return err
		}
		return q.SaveIssue(ctx, site, issue("Z", "", nil))
	})
	got, _ := s.ListIssues(ctx, site, 7)
	if keys(got)[0] != "A" || got[0].Summary != "changed" || *got[0].SprintID != 9 || keys(got)[2] != "Z" || got[2].RankIndex != 2 {
		t.Fatalf("save: %+v", got)
	}
}

func TestBoardsSprintsUsersTransitions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, _, err := s.GetBoard(ctx, site, 7); !errors.Is(err, ErrNotFound) {
		t.Fatal("unconfigured board must be ErrNotFound")
	}
	if err := s.ReplaceBoardList(ctx, site, []model.BoardSummary{{ID: 7, Name: "Seven", Type: "scrum"}, {ID: 8, Name: "Eight"}}); err != nil {
		t.Fatal(err)
	}
	boards, fetched, err := s.ListBoards(ctx, site)
	if err != nil || len(boards) != 2 || fetched.IsZero() {
		t.Fatalf("boards: %v %v %v", boards, fetched, err)
	}
	if _, _, err := s.GetBoard(ctx, site, 7); !errors.Is(err, ErrNotFound) {
		t.Fatal("listed board without config must be ErrNotFound")
	}
	board := model.Board{BoardSummary: model.BoardSummary{ID: 7, Name: "Seven", Type: "scrum"}, EstimationField: "cf_1", CostEstimateField: "cf_cost", FilterID: 99,
		Columns: []model.Column{{ID: "col-0", Name: "To Do", Statuses: []model.Status{{ID: "1", Name: "To Do", Category: "new"}}}}}
	s.InTx(ctx, func(q *Q) error {
		if err := q.SaveBoardConfig(ctx, site, board, BoardMeta{IssueTypes: []string{"Bug"}, Priorities: []string{"High"}}); err != nil {
			return err
		}
		if err := q.ReplaceSprints(ctx, site, 7, []model.Sprint{{ID: 2, BoardID: 7, Name: "S2", State: "active"}, {ID: 1, BoardID: 7, Name: "S1", State: "future"}}); err != nil {
			return err
		}
		return q.ReplaceUsers(ctx, site, 7, []model.User{{AccountID: "u1", DisplayName: "One"}})
	})
	got, meta, err := s.GetBoard(ctx, site, 7)
	if err != nil || got.FilterID != 99 || got.EstimationField != "cf_1" || got.CostEstimateField != "cf_cost" || len(got.Columns) != 1 || meta.IssueTypes[0] != "Bug" {
		t.Fatalf("board config: %+v %+v %v", got, meta, err)
	}
	sprints, _ := s.ListSprints(ctx, site, 7)
	if sprints[0].ID != 2 {
		t.Fatalf("sprint order: %+v", sprints)
	}
	if _, err := s.GetSprint(ctx, site, 7, 3); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown sprint")
	}
	if u, err := s.GetUser(ctx, site, 7, "u1"); err != nil || u.DisplayName != "One" {
		t.Fatal("user")
	}
	ts := []model.Transition{{ID: "11", Name: "Go", ToStatusID: "2"}}
	s.PutTransitions(ctx, site, "A-1", "1", ts)
	if got, ok, _ := s.CachedTransitions(ctx, site, "A-1", "1", time.Minute); !ok || got[0].ID != "11" {
		t.Fatal("transition cache hit")
	}
	if _, ok, _ := s.CachedTransitions(ctx, site, "A-1", "2", time.Minute); ok {
		t.Fatal("status change must miss the cache")
	}
	s.InvalidateTransitions(ctx, site, []string{"A-1"})
	if _, ok, _ := s.CachedTransitions(ctx, site, "A-1", "1", time.Minute); ok {
		t.Fatal("invalidated")
	}
}

func TestOutboxAbandon(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	s.InTx(ctx, func(q *Q) error {
		if err := q.PutSyncState(ctx, site, 7, SyncState{Status: "idle", LastSyncedAt: time.Now(), LastFullSyncAt: time.Now()}); err != nil {
			return err
		}
		if err := q.InsertOutbox(ctx, OutboxEntry{ID: "m1", SiteID: site, BoardID: 7, Kind: "rank", IssueKeys: []string{"A"}, Payload: map[string]string{"x": "y"}}); err != nil {
			return err
		}
		return q.InsertOutbox(ctx, OutboxEntry{ID: "m2", SiteID: site, BoardID: 7, Kind: "rank"})
	})
	s.SetOutboxStatus(ctx, "m2", "committed", "")
	refs, err := s.AbandonPendingOutbox(ctx)
	if err != nil || len(refs) != 1 || refs[0] != (BoardRef{site, 7}) {
		t.Fatalf("refs %v err %v", refs, err)
	}
	if st, _, _ := s.OutboxStatus(ctx, "m1"); st != "failed" {
		t.Fatalf("m1 status %s", st)
	}
	if st, _, _ := s.OutboxStatus(ctx, "m2"); st != "committed" {
		t.Fatalf("m2 status %s", st)
	}
	if ss, _ := s.GetSyncState(ctx, site, 7); !ss.LastFullSyncAt.IsZero() {
		t.Fatal("abandoned board must be marked for full resync")
	}
}

func TestReorder(t *testing.T) {
	got, err := Reorder([]string{"A", "B", "C"}, []string{"C"}, "A", "")
	if err != nil || !reflect.DeepEqual(got, []string{"C", "A", "B"}) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestOpenAddsCostColumnsToExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.NewReplacer("\tcost_estimate_field TEXT NOT NULL DEFAULT '',\n", "", "\tcost_estimate REAL,\n", "").Replace(schema)
	if legacy == schema {
		t.Fatal("legacy schema still has cost columns")
	}
	data, _ := json.Marshal(issue("A-1", "0|a", nil))
	for _, stmt := range []string{
		legacy,
		`INSERT INTO boards (site_id, id, name, estimation_field, columns_json) VALUES ('site-1', 7, 'Seven', 'cf_1', '[]')`,
		`INSERT INTO issues (site_id, board_id, key, id, data) VALUES ('site-1', 7, 'A-1', 'id-A-1', '` + string(data) + `')`,
	} {
		if _, err := old.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	for range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		b, _, err := s.GetBoard(ctx, site, 7)
		if err != nil || b.EstimationField != "cf_1" || b.CostEstimateField != "" {
			t.Fatalf("migrated board: %+v %v", b, err)
		}
		iss, err := s.GetIssue(ctx, site, 7, "A-1")
		if err != nil || iss.Summary != "Summary A-1" || iss.CostEstimate != nil {
			t.Fatalf("migrated issue: %+v %v", iss, err)
		}
		iss.CostEstimate = model.FloatPtr(25)
		if err := s.InTx(ctx, func(q *Q) error { return q.SaveIssue(ctx, site, iss) }); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetIssue(ctx, site, 7, "A-1"); got.CostEstimate == nil || *got.CostEstimate != 25 {
			t.Fatalf("cost after migration: %+v", got.CostEstimate)
		}
		iss.CostEstimate = nil
		s.InTx(ctx, func(q *Q) error { return q.SaveIssue(ctx, site, iss) })
		s.Close()
	}
}
