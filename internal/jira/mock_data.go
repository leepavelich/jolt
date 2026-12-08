package jira

import (
	"fmt"
	"time"

	"github.com/leepavelich/jolt/internal/model"
)

type seedIssue struct {
	num      int
	summary  string
	typ      string
	priority string
	status   model.Status
	sprint   int
	points   float64
	assignee string
	reporter string
	labels   []string
	epic     string
	desc     string
	comments [][2]string
}

var mockTeam = []model.User{
	MockUser,
	{AccountID: "demo-priya", DisplayName: "Priya Shah", Email: "priya@jolt.dev"},
	{AccountID: "demo-marcus", DisplayName: "Marcus Chen", Email: "marcus@jolt.dev"},
	{AccountID: "demo-sofia", DisplayName: "Sofia Martinez", Email: "sofia@jolt.dev"},
	{AccountID: "demo-dmitri", DisplayName: "Dmitri Volkov", Email: "dmitri@jolt.dev"},
	{AccountID: "demo-hannah", DisplayName: "Hannah Okafor", Email: "hannah@jolt.dev"},
	{AccountID: "demo-sam", DisplayName: "Sam Taylor", Email: "sam@jolt.dev"},
}

var mockEpics = map[string]string{
	"CORE-100": "Q4 Performance",
	"CORE-101": "Realtime Collaboration",
	"CORE-102": "Auth Hardening",
	"INFRA-20": "Platform Reliability",
}

// mockCostByPoints gives demo issues a cost estimate in dollars that scales
// with their story points.
var mockCostByPoints = map[float64]float64{1: 25, 2: 45, 3: 70, 5: 120, 8: 190, 13: 310}

const (
	sprint24 = 241
	sprint25 = 251
)

func (m *Mock) seed(now time.Time) {
	m.users = append([]model.User{}, mockTeam...)
	core := model.Board{
		BoardSummary:      model.BoardSummary{ID: 1, Name: "Core Platform", Type: "scrum", ProjectKey: "CORE", ProjectName: "Core Platform"},
		EstimationField:   mockSPField,
		CostEstimateField: mockCostField,
		Columns: []model.Column{
			{ID: "col-0", Name: "To Do", Statuses: []model.Status{stToDo}},
			{ID: "col-1", Name: "In Progress", Statuses: []model.Status{stProgress}},
			{ID: "col-2", Name: "In Review", Statuses: []model.Status{stReview}},
			{ID: "col-3", Name: "Done", Statuses: []model.Status{stDone}},
		},
	}
	infra := model.Board{
		BoardSummary:      model.BoardSummary{ID: 2, Name: "Infra & Ops", Type: "kanban", ProjectKey: "INFRA", ProjectName: "Infrastructure & Operations"},
		EstimationField:   mockSPField,
		CostEstimateField: mockCostField,
		Columns: []model.Column{
			{ID: "col-0", Name: "Triage", Statuses: []model.Status{stTriage}},
			{ID: "col-1", Name: "In Progress", Statuses: []model.Status{stProgress}},
			{ID: "col-2", Name: "Verifying", Statuses: []model.Status{stVerifying}},
			{ID: "col-3", Name: "Done", Statuses: []model.Status{stDone}},
		},
	}
	m.boards = []model.Board{core, infra}
	start := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.UTC).AddDate(0, 0, -7)
	m.sprints[core.ID] = []model.Sprint{
		{ID: sprint24, BoardID: core.ID, Name: "Sprint 24", State: "active", StartDate: start.Format(time.RFC3339),
			EndDate: start.AddDate(0, 0, 14).Add(8 * time.Hour).Format(time.RFC3339), Goal: "Ship instant board hydration and the token refresh fix"},
		{ID: sprint25, BoardID: core.ID, Name: "Sprint 25", State: "future", Goal: "Offline-tolerant mutations"},
	}

	m.keySeq["CORE"] = 165
	m.keySeq["INFRA"] = 40
	for i, si := range append(coreSeed(), infraSeed()...) {
		project := "CORE"
		if si.num < 100 {
			project = "INFRA"
		}
		key := fmt.Sprintf("%s-%d", project, si.num)
		created := now.Add(-time.Duration(30-i%30) * 24 * time.Hour).Add(-time.Duration(i) * time.Hour)
		updated := now.Add(-time.Duration(i*37) * time.Minute)
		iss := &model.Issue{
			ID: fmt.Sprint(10000 + si.num + map[string]int{"CORE": 0, "INFRA": 1000}[project]), Key: key,
			Summary: si.summary, DescriptionMD: si.desc, IssueType: si.typ, Priority: si.priority,
			StatusID: si.status.ID, StatusName: si.status.Name, StatusCategory: si.status.Category,
			Labels: append([]string{}, si.labels...), URL: mockSiteURL + "/browse/" + key,
			CreatedAt: created.Format(time.RFC3339), UpdatedAt: updated.Format(time.RFC3339),
		}
		if si.sprint != 0 {
			iss.SprintID = model.IntPtr(si.sprint)
		}
		if si.points > 0 {
			iss.StoryPoints = model.FloatPtr(si.points)
			if cost, ok := mockCostByPoints[si.points]; ok {
				iss.CostEstimate = model.FloatPtr(cost)
			}
		}
		if si.assignee != "" {
			iss.Assignee = m.teamUser(si.assignee)
		}
		rep := si.reporter
		if rep == "" {
			rep = "demo-priya"
		}
		iss.Reporter = m.teamUser(rep)
		if si.epic != "" {
			iss.EpicKey, iss.EpicName = si.epic, mockEpics[si.epic]
		}
		m.issues[key] = iss
		m.ranks[key] = rankBase + rankGap*int64(i)
		m.updated[key] = updated
		for j, c := range si.comments {
			m.addComment(key, *m.teamUser(c[0]), c[1], updated.Add(-time.Duration(len(si.comments)-j)*3*time.Hour))
		}
	}
}

func (m *Mock) teamUser(id string) *model.User {
	for _, u := range m.users {
		if u.AccountID == id {
			c := u
			return &c
		}
	}
	return nil
}

func coreSeed() []seedIssue {
	return []seedIssue{
		{num: 142, summary: "Cache board hydration payload in SQLite", typ: "Story", priority: "High", status: stProgress, sprint: sprint24, points: 5,
			assignee: "demo-priya", labels: []string{"backend", "perf"}, epic: "CORE-100",
			desc:     "## Goal\n\nOpening a board should render from the local cache in **under 50ms**, then reconcile with Jira in the background.\n\n## Approach\n\n1. Persist boards, sprints and issues in SQLite (WAL mode)\n2. Serve `GET /api/boards/{id}/state` straight from the cache\n3. Kick off a delta sync when the cache is older than the sync interval\n\n## Acceptance criteria\n\n- [x] Cold start hydrates from Jira\n- [ ] Warm start never blocks on Jira\n- [ ] Delta sync uses `updated >= -2m`",
			comments: [][2]string{{"demo-marcus", "Can we key the cache by `(site_id, board_id)` so multi-site users don't collide?"}, {"demo-priya", "Yes, that's how the schema is laid out. PR going up this afternoon."}}},
		{num: 143, summary: "Debounce SSE reconnect storms after laptop sleep", typ: "Bug", priority: "High", status: stToDo, sprint: sprint24, points: 3,
			assignee: "demo-marcus", reporter: "demo-hannah", labels: []string{"frontend", "sse"},
			desc: "When a laptop wakes from sleep every open tab reconnects at once and refetches full board state.\n\n### Steps to reproduce\n\n1. Open three boards in separate tabs\n2. Sleep the laptop for 10+ minutes\n3. Wake it and watch the network panel\n\n### Expected\n\nReconnects are jittered and reuse `Last-Event-ID`.\n\n```js\nconst delay = Math.min(30_000, 500 * 2 ** attempt) + Math.random() * 250;\n```"},
		{num: 144, summary: "Rotate OAuth refresh tokens without racing parallel requests", typ: "Bug", priority: "Highest", status: stReview, sprint: sprint24, points: 5,
			assignee: MockUser.AccountID, reporter: "demo-dmitri", labels: []string{"auth", "backend"}, epic: "CORE-102",
			desc:     "Atlassian **rotates refresh tokens**: using one invalidates it. Two concurrent API calls that both see an expired access token refresh twice, and the loser logs the user out.\n\n> Refresh token rotation is enabled for all 3LO apps.\n\n### Fix\n\n- Per-session mutex around refresh\n- Re-read the session after acquiring the lock\n- Persist access token, refresh token and expiry in one `UPDATE`",
			comments: [][2]string{{"demo-dmitri", "Repro'd with 8 parallel board loads: 1 in 5 sessions dropped."}, {MockUser.AccountID, "Fix is in review, added a race test that hammers `Token()` from 50 goroutines."}}},
		{num: 145, summary: "Keyboard shortcuts for moving cards between columns", typ: "Story", priority: "Medium", status: stToDo, sprint: sprint24, points: 3,
			assignee: "demo-sofia", labels: []string{"frontend", "a11y"},
			desc: "Power users want to triage without the mouse.\n\n| Key | Action |\n| --- | --- |\n| `j` / `k` | Next / previous card |\n| `[` / `]` | Move card left / right |\n| `e` | Edit summary |\n\nAll shortcuts must be announced to screen readers."},
		{num: 146, summary: "Add p95 latency panel to the ops dashboard", typ: "Task", priority: "Medium", status: stDone, sprint: sprint24, points: 2,
			assignee: "demo-dmitri", labels: []string{"observability"}, epic: "CORE-100",
			desc: "Track p50/p95/p99 for board hydration and mutation commit latency."},
		{num: 147, summary: "Sprint totals go stale after bulk moving issues", typ: "Bug", priority: "High", status: stProgress, sprint: sprint24, points: 3,
			assignee: "demo-hannah", reporter: "demo-sam", labels: []string{"frontend", "needs-resolution"},
			desc:     "After multi-selecting 12 issues and dragging them into Sprint 25, the sprint header still shows the old point total until refresh.\n\n**Workflow note:** this ticket is labeled `needs-resolution`, so Jira requires it to pass through *In Review* before *Done*. Try dragging it straight to Done to see Jolt roll back.",
			comments: [][2]string{{"demo-sam", "Customer escalation from Acme, please prioritize."}}},
		{num: 148, summary: "Virtualize backlog list for 5k+ issue projects", typ: "Story", priority: "High", status: stToDo, sprint: sprint24, points: 8,
			assignee: "demo-priya", labels: []string{"frontend", "perf"}, epic: "CORE-100",
			desc: "The backlog renders every row. With 5,000 issues the first paint is 1.8s on an M1.\n\n- Windowed rendering with a fixed row height\n- Keep drag and drop working across the window boundary\n- Preserve keyboard focus while scrolling"},
		{num: 149, summary: "Write runbook for Jira rate-limit incidents", typ: "Task", priority: "Low", status: stReview, sprint: sprint24, points: 1,
			assignee: "demo-sam", labels: []string{"docs"},
			desc: "Document how to read `Retry-After`, where the backoff lives and which dashboard shows 429 rates."},
		{num: 150, summary: "Presence avatars on the board header", typ: "Story", priority: "Medium", status: stProgress, sprint: sprint24, points: 5,
			assignee: "demo-sofia", reporter: MockUser.AccountID, labels: []string{"frontend", "realtime"}, epic: "CORE-101",
			desc: "Show who else is viewing the board, fed by the SSE hub's subscriber list."},
		{num: 151, summary: "Lexorank collision when ranking to the very top", typ: "Bug", priority: "Medium", status: stDone, sprint: sprint24, points: 2,
			assignee: "demo-marcus", labels: []string{"backend"},
			desc: "Ranking above the first issue in a bucket produced a duplicate rank. Fixed by rebalancing when no gap remains."},
		{num: 152, summary: "Escape ADF code marks containing backticks", typ: "Bug", priority: "Low", status: stToDo, sprint: sprint24, points: 1,
			labels: []string{"backend", "adf", "needs-resolution"},
			desc:   "Inline code like ``` `a` ``` round-trips to broken Markdown. Use a longer backtick fence when the code contains backticks."},
		{num: 153, summary: "Offline queue for mutations made while disconnected", typ: "Story", priority: "High", status: stToDo, sprint: sprint25, points: 8,
			assignee: MockUser.AccountID, labels: []string{"frontend", "realtime"}, epic: "CORE-101",
			desc: "## Problem\n\nOn flaky Wi-Fi, drags fail and roll back.\n\n## Proposal\n\nQueue mutations in IndexedDB and replay them in order on reconnect, surfacing conflicts in a toast."},
		{num: 154, summary: "Per-board WIP limits with soft warnings", typ: "Story", priority: "Medium", status: stToDo, sprint: sprint25, points: 5,
			assignee: "demo-hannah", labels: []string{"frontend"},
			desc: "Read column min/max from the board configuration and tint the column header when over the limit."},
		{num: 155, summary: "SAML login for enterprise tenants", typ: "Story", priority: "High", status: stToDo, sprint: sprint25, points: 8,
			assignee: "demo-dmitri", labels: []string{"auth"}, epic: "CORE-102",
			desc: "Support SP-initiated SAML in front of the Atlassian OAuth flow for self-hosted deployments."},
		{num: 156, summary: "Batch transitions endpoint for multi-select drag", typ: "Story", priority: "Medium", status: stToDo, sprint: sprint25, points: 3,
			assignee: "demo-priya", labels: []string{"backend"},
			desc: "Jira has no bulk transition API, so fan out with bounded concurrency (4) and report per-issue results."},
		{num: 157, summary: "Flaky e2e: drag card across swimlanes", typ: "Bug", priority: "Medium", status: stToDo, sprint: sprint25, points: 2,
			assignee: "demo-sam", labels: []string{"testing", "needs-resolution"},
			desc: "Fails ~1 in 30 runs on CI. Likely the drop target measures before the lane finishes expanding."},
		{num: 158, summary: "Audit log export to CSV", typ: "Task", priority: "Low", status: stToDo, sprint: sprint25, points: 3,
			labels: []string{"backend"}, desc: "Export the mutation outbox as CSV for compliance reviews."},
		{num: 159, summary: "Dark mode polish for issue detail drawer", typ: "Story", priority: "Low", status: stToDo, points: 2,
			labels: []string{"frontend", "design"}, desc: "Contrast on secondary text is 3.9:1, below WCAG AA."},
		{num: 160, summary: "Investigate memory growth in SSE hub after 48h", typ: "Bug", priority: "Medium", status: stToDo,
			assignee: "demo-marcus", labels: []string{"backend", "sse"},
			desc: "RSS grows ~40MB/day. Suspect subscribers that never unregister after a write error.\n\n```go\nselect {\ncase sub.ch <- ev:\ndefault:\n\t// slow client: drop and disconnect\n}\n```"},
		{num: 161, summary: "Swimlanes by assignee", typ: "Story", priority: "Medium", status: stToDo, points: 5,
			labels: []string{"frontend"}, desc: "Group board rows by assignee with an *Unassigned* lane at the bottom."},
		{num: 162, summary: "Adopt range-over-func iterators in the store", typ: "Task", priority: "Low", status: stToDo, points: 2,
			assignee: "demo-dmitri", labels: []string{"backend", "tech-debt"}, desc: "Replace slice-returning scans with `iter.Seq2` where callers stream."},
		{num: 163, summary: "Slack notification when a sprint is at risk", typ: "Story", priority: "Low", status: stToDo, points: 5,
			labels: []string{"integrations"}, desc: "Post to the team channel when remaining points exceed remaining capacity by 20%."},
		{num: 164, summary: "Rate-limit aware backoff in the Jira client", typ: "Story", priority: "High", status: stToDo, points: 3,
			assignee: "demo-priya", labels: []string{"backend", "perf"}, epic: "CORE-100",
			desc: "Honor `Retry-After` on 429 and back off exponentially on 502/503 with jitter."},
		{num: 165, summary: "Inline story point editing on backlog rows", typ: "Story", priority: "Medium", status: stToDo, points: 2,
			assignee: "demo-sofia", labels: []string{"frontend"}, desc: "Click the estimate pill to edit; Enter saves, Escape cancels."},
	}
}

func infraSeed() []seedIssue {
	return []seedIssue{
		{num: 31, summary: "Rotate TLS certificates on edge load balancers", typ: "Task", priority: "High", status: stProgress, points: 2,
			assignee: "demo-dmitri", reporter: "demo-hannah", labels: []string{"security"}, epic: "INFRA-20",
			desc: "Certificates expire in **12 days**. Rotate via cert-manager and verify OCSP stapling."},
		{num: 32, summary: "Postgres 17 upgrade rehearsal on staging", typ: "Task", priority: "Medium", status: stTriage, points: 5,
			assignee: "demo-hannah", labels: []string{"database"},
			desc: "1. Snapshot staging\n2. `pg_upgrade --link`\n3. Run the replay suite\n4. Record downtime"},
		{num: 33, summary: "Dedupe disk-space pages in PagerDuty", typ: "Bug", priority: "High", status: stVerifying, points: 3,
			assignee: "demo-sam", labels: []string{"alerts"}, desc: "One full disk paged 14 times overnight. Group by host and mount."},
		{num: 34, summary: "Terraform state lock contention in CI", typ: "Bug", priority: "Medium", status: stTriage, points: 3,
			labels: []string{"terraform", "ci"}, desc: "Parallel plan jobs fight over the DynamoDB lock. Serialize applies per workspace."},
		{num: 35, summary: "Move build cache to object storage", typ: "Task", priority: "Low", status: stDone, points: 2,
			assignee: "demo-marcus", labels: []string{"ci", "cost"}, desc: "Cut cache egress costs by ~60%."},
		{num: 36, summary: "Grafana dashboard for SSE connection counts", typ: "Task", priority: "Medium", status: stProgress, points: 2,
			assignee: "demo-priya", labels: []string{"observability"}, epic: "INFRA-20", desc: "Per-board subscriber gauges plus dropped-slow-client counters."},
		{num: 37, summary: "Backup restore drill for the analytics cluster", typ: "Task", priority: "High", status: stTriage, points: 5,
			assignee: "demo-dmitri", labels: []string{"database", "needs-resolution"},
			desc: "Quarterly drill. Labeled `needs-resolution`: must pass through **Verifying** before Done."},
		{num: 38, summary: "Kubernetes node pool rollout", typ: "Task", priority: "Medium", status: stVerifying, points: 3,
			assignee: "demo-hannah", labels: []string{"kubernetes"}, desc: "Surge one pool at a time; watch PodDisruptionBudgets."},
		{num: 39, summary: "Reduce NAT gateway egress costs", typ: "Story", priority: "Low", status: stTriage,
			labels: []string{"cost"}, desc: "Route S3 traffic through a gateway endpoint."},
		{num: 40, summary: "Investigate 502s from the Atlassian API proxy", typ: "Bug", priority: "Highest", status: stProgress, points: 3,
			assignee: MockUser.AccountID, labels: []string{"networking", "needs-resolution"}, epic: "INFRA-20",
			desc:     "Spikes of 502 between 09:00 and 09:15 UTC. Jolt retries them with backoff, but we should find the source.",
			comments: [][2]string{{"demo-sam", "Correlates with the nightly batch export finishing."}}},
	}
}
