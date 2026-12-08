package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

type staticTokens struct {
	mu        sync.Mutex
	token     string
	refreshes int
}

func (s *staticTokens) Token(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token, nil
}

func (s *staticTokens) Refresh(_ context.Context, rejected string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshes++
	s.token = "fresh"
	return s.token, nil
}

type recorded struct {
	method, path, query, auth string
	body                      map[string]any
}

func newTestClient(t *testing.T, h http.HandlerFunc) (*Client, *[]recorded, *[]time.Duration) {
	var mu sync.Mutex
	var calls []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec := recorded{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization")}
		json.Unmarshal(b, &rec.body)
		mu.Lock()
		calls = append(calls, rec)
		mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c := NewClient("cloud-1", "https://acme.atlassian.net", &staticTokens{token: "tok"})
	c.BaseURL = srv.URL
	var sleeps []time.Duration
	c.Sleep = func(_ context.Context, d time.Duration) error { sleeps = append(sleeps, d); return nil }
	return c, &calls, &sleeps
}

func TestRetryOn429HonorsRetryAfter(t *testing.T) {
	n := 0
	c, calls, sleeps := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(429)
			return
		}
		if n == 2 {
			w.WriteHeader(503)
			return
		}
		json.NewEncoder(w).Encode([]map[string]any{{"id": "1", "name": "High"}})
	})
	var out []map[string]any
	if err := c.do(context.Background(), "GET", "/rest/api/3/priority", nil, nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 3 || (*sleeps)[0] != 3*time.Second || (*sleeps)[1] < 500*time.Millisecond {
		t.Fatalf("calls=%d sleeps=%v", len(*calls), *sleeps)
	}
}

func TestPostNotRetriedOn503ButRetriedOn429(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	err := c.TransitionIssue(context.Background(), "A-1", "21")
	if StatusCode(err) != 503 || len(*calls) != 1 {
		t.Fatalf("non-idempotent POST must not retry 503: err=%v calls=%d", err, len(*calls))
	}
	n := 0
	c2, calls2, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if n++; n == 1 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(204)
	})
	if err := c2.TransitionIssue(context.Background(), "A-1", "21"); err != nil || len(*calls2) != 2 {
		t.Fatalf("429 must retry: %v calls=%d", err, len(*calls2))
	}
}

func TestRefreshOn401(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fresh" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	})
	if err := c.MoveIssuesToBacklog(context.Background(), []string{"A-1"}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || (*calls)[1].auth != "Bearer fresh" {
		t.Fatalf("calls: %+v", *calls)
	}
	c2, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	if err := c2.MoveIssuesToBacklog(context.Background(), []string{"A-1"}); !errors.Is(err, ErrReauth) {
		t.Fatalf("second 401 should need reauth: %v", err)
	}
}

func TestAPIErrorMessages(t *testing.T) {
	c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"errorMessages":["Workflow rejected"],"errors":{"resolution":"Resolution is required."}}`))
	})
	err := c.TransitionIssue(context.Background(), "A-1", "41")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || err.Error() != "Workflow rejected; Resolution is required." {
		t.Fatalf("got %v", err)
	}
}

func fieldsHandler(w http.ResponseWriter) {
	json.NewEncoder(w).Encode([]map[string]any{
		{"id": "customfield_10020", "name": "Sprint", "schema": map[string]any{"type": "array", "custom": "com.pyxis.greenhopper.jira:gh-sprint"}},
		{"id": "customfield_10019", "name": "Rank", "schema": map[string]any{"type": "any", "custom": "com.pyxis.greenhopper.jira:gh-lexo-rank"}},
		{"id": "customfield_10016", "name": "Story point estimate", "schema": map[string]any{"type": "number"}},
	})
}

func rawIssueJSON(key, rank string, sprint any, points any) map[string]any {
	return map[string]any{"id": "1" + key[len(key)-1:], "key": key, "fields": map[string]any{
		"summary":           "Summary " + key,
		"description":       map[string]any{"type": "doc", "version": 1, "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Hi", "marks": []any{map[string]any{"type": "strong"}}}}}}},
		"status":            map[string]any{"id": "3", "name": "In Progress", "statusCategory": map[string]any{"key": "indeterminate"}},
		"issuetype":         map[string]any{"name": "Story", "iconUrl": "https://icon"},
		"priority":          map[string]any{"name": "High"},
		"assignee":          map[string]any{"accountId": "u1", "displayName": "Ada", "avatarUrls": map[string]string{"48x48": "https://a"}},
		"reporter":          nil,
		"labels":            []string{"x"},
		"parent":            map[string]any{"key": "E-1", "fields": map[string]any{"summary": "Epic One", "issuetype": map[string]any{"name": "Epic", "hierarchyLevel": 1}}},
		"created":           "2026-12-02T14:00:00.000+0000",
		"updated":           "2026-12-08T10:30:00.000-0600",
		"customfield_10019": rank,
		"customfield_10020": sprint,
		"customfield_10016": points,
	}}
}

func TestListBoardIssuesPaginatesAndParses(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/field":
			fieldsHandler(w)
		case strings.HasSuffix(r.URL.Path, "/sprint/5/issue"):
			if r.URL.Query().Get("startAt") == "0" {
				json.NewEncoder(w).Encode(map[string]any{"startAt": 0, "total": 2, "issues": []any{rawIssueJSON("A-2", "0|b", []any{map[string]any{"id": 5, "state": "active"}}, 3)}})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"startAt": 1, "total": 2, "issues": []any{rawIssueJSON("A-1", "0|a", []any{map[string]any{"id": 4, "state": "closed"}, map[string]any{"id": 5, "state": "active"}}, nil)}})
		case strings.HasSuffix(r.URL.Path, "/backlog"):
			json.NewEncoder(w).Encode(map[string]any{"startAt": 0, "total": 1, "issues": []any{rawIssueJSON("A-3", "0|c", nil, 1.5)}})
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	board := model.Board{BoardSummary: model.BoardSummary{ID: 9, Type: "scrum"}, EstimationField: "customfield_10016"}
	issues, err := c.ListBoardIssues(context.Background(), board, []model.Sprint{{ID: 5, State: "active"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(issues); strings.Join(got, ",") != "A-1,A-2,A-3" {
		t.Fatalf("rank order: %v", got)
	}
	a1, a3 := issues[0], issues[2]
	if *a1.SprintID != 5 || a1.StoryPoints != nil || a1.DescriptionMD != "**Hi**" || a1.EpicKey != "E-1" || a1.EpicName != "Epic One" ||
		a1.Assignee.AvatarURL != "https://a" || a1.Reporter != nil || a1.URL != "https://acme.atlassian.net/browse/A-1" ||
		a1.CreatedAt != "2026-12-02T14:00:00Z" || a1.UpdatedAt != "2026-12-08T16:30:00Z" || a1.StatusCategory != "indeterminate" || a1.BoardID != 9 {
		t.Fatalf("parsed A-1: %+v", a1)
	}
	if a3.SprintID != nil || *a3.StoryPoints != 1.5 {
		t.Fatalf("backlog issue: %+v", a3)
	}
	for _, call := range *calls {
		if strings.Contains(call.path, "/issue") && !strings.Contains(call.query, "customfield_10020") {
			t.Fatalf("sprint field not requested: %s", call.query)
		}
	}
}

func keys(issues []model.Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Key)
	}
	return out
}

func TestSearchJQLUsesNextPageToken(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/api/3/field":
			fieldsHandler(w)
		case "/rest/api/3/search/jql":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["nextPageToken"] == nil {
				json.NewEncoder(w).Encode(map[string]any{"issues": []any{rawIssueJSON("A-1", "0|a", nil, nil)}, "nextPageToken": "p2"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"issues": []any{rawIssueJSON("A-2", "0|b", nil, nil)}, "isLast": true})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	board := model.Board{BoardSummary: model.BoardSummary{ID: 9, ProjectKey: "A"}, FilterID: 77}
	issues, err := c.ListUpdatedIssues(context.Background(), board, time.Now().Add(-90*time.Second))
	if err != nil || len(issues) != 2 {
		t.Fatalf("%v %v", issues, err)
	}
	search := (*calls)[1]
	if search.method != "POST" || search.body["jql"] != `filter = 77 AND updated >= "-3m" ORDER BY Rank ASC` {
		t.Fatalf("search call: %+v", search)
	}
	for _, call := range *calls {
		if call.path == "/rest/api/3/search" {
			t.Fatal("deprecated /rest/api/3/search used")
		}
	}
}

func TestRankAndSprintMovesChunkBy50(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/3/field" {
			fieldsHandler(w)
			return
		}
		w.WriteHeader(204)
	})
	var ks []string
	for i := range 120 {
		ks = append(ks, fmt.Sprintf("A-%d", i))
	}
	ctx := context.Background()
	if err := c.MoveIssuesToSprint(ctx, 5, ks); err != nil {
		t.Fatal(err)
	}
	if err := c.RankIssues(ctx, model.Board{}, ks, "B-1", ""); err != nil {
		t.Fatal(err)
	}
	var sprintCalls, rankCalls []recorded
	for _, call := range *calls {
		switch call.path {
		case "/rest/agile/1.0/sprint/5/issue":
			sprintCalls = append(sprintCalls, call)
		case "/rest/agile/1.0/issue/rank":
			rankCalls = append(rankCalls, call)
		}
	}
	if len(sprintCalls) != 3 || len(sprintCalls[2].body["issues"].([]any)) != 20 {
		t.Fatalf("sprint chunks: %d", len(sprintCalls))
	}
	if len(rankCalls) != 3 || rankCalls[0].body["rankBeforeIssue"] != "B-1" || rankCalls[1].body["rankAfterIssue"] != "A-49" ||
		rankCalls[0].body["rankCustomFieldId"] != float64(10019) {
		t.Fatalf("rank chunks: %+v", rankCalls)
	}
}

func TestRankMultiStatusError(t *testing.T) {
	c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/3/field" {
			fieldsHandler(w)
			return
		}
		w.WriteHeader(207)
		w.Write([]byte(`{"entries":[{"issueKey":"A-1","status":200},{"issueKey":"A-2","status":400,"errors":["Issue is in a closed sprint"]}]}`))
	})
	if err := c.RankIssues(context.Background(), model.Board{}, []string{"A-1", "A-2"}, "B-1", ""); err == nil || !strings.Contains(err.Error(), "closed sprint") {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateIssueBody(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	desc, prio := "## Notes\n\nUpdated", "High"
	labels := []string{}
	board := model.Board{EstimationField: "customfield_10016"}
	err := c.UpdateIssue(context.Background(), board, "A-1", IssueUpdate{DescriptionMD: &desc, AssigneeSet: true, StoryPointsSet: true, Priority: &prio, Labels: &labels})
	if err != nil {
		t.Fatal(err)
	}
	f := (*calls)[0].body["fields"].(map[string]any)
	if (*calls)[0].method != "PUT" || (*calls)[0].path != "/rest/api/3/issue/A-1" {
		t.Fatalf("call: %+v", (*calls)[0])
	}
	assignee := f["assignee"].(map[string]any)
	if v, ok := assignee["accountId"]; !ok || v != nil {
		t.Fatalf("unassign must send accountId null: %v", f["assignee"])
	}
	if v, ok := f["customfield_10016"]; !ok || v != nil {
		t.Fatalf("clearing points must send null: %v", f)
	}
	if f["description"].(map[string]any)["type"] != "doc" || f["priority"].(map[string]any)["name"] != "High" || len(f["labels"].([]any)) != 0 {
		t.Fatalf("fields: %v", f)
	}
	if _, ok := f["summary"]; ok {
		t.Fatal("absent fields must not be sent")
	}
}

func TestGetBoardConfig(t *testing.T) {
	c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/agile/1.0/board/9":
			w.Write([]byte(`{"id":9,"name":"Eng","type":"scrum","location":{"projectKey":"ENG","projectName":"Engineering"}}`))
		case "/rest/agile/1.0/board/9/configuration":
			w.Write([]byte(`{"filter":{"id":"1234"},"columnConfig":{"columns":[{"name":"To Do","statuses":[{"id":"10000"}]},{"name":"Done","statuses":[{"id":"10002"}]}]},"estimation":{"type":"field","field":{"fieldId":"customfield_10016"}}}`))
		case "/rest/api/3/status":
			w.Write([]byte(`[{"id":"10000","name":"To Do","statusCategory":{"key":"new"}},{"id":"10002","name":"Done","statusCategory":{"key":"done"}}]`))
		case "/rest/api/3/field":
			fieldsHandler(w)
		}
	})
	b, err := c.GetBoard(context.Background(), 9)
	if err != nil {
		t.Fatal(err)
	}
	if b.FilterID != 1234 || b.ProjectKey != "ENG" || b.EstimationField != "customfield_10016" || len(b.Columns) != 2 ||
		b.Columns[1].ID != "col-1" || b.Columns[1].Statuses[0] != (model.Status{ID: "10002", Name: "Done", Category: "done"}) {
		t.Fatalf("board: %+v", b)
	}
}

func TestScopeMismatchReturnsAPIErrorWithoutRefresh(t *testing.T) {
	c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"code":401,"message":"Unauthorized; scope does not match"}`))
	})
	_, err := c.GetBoard(context.Background(), 9)
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, ErrReauth) {
		t.Fatalf("scope mismatch must not map to ErrReauth: %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden || !strings.Contains(err.Error(), "scope does not match") {
		t.Fatalf("expected 403 APIError with scope message, got %v", err)
	}
	if got := c.Tokens.(*staticTokens).refreshes; got != 0 {
		t.Fatalf("expected 0 refreshes on scope mismatch, got %d", got)
	}
}

func costFieldsHandler(w http.ResponseWriter) {
	json.NewEncoder(w).Encode([]map[string]any{
		{"id": "customfield_10016", "name": "Story point estimate", "schema": map[string]any{"type": "number"}},
		{"id": "customfield_20001", "name": "Cost Estimate", "schema": map[string]any{"type": "string"}},
		{"id": "customfield_20002", "name": "cost estimate", "schema": map[string]any{"type": "number"}},
		{"id": "customfield_20003", "name": "Estimated Cost", "schema": map[string]any{"type": "number"}},
	})
}

func TestCostEstimateFieldDiscoveredByName(t *testing.T) {
	cases := []struct {
		name    string
		handler func(http.ResponseWriter)
		want    string
	}{
		{"prefers estimated cost over cost estimate, ignores non-number", costFieldsHandler, "customfield_20003"},
		{"falls back to cost estimate", func(w http.ResponseWriter) {
			json.NewEncoder(w).Encode([]map[string]any{{"id": "customfield_30000", "name": "COST ESTIMATE", "schema": map[string]any{"type": "number"}}})
		}, "customfield_30000"},
		{"absent", fieldsHandler, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { tc.handler(w) })
			f, err := c.fieldIDs(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if f.CostEstimate != tc.want {
				t.Fatalf("cost field = %q, want %q", f.CostEstimate, tc.want)
			}
		})
	}
}

func TestCostEstimateParseUpdateCreate(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/field":
			costFieldsHandler(w)
		case r.URL.Path == "/rest/agile/1.0/board/9":
			w.Write([]byte(`{"id":9,"name":"Eng","type":"scrum","location":{"projectKey":"ENG"}}`))
		case r.URL.Path == "/rest/agile/1.0/board/9/configuration":
			w.Write([]byte(`{"filter":{"id":"1"},"columnConfig":{"columns":[]},"estimation":{"type":"field","field":{"fieldId":"customfield_10016"}}}`))
		case r.URL.Path == "/rest/api/3/status":
			w.Write([]byte(`[]`))
		case r.URL.Path == "/rest/api/3/search/jql":
			raw := rawIssueJSON("A-1", "0|a", nil, 3)
			raw["fields"].(map[string]any)["customfield_20003"] = 70.5
			json.NewEncoder(w).Encode(map[string]any{"issues": []any{raw, rawIssueJSON("A-2", "0|b", nil, nil)}, "isLast": true})
		case r.Method == http.MethodPost && r.URL.Path == "/rest/api/3/issue":
			w.Write([]byte(`{"id":"10","key":"A-9"}`))
		default:
			w.WriteHeader(204)
		}
	})
	ctx := context.Background()
	board, err := c.GetBoard(ctx, 9)
	if err != nil {
		t.Fatal(err)
	}
	if board.CostEstimateField != "customfield_20003" {
		t.Fatalf("board cost field: %q", board.CostEstimateField)
	}
	issues, err := c.GetIssues(ctx, board, []string{"A-1", "A-2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 || issues[0].CostEstimate == nil || *issues[0].CostEstimate != 70.5 || issues[1].CostEstimate != nil {
		t.Fatalf("parsed cost: %+v", issues)
	}
	var search recorded
	for _, call := range *calls {
		if call.path == "/rest/api/3/search/jql" {
			search = call
		}
	}
	if !strings.Contains(fmt.Sprint(search.body["fields"]), "customfield_20003") {
		t.Fatalf("cost field not requested: %v", search.body["fields"])
	}

	*calls = nil
	if err := c.UpdateIssue(ctx, board, "A-1", IssueUpdate{CostEstimateSet: true, CostEstimate: model.FloatPtr(120)}); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateIssue(ctx, model.Board{}, "A-2", IssueUpdate{CostEstimateSet: true}); err != nil {
		t.Fatal(err)
	}
	set := (*calls)[0].body["fields"].(map[string]any)
	if set["customfield_20003"] != 120.0 {
		t.Fatalf("set cost: %v", set)
	}
	cleared := (*calls)[1].body["fields"].(map[string]any)
	if v, ok := cleared["customfield_20003"]; !ok || v != nil {
		t.Fatalf("clearing cost via discovered field must send null: %v", cleared)
	}

	*calls = nil
	if _, err := c.CreateIssue(ctx, board, CreateIssueInput{Summary: "New", IssueType: "Task", CostEstimate: model.FloatPtr(45)}); err != nil {
		t.Fatal(err)
	}
	created := (*calls)[0]
	if created.method != http.MethodPost || created.body["fields"].(map[string]any)["customfield_20003"] != 45.0 {
		t.Fatalf("create body: %+v", created)
	}
}

func TestUpdateCostEstimateWithoutFieldFails(t *testing.T) {
	c, calls, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/3/field" {
			fieldsHandler(w)
			return
		}
		w.WriteHeader(204)
	})
	err := c.UpdateIssue(context.Background(), model.Board{}, "A-1", IssueUpdate{CostEstimateSet: true, CostEstimate: model.FloatPtr(5)})
	if err == nil {
		t.Fatal("expected an error when the site has no cost field")
	}
	for _, call := range *calls {
		if call.method == http.MethodPut {
			t.Fatalf("must not write without a cost field: %+v", call)
		}
	}
}
