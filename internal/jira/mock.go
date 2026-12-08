package jira

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

const (
	MockSiteID  = "demo-site"
	mockSiteURL = "https://jolt-demo.atlassian.net"
	mockSPField = "customfield_10016"
	// mockCostField is the demo boards' cost estimate field.
	mockCostField = "customfield_cost"
	rankGap       = int64(1 << 20)
	rankBase      = int64(1 << 32)
)

// MockSite describes the demo Jira site.
var MockSite = model.Site{ID: MockSiteID, Name: "Jolt Demo", URL: mockSiteURL}

// MockUser is the signed-in demo user.
var MockUser = model.User{AccountID: "demo-alex", DisplayName: "Alex Rivera", Email: "alex@jolt.dev"}

type MockOptions struct {
	// WriteLatency simulates Jira's write round trip (0 in unit tests).
	WriteLatency time.Duration
	// ReadLatency simulates Jira's read round trip.
	ReadLatency time.Duration
	// ActivityInterval makes simulated teammates edit issues (0 disables).
	ActivityInterval time.Duration
}

// Mock is a thread-safe in-memory Jira backend for demo mode and tests.
type Mock struct {
	opts MockOptions

	mu          sync.Mutex
	boards      []model.Board
	sprints     map[int][]model.Sprint
	issues      map[string]*model.Issue
	ranks       map[string]int64
	updated     map[string]time.Time
	comments    map[string][]model.Comment
	users       []model.User
	nextID      int
	nextComment int
	keySeq      map[string]int
	failNext    map[string]error
	calls       []string

	stopOnce sync.Once
	stop     chan struct{}
}

var (
	stToDo      = model.Status{ID: "10000", Name: "To Do", Category: "new"}
	stProgress  = model.Status{ID: "3", Name: "In Progress", Category: "indeterminate"}
	stReview    = model.Status{ID: "10001", Name: "In Review", Category: "indeterminate"}
	stDone      = model.Status{ID: "10002", Name: "Done", Category: "done"}
	stTriage    = model.Status{ID: "10003", Name: "Triage", Category: "new"}
	stVerifying = model.Status{ID: "10004", Name: "Verifying", Category: "indeterminate"}

	transitionIDs   = map[string]string{"10000": "11", "3": "21", "10001": "31", "10002": "41", "10003": "51", "10004": "61"}
	transitionNames = map[string]string{"10000": "Back to To Do", "3": "Start Progress", "10001": "Request Review", "10002": "Done",
		"10003": "Send to Triage", "10004": "Verify"}
)

// NewMock builds the demo backend with two boards of realistic issues.
func NewMock(opts MockOptions) *Mock {
	m := &Mock{
		opts:     opts,
		sprints:  map[int][]model.Sprint{},
		issues:   map[string]*model.Issue{},
		ranks:    map[string]int64{},
		updated:  map[string]time.Time{},
		comments: map[string][]model.Comment{},
		keySeq:   map[string]int{},
		failNext: map[string]error{},
		nextID:   10500,
		stop:     make(chan struct{}),
	}
	m.seed(time.Now().UTC())
	if opts.ActivityInterval > 0 {
		go m.simulate()
	}
	return m
}

// Close stops simulated teammate activity.
func (m *Mock) Close() { m.stopOnce.Do(func() { close(m.stop) }) }

// FailNext makes the next call of op ("transition", "rank", "moveSprint",
// "moveBacklog", "update", "create", "comment") fail with err.
func (m *Mock) FailNext(op string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failNext[op] = err
}

// Calls returns the write operations performed so far.
func (m *Mock) Calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.calls)
}

// Issue returns a copy of the mock's authoritative issue.
func (m *Mock) Issue(key string) (model.Issue, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	iss, ok := m.issues[key]
	if !ok {
		return model.Issue{}, false
	}
	return m.snapshot(iss), true
}

// Touch marks issues as changed externally (as a teammate edit would).
func (m *Mock) Touch(key string, fn func(*model.Issue)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if iss, ok := m.issues[key]; ok {
		fn(iss)
		m.bump(key)
	}
}

func (m *Mock) SiteURL() string { return mockSiteURL }

func (m *Mock) wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *Mock) read(ctx context.Context) error  { return m.wait(ctx, m.opts.ReadLatency) }
func (m *Mock) write(ctx context.Context) error { return m.wait(ctx, m.opts.WriteLatency) }

// takeFailure must be called with mu held.
func (m *Mock) takeFailure(op string) error {
	m.calls = append(m.calls, op)
	if err, ok := m.failNext[op]; ok {
		delete(m.failNext, op)
		return err
	}
	return nil
}

func (m *Mock) bump(key string) {
	now := time.Now().UTC()
	m.updated[key] = now
	m.issues[key].UpdatedAt = now.Format(time.RFC3339)
}

func (m *Mock) snapshot(iss *model.Issue) model.Issue {
	c := iss.Clone()
	c.Rank = fmt.Sprintf("0|%012d:", m.ranks[iss.Key])
	return c
}

func (m *Mock) board(id int) (model.Board, error) {
	for _, b := range m.boards {
		if b.ID == id {
			return b, nil
		}
	}
	return model.Board{}, &APIError{Status: 404, Messages: []string{fmt.Sprintf("Board %d does not exist or you do not have permission to see it.", id)}}
}

func projectOf(key string) string {
	p, _, _ := strings.Cut(key, "-")
	return p
}

func (m *Mock) boardFor(key string) (model.Board, bool) {
	for _, b := range m.boards {
		if b.ProjectKey == projectOf(key) {
			return b, true
		}
	}
	return model.Board{}, false
}

func (m *Mock) ListBoards(ctx context.Context) ([]model.BoardSummary, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.BoardSummary, 0, len(m.boards))
	for _, b := range m.boards {
		out = append(out, b.BoardSummary)
	}
	return out, nil
}

func (m *Mock) GetBoard(ctx context.Context, boardID int) (model.Board, error) {
	if err := m.read(ctx); err != nil {
		return model.Board{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.board(boardID)
}

func (m *Mock) BoardMeta(ctx context.Context, board model.Board) (BoardMeta, error) {
	return BoardMeta{
		IssueTypes: []string{"Story", "Bug", "Task", "Sub-task"},
		Priorities: []string{"Highest", "High", "Medium", "Low", "Lowest"},
	}, m.read(ctx)
}

func (m *Mock) ListSprints(ctx context.Context, board model.Board) ([]model.Sprint, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.sprints[board.ID]), nil
}

func (m *Mock) boardIssues(board model.Board, include func(*model.Issue) bool) []model.Issue {
	var out []model.Issue
	for _, iss := range m.issues {
		if projectOf(iss.Key) != board.ProjectKey || !include(iss) {
			continue
		}
		c := m.snapshot(iss)
		c.BoardID = board.ID
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b model.Issue) int { return strings.Compare(a.Rank, b.Rank) })
	if out == nil {
		out = []model.Issue{}
	}
	return out
}

func (m *Mock) lastStatus(board model.Board) string {
	if len(board.Columns) == 0 || len(board.Columns[len(board.Columns)-1].Statuses) == 0 {
		return ""
	}
	return board.Columns[len(board.Columns)-1].Statuses[0].ID
}

func (m *Mock) ListBoardIssues(ctx context.Context, board model.Board, sprints []model.Sprint) ([]model.Issue, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	done := m.lastStatus(board)
	return m.boardIssues(board, func(iss *model.Issue) bool {
		if board.Type != "scrum" {
			return true
		}
		return iss.SprintID != nil || iss.StatusID != done
	}), nil
}

func (m *Mock) ListUpdatedIssues(ctx context.Context, board model.Board, since time.Time) ([]model.Issue, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.boardIssues(board, func(iss *model.Issue) bool { return !m.updated[iss.Key].Before(since) }), nil
}

func (m *Mock) GetIssues(ctx context.Context, board model.Board, keys []string) ([]model.Issue, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Issue{}
	for _, k := range keys {
		if iss, ok := m.issues[k]; ok {
			c := m.snapshot(iss)
			c.BoardID = board.ID
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *Mock) ListAssignableUsers(ctx context.Context, board model.Board) ([]model.User, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.users), nil
}

func (m *Mock) issue(key string) (*model.Issue, error) {
	iss, ok := m.issues[key]
	if !ok {
		return nil, &APIError{Status: 404, Messages: []string{fmt.Sprintf("Issue %s does not exist or you do not have permission to see it.", key)}}
	}
	return iss, nil
}

func (m *Mock) GetTransitions(ctx context.Context, key string) ([]model.Transition, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	iss, err := m.issue(key)
	if err != nil {
		return nil, err
	}
	board, _ := m.boardFor(key)
	out := []model.Transition{}
	for _, col := range board.Columns {
		for _, s := range col.Statuses {
			if s.ID == iss.StatusID {
				continue
			}
			out = append(out, model.Transition{ID: transitionIDs[s.ID], Name: transitionNames[s.ID], ToStatusID: s.ID, ToStatusName: s.Name, ToStatusCategory: s.Category})
		}
	}
	return out, nil
}

func (m *Mock) TransitionIssue(ctx context.Context, key, transitionID string) error {
	if err := m.write(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("transition"); err != nil {
		return err
	}
	iss, err := m.issue(key)
	if err != nil {
		return err
	}
	board, _ := m.boardFor(key)
	var target model.Status
	for _, col := range board.Columns {
		for _, s := range col.Statuses {
			if transitionIDs[s.ID] == transitionID && s.ID != iss.StatusID {
				target = s
			}
		}
	}
	if target.ID == "" {
		return &APIError{Status: 400, Messages: []string{fmt.Sprintf("Transition id '%s' is not valid for this issue.", transitionID)}}
	}
	// Workflow validator used to demo rollbacks: needs-resolution issues must
	// pass through the review column before Done.
	if target.Category == "done" && slices.Contains(iss.Labels, "needs-resolution") && len(board.Columns) >= 2 {
		review := board.Columns[len(board.Columns)-2]
		if !slices.ContainsFunc(review.Statuses, func(s model.Status) bool { return s.ID == iss.StatusID }) {
			return &APIError{Status: 400, Messages: []string{fmt.Sprintf(
				"Resolution field required: %s is labeled needs-resolution and must pass through %s before %s", key, review.Name, target.Name)}}
		}
	}
	iss.StatusID, iss.StatusName, iss.StatusCategory = target.ID, target.Name, target.Category
	m.bump(key)
	return nil
}

func (m *Mock) RankIssues(ctx context.Context, board model.Board, keys []string, beforeKey, afterKey string) error {
	if beforeKey == "" && afterKey == "" {
		return nil
	}
	if err := m.write(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("rank"); err != nil {
		return err
	}
	moving := map[string]bool{}
	for _, k := range keys {
		if _, err := m.issue(k); err != nil {
			return err
		}
		moving[k] = true
	}
	target := beforeKey
	if target == "" {
		target = afterKey
	}
	if _, err := m.issue(target); err != nil || moving[target] {
		return &APIError{Status: 400, Messages: []string{fmt.Sprintf("Cannot rank relative to %s.", target)}}
	}
	var order []string
	for k := range m.issues {
		if !moving[k] {
			order = append(order, k)
		}
	}
	slices.SortFunc(order, func(a, b string) int { return cmp.Compare(m.ranks[a], m.ranks[b]) })
	if !m.placeRanks(order, keys, target, beforeKey != "") {
		m.rebalance(order)
		m.placeRanks(order, keys, target, beforeKey != "")
	}
	return nil
}

// placeRanks spaces keys evenly between target and its neighbor, reporting
// false when there is no room left (the caller rebalances and retries).
func (m *Mock) placeRanks(order, keys []string, target string, before bool) bool {
	pos := slices.Index(order, target)
	var lo, hi int64
	if before {
		hi = m.ranks[target]
		lo = 0
		if pos > 0 {
			lo = m.ranks[order[pos-1]]
		}
	} else {
		lo = m.ranks[target]
		hi = lo + rankGap*int64(len(keys)+1)
		if pos+1 < len(order) {
			hi = m.ranks[order[pos+1]]
		}
	}
	step := (hi - lo) / int64(len(keys)+1)
	if step < 1 {
		return false
	}
	for i, k := range keys {
		m.ranks[k] = lo + step*int64(i+1)
		m.bump(k)
	}
	return true
}

func (m *Mock) rebalance(order []string) {
	for i, k := range order {
		m.ranks[k] = rankBase + rankGap*int64(i)
		m.bump(k)
	}
}

func (m *Mock) MoveIssuesToSprint(ctx context.Context, sprintID int, keys []string) error {
	if err := m.write(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("moveSprint"); err != nil {
		return err
	}
	found := false
	for _, sps := range m.sprints {
		for _, sp := range sps {
			found = found || sp.ID == sprintID
		}
	}
	if !found {
		return &APIError{Status: 400, Messages: []string{fmt.Sprintf("Sprint %d does not exist or is closed.", sprintID)}}
	}
	for _, k := range keys {
		iss, err := m.issue(k)
		if err != nil {
			return err
		}
		iss.SprintID = model.IntPtr(sprintID)
		m.bump(k)
	}
	return nil
}

func (m *Mock) MoveIssuesToBacklog(ctx context.Context, keys []string) error {
	if err := m.write(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("moveBacklog"); err != nil {
		return err
	}
	for _, k := range keys {
		iss, err := m.issue(k)
		if err != nil {
			return err
		}
		iss.SprintID = nil
		m.bump(k)
	}
	return nil
}

func (m *Mock) user(accountID string) (*model.User, error) {
	for _, u := range m.users {
		if u.AccountID == accountID {
			c := u
			return &c, nil
		}
	}
	return nil, &APIError{Status: 400, Messages: []string{fmt.Sprintf("User '%s' cannot be assigned issues.", accountID)}}
}

func (m *Mock) UpdateIssue(ctx context.Context, board model.Board, key string, upd IssueUpdate) error {
	if err := m.write(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("update"); err != nil {
		return err
	}
	iss, err := m.issue(key)
	if err != nil {
		return err
	}
	next := iss.Clone()
	if upd.Summary != nil {
		if strings.TrimSpace(*upd.Summary) == "" {
			return &APIError{Status: 400, Messages: []string{"You must specify a summary of the issue."}}
		}
		next.Summary = *upd.Summary
	}
	if upd.DescriptionMD != nil {
		next.DescriptionMD = NodeToMarkdown(&Node{Type: "doc", Content: MarkdownToADF(*upd.DescriptionMD).Content})
	}
	if upd.AssigneeSet {
		next.Assignee = nil
		if upd.AssigneeAccountID != nil && *upd.AssigneeAccountID != "" {
			if next.Assignee, err = m.user(*upd.AssigneeAccountID); err != nil {
				return err
			}
		}
	}
	if upd.StoryPointsSet {
		next.StoryPoints = upd.StoryPoints
	}
	if upd.CostEstimateSet {
		next.CostEstimate = upd.CostEstimate
	}
	if upd.Priority != nil {
		next.Priority = *upd.Priority
	}
	if upd.Labels != nil {
		next.Labels = append([]string{}, (*upd.Labels)...)
	}
	*iss = next
	m.bump(key)
	return nil
}

func (m *Mock) CreateIssue(ctx context.Context, board model.Board, in CreateIssueInput) (model.Issue, error) {
	if err := m.wait(ctx, m.opts.WriteLatency+m.opts.WriteLatency*2/3); err != nil {
		return model.Issue{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("create"); err != nil {
		return model.Issue{}, err
	}
	if strings.TrimSpace(in.Summary) == "" {
		return model.Issue{}, &APIError{Status: 400, Messages: []string{"You must specify a summary of the issue."}}
	}
	first := board.Columns[0].Statuses[0]
	iss := &model.Issue{
		Summary: in.Summary, DescriptionMD: in.DescriptionMD, IssueType: in.IssueType, Priority: in.Priority,
		StatusID: first.ID, StatusName: first.Name, StatusCategory: first.Category,
		StoryPoints: in.StoryPoints, CostEstimate: in.CostEstimate, SprintID: in.SprintID, Labels: append([]string{}, in.Labels...),
	}
	if iss.IssueType == "" {
		iss.IssueType = "Task"
	}
	if iss.Priority == "" {
		iss.Priority = "Medium"
	}
	if in.AssigneeAccountID != "" {
		u, err := m.user(in.AssigneeAccountID)
		if err != nil {
			return model.Issue{}, err
		}
		iss.Assignee = u
	}
	reporter := MockUser
	iss.Reporter = &reporter
	m.keySeq[board.ProjectKey]++
	iss.Key = fmt.Sprintf("%s-%d", board.ProjectKey, m.keySeq[board.ProjectKey])
	m.nextID++
	iss.ID = fmt.Sprint(m.nextID)
	iss.URL = mockSiteURL + "/browse/" + iss.Key
	iss.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	var maxRank int64
	for _, r := range m.ranks {
		maxRank = max(maxRank, r)
	}
	m.issues[iss.Key] = iss
	m.ranks[iss.Key] = maxRank + rankGap
	m.bump(iss.Key)
	c := m.snapshot(iss)
	c.BoardID = board.ID
	return c, nil
}

func (m *Mock) ListComments(ctx context.Context, key string) ([]model.Comment, error) {
	if err := m.read(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.issue(key); err != nil {
		return nil, err
	}
	out := slices.Clone(m.comments[key])
	if out == nil {
		out = []model.Comment{}
	}
	return out, nil
}

func (m *Mock) AddComment(ctx context.Context, key, bodyMD string) (model.Comment, error) {
	if err := m.write(ctx); err != nil {
		return model.Comment{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.takeFailure("comment"); err != nil {
		return model.Comment{}, err
	}
	if _, err := m.issue(key); err != nil {
		return model.Comment{}, err
	}
	if strings.TrimSpace(bodyMD) == "" {
		return model.Comment{}, &APIError{Status: 400, Messages: []string{"Comment body can not be empty!"}}
	}
	c := m.addComment(key, MockUser, NodeToMarkdown(&Node{Type: "doc", Content: MarkdownToADF(bodyMD).Content}), time.Now().UTC())
	return c, nil
}

func (m *Mock) addComment(key string, author model.User, body string, at time.Time) model.Comment {
	m.nextComment++
	ts := at.Format(time.RFC3339)
	c := model.Comment{ID: fmt.Sprintf("c-%d", m.nextComment), Author: author, BodyMD: body, CreatedAt: ts, UpdatedAt: ts}
	m.comments[key] = append(m.comments[key], c)
	return c
}

// simulate makes teammates nudge issues so background sync is observable.
func (m *Mock) simulate() {
	t := time.NewTicker(m.opts.ActivityInterval)
	defer t.Stop()
	remarks := []string{
		"Picked this up, will post an update by EOD.",
		"Pushed a fix to the branch, CI is running.",
		"Can someone pair on this tomorrow morning?",
		"Repro'd locally, it only happens with 500+ issues on the board.",
	}
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
		}
		m.mu.Lock()
		var candidates []*model.Issue
		for _, iss := range m.issues {
			if iss.StatusCategory != "done" && iss.SprintID != nil && iss.Assignee != nil && iss.Assignee.AccountID != MockUser.AccountID {
				candidates = append(candidates, iss)
			}
		}
		if len(candidates) > 0 {
			iss := candidates[rand.IntN(len(candidates))]
			if rand.IntN(2) == 0 {
				m.addComment(iss.Key, *iss.Assignee, remarks[rand.IntN(len(remarks))], time.Now().UTC())
				m.bump(iss.Key)
			} else if board, ok := m.boardFor(iss.Key); ok {
				for i, col := range board.Columns {
					if i+2 < len(board.Columns) && slices.ContainsFunc(col.Statuses, func(s model.Status) bool { return s.ID == iss.StatusID }) {
						next := board.Columns[i+1].Statuses[0]
						iss.StatusID, iss.StatusName, iss.StatusCategory = next.ID, next.Name, next.Category
						m.bump(iss.Key)
						break
					}
				}
			}
		}
		m.mu.Unlock()
	}
}

var _ Provider = (*Mock)(nil)
