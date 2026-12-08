import type { Board, BoardColumn, BoardStatus, Issue } from "./types";

export interface ColumnIndex {
  byStatusId: Map<string, number>;
  byStatusName: Map<string, number>;
  byCategory: Map<string, number>;
}

const cache = new WeakMap<Board, ColumnIndex>();

export function columnIndex(board: Board): ColumnIndex {
  let idx = cache.get(board);
  if (idx) return idx;
  idx = { byStatusId: new Map(), byStatusName: new Map(), byCategory: new Map() };
  board.columns.forEach((col, i) => {
    for (const s of col.statuses) {
      if (!idx!.byStatusId.has(s.id)) idx!.byStatusId.set(s.id, i);
      const n = s.name.toLowerCase();
      if (!idx!.byStatusName.has(n)) idx!.byStatusName.set(n, i);
      if (!idx!.byCategory.has(s.category)) idx!.byCategory.set(s.category, i);
    }
  });
  cache.set(board, idx);
  return idx;
}

export function columnFor(board: Board, issue: Issue): number {
  const idx = columnIndex(board);
  return (
    idx.byStatusId.get(issue.statusId) ??
    idx.byStatusName.get(issue.statusName.toLowerCase()) ??
    idx.byCategory.get(issue.statusCategory) ??
    -1
  );
}

export function allStatuses(board: Board): BoardStatus[] {
  const seen = new Set<string>();
  const out: BoardStatus[] = [];
  for (const col of board.columns) {
    for (const s of col.statuses) {
      if (!seen.has(s.id)) {
        seen.add(s.id);
        out.push(s);
      }
    }
  }
  return out;
}

export function primaryStatus(col: BoardColumn): BoardStatus | undefined {
  return col.statuses[0];
}

export function columnCategory(col: BoardColumn): string {
  return col.statuses[0]?.category ?? "new";
}
