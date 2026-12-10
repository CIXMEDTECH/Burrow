import { CircleAlert, CircleCheck, CircleDashed, Info, TriangleAlert } from "lucide-react";
import { createContext, useCallback, useContext, useState, type ReactNode } from "react";
import { cn } from "./cn";

export function Spinner({ className, size = 16 }: { className?: string; size?: number }) {
  return (
    <span
      role="status"
      aria-label="加载中"
      className={cn("inline-block rounded-full border-2 border-current border-r-transparent text-label-2", className)}
      style={{ width: size, height: size, animation: "burrow-spin 0.8s linear infinite" }}
    />
  );
}

export type Status = "ok" | "warn" | "fail" | "info" | "pending";

const statusStyle: Record<Status, { icon: ReactNode; cls: string }> = {
  ok: { icon: <CircleCheck size={16} className="text-good" aria-hidden />, cls: "text-good-text" },
  warn: { icon: <TriangleAlert size={16} className="text-warning" aria-hidden />, cls: "text-warning-text" },
  fail: { icon: <CircleAlert size={16} className="text-critical" aria-hidden />, cls: "text-critical-text" },
  info: { icon: <Info size={16} className="text-label-3" aria-hidden />, cls: "text-label-2" },
  pending: { icon: <CircleDashed size={16} className="text-label-3" aria-hidden />, cls: "text-label-2" },
};

/** A status always shows an icon and a word, never colour alone. */
export function StatusBadge({ status, label }: { status: Status; label: string }) {
  const s = statusStyle[status];
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-[13px] font-medium", s.cls)}>
      {s.icon}
      {label}
    </span>
  );
}

export function StatusIcon({ status }: { status: Status }) {
  return statusStyle[status].icon;
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-1 py-12 text-center">
      <p className="text-[15px] font-medium text-label">{title}</p>
      {children && <div className="max-w-md text-[13px] text-label-2">{children}</div>}
    </div>
  );
}

export function ErrorText({ children }: { children?: ReactNode }) {
  if (!children) return null;
  return (
    <p role="alert" className="flex items-start gap-1.5 text-[13px] text-critical-text">
      <CircleAlert size={16} className="mt-[1px] shrink-0 text-critical" aria-hidden />
      <span>{children}</span>
    </p>
  );
}

// ---- toasts ----

type Toast = { id: number; text: string; kind: "ok" | "fail" };
const ToastCtx = createContext<(text: string, kind?: "ok" | "fail") => void>(() => {});

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const push = useCallback((text: string, kind: "ok" | "fail" = "ok") => {
    const id = Date.now() + Math.random();
    setToasts((t) => [...t, { id, text, kind }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === "fail" ? 6000 : 3000);
  }, []);
  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div aria-live="polite" className="pointer-events-none fixed inset-x-0 bottom-6 z-[60] flex flex-col items-center gap-2 px-4">
        {toasts.map((t) => (
          <div key={t.id} className="glass animate-in pointer-events-auto flex max-w-md items-center gap-2 rounded-full px-4 py-2.5 text-[15px]">
            <StatusIcon status={t.kind} />
            <span>{t.text}</span>
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}

export function useToast() {
  return useContext(ToastCtx);
}
