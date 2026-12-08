package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

type fieldIDs struct {
	Sprint       string
	Rank         string
	EpicLink     string
	StoryPoints  []string
	CostEstimate string
}

type statusInfo struct{ Name, Category string }

func trimCustomField(id string) string { return strings.TrimPrefix(id, "customfield_") }

// fieldIDs discovers custom field IDs once per client.
func (c *Client) fieldIDs(ctx context.Context) (fieldIDs, error) {
	c.mu.Lock()
	if c.fields != nil {
		f := *c.fields
		c.mu.Unlock()
		return f, nil
	}
	c.mu.Unlock()
	var raw []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Schema struct {
			Type   string `json:"type"`
			Custom string `json:"custom"`
		} `json:"schema"`
	}
	if err := c.do(ctx, http.MethodGet, "/rest/api/3/field", nil, nil, &raw); err != nil {
		return fieldIDs{}, err
	}
	var f fieldIDs
	preferredCost := false
	for _, fd := range raw {
		switch fd.Schema.Custom {
		case "com.pyxis.greenhopper.jira:gh-sprint":
			f.Sprint = fd.ID
		case "com.pyxis.greenhopper.jira:gh-lexo-rank":
			f.Rank = fd.ID
		case "com.pyxis.greenhopper.jira:gh-epic-link":
			f.EpicLink = fd.ID
		}
		if fd.Schema.Type != "number" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(fd.Name)) {
		case "story points", "story point estimate":
			f.StoryPoints = append(f.StoryPoints, fd.ID)
		case "estimated cost":
			if !preferredCost {
				f.CostEstimate, preferredCost = fd.ID, true
			}
		case "cost estimate":
			if f.CostEstimate == "" {
				f.CostEstimate = fd.ID
			}
		}
	}
	c.mu.Lock()
	c.fields = &f
	c.mu.Unlock()
	return f, nil
}

func (c *Client) statusMap(ctx context.Context) (map[string]statusInfo, error) {
	c.mu.Lock()
	if c.statuses != nil && time.Since(c.statusAt) < 10*time.Minute {
		m := c.statuses
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()
	var raw []struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		StatusCategory struct {
			Key string `json:"key"`
		} `json:"statusCategory"`
	}
	if err := c.do(ctx, http.MethodGet, "/rest/api/3/status", nil, nil, &raw); err != nil {
		return nil, err
	}
	m := make(map[string]statusInfo, len(raw))
	for _, s := range raw {
		m[s.ID] = statusInfo{Name: s.Name, Category: s.StatusCategory.Key}
	}
	c.mu.Lock()
	c.statuses, c.statusAt = m, time.Now()
	c.mu.Unlock()
	return m, nil
}

func (c *Client) issueFields(f fieldIDs, board model.Board) []string {
	out := []string{"summary", "description", "status", "issuetype", "priority", "assignee", "reporter", "labels", "parent", "created", "updated"}
	for _, id := range []string{f.Sprint, f.Rank, f.EpicLink, board.EstimationField, board.CostEstimateField, f.CostEstimate} {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, id := range f.StoryPoints {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

type rawIssue struct {
	ID     string                     `json:"id"`
	Key    string                     `json:"key"`
	Fields map[string]json.RawMessage `json:"fields"`
}

type rawUser struct {
	AccountID    string            `json:"accountId"`
	DisplayName  string            `json:"displayName"`
	EmailAddress string            `json:"emailAddress"`
	AvatarURLs   map[string]string `json:"avatarUrls"`
	AccountType  string            `json:"accountType"`
	Active       *bool             `json:"active"`
}

func (u *rawUser) model() *model.User {
	if u == nil || u.AccountID == "" {
		return nil
	}
	return &model.User{AccountID: u.AccountID, DisplayName: u.DisplayName, Email: u.EmailAddress, AvatarURL: u.AvatarURLs["48x48"]}
}

type rawSprintRef struct {
	ID    int    `json:"id"`
	State string `json:"state"`
}

// normTime converts Jira timestamps to RFC 3339 UTC.
func normTime(s string) string {
	if s == "" {
		return ""
	}
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", time.RFC3339Nano, "2006-01-02T15:04:05-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return s
}

// ParseIssue maps a raw Jira issue to the API model. sprintIDs (optional)
// prefers sprints that belong to the board when an issue is in several.
func parseIssue(raw rawIssue, f fieldIDs, board model.Board, siteURL string, sprintIDs map[int]bool) model.Issue {
	get := func(name string, v any) bool {
		b, ok := raw.Fields[name]
		if !ok || len(b) == 0 || string(b) == "null" {
			return false
		}
		return json.Unmarshal(b, v) == nil
	}
	iss := model.Issue{ID: raw.ID, Key: raw.Key, BoardID: board.ID, Labels: []string{}}
	get("summary", &iss.Summary)
	iss.DescriptionMD = ADFToMarkdown(raw.Fields["description"])
	var status struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		StatusCategory struct {
			Key string `json:"key"`
		} `json:"statusCategory"`
	}
	if get("status", &status) {
		iss.StatusID, iss.StatusName, iss.StatusCategory = status.ID, status.Name, status.StatusCategory.Key
	}
	var itype struct {
		Name    string `json:"name"`
		IconURL string `json:"iconUrl"`
	}
	if get("issuetype", &itype) {
		iss.IssueType, iss.IssueTypeIcon = itype.Name, itype.IconURL
	}
	var prio struct {
		Name string `json:"name"`
	}
	if get("priority", &prio) {
		iss.Priority = prio.Name
	}
	var assignee, reporter rawUser
	if get("assignee", &assignee) {
		iss.Assignee = assignee.model()
	}
	if get("reporter", &reporter) {
		iss.Reporter = reporter.model()
	}
	get("labels", &iss.Labels)
	if iss.Labels == nil {
		iss.Labels = []string{}
	}
	var parent struct {
		Key    string `json:"key"`
		Fields struct {
			Summary   string `json:"summary"`
			IssueType struct {
				Name           string `json:"name"`
				HierarchyLevel int    `json:"hierarchyLevel"`
			} `json:"issuetype"`
		} `json:"fields"`
	}
	if get("parent", &parent) && (parent.Fields.IssueType.HierarchyLevel == 1 || strings.EqualFold(parent.Fields.IssueType.Name, "Epic")) {
		iss.EpicKey, iss.EpicName = parent.Key, parent.Fields.Summary
	}
	var epic struct {
		Key     string `json:"key"`
		Name    string `json:"name"`
		Summary string `json:"summary"`
	}
	if iss.EpicKey == "" && get("epic", &epic) {
		iss.EpicKey, iss.EpicName = epic.Key, epic.Name
		if iss.EpicName == "" {
			iss.EpicName = epic.Summary
		}
	}
	var epicLink string
	if iss.EpicKey == "" && f.EpicLink != "" && get(f.EpicLink, &epicLink) {
		iss.EpicKey = epicLink
	}
	iss.SprintID = pickSprint(raw, f, sprintIDs)
	if f.Rank != "" {
		get(f.Rank, &iss.Rank)
	}
	estFields := append([]string{board.EstimationField}, f.StoryPoints...)
	for _, id := range estFields {
		var pts float64
		if id != "" && get(id, &pts) && !math.IsNaN(pts) {
			iss.StoryPoints = model.FloatPtr(pts)
			break
		}
	}
	for _, id := range []string{board.CostEstimateField, f.CostEstimate} {
		var cost float64
		if id != "" && get(id, &cost) && !math.IsNaN(cost) {
			iss.CostEstimate = model.FloatPtr(cost)
			break
		}
	}
	var created, updated string
	get("created", &created)
	get("updated", &updated)
	iss.CreatedAt, iss.UpdatedAt = normTime(created), normTime(updated)
	if siteURL != "" {
		iss.URL = siteURL + "/browse/" + raw.Key
	}
	return iss
}

func pickSprint(raw rawIssue, f fieldIDs, boardSprints map[int]bool) *int {
	var candidates []rawSprintRef
	var single rawSprintRef
	if b, ok := raw.Fields["sprint"]; ok && json.Unmarshal(b, &single) == nil && single.ID != 0 {
		candidates = append(candidates, single)
	}
	if f.Sprint != "" {
		var many []rawSprintRef
		if b, ok := raw.Fields[f.Sprint]; ok && json.Unmarshal(b, &many) == nil {
			candidates = append(candidates, many...)
		}
	}
	var best *int
	for _, s := range candidates {
		if s.State != "active" && s.State != "future" {
			continue
		}
		if boardSprints == nil || boardSprints[s.ID] {
			return model.IntPtr(s.ID)
		}
		if best == nil {
			best = model.IntPtr(s.ID)
		}
	}
	return best
}

func sprintSet(sprints []model.Sprint) map[int]bool {
	m := map[int]bool{}
	for _, s := range sprints {
		m[s.ID] = true
	}
	return m
}

func (c *Client) agileIssues(ctx context.Context, path string, q url.Values, f fieldIDs, board model.Board, sprints map[int]bool) ([]model.Issue, error) {
	q.Set("fields", strings.Join(c.issueFields(f, board), ","))
	q.Set("maxResults", "100")
	raw, err := paginate(ctx, c, path, q, func(p *agilePage[rawIssue]) []rawIssue { return p.Issues })
	if err != nil {
		return nil, err
	}
	out := make([]model.Issue, 0, len(raw))
	for _, r := range raw {
		out = append(out, parseIssue(r, f, board, c.Site, sprints))
	}
	return out, nil
}

func (c *Client) ListBoardIssues(ctx context.Context, board model.Board, sprints []model.Sprint) ([]model.Issue, error) {
	f, err := c.fieldIDs(ctx)
	if err != nil {
		return nil, err
	}
	set := sprintSet(sprints)
	var all []model.Issue
	if board.Type == "scrum" {
		for _, sp := range sprints {
			issues, err := c.agileIssues(ctx, fmt.Sprintf("/rest/agile/1.0/board/%d/sprint/%d/issue", board.ID, sp.ID), url.Values{}, f, board, set)
			if err != nil {
				return nil, err
			}
			for i := range issues {
				issues[i].SprintID = model.IntPtr(sp.ID)
			}
			all = append(all, issues...)
		}
		backlog, err := c.agileIssues(ctx, fmt.Sprintf("/rest/agile/1.0/board/%d/backlog", board.ID), url.Values{}, f, board, set)
		if err != nil {
			return nil, err
		}
		for i := range backlog {
			backlog[i].SprintID = nil
		}
		all = append(all, backlog...)
	} else {
		q := url.Values{"jql": {"statusCategory != Done OR resolutiondate >= -14d"}}
		issues, err := c.agileIssues(ctx, fmt.Sprintf("/rest/agile/1.0/board/%d/issue", board.ID), q, f, board, set)
		if err != nil {
			return nil, err
		}
		all = issues
	}
	return SortByRank(dedupe(all)), nil
}

func dedupe(issues []model.Issue) []model.Issue {
	seen := map[string]bool{}
	out := issues[:0]
	for _, iss := range issues {
		if !seen[iss.Key] {
			seen[iss.Key] = true
			out = append(out, iss)
		}
	}
	return out
}

// SortByRank orders issues by Jira LexoRank (lexicographic), keeping input
// order for issues without a rank.
func SortByRank(issues []model.Issue) []model.Issue {
	slices.SortStableFunc(issues, func(a, b model.Issue) int {
		switch {
		case a.Rank == b.Rank:
			return 0
		case a.Rank == "":
			return 1
		case b.Rank == "":
			return -1
		}
		return strings.Compare(a.Rank, b.Rank)
	})
	return issues
}

// search runs JQL through /rest/api/3/search/jql with nextPageToken paging.
func (c *Client) search(ctx context.Context, jql string, board model.Board, sprints map[int]bool) ([]model.Issue, error) {
	f, err := c.fieldIDs(ctx)
	if err != nil {
		return nil, err
	}
	var out []model.Issue
	token := ""
	for {
		body := map[string]any{"jql": jql, "fields": c.issueFields(f, board), "maxResults": 100}
		if token != "" {
			body["nextPageToken"] = token
		}
		var page struct {
			Issues        []rawIssue `json:"issues"`
			NextPageToken string     `json:"nextPageToken"`
			IsLast        bool       `json:"isLast"`
		}
		if err := c.do(ctx, http.MethodPost, "/rest/api/3/search/jql", nil, body, &page); err != nil {
			return nil, err
		}
		for _, r := range page.Issues {
			out = append(out, parseIssue(r, f, board, c.Site, sprints))
		}
		if page.NextPageToken == "" || page.IsLast || len(page.Issues) == 0 {
			return out, nil
		}
		token = page.NextPageToken
	}
}

func boardScopeJQL(board model.Board) string {
	if board.FilterID != 0 {
		return fmt.Sprintf("filter = %d", board.FilterID)
	}
	return fmt.Sprintf("project = %q", board.ProjectKey)
}

func (c *Client) ListUpdatedIssues(ctx context.Context, board model.Board, since time.Time) ([]model.Issue, error) {
	minutes := int(math.Ceil(time.Since(since).Minutes())) + 1
	jql := fmt.Sprintf("%s AND updated >= \"-%dm\" ORDER BY Rank ASC", boardScopeJQL(board), max(minutes, 2))
	issues, err := c.search(ctx, jql, board, nil)
	if err != nil {
		return nil, err
	}
	return SortByRank(issues), nil
}

func (c *Client) GetIssues(ctx context.Context, board model.Board, keys []string) ([]model.Issue, error) {
	if len(keys) == 0 {
		return []model.Issue{}, nil
	}
	quoted := make([]string, len(keys))
	for i, k := range keys {
		quoted[i] = strconv.Quote(k)
	}
	var out []model.Issue
	for _, part := range chunk(quoted, 50) {
		issues, err := c.search(ctx, "key in ("+strings.Join(part, ",")+")", board, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, issues...)
	}
	return out, nil
}

func (c *Client) ListAssignableUsers(ctx context.Context, board model.Board) ([]model.User, error) {
	if board.ProjectKey == "" {
		return []model.User{}, nil
	}
	var raw []rawUser
	q := url.Values{"project": {board.ProjectKey}, "maxResults": {"100"}}
	if err := c.do(ctx, http.MethodGet, "/rest/api/3/user/assignable/search", q, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]model.User, 0, len(raw))
	for i := range raw {
		u := raw[i]
		if (u.AccountType != "" && u.AccountType != "atlassian") || (u.Active != nil && !*u.Active) {
			continue
		}
		out = append(out, *u.model())
	}
	slices.SortFunc(out, func(a, b model.User) int {
		return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})
	return out, nil
}

func (c *Client) BoardMeta(ctx context.Context, board model.Board) (BoardMeta, error) {
	meta := BoardMeta{IssueTypes: []string{}, Priorities: []string{}}
	if board.ProjectKey != "" {
		var proj struct {
			IssueTypes []struct {
				Name    string `json:"name"`
				Subtask bool   `json:"subtask"`
			} `json:"issueTypes"`
		}
		if err := c.do(ctx, http.MethodGet, "/rest/api/3/project/"+url.PathEscape(board.ProjectKey), nil, nil, &proj); err != nil {
			return meta, err
		}
		for _, t := range proj.IssueTypes {
			if !slices.Contains(meta.IssueTypes, t.Name) {
				meta.IssueTypes = append(meta.IssueTypes, t.Name)
			}
		}
	}
	var prios []struct {
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/rest/api/3/priority", nil, nil, &prios); err != nil {
		return meta, err
	}
	for _, p := range prios {
		meta.Priorities = append(meta.Priorities, p.Name)
	}
	return meta, nil
}

func (c *Client) GetTransitions(ctx context.Context, key string) ([]model.Transition, error) {
	var res struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   struct {
				ID             string `json:"id"`
				Name           string `json:"name"`
				StatusCategory struct {
					Key string `json:"key"`
				} `json:"statusCategory"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if err := c.do(ctx, http.MethodGet, "/rest/api/3/issue/"+url.PathEscape(key)+"/transitions", nil, nil, &res); err != nil {
		return nil, err
	}
	out := make([]model.Transition, 0, len(res.Transitions))
	for _, t := range res.Transitions {
		out = append(out, model.Transition{ID: t.ID, Name: t.Name, ToStatusID: t.To.ID, ToStatusName: t.To.Name, ToStatusCategory: t.To.StatusCategory.Key})
	}
	return out, nil
}

func (c *Client) TransitionIssue(ctx context.Context, key, transitionID string) error {
	body := map[string]any{"transition": map[string]string{"id": transitionID}}
	return c.do(ctx, http.MethodPost, "/rest/api/3/issue/"+url.PathEscape(key)+"/transitions", nil, body, nil)
}

// costField is the board's cost estimate field, falling back to the one
// discovered from the site's field list.
func costField(board model.Board, f fieldIDs) string {
	return firstNonEmpty(board.CostEstimateField, f.CostEstimate)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func updateFields(board model.Board, costID string, upd IssueUpdate) map[string]any {
	fields := map[string]any{}
	if upd.Summary != nil {
		fields["summary"] = *upd.Summary
	}
	if upd.DescriptionMD != nil {
		fields["description"] = MarkdownToADFJSON(*upd.DescriptionMD)
	}
	if upd.AssigneeSet {
		if upd.AssigneeAccountID == nil || *upd.AssigneeAccountID == "" {
			fields["assignee"] = map[string]any{"accountId": nil}
		} else {
			fields["assignee"] = map[string]any{"accountId": *upd.AssigneeAccountID}
		}
	}
	if upd.StoryPointsSet && board.EstimationField != "" {
		if upd.StoryPoints == nil {
			fields[board.EstimationField] = nil
		} else {
			fields[board.EstimationField] = *upd.StoryPoints
		}
	}
	if upd.CostEstimateSet && costID != "" {
		if upd.CostEstimate == nil {
			fields[costID] = nil
		} else {
			fields[costID] = *upd.CostEstimate
		}
	}
	if upd.Priority != nil {
		fields["priority"] = map[string]string{"name": *upd.Priority}
	}
	if upd.Labels != nil {
		labels := *upd.Labels
		if labels == nil {
			labels = []string{}
		}
		fields["labels"] = labels
	}
	return fields
}

func (c *Client) UpdateIssue(ctx context.Context, board model.Board, key string, upd IssueUpdate) error {
	if upd.StoryPointsSet && board.EstimationField == "" {
		return fmt.Errorf("board %q has no story points field configured", board.Name)
	}
	costID := board.CostEstimateField
	if upd.CostEstimateSet && costID == "" {
		f, err := c.fieldIDs(ctx)
		if err != nil {
			return err
		}
		if costID = costField(board, f); costID == "" {
			return fmt.Errorf("site has no cost estimate field")
		}
	}
	fields := updateFields(board, costID, upd)
	if len(fields) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPut, "/rest/api/3/issue/"+url.PathEscape(key), url.Values{"notifyUsers": {"true"}}, map[string]any{"fields": fields}, nil)
}

func (c *Client) CreateIssue(ctx context.Context, board model.Board, in CreateIssueInput) (model.Issue, error) {
	fields := map[string]any{
		"project":   map[string]string{"key": board.ProjectKey},
		"issuetype": map[string]string{"name": in.IssueType},
		"summary":   in.Summary,
	}
	if strings.TrimSpace(in.DescriptionMD) != "" {
		fields["description"] = MarkdownToADF(in.DescriptionMD)
	}
	if in.Priority != "" {
		fields["priority"] = map[string]string{"name": in.Priority}
	}
	if in.AssigneeAccountID != "" {
		fields["assignee"] = map[string]string{"accountId": in.AssigneeAccountID}
	}
	if len(in.Labels) > 0 {
		fields["labels"] = in.Labels
	}
	if in.CostEstimate != nil {
		f, err := c.fieldIDs(ctx)
		if err != nil {
			return model.Issue{}, err
		}
		if id := costField(board, f); id != "" {
			fields[id] = *in.CostEstimate
		}
	}
	var created struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := c.do(ctx, http.MethodPost, "/rest/api/3/issue", nil, map[string]any{"fields": fields}, &created); err != nil {
		return model.Issue{}, err
	}
	// Story points are often missing from create screens, so set them with an
	// edit; a failure there must not lose the already-created issue.
	var followUp error
	if in.StoryPoints != nil && board.EstimationField != "" {
		followUp = c.UpdateIssue(ctx, board, created.Key, IssueUpdate{StoryPointsSet: true, StoryPoints: in.StoryPoints})
	}
	if in.SprintID != nil {
		if err := c.MoveIssuesToSprint(ctx, *in.SprintID, []string{created.Key}); err != nil && followUp == nil {
			followUp = err
		}
	}
	issues, err := c.GetIssues(ctx, board, []string{created.Key})
	if err != nil || len(issues) == 0 {
		iss := model.Issue{ID: created.ID, Key: created.Key, BoardID: board.ID, Summary: in.Summary, DescriptionMD: in.DescriptionMD,
			IssueType: in.IssueType, Priority: in.Priority, SprintID: in.SprintID, CostEstimate: in.CostEstimate, Labels: in.Labels, URL: c.Site + "/browse/" + created.Key}
		return iss, followUp
	}
	return issues[0], followUp
}

type rawComment struct {
	ID      string          `json:"id"`
	Author  rawUser         `json:"author"`
	Body    json.RawMessage `json:"body"`
	Created string          `json:"created"`
	Updated string          `json:"updated"`
}

func (r rawComment) model() model.Comment {
	cm := model.Comment{ID: r.ID, BodyMD: ADFToMarkdown(r.Body), CreatedAt: normTime(r.Created), UpdatedAt: normTime(r.Updated)}
	if u := r.Author.model(); u != nil {
		cm.Author = *u
	}
	return cm
}

func (c *Client) ListComments(ctx context.Context, key string) ([]model.Comment, error) {
	out := []model.Comment{}
	start := 0
	for {
		var page struct {
			Comments []rawComment `json:"comments"`
			Total    int          `json:"total"`
		}
		q := url.Values{"orderBy": {"created"}, "maxResults": {"100"}, "startAt": {strconv.Itoa(start)}}
		if err := c.do(ctx, http.MethodGet, "/rest/api/3/issue/"+url.PathEscape(key)+"/comment", q, nil, &page); err != nil {
			return nil, err
		}
		for _, r := range page.Comments {
			out = append(out, r.model())
		}
		start += len(page.Comments)
		if len(page.Comments) == 0 || start >= page.Total {
			return out, nil
		}
	}
}

func (c *Client) AddComment(ctx context.Context, key, bodyMD string) (model.Comment, error) {
	var r rawComment
	if err := c.do(ctx, http.MethodPost, "/rest/api/3/issue/"+url.PathEscape(key)+"/comment", nil,
		map[string]any{"body": MarkdownToADF(bodyMD)}, &r); err != nil {
		return model.Comment{}, err
	}
	return r.model(), nil
}

var _ Provider = (*Client)(nil)
