// Package jira talks to Jira Cloud (or the in-memory demo backend) behind a
// single Provider interface so the sync, optimistic-write and SSE pipeline is
// identical for live and demo sessions.
package jira

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

// Provider is everything Jolt needs from a Jira backend.
type Provider interface {
	SiteURL() string

	ListBoards(ctx context.Context) ([]model.BoardSummary, error)
	// GetBoard returns the board with its column/status configuration.
	GetBoard(ctx context.Context, boardID int) (model.Board, error)
	BoardMeta(ctx context.Context, board model.Board) (BoardMeta, error)
	ListSprints(ctx context.Context, board model.Board) ([]model.Sprint, error)
	// ListBoardIssues returns every issue shown on the board (sprints and
	// backlog for scrum, the board for kanban) in Jira rank order.
	ListBoardIssues(ctx context.Context, board model.Board, sprints []model.Sprint) ([]model.Issue, error)
	// ListUpdatedIssues returns board issues updated at or after since.
	ListUpdatedIssues(ctx context.Context, board model.Board, since time.Time) ([]model.Issue, error)
	GetIssues(ctx context.Context, board model.Board, keys []string) ([]model.Issue, error)
	ListAssignableUsers(ctx context.Context, board model.Board) ([]model.User, error)

	GetTransitions(ctx context.Context, key string) ([]model.Transition, error)
	TransitionIssue(ctx context.Context, key, transitionID string) error
	RankIssues(ctx context.Context, board model.Board, keys []string, beforeKey, afterKey string) error
	MoveIssuesToSprint(ctx context.Context, sprintID int, keys []string) error
	MoveIssuesToBacklog(ctx context.Context, keys []string) error
	UpdateIssue(ctx context.Context, board model.Board, key string, upd IssueUpdate) error
	CreateIssue(ctx context.Context, board model.Board, in CreateIssueInput) (model.Issue, error)

	ListComments(ctx context.Context, key string) ([]model.Comment, error)
	AddComment(ctx context.Context, key, bodyMD string) (model.Comment, error)
}

type BoardMeta struct {
	IssueTypes []string
	Priorities []string
}

// IssueUpdate is a partial field update. Nil pointers are left unchanged;
// the *Set flags distinguish "clear" (nil value) from "absent".
type IssueUpdate struct {
	Summary           *string   `json:"summary,omitempty"`
	DescriptionMD     *string   `json:"descriptionMd,omitempty"`
	AssigneeSet       bool      `json:"assigneeSet,omitempty"`
	AssigneeAccountID *string   `json:"assigneeAccountId,omitempty"`
	StoryPointsSet    bool      `json:"storyPointsSet,omitempty"`
	StoryPoints       *float64  `json:"storyPoints,omitempty"`
	CostEstimateSet   bool      `json:"costEstimateSet,omitempty"`
	CostEstimate      *float64  `json:"costEstimate,omitempty"`
	Priority          *string   `json:"priority,omitempty"`
	Labels            *[]string `json:"labels,omitempty"`
}

func (u IssueUpdate) Empty() bool {
	return u.Summary == nil && u.DescriptionMD == nil && !u.AssigneeSet && !u.StoryPointsSet && !u.CostEstimateSet && u.Priority == nil && u.Labels == nil
}

type CreateIssueInput struct {
	Summary           string   `json:"summary"`
	DescriptionMD     string   `json:"descriptionMd"`
	IssueType         string   `json:"issueType"`
	Priority          string   `json:"priority"`
	AssigneeAccountID string   `json:"assigneeAccountId"`
	StoryPoints       *float64 `json:"storyPoints"`
	CostEstimate      *float64 `json:"costEstimate"`
	SprintID          *int     `json:"sprintId"`
	Labels            []string `json:"labels"`
}

// APIError is a non-2xx response from Jira.
type APIError struct {
	Status   int
	Method   string
	Path     string
	Messages []string
}

func (e *APIError) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("Jira returned HTTP %d for %s %s", e.Status, e.Method, e.Path)
	}
	return strings.Join(e.Messages, "; ")
}

// StatusCode returns the HTTP status of a Jira API error, or 0.
func StatusCode(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

// ErrReauth means the session's Atlassian grant is no longer valid.
var ErrReauth = errors.New("Atlassian session expired: sign in again")

// ErrNoTransition means the workflow has no transition to the target status.
var ErrNoTransition = errors.New("no workflow transition to the target status")

// FindTransition picks the transition reaching statusID (or statusName).
func FindTransition(ts []model.Transition, statusID, statusName string) (model.Transition, bool) {
	for _, t := range ts {
		if statusID != "" && t.ToStatusID == statusID {
			return t, true
		}
	}
	for _, t := range ts {
		if statusName != "" && strings.EqualFold(t.ToStatusName, statusName) {
			return t, true
		}
	}
	return model.Transition{}, false
}

func chunk(keys []string, n int) [][]string {
	var out [][]string
	for len(keys) > n {
		out = append(out, keys[:n])
		keys = keys[n:]
	}
	if len(keys) > 0 {
		out = append(out, keys)
	}
	return out
}
