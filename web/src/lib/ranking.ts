import type { Issue } from "./types";

export function compareRank(a: Issue, b: Issue): number {
  return a.rankIndex - b.rankIndex || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0);
}

const sortedCache = new WeakMap<Map<string, Issue>, Issue[]>();

export function sortedIssues(issues: Map<string, Issue>): Issue[] {
  let sorted = sortedCache.get(issues);
  if (!sorted) {
    sorted = Array.from(issues.values()).sort(compareRank);
    sortedCache.set(issues, sorted);
  }
  return sorted;
}

export interface RankHint {
  rankBeforeKey: string;
  rankAfterKey: string;
}

export function rankIndexesFor(
  issues: Map<string, Issue>,
  movingKeys: readonly string[],
  hint: RankHint,
): number[] | null {
  const moving = new Set(movingKeys);
  const order = sortedIssues(issues).filter((i) => !moving.has(i.key));
  let prev: number;
  let next: number;
  if (hint.rankBeforeKey) {
    const idx = order.findIndex((i) => i.key === hint.rankBeforeKey);
    if (idx < 0) return null;
    next = order[idx].rankIndex;
    prev = idx > 0 ? order[idx - 1].rankIndex : next - 1;
  } else if (hint.rankAfterKey) {
    const idx = order.findIndex((i) => i.key === hint.rankAfterKey);
    if (idx < 0) return null;
    prev = order[idx].rankIndex;
    next = idx + 1 < order.length ? order[idx + 1].rankIndex : prev + 1;
  } else {
    return null;
  }
  if (next <= prev) next = prev + 1;
  const step = (next - prev) / (movingKeys.length + 1);
  return movingKeys.map((_, i) => prev + step * (i + 1));
}

export function hintForDrop(visible: readonly Issue[], index: number, movingKeys: readonly string[]): RankHint {
  const moving = new Set(movingKeys);
  const before = visible.slice(0, index).filter((i) => !moving.has(i.key));
  const after = visible.slice(index).filter((i) => !moving.has(i.key));
  if (after.length) return { rankBeforeKey: after[0].key, rankAfterKey: "" };
  if (before.length) return { rankBeforeKey: "", rankAfterKey: before[before.length - 1].key };
  return { rankBeforeKey: "", rankAfterKey: "" };
}

export function isNoopDrop(visible: readonly Issue[], index: number, key: string): boolean {
  const pos = visible.findIndex((i) => i.key === key);
  return pos >= 0 && (index === pos || index === pos + 1);
}
