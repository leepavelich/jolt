import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { store, useActiveBoard, useIsPending, useStore } from "../lib/appStore";
import { columnCategory, columnFor } from "../lib/columns";
import { resolveBoardSprint } from "../lib/derived";
import { useIssueFilter } from "../lib/derived";
import { isTypingTarget } from "../lib/keys";
import { hintForDrop, isNoopDrop, sortedIssues } from "../lib/ranking";
import { isTempKey } from "../lib/store";
import type { BoardColumn, Issue } from "../lib/types";
import { Avatar, CostBadge, formatCost, formatPoints, IssueTypeIcon, PointsBadge, PriorityIcon, StatusDot } from "./ui";

interface DragInfo {
  key: string;
  fromCol: number;
}

interface DropTarget {
  col: number;
  index: number;
}

export function BoardView() {
  const data = useActiveBoard()!;
  const filter = useIssueFilter();
  const boardSprintId = useStore((s) => s.boardSprintId);
  const drawerKey = useStore((s) => s.drawerKey);
  const sprintId = resolveBoardSprint(data, boardSprintId);
  const isScrum = data.board.type === "scrum";

  const columns = useMemo(() => {
    const cols: Issue[][] = data.board.columns.map(() => []);
    for (const issue of sortedIssues(data.issues)) {
      if (isScrum && issue.sprintId !== sprintId) continue;
      if (!filter(issue)) continue;
      const c = columnFor(data.board, issue);
      if (c >= 0) cols[c].push(issue);
    }
    return cols;
  }, [data.issues, data.board, sprintId, isScrum, filter]);

  const [focusedKey, setFocusedKey] = useState<string | null>(null);
  const [drop, setDrop] = useState<DropTarget | null>(null);
  const [draggingKey, setDraggingKey] = useState<string | null>(null);
  const [panning, setPanning] = useState(false);
  const boardRef = useRef<HTMLDivElement>(null);
  const pan = useRef<{ startX: number; startY: number; startScrollLeft: number; startScrollTop: number; pointerId: number } | null>(null);
  const drag = useRef<DragInfo | null>(null);
  const columnsRef = useRef(columns);
  columnsRef.current = columns;

  useEffect(() => {
    if (drawerKey) setFocusedKey(drawerKey);
  }, [drawerKey]);

  const onCardDragStart = useCallback((key: string, fromCol: number) => {
    drag.current = { key, fromCol };
    requestAnimationFrame(() => setDraggingKey(key));
  }, []);

  const onDragEnd = useCallback(() => {
    drag.current = null;
    setDraggingKey(null);
    setDrop(null);
  }, []);

  const onColumnDragOver = useCallback((col: number, index: number) => {
    setDrop((d) => (d && d.col === col && d.index === index ? d : { col, index }));
  }, []);

  const onColumnLeave = useCallback((col: number) => {
    setDrop((d) => (d && d.col === col ? null : d));
  }, []);

  const onColumnDrop = useCallback(
    (col: number, index: number) => {
      const info = drag.current;
      onDragEnd();
      if (!info) return;
      const visible = columnsRef.current[col];
      const hint = hintForDrop(visible, index, [info.key]);
      if (info.fromCol === col) {
        if (isNoopDrop(visible, index, info.key)) return;
        void store.rankIssue(info.key, hint);
      } else {
        const status = data.board.columns[col].statuses[0];
        if (status) void store.transitionIssue(info.key, status, hint);
      }
      setFocusedKey(info.key);
    },
    [data.board, onDragEnd],
  );

  const onOpen = useCallback((key: string) => {
    setFocusedKey(key);
    store.toggleDrawer(key);
  }, []);

  const onBoardPointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || e.pointerType === "touch") return;
    const target = e.target as HTMLElement | null;
    if (target?.closest('[data-card], button, input, textarea, select, a')) return;
    const el = boardRef.current;
    if (!el) return;
    // Let native horizontal/vertical scrollbar drags pass through untouched.
    const rect = el.getBoundingClientRect();
    if (e.clientY >= rect.bottom - 14 || e.clientX >= rect.right - 14) return;
    pan.current = {
      startX: e.clientX,
      startY: e.clientY,
      startScrollLeft: el.scrollLeft,
      startScrollTop: el.scrollTop,
      pointerId: e.pointerId,
    };
    el.setPointerCapture(e.pointerId);
    setPanning(true);
  }, []);

  const onBoardPointerMove = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    const p = pan.current;
    const el = boardRef.current;
    if (!p || !el) return;
    el.scrollLeft = p.startScrollLeft - (e.clientX - p.startX);
    el.scrollTop = p.startScrollTop - (e.clientY - p.startY);
  }, []);

  const endPan = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    const p = pan.current;
    if (!p) return;
    pan.current = null;
    setPanning(false);
    const el = boardRef.current;
    if (el?.hasPointerCapture(p.pointerId)) el.releasePointerCapture(e.pointerId);
  }, []);

  const onBoardDragOver = useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      if (!draggingKey) return;
      const el = boardRef.current;
      if (!el) return;
      const rect = el.getBoundingClientRect();
      const edge = 72;
      if (e.clientX < rect.left + edge) el.scrollLeft -= 18;
      else if (e.clientX > rect.right - edge) el.scrollLeft += 18;
      if (e.clientY < rect.top + edge) el.scrollTop -= 18;
      else if (e.clientY > rect.bottom - edge) el.scrollTop += 18;
    },
    [draggingKey],
  );

  useBoardKeys(columns, focusedKey, setFocusedKey, data.board.columns);

  const noSprint = isScrum && sprintId == null;

  return (
    <div
      ref={boardRef}
      onPointerDown={onBoardPointerDown}
      onPointerMove={onBoardPointerMove}
      onPointerUp={endPan}
      onPointerCancel={endPan}
      onDragOver={onBoardDragOver}
      className={`board-scroll min-h-0 flex-1 overflow-scroll px-3 ${
        panning ? "cursor-grabbing select-none" : "cursor-grab"
      }`}
    >
      {noSprint ? (
        <div className="flex h-full flex-col items-center justify-center text-center text-muted">
          <div className="mb-1 text-[14px] font-semibold text-fg">No active sprint</div>
          <div className="text-[12.5px]">Plan one in Backlog & Sprints (press 2).</div>
        </div>
      ) : (
        <div className="flex min-h-full w-max min-w-full items-stretch gap-2.5 pb-6">
          {data.board.columns.map((col, i) => (
            <Column
              key={col.id}
              col={col}
              colIndex={i}
              issues={columns[i]}
              dropIndex={drop?.col === i ? drop.index : null}
              draggingKey={draggingKey}
              focusedKey={focusedKey}
              onCardDragStart={onCardDragStart}
              onDragEnd={onDragEnd}
              onDragOverAt={onColumnDragOver}
              onLeave={onColumnLeave}
              onDropAt={onColumnDrop}
              onOpen={onOpen}
            />
          ))}
          <div className="w-1 shrink-0" />
        </div>
      )}
    </div>
  );
}

function useBoardKeys(
  columns: Issue[][],
  focusedKey: string | null,
  setFocusedKey: (k: string | null) => void,
  boardColumns: BoardColumn[],
) {
  const stateRef = useRef({ columns, focusedKey });
  stateRef.current = { columns, focusedKey };

  useEffect(() => {
    const locate = (key: string | null): [number, number] => {
      if (!key) return [-1, -1];
      const cols = stateRef.current.columns;
      for (let c = 0; c < cols.length; c++) {
        const r = cols[c].findIndex((i) => i.key === key);
        if (r >= 0) return [c, r];
      }
      return [-1, -1];
    };
    const focus = (key: string) => {
      setFocusedKey(key);
      if (store.getState().drawerKey) store.openDrawer(key);
      requestAnimationFrame(() =>
        document.querySelector(`[data-card][data-key="${CSS.escape(key)}"]`)?.scrollIntoView({ block: "nearest", inline: "nearest" }),
      );
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || isTypingTarget(e.target) || e.metaKey || e.ctrlKey || e.altKey) return;
      const s = store.getState();
      if (s.paletteOpen || s.createDraft || s.view !== "board") return;
      const cols = stateRef.current.columns;
      const [c, r] = locate(stateRef.current.focusedKey);
      const firstNonEmpty = cols.findIndex((col) => col.length);
      const key = e.key;
      if (["j", "k", "h", "l", "ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "H", "L"].includes(key) && c < 0) {
        if (firstNonEmpty >= 0) {
          e.preventDefault();
          focus(cols[firstNonEmpty][0].key);
        }
        return;
      }
      const current = c >= 0 ? cols[c][r] : undefined;
      if ((key === "H" || key === "L") && e.shiftKey && current) {
        e.preventDefault();
        const target = c + (key === "L" ? 1 : -1);
        const status = boardColumns[target]?.statuses[0];
        if (status) void store.transitionIssue(current.key, status);
        return;
      }
      if (e.shiftKey && key !== "?") return;
      switch (key) {
        case "j":
        case "ArrowDown":
          e.preventDefault();
          if (r + 1 < cols[c].length) focus(cols[c][r + 1].key);
          break;
        case "k":
        case "ArrowUp":
          e.preventDefault();
          if (r > 0) focus(cols[c][r - 1].key);
          break;
        case "h":
        case "ArrowLeft":
        case "l":
        case "ArrowRight": {
          e.preventDefault();
          const dir = key === "h" || key === "ArrowLeft" ? -1 : 1;
          for (let t = c + dir; t >= 0 && t < cols.length; t += dir) {
            if (cols[t].length) {
              focus(cols[t][Math.min(r, cols[t].length - 1)].key);
              break;
            }
          }
          break;
        }
        case "Enter":
          if (current) {
            e.preventDefault();
            store.openDrawer(current.key);
          }
          break;
        case "o":
          if (current?.url) {
            e.preventDefault();
            window.open(current.url, "_blank", "noopener");
          }
          break;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [setFocusedKey, boardColumns]);
}

interface ColumnProps {
  col: BoardColumn;
  colIndex: number;
  issues: Issue[];
  dropIndex: number | null;
  draggingKey: string | null;
  focusedKey: string | null;
  onCardDragStart: (key: string, fromCol: number) => void;
  onDragEnd: () => void;
  onDragOverAt: (col: number, index: number) => void;
  onLeave: (col: number) => void;
  onDropAt: (col: number, index: number) => void;
  onOpen: (key: string) => void;
}

const Column = memo(function Column({
  col,
  colIndex,
  issues,
  dropIndex,
  draggingKey,
  focusedKey,
  onCardDragStart,
  onDragEnd,
  onDragOverAt,
  onLeave,
  onDropAt,
  onOpen,
}: ColumnProps) {
  const listRef = useRef<HTMLDivElement>(null);
  const { points, cost } = useMemo(
    () =>
      issues.reduce(
        (sum, i) => ({ points: sum.points + (i.storyPoints ?? 0), cost: sum.cost + (i.costEstimate ?? 0) }),
        { points: 0, cost: 0 },
      ),
    [issues],
  );

  const indexAt = (clientY: number): number => {
    const cards = listRef.current?.querySelectorAll<HTMLElement>(":scope > [data-card]");
    if (!cards) return issues.length;
    for (let i = 0; i < cards.length; i++) {
      const r = cards[i].getBoundingClientRect();
      if (clientY < r.top + r.height / 2) return i;
    }
    return cards.length;
  };

  const focusedHere = focusedKey && issues.some((i) => i.key === focusedKey) ? focusedKey : null;
  const draggingHere = draggingKey && issues.some((i) => i.key === draggingKey) ? draggingKey : null;
  const isTarget = dropIndex !== null;

  return (
    <section
      className={`flex w-[288px] shrink-0 flex-col rounded-[10px] transition-colors duration-100 ${isTarget ? "bg-accent-soft/50" : ""}`}
      onDragOver={(e) => {
        if (!draggingKey) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "move";
        onDragOverAt(colIndex, indexAt(e.clientY));
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) onLeave(colIndex);
      }}
      onDrop={(e) => {
        e.preventDefault();
        onDropAt(colIndex, indexAt(e.clientY));
      }}
    >
      <header className="sticky top-0 z-10 flex shrink-0 items-center gap-2 bg-bg/95 px-2 pt-3 pb-2 backdrop-blur">
        <StatusDot category={columnCategory(col)} />
        <span className="truncate text-[12.5px] font-medium">{col.name}</span>
        <span className="num text-[12px] text-faint">{issues.length}</span>
        <span className="flex-1" />
        {points > 0 && <span className="num text-[11px] text-faint" title="Story points">{formatPoints(points)} pts</span>}
        {points > 0 && cost > 0 && <span className="text-[11px] text-faint">·</span>}
        {cost > 0 && <span className="num text-[11px] text-ok/80" title="Cost estimate">{formatCost(cost)}</span>}
      </header>
      <div ref={listRef} className="flex flex-1 flex-col gap-1.5 px-1 pb-4">
        {issues.map((issue, i) => (
          <CardSlot key={issue.key} showBar={dropIndex === i}>
            <Card
              issue={issue}
              colIndex={colIndex}
              focused={issue.key === focusedHere}
              dragging={issue.key === draggingHere}
              onDragStart={onCardDragStart}
              onDragEnd={onDragEnd}
              onOpen={onOpen}
            />
          </CardSlot>
        ))}
        {dropIndex === issues.length && <div className="drop-bar -my-[4px] shrink-0" />}
        {!issues.length && (
          <div
            className={`flex h-20 shrink-0 items-center justify-center rounded-lg border border-dashed text-[12px] text-faint ${
              isTarget ? "border-accent" : "border-line"
            }`}
          >
            {draggingKey ? "Drop here" : "No issues"}
          </div>
        )}
      </div>
    </section>
  );
});

function CardSlot({ showBar, children }: { showBar: boolean; children: React.ReactNode }) {
  return (
    <>
      {showBar && <div className="drop-bar -my-[4px] shrink-0" />}
      {children}
    </>
  );
}

interface CardProps {
  issue: Issue;
  colIndex: number;
  focused: boolean;
  dragging: boolean;
  onDragStart: (key: string, fromCol: number) => void;
  onDragEnd: () => void;
  onOpen: (key: string) => void;
}

const Card = memo(function Card({ issue, colIndex, focused, dragging, onDragStart, onDragEnd, onOpen }: CardProps) {
  const pending = useIsPending(issue.key);
  const temp = isTempKey(issue.key);
  return (
    <div
      data-card
      data-key={issue.key}
      draggable={!temp}
      onDragStart={(e) => {
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", issue.key);
        onDragStart(issue.key, colIndex);
      }}
      onDragEnd={onDragEnd}
      onClick={() => onOpen(issue.key)}
      className={`card-cv group relative shrink-0 cursor-pointer rounded-[8px] border bg-surface px-2.5 pt-2 pb-2 transition-[background-color,border-color,opacity] duration-100 hover:border-line-strong hover:bg-raised ${
        focused ? "border-accent/80 ring-1 ring-accent/60" : "border-line"
      } ${dragging ? "opacity-35" : ""} ${temp ? "opacity-70" : ""}`}
    >
      {pending && <span className="pending-dot top-1.5 right-1.5" title="Saving to Jira…" />}
      <div className="mb-1 flex items-center gap-1.5">
        <IssueTypeIcon type={issue.issueType} size={13} />
        <span className="issue-key text-faint">{temp ? "Creating…" : issue.key}</span>
        <span className="flex-1" />
        <PriorityIcon priority={issue.priority} size={13} />
      </div>
      <div className="mb-1.5 line-clamp-2 text-[12.75px] leading-[1.4] text-fg">{issue.summary}</div>
      <div className="flex min-h-[18px] items-center gap-1">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1 overflow-hidden" style={{ maxHeight: 18 }}>
          {issue.epicName && (
            <span className="inline-flex h-[18px] max-w-[130px] items-center gap-1 truncate rounded-[5px] border border-line px-1.5 text-[11px] text-muted">
              <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#a78bfa]" />
              <span className="truncate">{issue.epicName}</span>
            </span>
          )}
          {issue.labels.slice(0, 2).map((l) => (
            <span key={l} className="inline-flex h-[18px] max-w-[90px] items-center truncate rounded-[5px] bg-raised px-1.5 text-[11px] text-muted">
              {l}
            </span>
          ))}
        </div>
        <PointsBadge points={issue.storyPoints} />
        <CostBadge cost={issue.costEstimate} />
        <Avatar user={issue.assignee} size={18} />
      </div>
    </div>
  );
});
