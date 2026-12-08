export type StatusCategory = "new" | "indeterminate" | "done";

export interface User {
  accountId: string;
  displayName: string;
  email?: string;
  avatarUrl?: string;
}

export interface Site {
  id: string;
  name: string;
  url: string;
  avatarUrl: string;
}

export type AuthMode = "broker" | "direct" | "none";

export type AuthConfigPayload =
  | { mode: "broker"; brokerUrl: string }
  | { mode: "direct"; clientId: string; clientSecret: string }
  | { mode: "clear" };

export interface Me {
  authenticated: boolean;
  oauthConfigured: boolean;
  authMode: AuthMode;
  authBrokerUrl: string;
  canConfigureAuth: boolean;
  demoMode: boolean;
  callbackUrl: string;
  requiredScopes: string[];
  user: User | null;
  sites: Site[];
  activeSiteId: string;
}

export interface BoardSummary {
  id: number;
  name: string;
  type: string;
  projectKey: string;
  projectName: string;
}

export interface BoardStatus {
  id: string;
  name: string;
  category: string;
}

export interface BoardColumn {
  id: string;
  name: string;
  statuses: BoardStatus[];
}

export interface Board extends BoardSummary {
  estimationField: string;
  costEstimateField?: string;
  columns: BoardColumn[];
}

export interface Sprint {
  id: number;
  boardId: number;
  name: string;
  state: string;
  startDate: string;
  endDate: string;
  goal: string;
}

export interface Issue {
  id: string;
  key: string;
  boardId: number;
  summary: string;
  descriptionMd: string;
  statusId: string;
  statusName: string;
  statusCategory: string;
  issueType: string;
  issueTypeIcon: string;
  priority: string;
  assignee: User | null;
  reporter: User | null;
  sprintId: number | null;
  storyPoints: number | null;
  costEstimate: number | null;
  labels: string[];
  epicKey: string;
  epicName: string;
  rank: string;
  rankIndex: number;
  url: string;
  createdAt: string;
  updatedAt: string;
}

export type SyncStatus = "idle" | "syncing" | "error";

export interface SyncState {
  status: SyncStatus;
  lastSyncedAt: string;
  pendingMutations: number;
  lastError: string;
}

export interface BoardStateResponse {
  board: Board;
  sprints: Sprint[];
  issues: Issue[];
  users: User[];
  issueTypes: string[];
  priorities: string[];
  sync: SyncState;
}

export interface Transition {
  id: string;
  name: string;
  toStatusId: string;
  toStatusName: string;
  toStatusCategory: string;
}

export interface Comment {
  id: string;
  author: User | null;
  bodyMd: string;
  createdAt: string;
  updatedAt: string;
}

export interface MutationResponse {
  mutationId?: string;
  issue?: Issue;
  issues?: Issue[];
}

export interface TransitionBody {
  boardId: number;
  targetStatusId: string;
  targetStatusName: string;
  rankBeforeKey: string;
  rankAfterKey: string;
}

export interface RankBody {
  boardId: number;
  rankBeforeKey: string;
  rankAfterKey: string;
}

export interface MoveSprintBody {
  boardId: number;
  issueKeys: string[];
  sprintId: number | null;
  rankBeforeKey: string;
  rankAfterKey: string;
}

export interface IssuePatch {
  summary?: string;
  descriptionMd?: string;
  assigneeAccountId?: string | null;
  storyPoints?: number | null;
  costEstimate?: number | null;
  priority?: string;
  labels?: string[];
}

export interface CreateIssueBody {
  summary: string;
  descriptionMd: string;
  issueType: string;
  priority: string;
  assigneeAccountId: string | null;
  storyPoints: number | null;
  costEstimate?: number | null;
  sprintId: number | null;
  labels: string[];
}

export interface SyncStatusEvent extends SyncState {
  boardId: number;
}

export interface BoardUpdatedEvent {
  boardId: number;
  issues?: Issue[];
  sprints?: Sprint[];
}

export interface IssueEvent {
  boardId: number;
  issue: Issue;
}

export interface MutationCommittedEvent {
  mutationId: string;
  boardId: number;
  issueKeys: string[];
}

export interface MutationFailedEvent extends MutationCommittedEvent {
  error: string;
  rollbackIssues: Issue[];
}
