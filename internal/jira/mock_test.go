package jira

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

func TestMockSeedShape(t *testing.T) {
	m := NewMock(MockOptions{})
	ctx := context.Background()
	boards, _ := m.ListBoards(ctx)
	if len(boards) != 2 || boards[0].Name != "Core Platform" || boards[1].Type != "kanban" {
		t.Fatalf("boards: %+v", boards)
	}
	core, _ := m.GetBoard(ctx, 1)
	sprints, _ := m.ListSprints(ctx, core)
	if len(sprints) != 2 || sprints[0].State != "active" || sprints[1].State != "future" {
		t.Fatalf("sprints: %+v", sprints)
	}
	if core.CostEstimateField != mockCostField {
		t.Fatalf("core cost field: %q", core.CostEstimateField)
	}
	issues, _ := m.ListBoardIssues(ctx, core, sprints)
	inSprint, backlog, costed := 0, 0, 0
	for i, iss := range issues {
		if iss.CostEstimate != nil {
			costed++
		}
		if i > 0 && issues[i-1].Rank >= iss.Rank {
			t.Fatal("issues not in rank order")
		}
		if iss.SprintID != nil {
			inSprint++
		} else {
			backlog++
		}
	}
	if len(issues) < 20 || backlog < 5 || inSprint < 12 || costed < 10 {
		t.Fatalf("core issues=%d backlog=%d sprint=%d costed=%d", len(issues), backlog, inSprint, costed)
	}
	infra, _ := m.GetBoard(ctx, 2)
	if ii, _ := m.ListBoardIssues(ctx, infra, nil); len(ii) < 8 {
		t.Fatalf("infra issues: %d", len(ii))
	}
}

func transitionTo(t *testing.T, m *Mock, key, statusID string) error {
	t.Helper()
	ts, err := m.GetTransitions(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := FindTransition(ts, statusID, "")
	if !ok {
		t.Fatalf("no transition to %s", statusID)
	}
	return m.TransitionIssue(context.Background(), key, tr.ID)
}

func TestMockNeedsResolutionWorkflow(t *testing.T) {
	m := NewMock(MockOptions{})
	err := transitionTo(t, m, "CORE-147", "10002")
	if err == nil || !strings.Contains(err.Error(), "Resolution field required") || StatusCode(err) != 400 {
		t.Fatalf("direct to Done must be rejected: %v", err)
	}
	if iss, _ := m.Issue("CORE-147"); iss.StatusID != "3" {
		t.Fatal("rejected transition must not change status")
	}
	if err := transitionTo(t, m, "CORE-147", "10001"); err != nil {
		t.Fatal(err)
	}
	if err := transitionTo(t, m, "CORE-147", "10002"); err != nil {
		t.Fatalf("via In Review should pass: %v", err)
	}
	if err := transitionTo(t, m, "CORE-142", "10002"); err != nil {
		t.Fatalf("normal tickets move freely: %v", err)
	}
}

func TestMockRankAndDelta(t *testing.T) {
	m := NewMock(MockOptions{})
	ctx := context.Background()
	core, _ := m.GetBoard(ctx, 1)
	since := time.Now()
	if err := m.RankIssues(ctx, core, []string{"CORE-165", "CORE-164"}, "CORE-142", ""); err != nil {
		t.Fatal(err)
	}
	sprints, _ := m.ListSprints(ctx, core)
	issues, _ := m.ListBoardIssues(ctx, core, sprints)
	if issues[0].Key != "CORE-165" || issues[1].Key != "CORE-164" || issues[2].Key != "CORE-142" {
		t.Fatalf("rank order: %s %s %s", issues[0].Key, issues[1].Key, issues[2].Key)
	}
	updated, _ := m.ListUpdatedIssues(ctx, core, since)
	if len(updated) != 2 {
		t.Fatalf("delta should contain the two ranked issues, got %d", len(updated))
	}
	for range 40 {
		if err := m.RankIssues(ctx, core, []string{"CORE-150"}, "CORE-165", ""); err != nil {
			t.Fatal(err)
		}
		if err := m.RankIssues(ctx, core, []string{"CORE-151"}, "CORE-150", ""); err != nil {
			t.Fatal(err)
		}
	}
	issues, _ = m.ListBoardIssues(ctx, core, sprints)
	if issues[0].Key != "CORE-151" || issues[1].Key != "CORE-150" {
		t.Fatalf("repeated top ranking (rebalance): %s %s", issues[0].Key, issues[1].Key)
	}
}

func TestMockCreateUpdateComment(t *testing.T) {
	m := NewMock(MockOptions{})
	ctx := context.Background()
	core, _ := m.GetBoard(ctx, 1)
	iss, err := m.CreateIssue(ctx, core, CreateIssueInput{Summary: "New", IssueType: "Bug", SprintID: model.IntPtr(sprint24), StoryPoints: model.FloatPtr(2), CostEstimate: model.FloatPtr(45)})
	if err != nil || iss.Key != "CORE-166" || *iss.SprintID != sprint24 || iss.StatusName != "To Do" || *iss.CostEstimate != 45 {
		t.Fatalf("create: %+v %v", iss, err)
	}
	acc := "demo-sam"
	if err := m.UpdateIssue(ctx, core, "CORE-166", IssueUpdate{AssigneeSet: true, AssigneeAccountID: &acc}); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Issue("CORE-166"); got.Assignee.DisplayName != "Sam Taylor" || *got.CostEstimate != 45 {
		t.Fatalf("assignee update must keep cost: %+v", got)
	}
	if err := m.UpdateIssue(ctx, core, "CORE-166", IssueUpdate{CostEstimateSet: true, CostEstimate: model.FloatPtr(1250.5)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Issue("CORE-166"); *got.CostEstimate != 1250.5 {
		t.Fatalf("cost update: %v", got.CostEstimate)
	}
	if err := m.UpdateIssue(ctx, core, "CORE-166", IssueUpdate{CostEstimateSet: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Issue("CORE-166"); got.CostEstimate != nil {
		t.Fatalf("cost clear: %v", *got.CostEstimate)
	}
	bad := "nobody"
	if err := m.UpdateIssue(ctx, core, "CORE-166", IssueUpdate{AssigneeSet: true, AssigneeAccountID: &bad}); StatusCode(err) != 400 {
		t.Fatalf("unknown assignee: %v", err)
	}
	c, err := m.AddComment(ctx, "CORE-166", "Deploying **now**")
	if err != nil || c.BodyMD != "Deploying **now**" || c.Author.AccountID != MockUser.AccountID {
		t.Fatalf("comment: %+v %v", c, err)
	}
	cs, _ := m.ListComments(ctx, "CORE-166")
	if len(cs) != 1 {
		t.Fatal("comment not listed")
	}
}
