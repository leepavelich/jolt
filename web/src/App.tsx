import { RefreshCw, Zap } from "lucide-react";
import { useEffect } from "react";
import { BacklogView } from "./components/BacklogView";
import { BoardView } from "./components/BoardView";
import { BulkBar } from "./components/BulkBar";
import { CommandPalette } from "./components/CommandPalette";
import { CreateIssueModal } from "./components/CreateIssueModal";
import { IssueDrawer } from "./components/IssueDrawer";
import { SetupScreen } from "./components/SetupScreen";
import { Sidebar } from "./components/Sidebar";
import { Toasts } from "./components/Toasts";
import { TopBar } from "./components/TopBar";
import { store, useActiveBoard, useStore } from "./lib/appStore";
import { isTypingTarget, noModifiers, runEscape } from "./lib/keys";

export function App() {
  const me = useStore((s) => s.me);
  const meError = useStore((s) => s.meError);
  if (!me) {
    if (!meError) return <div className="h-full bg-bg" />;
    return (
      <div className="flex h-full items-center justify-center bg-bg p-6">
        <div className="pop w-[380px] p-6 text-center">
          <Zap className="mx-auto mb-3 text-accent" size={22} strokeWidth={1.5} />
          <div className="mb-1 text-[14px] font-semibold">Can't reach Jolt</div>
          <div className="mb-4 text-[12.5px] text-muted">{meError}</div>
          <button className="btn btn-outline mx-auto" onClick={() => void store.init()}>
            <RefreshCw size={13} strokeWidth={1.5} /> Retry
          </button>
        </div>
      </div>
    );
  }
  if (!me.authenticated) return <SetupScreen me={me} />;
  return <Shell />;
}

function useGlobalHotkeys() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const s = store.getState();
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        store.setPalette(!s.paletteOpen);
        return;
      }
      if (e.key === "Escape") {
        if (runEscape()) {
          e.preventDefault();
          return;
        }
        if (isTypingTarget(e.target)) {
          (e.target as HTMLElement).blur();
          return;
        }
        if (s.drawerKey) store.openDrawer(null);
        else if (s.selection.size) store.clearSelection();
        return;
      }
      if (e.defaultPrevented || isTypingTarget(e.target) || !noModifiers(e)) return;
      if (s.paletteOpen || s.createDraft) return;
      switch (e.key) {
        case "/":
          e.preventDefault();
          document.getElementById("jolt-search")?.focus();
          break;
        case "c":
          e.preventDefault();
          store.openCreate();
          break;
        case "1":
          store.setView("board");
          break;
        case "2":
          store.setView("backlog");
          break;
        case "m":
          store.setQuick("mine");
          break;
        case "r":
          void store.refresh();
          break;
        case "[":
          store.toggleSidebar();
          break;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}

function Shell() {
  useGlobalHotkeys();
  const view = useStore((s) => s.view);
  const createOpen = useStore((s) => s.createDraft !== null);
  const paletteOpen = useStore((s) => s.paletteOpen);
  return (
    <div className="flex h-full overflow-hidden bg-bg text-fg">
      <Sidebar />
      <main className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <TopBar />
        <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
          <BoardGate>{view === "board" ? <BoardView /> : <BacklogView />}</BoardGate>
        </div>
      </main>
      <IssueDrawer />
      {view === "backlog" && <BulkBar />}
      {createOpen && <CreateIssueModal />}
      {paletteOpen && <CommandPalette />}
      <Toasts />
    </div>
  );
}

function BoardGate({ children }: { children: React.ReactNode }) {
  const data = useActiveBoard();
  const boards = useStore((s) => s.boards);
  const boardsError = useStore((s) => s.boardsError);
  const boardError = useStore((s) => s.boardError);
  const activeId = useStore((s) => s.activeBoardId);
  if (data) return <>{children}</>;
  const err = boardError || boardsError;
  if (err) {
    return (
      <Centered>
        <div className="mb-1 text-[14px] font-semibold">Couldn't load board</div>
        <div className="mb-4 max-w-[420px] text-[12.5px] text-muted">{err}</div>
        <button
          className="btn btn-outline"
          onClick={() => (activeId != null ? void store.loadBoardState(activeId) : void store.loadBoards())}
        >
          <RefreshCw size={13} strokeWidth={1.5} /> Retry
        </button>
      </Centered>
    );
  }
  if (boards && !boards.length) {
    return (
      <Centered>
        <div className="mb-1 text-[14px] font-semibold">No boards on this site</div>
        <div className="text-[12.5px] text-muted">Create a Scrum or Kanban board in Jira, then press R to sync.</div>
      </Centered>
    );
  }
  return <BoardSkeleton />;
}

function Centered({ children }: { children: React.ReactNode }) {
  return <div className="flex h-full flex-col items-center justify-center p-6 text-center">{children}</div>;
}

function BoardSkeleton() {
  return (
    <div className="flex h-full gap-3 overflow-hidden p-4">
      {[5, 3, 4, 2].map((n, i) => (
        <div key={i} className="w-[288px] shrink-0">
          <div className="skeleton mb-3 h-5 w-32" />
          {Array.from({ length: n }, (_, j) => (
            <div key={j} className="skeleton mb-2 h-[84px]" />
          ))}
        </div>
      ))}
    </div>
  );
}
