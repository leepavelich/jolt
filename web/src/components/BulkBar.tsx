import { Archive, ArrowRight, X } from "lucide-react";
import { store, useActiveBoard, useStore } from "../lib/appStore";
import { openSprints } from "../lib/derived";
import { Kbd } from "./ui";

export function BulkBar() {
  const selection = useStore((s) => s.selection);
  const data = useActiveBoard();
  if (!selection.size || !data) return null;
  const { active, future } = openSprints(data.sprints);
  const keys = [...selection];
  const move = (sprintId: number | null) => {
    void store.moveToSprint(keys, sprintId);
    store.clearSelection();
  };
  return (
    <div className="pointer-events-none fixed inset-x-0 bottom-5 z-40 flex justify-center px-4">
      <div className="pop anim-in pointer-events-auto flex max-w-full items-center gap-1 overflow-x-auto p-1.5">
        <span className="num px-2 text-[12.5px] font-medium whitespace-nowrap">{selection.size} selected</span>
        <span className="mx-1 h-5 w-px bg-line" />
        {[...active, ...future].map((s) => (
          <button key={s.id} className="btn btn-ghost h-7 px-2 text-[12px] text-fg" onClick={() => move(s.id)}>
            <ArrowRight size={13} strokeWidth={1.5} className="text-faint" /> {s.name}
          </button>
        ))}
        <button className="btn btn-ghost h-7 px-2 text-[12px] text-fg" onClick={() => move(null)}>
          <Archive size={13} strokeWidth={1.5} className="text-faint" /> Backlog
        </button>
        <span className="mx-1 h-5 w-px bg-line" />
        <button className="btn btn-ghost h-7 px-2 text-[12px]" onClick={() => store.clearSelection()} title="Clear selection">
          <X size={13} strokeWidth={1.5} /> <Kbd>Esc</Kbd>
        </button>
      </div>
    </div>
  );
}
