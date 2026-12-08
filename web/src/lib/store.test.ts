import { describe, expect, test } from "bun:test";
import { type Api, ApiError } from "./api";
import { normalizeIssue, Store } from "./store";
import { sortedIssues } from "./ranking";
import type { BoardStateResponse, Issue, MutationResponse } from "./types";

function issue(key: string, rankIndex: number, extra: Partial<Issue> = {}): Issue {
  return {
    id: key,
    key,
    boardId: 42,
    summary: `Summary ${key}`,
    descriptionMd: "",
    statusId: "1",
    statusName: "To Do",
    statusCategory: "new",
    issueType: "Story",
    issueTypeIcon: "",
    priority: "Medium",
    assignee: null,
    reporter: null,
    sprintId: 101,
    storyPoints: 3,
    costEstimate: 70,
    labels: [],
    epicKey: "",
    epicName: "",
    rank: "",
    rankIndex,
    url: "",
    createdAt: "",
    updatedAt: "",
    ...extra,
  };
}

const state: BoardStateResponse = {
  board: {
    id: 42,
    name: "Eng",
    type: "scrum",
    projectKey: "ENG",
    projectName: "Engineering",
    estimationField: "",
    columns: [
      { id: "c0", name: "To Do", statuses: [{ id: "1", name: "To Do", category: "new" }] },
      { id: "c1", name: "Doing", statuses: [{ id: "3", name: "In Progress", category: "indeterminate" }] },
      { id: "c2", name: "Done", statuses: [{ id: "5", name: "Done", category: "done" }] },
    ],
  },
  sprints: [
    { id: 101, boardId: 42, name: "Sprint 24", state: "active", startDate: "", endDate: "", goal: "" },
    { id: 102, boardId: 42, name: "Sprint 25", state: "future", startDate: "", endDate: "", goal: "" },
  ],
  issues: [issue("ENG-1", 0), issue("ENG-2", 1), issue("ENG-3", 2), issue("ENG-4", 3, { sprintId: null })],
  users: [{ accountId: "u1", displayName: "Ada" }],
  issueTypes: ["Story", "Bug"],
  priorities: ["High", "Medium", "Low"],
  sync: { status: "idle", lastSyncedAt: "", pendingMutations: 0, lastError: "" },
};

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function setup() {
  const calls: { name: string; args: unknown[]; d: ReturnType<typeof deferred<MutationResponse>> }[] = [];
  const track =
    (name: string) =>
    (...args: unknown[]) => {
      const d = deferred<MutationResponse>();
      calls.push({ name, args, d });
      return d.promise;
    };
  const api = {
    transition: track("transition"),
    rank: track("rank"),
    moveSprint: track("moveSprint"),
    patchIssue: track("patchIssue"),
  } as unknown as Api;
  const store = new Store(api);
  (store as unknown as { set(p: object): void }).set({ activeBoardId: 42 });
  store.hydrate(42, structuredClone(state));
  const get = (key: string) => store.activeBoard!.issues.get(key)!;
  const order = () => sortedIssues(store.activeBoard!.issues).map((i) => i.key);
  const tick = () => new Promise((r) => setTimeout(r, 0));
  return { store, calls, get, order, tick };
}

const done = { id: "5", name: "Done", category: "done" };

describe("optimistic mutations", () => {
  test("transition applies instantly and marks the card pending", () => {
    const { store, calls, get } = setup();
    void store.transitionIssue("ENG-1", done);
    expect(get("ENG-1").statusId).toBe("5");
    expect(get("ENG-1").statusCategory).toBe("done");
    expect(store.isPending("ENG-1")).toBe(true);
    expect(calls[0].name).toBe("transition");
    expect(calls[0].args[1]).toMatchObject({ boardId: 42, targetStatusId: "5", targetStatusName: "Done" });
  });

  test("pending clears on mutation.committed after the HTTP ack", async () => {
    const { store, calls, tick } = setup();
    void store.transitionIssue("ENG-1", done);
    calls[0].d.resolve({ mutationId: "m1", issue: issue("ENG-1", 0, { statusId: "5", statusName: "Done", statusCategory: "done" }) });
    await tick();
    expect(store.isPending("ENG-1")).toBe(true);
    store.handleEvent("mutation.committed", { mutationId: "m1", boardId: 42, issueKeys: ["ENG-1"] });
    expect(store.isPending("ENG-1")).toBe(false);
  });

  test("mutation.failed rolls back to rollbackIssues and toasts", async () => {
    const { store, calls, get, tick } = setup();
    void store.transitionIssue("ENG-1", done);
    calls[0].d.resolve({ mutationId: "m1" });
    await tick();
    store.handleEvent("mutation.failed", {
      mutationId: "m1",
      boardId: 42,
      issueKeys: ["ENG-1"],
      error: "Resolution field required",
      rollbackIssues: [issue("ENG-1", 0, { summary: "Server copy" })],
    });
    expect(get("ENG-1").statusId).toBe("1");
    expect(get("ENG-1").summary).toBe("Server copy");
    expect(store.isPending("ENG-1")).toBe(false);
    const toast = store.getState().toasts.at(-1)!;
    expect(toast.kind).toBe("error");
    expect(toast.detail).toBe("Resolution field required");
  });

  test("HTTP error restores the local snapshot", async () => {
    const { store, calls, get, tick } = setup();
    const p = store.updateIssue("ENG-2", { storyPoints: 8 });
    expect(get("ENG-2").storyPoints).toBe(8);
    calls[0].d.reject(new Error("boom"));
    expect(await p).toBe(false);
    await tick();
    expect(get("ENG-2").storyPoints).toBe(3);
    expect(store.isPending("ENG-2")).toBe(false);
  });

  test("mutation.failed arriving before the HTTP ack is applied when the ack lands", async () => {
    const { store, calls, get, tick } = setup();
    void store.updateIssue("ENG-2", { summary: "New title" });
    store.handleEvent("mutation.failed", {
      mutationId: "m9",
      boardId: 42,
      issueKeys: ["ENG-2"],
      error: "nope",
      rollbackIssues: [issue("ENG-2", 1)],
    });
    expect(get("ENG-2").summary).toBe("New title");
    calls[0].d.resolve({ mutationId: "m9", issue: issue("ENG-2", 1, { summary: "New title" }) });
    await tick();
    expect(get("ENG-2").summary).toBe("Summary ENG-2");
    expect(store.isPending("ENG-2")).toBe(false);
  });

  test("mutation.committed arriving before the HTTP ack clears pending on ack", async () => {
    const { store, calls, tick } = setup();
    void store.updateIssue("ENG-2", { priority: "High" });
    store.handleEvent("mutation.committed", { mutationId: "m5", boardId: 42, issueKeys: ["ENG-2"] });
    calls[0].d.resolve({ mutationId: "m5" });
    await tick();
    expect(store.isPending("ENG-2")).toBe(false);
  });

  test("a failed older mutation does not clobber a newer optimistic edit", async () => {
    const { store, calls, get, tick } = setup();
    void store.updateIssue("ENG-3", { storyPoints: 5 });
    void store.updateIssue("ENG-3", { storyPoints: 8 });
    calls[0].d.reject(new Error("first failed"));
    await tick();
    expect(get("ENG-3").storyPoints).toBe(8);
    calls[1].d.resolve({ mutationId: "m2", issue: issue("ENG-3", 2, { storyPoints: 8 }) });
    await tick();
    expect(get("ENG-3").storyPoints).toBe(8);
  });

  test("stale ack responses do not overwrite newer local edits", async () => {
    const { store, calls, get, tick } = setup();
    void store.updateIssue("ENG-3", { summary: "A" });
    void store.updateIssue("ENG-3", { summary: "B" });
    calls[0].d.resolve({ mutationId: "m1", issue: issue("ENG-3", 2, { summary: "A" }) });
    await tick();
    expect(get("ENG-3").summary).toBe("B");
  });

  test("issue.updated pushes are ignored while a write is unacknowledged", async () => {
    const { store, calls, get, tick } = setup();
    void store.updateIssue("ENG-1", { summary: "Mine" });
    store.handleEvent("issue.updated", { boardId: 42, issue: issue("ENG-1", 0, { summary: "Stale poll" }) });
    expect(get("ENG-1").summary).toBe("Mine");
    calls[0].d.resolve({ mutationId: "m1" });
    await tick();
    store.handleEvent("issue.updated", { boardId: 42, issue: issue("ENG-1", 0, { summary: "Server" }) });
    expect(get("ENG-1").summary).toBe("Server");
  });

  test("rank places the issue between neighbours instantly", () => {
    const { store, calls, order } = setup();
    void store.rankIssue("ENG-3", { rankBeforeKey: "ENG-1", rankAfterKey: "" });
    expect(order()).toEqual(["ENG-3", "ENG-1", "ENG-2", "ENG-4"]);
    expect(calls[0].args[1]).toEqual({ boardId: 42, rankBeforeKey: "ENG-1", rankAfterKey: "" });
  });

  test("transition with rank hints moves status and order in one gesture", () => {
    const { store, order, get } = setup();
    void store.transitionIssue("ENG-1", done, { rankBeforeKey: "", rankAfterKey: "ENG-3" });
    expect(get("ENG-1").statusId).toBe("5");
    expect(order()).toEqual(["ENG-2", "ENG-3", "ENG-1", "ENG-4"]);
  });

  test("bulk move to backlog moves every key and sends one request", () => {
    const { store, calls, get } = setup();
    void store.moveToSprint(["ENG-1", "ENG-2"], null);
    expect(get("ENG-1").sprintId).toBeNull();
    expect(get("ENG-2").sprintId).toBeNull();
    expect(calls).toHaveLength(1);
    expect(calls[0].args[0]).toMatchObject({ issueKeys: ["ENG-1", "ENG-2"], sprintId: null });
  });

  test("bulk move skips issues already in the target sprint", () => {
    const { store, calls } = setup();
    void store.moveToSprint(["ENG-1", "ENG-4"], 101);
    expect(calls[0].args[0]).toMatchObject({ issueKeys: ["ENG-4"], sprintId: 101 });
  });

  test("bulk move failure rolls back every issue", async () => {
    const { store, calls, get, tick } = setup();
    void store.moveToSprint(["ENG-1", "ENG-2"], 102);
    calls[0].d.resolve({ mutationId: "mb" });
    await tick();
    store.handleEvent("mutation.failed", {
      mutationId: "mb",
      boardId: 42,
      issueKeys: ["ENG-1", "ENG-2"],
      error: "Sprint closed",
      rollbackIssues: [],
    });
    expect(get("ENG-1").sprintId).toBe(101);
    expect(get("ENG-2").sprintId).toBe(101);
  });

  test("moves over 50 issues are chunked", () => {
    const { store, calls } = setup();
    const many = Array.from({ length: 120 }, (_, i) => issue(`X-${i}`, 10 + i, { sprintId: null }));
    store.hydrate(42, { ...structuredClone(state), issues: many });
    void store.moveToSprint(many.map((i) => i.key), 101);
    expect(calls.map((c) => (c.args[0] as { issueKeys: string[] }).issueKeys.length)).toEqual([50, 50, 20]);
  });

  test("sync.status with zero pending clears stale acknowledged mutations", async () => {
    const { store, calls, tick } = setup();
    void store.updateIssue("ENG-1", { priority: "Low" });
    calls[0].d.resolve({ mutationId: "m1" });
    await tick();
    const rec = [...(store as unknown as { inflight: Map<number, { ackedAt: number }> }).inflight.values()][0];
    rec.ackedAt = Date.now() - 5000;
    store.handleEvent("sync.status", { boardId: 42, status: "idle", lastSyncedAt: "", pendingMutations: 0, lastError: "" });
    expect(store.isPending("ENG-1")).toBe(false);
  });

  test("hydration keeps unacknowledged optimistic edits", () => {
    const { store, get } = setup();
    void store.updateIssue("ENG-1", { summary: "Optimistic" });
    store.hydrate(42, structuredClone(state));
    expect(get("ENG-1").summary).toBe("Optimistic");
    expect(get("ENG-2").summary).toBe("Summary ENG-2");
  });

  test("cost estimate patch applies instantly and is sent to the server", () => {
    const { store, calls, get } = setup();
    void store.updateIssue("ENG-1", { costEstimate: 1250.5 });
    expect(get("ENG-1").costEstimate).toBe(1250.5);
    expect(get("ENG-1").storyPoints).toBe(3);
    expect(store.isPending("ENG-1")).toBe(true);
    expect(calls[0].name).toBe("patchIssue");
    expect(calls[0].args).toEqual(["ENG-1", { boardId: 42, costEstimate: 1250.5 }]);
    void store.updateIssue("ENG-1", { costEstimate: null });
    expect(get("ENG-1").costEstimate).toBeNull();
    expect(calls[1].args[1]).toEqual({ boardId: 42, costEstimate: null });
  });

  test("cost estimate rolls back when the write fails", async () => {
    const { store, calls, get, tick } = setup();
    const p = store.updateIssue("ENG-2", { costEstimate: 999 });
    expect(get("ENG-2").costEstimate).toBe(999);
    calls[0].d.reject(new Error("boom"));
    expect(await p).toBe(false);
    await tick();
    expect(get("ENG-2").costEstimate).toBe(70);
  });

  test("assignee patch resolves the user object locally", () => {
    const { store, get } = setup();
    void store.updateIssue("ENG-1", { assigneeAccountId: "u1" });
    expect(get("ENG-1").assignee?.displayName).toBe("Ada");
    void store.updateIssue("ENG-1", { assigneeAccountId: null });
    expect(get("ENG-1").assignee).toBeNull();
  });
});

describe("normalizeIssue", () => {
  test("defaults a missing cost estimate to null and keeps a present one", () => {
    const { costEstimate: _, ...legacy } = issue("ENG-9", 0);
    expect(normalizeIssue(legacy as Issue).costEstimate).toBeNull();
    expect(normalizeIssue(issue("ENG-9", 0, { costEstimate: 0 })).costEstimate).toBe(0);
    expect(normalizeIssue(issue("ENG-9", 0, { costEstimate: 45 })).costEstimate).toBe(45);
  });
});

describe("auth config", () => {
  const baseMe = {
    authenticated: false,
    oauthConfigured: false,
    demoMode: false,
    callbackUrl: "http://localhost:8080/auth/callback",
    requiredScopes: [],
    user: null,
    sites: [],
    activeSiteId: "",
  };

  test("init falls back to a derived authMode when the server omits it", async () => {
    const api = { me: async () => ({ ...baseMe, oauthConfigured: true }) } as unknown as Api;
    const store = new Store(api);
    await store.init();
    expect(store.getState().me).toMatchObject({ authMode: "direct", authBrokerUrl: "", canConfigureAuth: false });
  });

  test("saveAuthConfig posts the payload, swaps me in place and toasts", async () => {
    const sent: unknown[] = [];
    const api = {
      saveAuthConfig: async (payload: unknown) => {
        sent.push(payload);
        return { ...baseMe, oauthConfigured: true, authMode: "broker", authBrokerUrl: "https://b.example", canConfigureAuth: true };
      },
    } as unknown as Api;
    const store = new Store(api);
    expect(await store.saveAuthConfig({ mode: "broker", brokerUrl: "https://b.example" })).toBe(true);
    expect(sent).toEqual([{ mode: "broker", brokerUrl: "https://b.example" }]);
    expect(store.getState().me).toMatchObject({ oauthConfigured: true, authMode: "broker" });
    expect(store.getState().toasts.at(-1)?.kind).toBe("success");
  });

  test("saveAuthConfig keeps me and surfaces the server error", async () => {
    const api = {
      saveAuthConfig: async () => {
        throw new ApiError("broker unreachable", 400);
      },
    } as unknown as Api;
    const store = new Store(api);
    expect(await store.saveAuthConfig({ mode: "direct", clientId: "a", clientSecret: "b" })).toBe(false);
    expect(store.getState().me).toBeNull();
    expect(store.getState().toasts.at(-1)).toMatchObject({ kind: "error", detail: "broker unreachable" });
  });

  test("toggleDrawer opens a ticket and closes it on second click", () => {
    const store = new Store({} as Api);
    store.toggleDrawer("ENG-1");
    expect(store.getState().drawerKey).toBe("ENG-1");
    store.toggleDrawer("ENG-2");
    expect(store.getState().drawerKey).toBe("ENG-2");
    store.toggleDrawer("ENG-2");
    expect(store.getState().drawerKey).toBeNull();
  });
});
