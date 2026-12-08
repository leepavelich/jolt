// Package model holds the JSON types shared by the store, the Jira providers,
// the sync engine and the HTTP API. Field names follow CONTRACT.md exactly.
package model

import "encoding/json"

type User struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	AvatarURL   string `json:"avatarUrl"`
}

type Site struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	AvatarURL string `json:"avatarUrl"`
}

type Status struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
}

type Column struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Statuses []Status `json:"statuses"`
}

func (c Column) MarshalJSON() ([]byte, error) {
	type alias Column
	a := alias(c)
	if a.Statuses == nil {
		a.Statuses = []Status{}
	}
	return json.Marshal(a)
}

type BoardSummary struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	ProjectKey  string `json:"projectKey"`
	ProjectName string `json:"projectName"`
}

// Board is a board with its column configuration. FilterID is internal and
// used for JQL delta queries (`filter = N`).
type Board struct {
	BoardSummary
	EstimationField   string   `json:"estimationField"`
	CostEstimateField string   `json:"costEstimateField,omitempty"`
	Columns           []Column `json:"columns"`
	FilterID          int      `json:"-"`
}

func (b Board) MarshalJSON() ([]byte, error) {
	cols := b.Columns
	if cols == nil {
		cols = []Column{}
	}
	return json.Marshal(struct {
		BoardSummary
		EstimationField   string   `json:"estimationField"`
		CostEstimateField string   `json:"costEstimateField,omitempty"`
		Columns           []Column `json:"columns"`
	}{b.BoardSummary, b.EstimationField, b.CostEstimateField, cols})
}

// StatusByID finds a status in the board's columns.
func (b Board) StatusByID(id string) (Status, bool) {
	for _, c := range b.Columns {
		for _, s := range c.Statuses {
			if s.ID == id {
				return s, true
			}
		}
	}
	return Status{}, false
}

// StatusByName finds a status (or a column's first status) by name, case-insensitively.
func (b Board) StatusByName(name string) (Status, bool) {
	for _, c := range b.Columns {
		for _, s := range c.Statuses {
			if equalFold(s.Name, name) {
				return s, true
			}
		}
	}
	for _, c := range b.Columns {
		if equalFold(c.Name, name) && len(c.Statuses) > 0 {
			return c.Statuses[0], true
		}
	}
	return Status{}, false
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

type Sprint struct {
	ID        int    `json:"id"`
	BoardID   int    `json:"boardId"`
	Name      string `json:"name"`
	State     string `json:"state"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Goal      string `json:"goal"`
}

type Issue struct {
	ID             string   `json:"id"`
	Key            string   `json:"key"`
	BoardID        int      `json:"boardId"`
	Summary        string   `json:"summary"`
	DescriptionMD  string   `json:"descriptionMd"`
	StatusID       string   `json:"statusId"`
	StatusName     string   `json:"statusName"`
	StatusCategory string   `json:"statusCategory"`
	IssueType      string   `json:"issueType"`
	IssueTypeIcon  string   `json:"issueTypeIcon"`
	Priority       string   `json:"priority"`
	Assignee       *User    `json:"assignee"`
	Reporter       *User    `json:"reporter"`
	SprintID       *int     `json:"sprintId"`
	StoryPoints    *float64 `json:"storyPoints"`
	CostEstimate   *float64 `json:"costEstimate"`
	Labels         []string `json:"labels"`
	EpicKey        string   `json:"epicKey"`
	EpicName       string   `json:"epicName"`
	Rank           string   `json:"rank"`
	RankIndex      int      `json:"rankIndex"`
	URL            string   `json:"url"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

func (i Issue) MarshalJSON() ([]byte, error) {
	type alias Issue
	a := alias(i)
	if a.Labels == nil {
		a.Labels = []string{}
	}
	return json.Marshal(a)
}

// Clone returns a deep copy so snapshots are never aliased by later edits.
func (i Issue) Clone() Issue {
	c := i
	if i.Assignee != nil {
		u := *i.Assignee
		c.Assignee = &u
	}
	if i.Reporter != nil {
		u := *i.Reporter
		c.Reporter = &u
	}
	if i.SprintID != nil {
		v := *i.SprintID
		c.SprintID = &v
	}
	if i.StoryPoints != nil {
		v := *i.StoryPoints
		c.StoryPoints = &v
	}
	if i.CostEstimate != nil {
		v := *i.CostEstimate
		c.CostEstimate = &v
	}
	c.Labels = append([]string{}, i.Labels...)
	return c
}

// SameContent reports whether two issues are equal ignoring rankIndex.
func SameContent(a, b Issue) bool {
	a.RankIndex, b.RankIndex = 0, 0
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

type Transition struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	ToStatusID       string `json:"toStatusId"`
	ToStatusName     string `json:"toStatusName"`
	ToStatusCategory string `json:"toStatusCategory"`
}

type Comment struct {
	ID        string `json:"id"`
	Author    User   `json:"author"`
	BodyMD    string `json:"bodyMd"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

type SyncInfo struct {
	Status           string `json:"status"`
	LastSyncedAt     string `json:"lastSyncedAt"`
	PendingMutations int    `json:"pendingMutations"`
	LastError        string `json:"lastError"`
}

// IntPtr and FloatPtr are small helpers for nullable JSON fields.
func IntPtr(v int) *int           { return &v }
func FloatPtr(v float64) *float64 { return &v }
