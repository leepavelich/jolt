import type {
  AuthConfigPayload,
  BoardStateResponse,
  BoardSummary,
  Comment,
  CreateIssueBody,
  Issue,
  IssuePatch,
  Me,
  MoveSprintBody,
  MutationResponse,
  RankBody,
  Transition,
  TransitionBody,
} from "./types";

export class ApiError extends Error {
  readonly status: number;
  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

function errorMessage(data: unknown, fallback: string): string {
  if (data && typeof data === "object") {
    const d = data as Record<string, unknown>;
    for (const k of ["error", "message", "detail"]) {
      if (typeof d[k] === "string" && d[k]) return d[k] as string;
    }
  }
  if (typeof data === "string" && data.trim()) return data.trim().slice(0, 300);
  return fallback;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: body === undefined ? { Accept: "application/json" } : { Accept: "application/json", "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("Can't reach the Jolt server", 0);
  }
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) throw new ApiError(errorMessage(data, `${res.status} ${res.statusText}`), res.status);
  return data as T;
}

const enc = encodeURIComponent;

export interface Api {
  me(): Promise<Me>;
  saveAuthConfig(payload: AuthConfigPayload): Promise<Me>;
  boards(): Promise<{ boards: BoardSummary[] }>;
  boardState(boardId: number, refresh?: boolean): Promise<BoardStateResponse>;
  syncBoard(boardId: number): Promise<{ ok: boolean }>;
  selectSite(siteId: string): Promise<{ ok: boolean; activeSiteId: string }>;
  demo(): Promise<{ ok: boolean }>;
  logout(): Promise<{ ok: boolean }>;
  transition(key: string, body: TransitionBody): Promise<MutationResponse>;
  rank(key: string, body: RankBody): Promise<MutationResponse>;
  moveSprint(body: MoveSprintBody): Promise<MutationResponse>;
  patchIssue(key: string, body: IssuePatch & { boardId: number }): Promise<MutationResponse>;
  createIssue(boardId: number, body: CreateIssueBody): Promise<{ issue: Issue }>;
  transitions(key: string): Promise<{ transitions: Transition[] }>;
  comments(key: string): Promise<{ comments: Comment[] }>;
  addComment(key: string, bodyMd: string): Promise<{ comment: Comment }>;
}

export const httpApi: Api = {
  me: () => request("GET", "/api/me"),
  saveAuthConfig: (payload) => request("POST", "/api/auth/config", payload),
  boards: () => request("GET", "/api/boards"),
  boardState: (id, refresh) => request("GET", `/api/boards/${id}/state${refresh ? "?refresh=1" : ""}`),
  syncBoard: (id) => request("POST", `/api/boards/${id}/sync`),
  selectSite: (siteId) => request("POST", "/api/sites/select", { siteId }),
  demo: () => request("POST", "/auth/demo"),
  logout: () => request("POST", "/auth/logout"),
  transition: (key, body) => request("POST", `/api/issues/${enc(key)}/transition`, body),
  rank: (key, body) => request("POST", `/api/issues/${enc(key)}/rank`, body),
  moveSprint: (body) => request("POST", "/api/issues/move-sprint", body),
  patchIssue: (key, body) => request("PATCH", `/api/issues/${enc(key)}`, body),
  createIssue: (boardId, body) => request("POST", `/api/boards/${boardId}/issues`, body),
  transitions: (key) => request("GET", `/api/issues/${enc(key)}/transitions`),
  comments: (key) => request("GET", `/api/issues/${enc(key)}/comments`),
  addComment: (key, bodyMd) => request("POST", `/api/issues/${enc(key)}/comments`, { bodyMd }),
};
