package jira

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/leepavelich/jolt/internal/model"
)

type rawBoard struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Location struct {
		ProjectKey  string `json:"projectKey"`
		ProjectName string `json:"projectName"`
	} `json:"location"`
}

func (b rawBoard) summary() model.BoardSummary {
	return model.BoardSummary{ID: b.ID, Name: b.Name, Type: b.Type, ProjectKey: b.Location.ProjectKey, ProjectName: b.Location.ProjectName}
}

func (c *Client) ListBoards(ctx context.Context) ([]model.BoardSummary, error) {
	raw, err := paginate(ctx, c, "/rest/agile/1.0/board", url.Values{}, func(p *agilePage[rawBoard]) []rawBoard { return p.Values })
	if err != nil {
		return nil, err
	}
	out := make([]model.BoardSummary, 0, len(raw))
	for _, b := range raw {
		out = append(out, b.summary())
	}
	return out, nil
}

func (c *Client) GetBoard(ctx context.Context, boardID int) (model.Board, error) {
	var rb rawBoard
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/rest/agile/1.0/board/%d", boardID), nil, nil, &rb); err != nil {
		return model.Board{}, err
	}
	var cfg struct {
		Filter struct {
			ID string `json:"id"`
		} `json:"filter"`
		ColumnConfig struct {
			Columns []struct {
				Name     string `json:"name"`
				Statuses []struct {
					ID string `json:"id"`
				} `json:"statuses"`
			} `json:"columns"`
		} `json:"columnConfig"`
		Estimation struct {
			Type  string `json:"type"`
			Field struct {
				FieldID string `json:"fieldId"`
			} `json:"field"`
		} `json:"estimation"`
		Ranking struct {
			RankCustomFieldID int `json:"rankCustomFieldId"`
		} `json:"ranking"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/rest/agile/1.0/board/%d/configuration", boardID), nil, nil, &cfg); err != nil {
		return model.Board{}, err
	}
	statuses, err := c.statusMap(ctx)
	if err != nil {
		return model.Board{}, err
	}
	fields, err := c.fieldIDs(ctx)
	if err != nil {
		return model.Board{}, err
	}
	b := model.Board{BoardSummary: rb.summary()}
	b.FilterID, _ = strconv.Atoi(cfg.Filter.ID)
	for i, col := range cfg.ColumnConfig.Columns {
		mc := model.Column{ID: fmt.Sprintf("col-%d", i), Name: col.Name, Statuses: []model.Status{}}
		for _, s := range col.Statuses {
			info := statuses[s.ID]
			mc.Statuses = append(mc.Statuses, model.Status{ID: s.ID, Name: info.Name, Category: info.Category})
		}
		b.Columns = append(b.Columns, mc)
	}
	if cfg.Estimation.Type == "field" && cfg.Estimation.Field.FieldID != "" && cfg.Estimation.Field.FieldID != "timeoriginalestimate" {
		b.EstimationField = cfg.Estimation.Field.FieldID
	} else if len(fields.StoryPoints) > 0 {
		b.EstimationField = fields.StoryPoints[0]
	}
	b.CostEstimateField = fields.CostEstimate
	return b, nil
}

func (c *Client) ListSprints(ctx context.Context, board model.Board) ([]model.Sprint, error) {
	if board.Type != "scrum" {
		return []model.Sprint{}, nil
	}
	type rawSprint struct {
		ID        int    `json:"id"`
		Name      string `json:"name"`
		State     string `json:"state"`
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
		Goal      string `json:"goal"`
	}
	raw, err := paginate(ctx, c, fmt.Sprintf("/rest/agile/1.0/board/%d/sprint", board.ID), url.Values{"state": {"active,future"}},
		func(p *agilePage[rawSprint]) []rawSprint { return p.Values })
	if err != nil {
		return nil, err
	}
	out := make([]model.Sprint, 0, len(raw))
	for _, s := range raw {
		out = append(out, model.Sprint{ID: s.ID, BoardID: board.ID, Name: s.Name, State: s.State,
			StartDate: normTime(s.StartDate), EndDate: normTime(s.EndDate), Goal: s.Goal})
	}
	SortSprints(out)
	return out, nil
}

// SortSprints orders active sprints before future ones, then by id.
func SortSprints(s []model.Sprint) {
	rank := func(state string) int {
		if state == "active" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(s, func(a, b model.Sprint) int {
		return cmp.Or(cmp.Compare(rank(a.State), rank(b.State)), cmp.Compare(a.ID, b.ID))
	})
}

func (c *Client) RankIssues(ctx context.Context, board model.Board, keys []string, beforeKey, afterKey string) error {
	if beforeKey == "" && afterKey == "" {
		return nil
	}
	fields, err := c.fieldIDs(ctx)
	if err != nil {
		return err
	}
	for i, part := range chunk(keys, 50) {
		body := map[string]any{"issues": part}
		switch {
		case i > 0:
			prev := chunk(keys, 50)[i-1]
			body["rankAfterIssue"] = prev[len(prev)-1]
		case beforeKey != "":
			body["rankBeforeIssue"] = beforeKey
		default:
			body["rankAfterIssue"] = afterKey
		}
		if id, err := strconv.Atoi(trimCustomField(fields.Rank)); err == nil {
			body["rankCustomFieldId"] = id
		}
		var res struct {
			Entries []struct {
				IssueKey string   `json:"issueKey"`
				Status   int      `json:"status"`
				Errors   []string `json:"errors"`
			} `json:"entries"`
		}
		if err := c.do(ctx, http.MethodPut, "/rest/agile/1.0/issue/rank", nil, body, &res); err != nil {
			return err
		}
		for _, e := range res.Entries {
			if e.Status >= 300 {
				msgs := append([]string{}, e.Errors...)
				if len(msgs) == 0 {
					msgs = []string{fmt.Sprintf("rank failed for %s (HTTP %d)", e.IssueKey, e.Status)}
				}
				return &APIError{Status: e.Status, Method: http.MethodPut, Path: "/rest/agile/1.0/issue/rank", Messages: msgs}
			}
		}
	}
	return nil
}

func (c *Client) MoveIssuesToSprint(ctx context.Context, sprintID int, keys []string) error {
	for _, part := range chunk(keys, 50) {
		if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/rest/agile/1.0/sprint/%d/issue", sprintID), nil, map[string]any{"issues": part}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) MoveIssuesToBacklog(ctx context.Context, keys []string) error {
	for _, part := range chunk(keys, 50) {
		if err := c.do(ctx, http.MethodPost, "/rest/agile/1.0/backlog/issue", nil, map[string]any{"issues": part}, nil); err != nil {
			return err
		}
	}
	return nil
}
