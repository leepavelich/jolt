import { CircleUser, Columns3, FilterX, LayoutList, Moon, Plus, RefreshCw, Search, SquareKanban } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { store, useActiveBoard, useStore } from "../lib/appStore";
import { fuzzyFilter, fuzzyScore } from "../lib/fuzzy";
import { pushEscape } from "../lib/keys";
import { sortedIssues } from "../lib/ranking";
import { isTempKey } from "../lib/store";
import { IssueTypeIcon, Kbd, StatusDot } from "./ui";

interface Item {
  id: string;
  group: "Actions" | "Issues" | "Boards";
  label: string;
  sub?: string;
  icon: ReactNode;
  hint?: string;
  run: () => void;
}

export function CommandPalette() {
  const data = useActiveBoard();
  const boards = useStore((s) => s.boards);
  const activeBoardId = useStore((s) => s.activeBoardId);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
    return pushEscape(() => store.setPalette(false));
  }, []);

  const close = () => store.setPalette(false);

  const actions = useMemo<Item[]>(
    () => [
      { id: "a:board", group: "Actions", label: "Go to Board", icon: <Columns3 size={14} strokeWidth={1.5} />, hint: "1", run: () => store.setView("board") },
      { id: "a:backlog", group: "Actions", label: "Go to Backlog & Sprints", icon: <LayoutList size={14} strokeWidth={1.5} />, hint: "2", run: () => store.setView("backlog") },
      { id: "a:create", group: "Actions", label: "Create issue", icon: <Plus size={14} strokeWidth={1.5} />, hint: "C", run: () => store.openCreate() },
      { id: "a:mine", group: "Actions", label: "Filter: My issues", icon: <CircleUser size={14} strokeWidth={1.5} />, hint: "M", run: () => store.setFilters({ quick: "mine" }) },
      { id: "a:clear", group: "Actions", label: "Clear filters", icon: <FilterX size={14} strokeWidth={1.5} />, run: () => store.clearFilters() },
      { id: "a:sync", group: "Actions", label: "Force sync now", icon: <RefreshCw size={14} strokeWidth={1.5} />, hint: "R", run: () => void store.refresh() },
      { id: "a:theme", group: "Actions", label: "Toggle dark / light theme", icon: <Moon size={14} strokeWidth={1.5} />, run: () => store.toggleTheme() },
    ],
    [],
  );

  const boardItems = useMemo<Item[]>(
    () =>
      (boards ?? [])
        .filter((b) => b.id !== activeBoardId)
        .map((b) => ({
          id: `b:${b.id}`,
          group: "Boards",
          label: `Switch board: ${b.name}`,
          sub: b.projectKey,
          icon: <SquareKanban size={14} strokeWidth={1.5} />,
          run: () => store.selectBoard(b.id),
        })),
    [boards, activeBoardId],
  );

  const issues = useMemo(() => (data ? sortedIssues(data.issues).filter((i) => !isTempKey(i.key)) : []), [data?.issues]);

  const results = useMemo<Item[]>(() => {
    const q = query.trim();
    const acts = fuzzyFilter([...actions, ...boardItems], q, (a) => `${a.label} ${a.sub ?? ""}`, q ? 6 : 20);
    const upper = q.toUpperCase();
    const exact = issues.find((i) => i.key === upper);
    let matched = q
      ? issues
          .map((i) => {
            const keyScore = fuzzyScore(q, i.key);
            const sumScore = fuzzyScore(q, i.summary);
            const best = Math.max(keyScore === null ? -Infinity : keyScore + 50, sumScore ?? -Infinity);
            return { i, s: best };
          })
          .filter((x) => x.s > -Infinity)
          .sort((a, b) => b.s - a.s)
          .slice(0, 40)
          .map((x) => x.i)
      : issues.slice(0, 8);
    if (exact) matched = [exact, ...matched.filter((i) => i !== exact)];
    const issueItems: Item[] = matched.map((i) => ({
      id: `i:${i.key}`,
      group: "Issues",
      label: i.summary,
      sub: i.key,
      icon: <IssueTypeIcon type={i.issueType} />,
      hint: i.statusName,
      run: () => store.openDrawer(i.key),
    }));
    return exact || (q && /^[A-Z][A-Z0-9]+-\d*$/i.test(q)) ? [...issueItems, ...acts] : [...acts, ...issueItems];
  }, [query, actions, boardItems, issues]);

  useEffect(() => setActive(0), [query]);
  useEffect(() => {
    listRef.current?.querySelector(`[data-idx="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const runItem = (item: Item | undefined) => {
    if (!item) return;
    close();
    item.run();
  };

  const statusOf = (key: string) => data?.issues.get(key)?.statusCategory ?? "new";

  let lastGroup = "";
  return (
    <div className="fixed inset-0 z-[60] flex items-start justify-center bg-[var(--scrim)] px-4 pt-[14vh]" onMouseDown={close}>
      <div className="pop anim-in w-full max-w-[600px] overflow-hidden" onMouseDown={(e) => e.stopPropagation()} role="dialog" aria-label="Command palette">
        <div className="flex items-center gap-2.5 border-b border-line px-3.5">
          <Search size={15} strokeWidth={1.5} className="text-faint" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown" || (e.ctrlKey && e.key === "n")) {
                e.preventDefault();
                setActive((a) => Math.min(a + 1, results.length - 1));
              } else if (e.key === "ArrowUp" || (e.ctrlKey && e.key === "p")) {
                e.preventDefault();
                setActive((a) => Math.max(a - 1, 0));
              } else if (e.key === "Enter") {
                e.preventDefault();
                runItem(results[active]);
              }
            }}
            placeholder="Search issues or type a command…"
            className="h-12 w-full bg-transparent text-[14px] outline-none placeholder:text-faint"
          />
          <Kbd>Esc</Kbd>
        </div>
        <div ref={listRef} className="max-h-[420px] overflow-y-auto p-1.5" role="listbox">
          {results.map((item, idx) => {
            const header = item.group !== lastGroup ? item.group : null;
            lastGroup = item.group;
            return (
              <div key={item.id}>
                {header && <div className="px-2 pt-2 pb-1 text-[11px] font-medium text-faint">{header}</div>}
                <div
                  data-idx={idx}
                  role="option"
                  aria-selected={idx === active}
                  onPointerMove={() => idx !== active && setActive(idx)}
                  onClick={() => runItem(item)}
                  className={`flex h-[34px] items-center gap-2.5 rounded-[6px] px-2.5 text-[13px] ${idx === active ? "bg-hover" : ""}`}
                >
                  <span className="flex w-4 shrink-0 justify-center text-muted">{item.icon}</span>
                  {item.group === "Issues" && <span className="issue-key w-[72px] shrink-0 truncate text-faint">{item.sub}</span>}
                  <span className="min-w-0 flex-1 truncate">{item.label}</span>
                  {item.group === "Issues" ? (
                    <span className="flex shrink-0 items-center gap-1.5 text-[11.5px] text-faint">
                      <StatusDot category={statusOf(item.sub!)} size={6} />
                      {item.hint}
                    </span>
                  ) : (
                    item.hint && <Kbd>{item.hint}</Kbd>
                  )}
                </div>
              </div>
            );
          })}
          {!results.length && <div className="px-3 py-6 text-center text-[12.5px] text-faint">No results</div>}
        </div>
      </div>
    </div>
  );
}
