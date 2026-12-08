import { Check, Search } from "lucide-react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { fuzzyFilter } from "../lib/fuzzy";
import { pushEscape } from "../lib/keys";

interface PopoverProps {
  anchor: HTMLElement | null;
  onClose: () => void;
  children: ReactNode;
  align?: "start" | "end";
  width?: number;
}

export function Popover({ anchor, onClose, children, align = "start", width = 240 }: PopoverProps) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useLayoutEffect(() => {
    if (!anchor || !ref.current) return;
    const a = anchor.getBoundingClientRect();
    const h = ref.current.offsetHeight;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    let left = align === "end" ? a.right - width : a.left;
    left = Math.max(8, Math.min(left, vw - width - 8));
    let top = a.bottom + 4;
    if (top + h > vh - 8 && a.top - h - 4 > 8) top = a.top - h - 4;
    top = Math.max(8, Math.min(top, vh - h - 8));
    setPos({ top, left });
  }, [anchor, align, width]);

  useEffect(() => {
    if (!anchor) return;
    const popEsc = pushEscape(() => onCloseRef.current());
    const onDown = (e: PointerEvent) => {
      const t = e.target as Node;
      if (ref.current?.contains(t) || anchor.contains(t)) return;
      onCloseRef.current();
    };
    const onScroll = (e: Event) => {
      if (ref.current?.contains(e.target as Node)) return;
      onCloseRef.current();
    };
    document.addEventListener("pointerdown", onDown, true);
    window.addEventListener("resize", onScroll);
    document.addEventListener("scroll", onScroll, true);
    return () => {
      popEsc();
      document.removeEventListener("pointerdown", onDown, true);
      window.removeEventListener("resize", onScroll);
      document.removeEventListener("scroll", onScroll, true);
    };
  }, [anchor]);

  if (!anchor) return null;
  return createPortal(
    <div
      ref={ref}
      className="pop anim-in fixed z-[70] overflow-hidden"
      style={{ width, top: pos?.top ?? -9999, left: pos?.left ?? -9999 }}
      onClick={(e) => e.stopPropagation()}
    >
      {children}
    </div>,
    document.body,
  );
}

export interface PickerItem {
  id: string;
  label: string;
  icon?: ReactNode;
  hint?: ReactNode;
  selected?: boolean;
  keywords?: string;
}

interface PickerListProps {
  items: PickerItem[];
  onSelect: (item: PickerItem) => void;
  placeholder?: string;
  searchable?: boolean;
  footer?: ReactNode;
}

export function PickerList({ items, onSelect, placeholder = "Search…", searchable, footer }: PickerListProps) {
  const [query, setQuery] = useState("");
  const showSearch = searchable ?? items.length > 7;
  const filtered = useMemo(
    () => (query ? fuzzyFilter(items, query, (i) => `${i.label} ${i.keywords ?? ""}`, 100) : items),
    [items, query],
  );
  const initial = Math.max(0, items.findIndex((i) => i.selected));
  const [active, setActive] = useState(initial);
  const listRef = useRef<HTMLDivElement>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (showSearch) inputRef.current?.focus();
    else rootRef.current?.focus();
  }, [showSearch]);

  useEffect(() => setActive(query ? 0 : initial), [query, initial]);

  useEffect(() => {
    const el = listRef.current?.children[active] as HTMLElement | undefined;
    el?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown" || (e.key === "j" && !showSearch) || (e.ctrlKey && e.key === "n")) {
      e.preventDefault();
      setActive((a) => Math.min(a + 1, filtered.length - 1));
    } else if (e.key === "ArrowUp" || (e.key === "k" && !showSearch) || (e.ctrlKey && e.key === "p")) {
      e.preventDefault();
      setActive((a) => Math.max(a - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      e.stopPropagation();
      const item = filtered[active];
      if (item) onSelect(item);
    }
  };

  return (
    <div ref={rootRef} tabIndex={-1} onKeyDown={onKeyDown} className="outline-none">
      {showSearch && (
        <div className="flex items-center gap-2 border-b border-line px-2.5">
          <Search size={13} strokeWidth={1.5} className="text-faint" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={placeholder}
            className="h-8 w-full bg-transparent text-[12.5px] outline-none placeholder:text-faint"
          />
        </div>
      )}
      <div ref={listRef} className="max-h-[300px] overflow-y-auto p-1" role="listbox">
        {filtered.map((item, i) => (
          <div
            key={item.id}
            role="option"
            aria-selected={i === active}
            onPointerMove={() => i !== active && setActive(i)}
            onClick={() => onSelect(item)}
            className={`flex h-[30px] items-center gap-2 rounded-[5px] px-2 text-[12.5px] ${i === active ? "bg-hover text-fg" : "text-fg/90"}`}
          >
            {item.icon && <span className="flex w-4 shrink-0 justify-center">{item.icon}</span>}
            <span className="min-w-0 flex-1 truncate">{item.label}</span>
            {item.hint && <span className="shrink-0 text-[11px] text-faint">{item.hint}</span>}
            {item.selected && <Check size={13} strokeWidth={2} className="shrink-0 text-accent-strong" />}
          </div>
        ))}
        {!filtered.length && <div className="px-2 py-3 text-center text-[12px] text-faint">No matches</div>}
      </div>
      {footer}
    </div>
  );
}
