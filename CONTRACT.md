# Jolt API & SSE Contract

This document defines the exact JSON API and Server-Sent Events (SSE) contract between the Go backend (`internal/server`) and the React/Vite frontend (`web/`).

## 1. Auth & Session Endpoints

### `GET /api/me`
Returns auth status, OAuth configuration state, current user, accessible Jira sites, and selected site.
```json
{
  "authenticated": true,
  "oauthConfigured": true,
  "authMode": "broker",
  "authBrokerUrl": "https://jolt-auth-broker.example.workers.dev",
  "canConfigureAuth": true,
  "demoMode": false,
  "callbackUrl": "http://localhost:8080/auth/callback",
  "requiredScopes": [
    "offline_access",
    "read:jira-work",
    "write:jira-work",
    "read:jira-user",
    "read:project:jira",
    "read:issue-details:jira",
    "read:jql:jira",
    "read:board-scope:jira-software",
    "read:board-scope.admin:jira-software",
    "write:board-scope:jira-software",
    "read:sprint:jira-software",
    "write:sprint:jira-software",
    "read:issue:jira-software",
    "write:issue:jira-software"
  ],
  "user": {
    "accountId": "5b10ac8d82e05b22cc7d4ef5",
    "displayName": "Lee Pavelich",
    "email": "lee@example.com",
    "avatarUrl": "https://..."
  },
  "sites": [
    {
      "id": "cloud-id-123",
      "name": "My Site",
      "url": "https://mysite.atlassian.net",
      "avatarUrl": "https://..."
    }
  ],
  "activeSiteId": "cloud-id-123"
}
```
When unauthenticated, returns `200 OK` with `"authenticated": false`, `"user": null`, `"sites": []`, `"activeSiteId": ""` (still including the auth fields, `demoMode`, `callbackUrl` and `requiredScopes` so the setup/login screen renders cleanly).

Auth fields:

| Field | Meaning |
|---|---|
| `authMode` | `"broker"` (sign in through a jolt auth broker, no client secret on this machine), `"direct"` (this install's own Atlassian client ID + secret) or `"none"` |
| `authBrokerUrl` | Broker base URL in broker mode, otherwise `""` |
| `oauthConfigured` | `authMode != "none"` |
| `canConfigureAuth` | `false` when the server runs with `JOLT_LOCK_AUTH_CONFIG=1`; the UI should then hide sign-in settings |

The client secret is never returned.

### `POST /api/auth/config`
Chooses the sign-in method from the app. The choice is saved in SQLite and applies immediately (no restart). Returns `403` when `canConfigureAuth` is `false`, `400` for invalid input, otherwise `200 OK` with the full `GET /api/me` body.

```json
{ "mode": "broker", "brokerUrl": "https://jolt-auth-broker.example.workers.dev" }
{ "mode": "direct", "clientId": "...", "clientSecret": "..." }
{ "mode": "clear" }
```

- `broker`: `brokerUrl` must be `https://` (or `http://localhost` / `http://127.0.0.1`), without credentials, query or fragment; a trailing slash is dropped. Rejected when Jolt's own callback is not `http://localhost:<port>` or `http://127.0.0.1:<port>`, because brokers only redirect there.
- `direct`: `clientId` and `clientSecret` are both required.
- `clear`: forgets the saved choice and returns to the environment/flag configuration (which may be `"none"`).

At startup, saved settings are used only when the environment and flags do not set `JOLT_AUTH_BROKER_URL` / `--auth-broker-url` or both `ATLASSIAN_CLIENT_ID` and `ATLASSIAN_CLIENT_SECRET`. A broker URL baked in at build time (`DefaultAuthBrokerURL`) does not count as explicit, so saved settings override it.

### `GET /auth/login`
Generates a `state` and a PKCE verifier, stores `state.verifier` in a 10-minute `HttpOnly; SameSite=Lax` cookie (`jolt_oauth_state`, path `/auth`) and redirects (`302`):
- **direct:** to `https://auth.atlassian.com/authorize` (Atlassian 3LO has no PKCE, so the challenge is not sent; the confidential client secret protects the code).
- **broker:** to `{brokerUrl}/login?redirect_uri={callbackUrl}&code_challenge={S256 challenge}&state={state}`.

### `GET /auth/callback`
Checks `state` against the cookie, then exchanges the code: **direct** at `https://auth.atlassian.com/oauth/token` with the client secret; **broker** at `POST {brokerUrl}/token` with `{"grant_type":"authorization_code","code":...,"code_verifier":...}`. Then fetches `/oauth/token/accessible-resources` + `/rest/api/3/myself`, persists the session in SQLite, sets the `HttpOnly; SameSite=Lax` cookie (`jolt_session`) and redirects to `/`. Token refreshes go to the same endpoint (broker: `{"grant_type":"refresh_token","refresh_token":...}`).

### `POST /auth/demo`
Enabled when server runs with `--demo` or `JOLT_DEMO=1` (or `JOLT_ALLOW_DEMO=1`). Creates a demo session backed by the in-memory mock Jira provider and returns `200 OK` `{ "ok": true }`.

### `POST /auth/logout`
Clears session cookie and deletes session from SQLite. Returns `{ "ok": true }`.

### `POST /api/sites/select`
Body: `{ "siteId": "cloud-id-123" }`
Switches active Jira site for the session and triggers board refresh. Returns `{ "ok": true, "activeSiteId": "..." }`.

---

## 2. Boards & Hydrated Workspace State

### `GET /api/boards`
Returns cached (or freshly fetched) Jira boards for the active site.
```json
{
  "boards": [
    {
      "id": 42,
      "name": "Engineering Scrum",
      "type": "scrum",
      "projectKey": "ENG",
      "projectName": "Engineering"
    }
  ]
}
```

### `GET /api/boards/{boardId}/state`
**Single-shot hydration endpoint** returning everything needed to render both Board view and Backlog/Sprint Planning view with 0ms client latency.
Query params: optional `?refresh=1` to trigger an immediate background sync.
```json
{
  "board": {
    "id": 42,
    "name": "Engineering Scrum",
    "type": "scrum",
    "projectKey": "ENG",
    "projectName": "Engineering",
    "estimationField": "customfield_10016",
    "costEstimateField": "customfield_10050",
    "columns": [
      {
        "id": "col-0",
        "name": "To Do",
        "statuses": [
          { "id": "10000", "name": "To Do", "category": "new" }
        ]
      },
      {
        "id": "col-1",
        "name": "In Progress",
        "statuses": [
          { "id": "3", "name": "In Progress", "category": "indeterminate" }
        ]
      },
      {
        "id": "col-2",
        "name": "In Review",
        "statuses": [
          { "id": "10001", "name": "In Review", "category": "indeterminate" }
        ]
      },
      {
        "id": "col-3",
        "name": "Done",
        "statuses": [
          { "id": "10002", "name": "Done", "category": "done" }
        ]
      }
    ]
  },
  "sprints": [
    {
      "id": 101,
      "boardId": 42,
      "name": "Sprint 24",
      "state": "active",
      "startDate": "2026-12-01T09:00:00Z",
      "endDate": "2026-12-15T17:00:00Z",
      "goal": "Ship v2 onboarding"
    },
    {
      "id": 102,
      "boardId": 42,
      "name": "Sprint 25",
      "state": "future",
      "startDate": "",
      "endDate": "",
      "goal": ""
    }
  ],
  "issues": [
    {
      "id": "10501",
      "key": "ENG-142",
      "boardId": 42,
      "summary": "Speed up Jira board rendering",
      "descriptionMd": "Full markdown representation of ADF...",
      "statusId": "3",
      "statusName": "In Progress",
      "statusCategory": "indeterminate",
      "issueType": "Story",
      "issueTypeIcon": "",
      "priority": "High",
      "assignee": {
        "accountId": "5b10ac8d82e05b22cc7d4ef5",
        "displayName": "Lee Pavelich",
        "email": "lee@example.com",
        "avatarUrl": ""
      },
      "reporter": {
        "accountId": "acc-2",
        "displayName": "Alex Rivera",
        "email": "alex@example.com",
        "avatarUrl": ""
      },
      "sprintId": 101,
      "storyPoints": 3,
      "costEstimate": 70,
      "labels": ["frontend", "perf"],
      "epicKey": "ENG-100",
      "epicName": "Q4 Performance",
      "rank": "0|i00007:",
      "rankIndex": 0,
      "url": "https://mysite.atlassian.net/browse/ENG-142",
      "createdAt": "2026-12-02T14:00:00Z",
      "updatedAt": "2026-12-08T10:30:00Z"
    }
  ],
  "users": [
    {
      "accountId": "5b10ac8d82e05b22cc7d4ef5",
      "displayName": "Lee Pavelich",
      "email": "lee@example.com",
      "avatarUrl": ""
    }
  ],
  "issueTypes": ["Story", "Bug", "Task", "Sub-task"],
  "priorities": ["Highest", "High", "Medium", "Low", "Lowest"],
  "sync": {
    "status": "idle",
    "lastSyncedAt": "2026-12-08T11:55:00Z",
    "pendingMutations": 0,
    "lastError": ""
  }
}
```
Notes:
- `sprintId`: `null` (or `0` omitted -> use `null` in JSON) means the issue is in the **Backlog**.
- `storyPoints`: `number | null`.
- `costEstimate`: `number | null`, read from the site's number field named "Estimated Cost" or "Cost Estimate" (case-insensitive, discovered from `/rest/api/3/field`). `board.costEstimateField` is that field's ID, omitted when the site has none.
- `assignee` / `reporter`: object or `null`.
- `rankIndex`: integer reflecting board rank order (0, 1, 2, ...) so client sorting is deterministic and O(n log n) without parsing Jira lexorank strings; updated immediately on local rank mutations.

### `POST /api/boards/{boardId}/sync`
Triggers an immediate sync of the board in the background (or waits if `?wait=1`). Returns `{ "ok": true }`.

---

## 3. Issue Mutations (Optimistic Local Apply + Async Jira Write Queue)

All mutation endpoints return **immediately** (`200 OK`) after updating the local SQLite cache and enqueueing the Jira API call in the write-behind queue. Each response includes:
```json
{
  "mutationId": "mut_01abc...",
  "issue": { "...updated Issue..." }
}
```
(Or `{ "mutationId": "...", "issues": [...] }` for bulk endpoints.)
When the background Jira API call succeeds or fails, the Go server broadcasts an SSE event (`mutation.committed` or `mutation.failed` with rollback state!).

### `POST /api/issues/{key}/transition`
Move an issue to a target status (or target column's first/preferred status) AND optionally rank it in the same gesture!
Body:
```json
{
  "boardId": 42,
  "targetStatusId": "10001",
  "targetStatusName": "In Review",
  "rankBeforeKey": "ENG-145",
  "rankAfterKey": ""
}
```
- Backend updates local issue status (and `rankIndex` if `rankBeforeKey`/`rankAfterKey` provided) immediately.
- Worker finds the valid Jira transition ID matching `targetStatusId` (or `targetStatusName`), executes `POST /rest/api/3/issue/{key}/transitions`, and if ranking was requested, executes `PUT /rest/agile/1.0/issue/rank`.

### `POST /api/issues/{key}/rank`
Reorder an issue within a column, sprint, or backlog.
Body:
```json
{
  "boardId": 42,
  "rankBeforeKey": "ENG-140",
  "rankAfterKey": ""
}
```

### `POST /api/issues/move-sprint`
Single or **bulk** move of up to 50 issues to a sprint OR to the backlog!
Body:
```json
{
  "boardId": 42,
  "issueKeys": ["ENG-142", "ENG-143"],
  "sprintId": 102,
  "rankBeforeKey": "",
  "rankAfterKey": ""
}
```
- `sprintId: null` moves the issues to the **Backlog** (`POST /rest/agile/1.0/backlog/issue`).
- `sprintId: 102` moves the issues into Sprint 102 (`POST /rest/agile/1.0/sprint/102/issue`), batching up to 50 keys per Jira call.

### `PATCH /api/issues/{key}`
Partial update of issue fields. Only present fields are updated (use explicit `null` to clear `assigneeAccountId`, `storyPoints` or `costEstimate`).
Body:
```json
{
  "boardId": 42,
  "summary": "Updated summary",
  "descriptionMd": "## Notes\n\nUpdated description",
  "assigneeAccountId": "5b10ac8d82e05b22cc7d4ef5",
  "storyPoints": 5,
  "costEstimate": 120,
  "priority": "High",
  "labels": ["frontend", "urgent"]
}
```

### `POST /api/boards/{boardId}/issues`
Create a new issue on the board (optionally directly inside a sprint).
Body:
```json
{
  "summary": "Fix OAuth refresh race",
  "descriptionMd": "Details here...",
  "issueType": "Task",
  "priority": "Medium",
  "assigneeAccountId": "5b10ac8d82e05b22cc7d4ef5",
  "storyPoints": 2,
  "costEstimate": 45,
  "sprintId": 101,
  "labels": ["backend"]
}
```
Returns `201 Created` with `{ "issue": { ... } }` (creates synchronously against Jira so the real Jira key is returned immediately, typically ~250ms, and inserts into SQLite cache + broadcasts `issue.created`).

### `GET /api/issues/{key}/transitions`
Returns available workflow transitions for an issue (cached per site/issue-type/status or fetched live).
```json
{
  "transitions": [
    { "id": "21", "name": "Start Progress", "toStatusId": "3", "toStatusName": "In Progress", "toStatusCategory": "indeterminate" }
  ]
}
```

### `GET /api/issues/{key}/comments`
Fetches comments for an issue (cached/live) with Markdown body.
```json
{
  "comments": [
    {
      "id": "c-1",
      "author": { "accountId": "...", "displayName": "Lee Pavelich", "avatarUrl": "" },
      "bodyMd": "Looks good to ship!",
      "createdAt": "2026-12-08T10:00:00Z",
      "updatedAt": "2026-12-08T10:00:00Z"
    }
  ]
}
```

### `POST /api/issues/{key}/comments`
Body: `{ "bodyMd": "Deploying now" }`
Returns `201 Created` `{ "comment": { ... } }`.

---

## 4. Server-Sent Events (`GET /api/events?boardId=42`)

Content-Type: `text/event-stream`
Keep-alive comments every 15s (`: ping\n\n`).

Event types (`event: <name>\ndata: <json>\n\n`):
- `sync.status`: `{ "boardId": 42, "status": "syncing" | "idle" | "error", "lastSyncedAt": "...", "pendingMutations": 1, "lastError": "" }`
- `board.updated`: `{ "boardId": 42, "issues": [...], "sprints": [...] }` (emitted when background poll detects external changes)
- `issue.updated`: `{ "boardId": 42, "issue": { ... } }`
- `issue.created`: `{ "boardId": 42, "issue": { ... } }`
- `mutation.committed`: `{ "mutationId": "mut_...", "boardId": 42, "issueKeys": ["ENG-142"] }`
- `mutation.failed`: `{ "mutationId": "mut_...", "boardId": 42, "issueKeys": ["ENG-142"], "error": "Jira rejected transition: Resolution field required", "rollbackIssues": [ { ...previous authoritative issue(s)... } ] }`
