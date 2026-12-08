import { type Api, ApiError } from "./api";
import { allStatuses } from "./columns";
import { emptyFilters, type Filters, type QuickView } from "./filters";
import { rankIndexesFor, sortedIssues, type RankHint } from "./ranking";
import type {
  AuthConfigPayload,
  Board,
  BoardStateResponse,
  BoardStatus,
  BoardSummary,
  BoardUpdatedEvent,
  CreateIssueBody,
  Issue,
  IssueEvent,
  IssuePatch,
  Me,
  MutationCommittedEvent,
  MutationFailedEvent,
  MutationResponse,
  Sprint,
  SyncState,
  SyncStatusEvent,
  User,
} from "./types";

export type View = "board" | "backlog";
export type Theme = "dark" | "light";

export interface Toast {
  id: number;
  kind: "error" | "success" | "info";
  message: string;
  detail?: string;
}

export interface BoardData {
  board: Board;
  sprints: Sprint[];
  issues: Map<string, Issue>;
  users: User[];
  issueTypes: string[];
  priorities: string[];
  sync: SyncState;
  loadedAt: number;
}

export interface CreateDraft {
  sprintId?: number | null;
}

export interface AppState {
  me: Me | null;
  meError: string;
  boards: BoardSummary[] | null;
  boardsError: string;
  activeBoardId: number | null;
  boardCache: Map<number, BoardData>;
  boardError: string;
  view: View;
  filters: Filters;
  boardSprintId: number | null;
  selection: Set<string>;
  drawerKey: string | null;
  createDraft: CreateDraft | null;
  paletteOpen: boolean;
  theme: Theme;
  sidebarCollapsed: boolean;
  pending: Map<string, number>;
  toasts: Toast[];
  sseConnected: boolean;
}

interface InFlight {
  id: number;
  boardId: number;
  keys: string[];
  snapshot: Map<string, Issue | undefined>;
  mutationId: string | null;
  ackedAt: number;
  label: string;
}

type EarlyResolution = { kind: "committed" } | { kind: "failed"; evt: MutationFailedEvent };

export interface Storage {
  get(key: string): string | null;
  set(key: string, value: string): void;
}

const memoryStorage = (): Storage => {
  const m = new Map<string, string>();
  return { get: (k) => m.get(k) ?? null, set: (k, v) => void m.set(k, v) };
};

export const TEMP_PREFIX = "tmp:";
export const isTempKey = (key: string) => key.startsWith(TEMP_PREFIX);
const MOVE_SPRINT_CHUNK = 50;
const EARLY_LIMIT = 500;

export function normalizeIssue(raw: Issue): Issue {
  return {
    ...raw,
    summary: raw.summary ?? "",
    descriptionMd: raw.descriptionMd ?? "",
    labels: Array.isArray(raw.labels) ? raw.labels : [],
    sprintId: raw.sprintId ? raw.sprintId : null,
    storyPoints: typeof raw.storyPoints === "number" ? raw.storyPoints : null,
    costEstimate: typeof raw.costEstimate === "number" ? raw.costEstimate : null,
    assignee: raw.assignee ?? null,
    reporter: raw.reporter ?? null,
    epicKey: raw.epicKey ?? "",
    epicName: raw.epicName ?? "",
    priority: raw.priority ?? "",
    issueType: raw.issueType ?? "",
    rankIndex: typeof raw.rankIndex === "number" ? raw.rankIndex : 0,
  };
}

export function normalizeMe(raw: Me): Me {
  return {
    ...raw,
    authMode: raw.authMode ?? (raw.oauthConfigured ? "direct" : "none"),
    authBrokerUrl: raw.authBrokerUrl ?? "",
    canConfigureAuth: raw.canConfigureAuth ?? false,
  };
}

function errText(e: unknown): string {
  if (e instanceof ApiError || e instanceof Error) return e.message;
  return String(e);
}

export class Store {
  private state: AppState;
  private listeners = new Set<() => void>();
  private seq = 0;
  private tempSeq = 0;
  private toastSeq = 0;
  private latestSeq = new Map<string, number>();
  private unacked = new Map<string, number>();
  private inflight = new Map<number, InFlight>();
  private byMutationId = new Map<string, number>();
  private early = new Map<string, EarlyResolution>();
  private preserveRank = new Set<string>();
  private es: EventSource | null = null;
  private esBoardId: number | null = null;
  private boardLoads = new Map<number, Promise<void>>();

  constructor(
    readonly api: Api,
    private readonly storage: Storage = memoryStorage(),
  ) {
    const theme = storage.get("jolt:theme");
    const view = storage.get("jolt:view");
    this.state = {
      me: null,
      meError: "",
      boards: null,
      boardsError: "",
      activeBoardId: null,
      boardCache: new Map(),
      boardError: "",
      view: view === "backlog" ? "backlog" : "board",
      filters: emptyFilters,
      boardSprintId: null,
      selection: new Set(),
      drawerKey: null,
      createDraft: null,
      paletteOpen: false,
      theme: theme === "light" ? "light" : "dark",
      sidebarCollapsed: storage.get("jolt:sidebar") === "collapsed",
      pending: new Map(),
      toasts: [],
      sseConnected: false,
    };
  }

  getState = (): AppState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  private set(patch: Partial<AppState>) {
    this.state = { ...this.state, ...patch };
    for (const l of this.listeners) l();
  }

  get activeBoard(): BoardData | undefined {
    const id = this.state.activeBoardId;
    return id == null ? undefined : this.state.boardCache.get(id);
  }

  // ---------- bootstrap ----------

  async init() {
    try {
      const me = normalizeMe(await this.api.me());
      this.set({ me, meError: "" });
      if (me.authenticated) await this.loadBoards();
    } catch (e) {
      this.set({ meError: errText(e) });
    }
  }

  async loadBoards() {
    try {
      const { boards } = await this.api.boards();
      this.set({ boards: boards ?? [], boardsError: "" });
      const siteId = this.state.me?.activeSiteId ?? "";
      const last = Number(this.storage.get(`jolt:board:${siteId}`));
      const pick = boards.find((b) => b.id === last) ?? boards[0];
      if (pick) this.selectBoard(pick.id);
    } catch (e) {
      this.set({ boards: [], boardsError: errText(e) });
    }
  }

  selectBoard(boardId: number) {
    if (this.state.activeBoardId === boardId && this.state.boardCache.has(boardId)) return;
    const siteId = this.state.me?.activeSiteId ?? "";
    this.storage.set(`jolt:board:${siteId}`, String(boardId));
    this.set({
      activeBoardId: boardId,
      boardError: "",
      boardSprintId: null,
      selection: new Set(),
      drawerKey: null,
      filters: { ...emptyFilters, quick: this.state.filters.quick, search: this.state.filters.search },
    });
    void this.loadBoardState(boardId, { silent: this.state.boardCache.has(boardId) });
    this.connectEvents(boardId);
  }

  loadBoardState(boardId: number, opts: { silent?: boolean; refresh?: boolean } = {}): Promise<void> {
    const existing = this.boardLoads.get(boardId);
    if (existing && !opts.refresh) return existing;
    const p = (async () => {
      try {
        const res = await this.api.boardState(boardId, opts.refresh);
        this.hydrate(boardId, res);
      } catch (e) {
        if (!opts.silent || !this.state.boardCache.has(boardId)) {
          if (this.state.activeBoardId === boardId) this.set({ boardError: errText(e) });
        } else {
          this.toast("error", "Couldn't refresh board", errText(e));
        }
      } finally {
        this.boardLoads.delete(boardId);
      }
    })();
    this.boardLoads.set(boardId, p);
    return p;
  }

  hydrate(boardId: number, res: BoardStateResponse) {
    const prev = this.state.boardCache.get(boardId);
    const issues = new Map<string, Issue>();
    for (const raw of res.issues ?? []) {
      const issue = normalizeIssue(raw);
      issues.set(issue.key, issue);
    }
    // Keep local optimistic state for issues with writes not yet acknowledged by the server.
    if (prev) {
      for (const [key, count] of this.unacked) {
        if (count > 0 && prev.issues.has(key)) issues.set(key, prev.issues.get(key)!);
      }
      for (const [key, issue] of prev.issues) if (isTempKey(key)) issues.set(key, issue);
    }
    this.preserveRank.clear();
    const data: BoardData = {
      board: res.board,
      sprints: res.sprints ?? [],
      issues,
      users: res.users ?? [],
      issueTypes: res.issueTypes ?? [],
      priorities: res.priorities ?? [],
      sync: res.sync ?? { status: "idle", lastSyncedAt: "", pendingMutations: 0, lastError: "" },
      loadedAt: Date.now(),
    };
    const cache = new Map(this.state.boardCache);
    cache.set(boardId, data);
    this.set({ boardCache: cache, boardError: this.state.activeBoardId === boardId ? "" : this.state.boardError });
  }

  async refresh() {
    const id = this.state.activeBoardId;
    if (id == null) return;
    this.patchBoard(id, (b) => ({ sync: { ...b.sync, status: "syncing", lastError: "" } }));
    try {
      await this.api.syncBoard(id);
      if (!this.state.sseConnected) await this.loadBoardState(id, { silent: true, refresh: true });
    } catch (e) {
      this.patchBoard(id, (b) => ({ sync: { ...b.sync, status: "error", lastError: errText(e) } }));
      this.toast("error", "Sync failed", errText(e));
    }
  }

  async selectSite(siteId: string) {
    if (!this.state.me || this.state.me.activeSiteId === siteId) return;
    try {
      await this.api.selectSite(siteId);
      this.closeEvents();
      this.set({
        me: { ...this.state.me, activeSiteId: siteId },
        boards: null,
        boardCache: new Map(),
        activeBoardId: null,
        drawerKey: null,
        selection: new Set(),
      });
      await this.loadBoards();
    } catch (e) {
      this.toast("error", "Couldn't switch site", errText(e));
    }
  }

  async saveAuthConfig(payload: AuthConfigPayload): Promise<boolean> {
    try {
      const me = normalizeMe(await this.api.saveAuthConfig(payload));
      this.set({ me, meError: "" });
      if (payload.mode === "clear") this.toast("success", "Atlassian connection reset");
      else this.toast("success", payload.mode === "broker" ? "SSO broker connected" : "Atlassian OAuth app connected", "Sign in to load your boards.");
      return true;
    } catch (e) {
      this.toast("error", payload.mode === "clear" ? "Couldn't reset connection" : "Couldn't save connection", errText(e));
      return false;
    }
  }

  async startDemo() {
    try {
      await this.api.demo();
      this.set({ me: null, boards: null, boardCache: new Map(), activeBoardId: null });
      await this.init();
    } catch (e) {
      this.toast("error", "Couldn't start demo", errText(e));
    }
  }

  async logout() {
    try {
      await this.api.logout();
    } finally {
      this.closeEvents();
      if (typeof location !== "undefined") location.reload();
    }
  }

  // ---------- SSE ----------

  connectEvents(boardId: number) {
    if (typeof EventSource === "undefined") return;
    if (this.es && this.esBoardId === boardId) return;
    this.closeEvents();
    const es = new EventSource(`/api/events?boardId=${boardId}`);
    this.es = es;
    this.esBoardId = boardId;
    let openedBefore = false;
    let failedSinceOpen = false;
    es.onopen = () => {
      if (this.es !== es) return;
      this.set({ sseConnected: true });
      if (openedBefore && failedSinceOpen) void this.loadBoardState(boardId, { silent: true });
      openedBefore = true;
      failedSinceOpen = false;
    };
    es.onerror = () => {
      if (this.es !== es) return;
      failedSinceOpen = true;
      if (this.state.sseConnected) this.set({ sseConnected: false });
    };
    const names = ["sync.status", "board.updated", "issue.updated", "issue.created", "mutation.committed", "mutation.failed"];
    for (const name of names) {
      es.addEventListener(name, (ev) => {
        if (this.es !== es) return;
        let payload: unknown;
        try {
          payload = JSON.parse((ev as MessageEvent<string>).data);
        } catch {
          return;
        }
        this.handleEvent(name, payload);
      });
    }
  }

  closeEvents() {
    this.es?.close();
    this.es = null;
    this.esBoardId = null;
    if (this.state.sseConnected) this.set({ sseConnected: false });
  }

  handleEvent(name: string, payload: unknown) {
    switch (name) {
      case "sync.status":
        return this.onSyncStatus(payload as SyncStatusEvent);
      case "board.updated":
        return this.onBoardUpdated(payload as BoardUpdatedEvent);
      case "issue.updated":
      case "issue.created":
        return this.onIssueEvent(payload as IssueEvent);
      case "mutation.committed":
        return this.onCommitted(payload as MutationCommittedEvent);
      case "mutation.failed":
        return this.onFailed(payload as MutationFailedEvent);
    }
  }

  private onSyncStatus(evt: SyncStatusEvent) {
    this.patchBoard(evt.boardId, () => ({
      sync: {
        status: evt.status,
        lastSyncedAt: evt.lastSyncedAt,
        pendingMutations: evt.pendingMutations ?? 0,
        lastError: evt.lastError ?? "",
      },
    }));
    if ((evt.pendingMutations ?? 0) === 0) {
      // Fallback when a mutation.* event was missed (e.g. during an SSE reconnect).
      const cutoff = Date.now() - 1500;
      for (const rec of [...this.inflight.values()]) {
        if (rec.boardId === evt.boardId && rec.mutationId && rec.ackedAt && rec.ackedAt < cutoff) this.finish(rec);
      }
    }
  }

  private onBoardUpdated(evt: BoardUpdatedEvent) {
    const b = this.state.boardCache.get(evt.boardId);
    if (!b) return;
    const patch: Partial<BoardData> = {};
    if (evt.sprints) patch.sprints = evt.sprints;
    if (evt.issues?.length) {
      const issues = new Map(b.issues);
      for (const raw of evt.issues) {
        const issue = normalizeIssue(raw);
        if (this.touchedByInflight(issue.key)) continue;
        this.preserveRank.delete(issue.key);
        issues.set(issue.key, issue);
      }
      patch.issues = issues;
    }
    this.patchBoard(evt.boardId, () => patch);
  }

  private onIssueEvent(evt: IssueEvent) {
    if (!evt.issue) return;
    const issue = normalizeIssue(evt.issue);
    if ((this.unacked.get(issue.key) ?? 0) > 0) return;
    this.writeIssues(evt.boardId, [this.withLocalRank(evt.boardId, issue)]);
  }

  private onCommitted(evt: MutationCommittedEvent) {
    const id = this.byMutationId.get(evt.mutationId);
    const rec = id != null ? this.inflight.get(id) : undefined;
    if (rec) this.finish(rec);
    else this.remember(evt.mutationId, { kind: "committed" });
  }

  private onFailed(evt: MutationFailedEvent) {
    const id = this.byMutationId.get(evt.mutationId);
    const rec = id != null ? this.inflight.get(id) : undefined;
    if (rec) return this.failRecord(rec, evt);
    const keys = evt.issueKeys ?? [];
    if (keys.some((k) => (this.unacked.get(k) ?? 0) > 0)) {
      this.remember(evt.mutationId, { kind: "failed", evt });
      return;
    }
    this.applyRollback(evt.boardId, evt.rollbackIssues ?? [], null);
    this.toast("error", `Jira rejected change to ${keys.join(", ") || "issue"}`, evt.error);
  }

  private remember(mutationId: string, res: EarlyResolution) {
    if (!mutationId) return;
    this.early.set(mutationId, res);
    if (this.early.size > EARLY_LIMIT) this.early.delete(this.early.keys().next().value!);
  }

  // ---------- optimistic mutation engine ----------

  isPending(key: string): boolean {
    return (this.state.pending.get(key) ?? 0) > 0;
  }

  get inflightCount(): number {
    return this.inflight.size;
  }

  private touchedByInflight(key: string, except?: InFlight): boolean {
    for (const rec of this.inflight.values()) if (rec !== except && rec.keys.includes(key)) return true;
    return false;
  }

  private withLocalRank(boardId: number, issue: Issue): Issue {
    if (!this.preserveRank.has(issue.key)) return issue;
    const local = this.state.boardCache.get(boardId)?.issues.get(issue.key);
    return local ? { ...issue, rankIndex: local.rankIndex } : issue;
  }

  private bumpPending(keys: string[], delta: number) {
    const pending = new Map(this.state.pending);
    for (const k of keys) {
      const n = (pending.get(k) ?? 0) + delta;
      if (n > 0) pending.set(k, n);
      else pending.delete(k);
    }
    this.set({ pending });
  }

  private bumpUnacked(keys: string[], delta: number) {
    for (const k of keys) {
      const n = (this.unacked.get(k) ?? 0) + delta;
      if (n > 0) this.unacked.set(k, n);
      else this.unacked.delete(k);
    }
  }

  private finish(rec: InFlight) {
    if (!this.inflight.delete(rec.id)) return;
    if (rec.mutationId) this.byMutationId.delete(rec.mutationId);
    this.bumpPending(rec.keys, -1);
  }

  private failRecord(rec: InFlight, evt: MutationFailedEvent) {
    this.finish(rec);
    this.applyRollback(rec.boardId, evt.rollbackIssues ?? [], rec);
    this.toast("error", `Couldn't ${rec.label}`, evt.error);
  }

  private applyRollback(boardId: number, rollbackIssues: Issue[], rec: InFlight | null) {
    const restore: Issue[] = [];
    const remove: string[] = [];
    const seen = new Set<string>();
    for (const raw of rollbackIssues) {
      const issue = normalizeIssue(raw);
      seen.add(issue.key);
      if (this.touchedByInflight(issue.key, rec ?? undefined)) continue;
      if (rec && (this.latestSeq.get(issue.key) ?? 0) > rec.id) continue;
      this.preserveRank.delete(issue.key);
      restore.push(issue);
    }
    if (rec) {
      for (const key of rec.keys) {
        if (seen.has(key) || this.touchedByInflight(key, rec)) continue;
        if (this.latestSeq.get(key) !== rec.id) continue;
        const prev = rec.snapshot.get(key);
        if (prev) restore.push(prev);
        else remove.push(key);
      }
    }
    this.writeIssues(boardId, restore, remove);
  }

  private async mutate(opts: {
    boardId: number;
    keys: string[];
    label: string;
    rankChanged?: boolean;
    apply: (issues: Map<string, Issue>) => Issue[];
    call: () => Promise<MutationResponse>;
  }): Promise<boolean> {
    const board = this.state.boardCache.get(opts.boardId);
    if (!board) return false;
    const rec: InFlight = {
      id: ++this.seq,
      boardId: opts.boardId,
      keys: opts.keys,
      snapshot: new Map(opts.keys.map((k) => [k, board.issues.get(k)])),
      mutationId: null,
      ackedAt: 0,
      label: opts.label,
    };
    const patched = opts.apply(board.issues);
    for (const k of opts.keys) {
      this.latestSeq.set(k, rec.id);
      if (opts.rankChanged) this.preserveRank.add(k);
    }
    this.inflight.set(rec.id, rec);
    this.bumpUnacked(opts.keys, 1);
    this.writeIssues(opts.boardId, patched);
    this.bumpPending(opts.keys, 1);

    let res: MutationResponse;
    try {
      res = await opts.call();
    } catch (e) {
      this.bumpUnacked(opts.keys, -1);
      this.finish(rec);
      this.applyRollback(opts.boardId, [], rec);
      this.toast("error", `Couldn't ${opts.label}`, errText(e));
      return false;
    }
    this.bumpUnacked(opts.keys, -1);
    rec.ackedAt = Date.now();
    const mutationId = res?.mutationId ?? "";
    const early = mutationId ? this.early.get(mutationId) : undefined;
    if (early) this.early.delete(mutationId);
    if (early?.kind === "failed") {
      this.failRecord(rec, early.evt);
      return false;
    }
    const serverIssues = (res?.issues ?? (res?.issue ? [res.issue] : [])).map(normalizeIssue);
    const fresh = serverIssues
      .filter((i) => this.latestSeq.get(i.key) === rec.id)
      .map((i) => this.withLocalRank(opts.boardId, i));
    if (fresh.length) this.writeIssues(opts.boardId, fresh);
    if (!mutationId || early?.kind === "committed") {
      this.finish(rec);
    } else {
      rec.mutationId = mutationId;
      this.byMutationId.set(mutationId, rec.id);
    }
    return true;
  }

  private patchBoard(boardId: number, fn: (b: BoardData) => Partial<BoardData> | null) {
    const b = this.state.boardCache.get(boardId);
    if (!b) return;
    const patch = fn(b);
    if (!patch) return;
    const cache = new Map(this.state.boardCache);
    cache.set(boardId, { ...b, ...patch });
    this.set({ boardCache: cache });
  }

  private writeIssues(boardId: number, upserts: Issue[], removes: string[] = []) {
    if (!upserts.length && !removes.length) return;
    this.patchBoard(boardId, (b) => {
      const issues = new Map(b.issues);
      for (const i of upserts) issues.set(i.key, i);
      for (const k of removes) issues.delete(k);
      return { issues };
    });
  }

  // ---------- issue actions ----------

  transitionIssue(key: string, status: BoardStatus, hint?: RankHint) {
    const boardId = this.state.activeBoardId;
    if (boardId == null) return Promise.resolve(false);
    const h = hint ?? { rankBeforeKey: "", rankAfterKey: "" };
    return this.mutate({
      boardId,
      keys: [key],
      label: `move ${key} to ${status.name}`,
      rankChanged: !!(h.rankBeforeKey || h.rankAfterKey),
      apply: (issues) => {
        const issue = issues.get(key);
        if (!issue) return [];
        const ranks = rankIndexesFor(issues, [key], h);
        return [
          {
            ...issue,
            statusId: status.id,
            statusName: status.name,
            statusCategory: status.category,
            rankIndex: ranks ? ranks[0] : issue.rankIndex,
          },
        ];
      },
      call: () =>
        this.api.transition(key, {
          boardId,
          targetStatusId: status.id,
          targetStatusName: status.name,
          rankBeforeKey: h.rankBeforeKey,
          rankAfterKey: h.rankAfterKey,
        }),
    });
  }

  rankIssue(key: string, hint: RankHint) {
    const boardId = this.state.activeBoardId;
    if (boardId == null || (!hint.rankBeforeKey && !hint.rankAfterKey)) return Promise.resolve(false);
    return this.mutate({
      boardId,
      keys: [key],
      label: `reorder ${key}`,
      rankChanged: true,
      apply: (issues) => {
        const issue = issues.get(key);
        const ranks = rankIndexesFor(issues, [key], hint);
        return issue && ranks ? [{ ...issue, rankIndex: ranks[0] }] : [];
      },
      call: () => this.api.rank(key, { boardId, ...hint }),
    });
  }

  async moveToSprint(keys: string[], sprintId: number | null, hint?: RankHint): Promise<boolean> {
    const boardId = this.state.activeBoardId;
    const board = this.activeBoard;
    if (boardId == null || !board) return false;
    const h = hint ?? { rankBeforeKey: "", rankAfterKey: "" };
    const ranked = !!(h.rankBeforeKey || h.rankAfterKey);
    const order = sortedIssues(board.issues);
    const wanted = new Set(keys);
    const ordered = order
      .filter((i) => wanted.has(i.key) && !isTempKey(i.key))
      .filter((i) => ranked || i.sprintId !== sprintId)
      .map((i) => i.key);
    if (!ordered.length) return false;
    const target = sprintId == null ? "Backlog" : (board.sprints.find((s) => s.id === sprintId)?.name ?? "sprint");
    const calls: Promise<boolean>[] = [];
    let chunkHint = h;
    for (let i = 0; i < ordered.length; i += MOVE_SPRINT_CHUNK) {
      const chunk = ordered.slice(i, i + MOVE_SPRINT_CHUNK);
      const ch = chunkHint;
      calls.push(
        this.mutate({
          boardId,
          keys: chunk,
          label: chunk.length === 1 ? `move ${chunk[0]} to ${target}` : `move ${chunk.length} issues to ${target}`,
          rankChanged: ranked,
          apply: (issues) => {
            const ranks = ranked ? rankIndexesFor(issues, chunk, ch) : null;
            return chunk.flatMap((k, idx) => {
              const issue = issues.get(k);
              return issue ? [{ ...issue, sprintId, rankIndex: ranks ? ranks[idx] : issue.rankIndex }] : [];
            });
          },
          call: () =>
            this.api.moveSprint({
              boardId,
              issueKeys: chunk,
              sprintId,
              rankBeforeKey: ch.rankBeforeKey,
              rankAfterKey: ch.rankAfterKey,
            }),
        }),
      );
      if (ranked) chunkHint = { rankBeforeKey: "", rankAfterKey: chunk[chunk.length - 1] };
    }
    const results = await Promise.all(calls);
    return results.every(Boolean);
  }

  updateIssue(key: string, patch: IssuePatch) {
    const boardId = this.state.activeBoardId;
    const board = this.activeBoard;
    if (boardId == null || !board) return Promise.resolve(false);
    const fields = Object.keys(patch);
    const label =
      fields.length === 1
        ? `update ${{ assigneeAccountId: "assignee", storyPoints: "story points", costEstimate: "cost estimate", descriptionMd: "description" }[fields[0]] ?? fields[0]} on ${key}`
        : `update ${key}`;
    return this.mutate({
      boardId,
      keys: [key],
      label,
      apply: (issues) => {
        const issue = issues.get(key);
        if (!issue) return [];
        const next: Issue = { ...issue, updatedAt: new Date().toISOString() };
        if (patch.summary !== undefined) next.summary = patch.summary;
        if (patch.descriptionMd !== undefined) next.descriptionMd = patch.descriptionMd;
        if (patch.storyPoints !== undefined) next.storyPoints = patch.storyPoints;
        if (patch.costEstimate !== undefined) next.costEstimate = patch.costEstimate;
        if (patch.priority !== undefined) next.priority = patch.priority;
        if (patch.labels !== undefined) next.labels = patch.labels;
        if (patch.assigneeAccountId !== undefined) next.assignee = this.findUser(patch.assigneeAccountId);
        return [next];
      },
      call: () => this.api.patchIssue(key, { boardId, ...patch }),
    });
  }

  findUser(accountId: string | null): User | null {
    if (!accountId) return null;
    const board = this.activeBoard;
    const u = board?.users.find((x) => x.accountId === accountId);
    if (u) return u;
    for (const i of board?.issues.values() ?? []) {
      if (i.assignee?.accountId === accountId) return i.assignee;
    }
    const me = this.state.me?.user;
    return me?.accountId === accountId ? me : { accountId, displayName: "Unknown user" };
  }

  async createIssue(body: CreateIssueBody): Promise<Issue | null> {
    const boardId = this.state.activeBoardId;
    const board = this.activeBoard;
    if (boardId == null || !board) return null;
    const tempKey = `${TEMP_PREFIX}${++this.tempSeq}`;
    const status = allStatuses(board.board)[0] ?? { id: "", name: "To Do", category: "new" };
    const order = sortedIssues(board.issues);
    const now = new Date().toISOString();
    const temp: Issue = {
      id: tempKey,
      key: tempKey,
      boardId,
      summary: body.summary,
      descriptionMd: body.descriptionMd,
      statusId: status.id,
      statusName: status.name,
      statusCategory: status.category,
      issueType: body.issueType,
      issueTypeIcon: "",
      priority: body.priority,
      assignee: this.findUser(body.assigneeAccountId),
      reporter: this.state.me?.user ?? null,
      sprintId: body.sprintId,
      storyPoints: body.storyPoints,
      costEstimate: body.costEstimate ?? null,
      labels: body.labels,
      epicKey: "",
      epicName: "",
      rank: "",
      rankIndex: order.length ? order[order.length - 1].rankIndex + 1 : 0,
      url: "",
      createdAt: now,
      updatedAt: now,
    };
    this.writeIssues(boardId, [temp]);
    this.bumpPending([tempKey], 1);
    try {
      const res = await this.api.createIssue(boardId, body);
      const issue = normalizeIssue(res.issue);
      this.writeIssues(boardId, [issue], [tempKey]);
      this.toast("success", `Created ${issue.key}`, issue.summary);
      return issue;
    } catch (e) {
      this.writeIssues(boardId, [], [tempKey]);
      this.toast("error", "Couldn't create issue", errText(e));
      return null;
    } finally {
      this.bumpPending([tempKey], -1);
    }
  }

  // ---------- UI state ----------

  setView(view: View) {
    if (this.state.view === view) return;
    this.storage.set("jolt:view", view);
    this.set({ view });
  }

  setFilters(patch: Partial<Filters>) {
    this.set({ filters: { ...this.state.filters, ...patch } });
  }

  setQuick(quick: QuickView) {
    this.setFilters({ quick: this.state.filters.quick === quick && quick !== "all" ? "all" : quick });
  }

  clearFilters() {
    this.set({ filters: emptyFilters });
  }

  toggleFilterValue(field: "assignees" | "types" | "priorities", value: string) {
    const cur = this.state.filters[field];
    this.setFilters({ [field]: cur.includes(value) ? cur.filter((v) => v !== value) : [...cur, value] });
  }

  setBoardSprint(id: number | null) {
    this.set({ boardSprintId: id });
  }

  openDrawer(key: string | null) {
    if (key && isTempKey(key)) return;
    if (this.state.drawerKey !== key) this.set({ drawerKey: key });
  }

  toggleDrawer(key: string) {
    if (isTempKey(key)) return;
    this.set({ drawerKey: this.state.drawerKey === key ? null : key });
  }

  setSelection(selection: Set<string>) {
    this.set({ selection });
  }

  toggleSelected(key: string) {
    const s = new Set(this.state.selection);
    if (s.has(key)) s.delete(key);
    else s.add(key);
    this.set({ selection: s });
  }

  clearSelection() {
    if (this.state.selection.size) this.set({ selection: new Set() });
  }

  openCreate(draft: CreateDraft = {}) {
    this.set({ createDraft: draft, paletteOpen: false });
  }

  closeCreate() {
    this.set({ createDraft: null });
  }

  setPalette(open: boolean) {
    if (this.state.paletteOpen !== open) this.set({ paletteOpen: open });
  }

  setTheme(theme: Theme) {
    this.storage.set("jolt:theme", theme);
    this.set({ theme });
  }

  toggleTheme() {
    this.setTheme(this.state.theme === "dark" ? "light" : "dark");
  }

  toggleSidebar() {
    const collapsed = !this.state.sidebarCollapsed;
    this.storage.set("jolt:sidebar", collapsed ? "collapsed" : "open");
    this.set({ sidebarCollapsed: collapsed });
  }

  toast(kind: Toast["kind"], message: string, detail?: string) {
    const id = ++this.toastSeq;
    this.set({ toasts: [...this.state.toasts.slice(-3), { id, kind, message, detail }] });
    setTimeout(() => this.dismissToast(id), kind === "error" ? 7000 : 3500);
  }

  dismissToast(id: number) {
    if (this.state.toasts.some((t) => t.id === id)) this.set({ toasts: this.state.toasts.filter((t) => t.id !== id) });
  }
}
