import { useMemo } from "react";
import { useStore } from "./appStore";
import { makeFilter } from "./filters";
import type { BoardData } from "./store";
import type { Issue, Sprint, User } from "./types";

const usersCache = new WeakMap<Map<string, Issue>, WeakMap<User[], User[]>>();

export function boardUsers(data: BoardData): User[] {
  let inner = usersCache.get(data.issues);
  if (!inner) {
    inner = new WeakMap();
    usersCache.set(data.issues, inner);
  }
  let list = inner.get(data.users);
  if (!list) {
    const byId = new Map<string, User>();
    for (const u of data.users) byId.set(u.accountId, u);
    for (const i of data.issues.values()) {
      if (i.assignee && !byId.has(i.assignee.accountId)) byId.set(i.assignee.accountId, i.assignee);
    }
    list = [...byId.values()].sort((a, b) => a.displayName.localeCompare(b.displayName));
    inner.set(data.users, list);
  }
  return list;
}

export function useIssueFilter(): (issue: Issue) => boolean {
  const filters = useStore((s) => s.filters);
  const meId = useStore((s) => s.me?.user?.accountId);
  return useMemo(() => makeFilter(filters, meId), [filters, meId]);
}

export function openSprints(sprints: Sprint[]): { active: Sprint[]; future: Sprint[] } {
  return {
    active: sprints.filter((s) => s.state === "active"),
    future: sprints.filter((s) => s.state === "future"),
  };
}

export function resolveBoardSprint(data: BoardData, selected: number | null): number | null {
  if (data.board.type !== "scrum") return null;
  const { active, future } = openSprints(data.sprints);
  if (selected != null && data.sprints.some((s) => s.id === selected)) return selected;
  return active[0]?.id ?? future[0]?.id ?? null;
}
