import { AlertTriangle, CheckCircle2, Info, X } from "lucide-react";
import { store, useStore } from "../lib/appStore";

export function Toasts() {
  const toasts = useStore((s) => s.toasts);
  if (!toasts.length) return null;
  return (
    <div className="pointer-events-none fixed right-4 bottom-4 z-[90] flex w-[340px] flex-col gap-2" aria-live="polite">
      {toasts.map((t) => {
        const Icon = t.kind === "error" ? AlertTriangle : t.kind === "success" ? CheckCircle2 : Info;
        const color = t.kind === "error" ? "text-danger" : t.kind === "success" ? "text-ok" : "text-accent-strong";
        return (
          <div
            key={t.id}
            role={t.kind === "error" ? "alert" : "status"}
            className={`pop anim-in pointer-events-auto flex items-start gap-2.5 px-3 py-2.5 ${t.kind === "error" ? "border-danger/40" : ""}`}
          >
            <Icon size={15} strokeWidth={1.75} className={`mt-px shrink-0 ${color}`} />
            <div className="min-w-0 flex-1">
              <div className="text-[12.5px] font-medium">{t.message}</div>
              {t.detail && <div className="mt-0.5 line-clamp-3 text-[12px] text-muted">{t.detail}</div>}
            </div>
            <button className="shrink-0 text-faint hover:text-fg" onClick={() => store.dismissToast(t.id)} title="Dismiss">
              <X size={13} />
            </button>
          </div>
        );
      })}
    </div>
  );
}
