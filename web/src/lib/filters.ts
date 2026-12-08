import type { Issue } from "./types";

export type QuickView = "all" | "mine" | "high" | "unassigned";

export interface Filters {
  search: string;
  assignees: string[];
  types: string[];
  priorities: string[];
  quick: QuickView;
}

export const UNASSIGNED = "__unassigned__";

export const emptyFilters: Filters = { search: "", assignees: [], types: [], priorities: [], quick: "all" };

export function hasActiveFilters(f: Filters): boolean {
  return !!(f.search.trim() || f.assignees.length || f.types.length || f.priorities.length || f.quick !== "all");
}

const HIGH = new Set(["highest", "high", "critical", "blocker", "urgent"]);

export function isHighPriority(p: string): boolean {
  return HIGH.has(p.toLowerCase());
}

export function matchesQuick(issue: Issue, quick: QuickView, meId: string | undefined): boolean {
  switch (quick) {
    case "mine":
      return !!meId && issue.assignee?.accountId === meId;
    case "high":
      return isHighPriority(issue.priority);
    case "unassigned":
      return !issue.assignee;
    default:
      return true;
  }
}

export function matchesSearch(issue: Issue, terms: string[]): boolean {
  if (!terms.length) return true;
  const hay = `${issue.key} ${issue.summary} ${issue.epicName} ${issue.labels.join(" ")} ${issue.assignee?.displayName ?? ""}`.toLowerCase();
  return terms.every((t) => hay.includes(t));
}

export function searchTerms(search: string): string[] {
  return search.toLowerCase().split(/\s+/).filter(Boolean);
}

export function makeFilter(f: Filters, meId: string | undefined): (issue: Issue) => boolean {
  const terms = searchTerms(f.search);
  const assignees = f.assignees.length ? new Set(f.assignees) : null;
  const types = f.types.length ? new Set(f.types) : null;
  const priorities = f.priorities.length ? new Set(f.priorities) : null;
  return (issue) =>
    matchesQuick(issue, f.quick, meId) &&
    (!assignees || assignees.has(issue.assignee?.accountId ?? UNASSIGNED)) &&
    (!types || types.has(issue.issueType)) &&
    (!priorities || priorities.has(issue.priority)) &&
    matchesSearch(issue, terms);
}
