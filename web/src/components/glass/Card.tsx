import type { ReactNode } from "react";
import { cn } from "./cn";

/** Content-layer container: opaque, no glass (UI.md section 3). */
export function Card({ title, actions, children, className, padded = true }: {
  title?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
  padded?: boolean;
}) {
  return (
    <section className={cn("rounded-[18px] bg-surface shadow-[0_1px_2px_rgb(0_0_0/0.04),0_0_0_0.5px_rgb(0_0_0/0.04)]", className)}>
      {(title || actions) && (
        <header className="flex flex-wrap items-center justify-between gap-3 px-4 pt-4 pb-1">
          {title && <h2 className="text-[17px] font-semibold">{title}</h2>}
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </header>
      )}
      <div className={padded ? "p-4" : ""}>{children}</div>
    </section>
  );
}

/** Stat tile: label, value (semibold, auto-compact), optional note. */
export function StatTile({ label, value, note }: { label: string; value: ReactNode; note?: ReactNode }) {
  return (
    <div className="h-full rounded-[18px] bg-surface p-4 shadow-[0_1px_2px_rgb(0_0_0/0.04),0_0_0_0.5px_rgb(0_0_0/0.04)]">
      <p className="text-[13px] text-label-2">{label}</p>
      <p className="mt-1 text-[28px] leading-tight font-semibold">{value}</p>
      {note && <div className="mt-1 text-[13px] text-label-2">{note}</div>}
    </div>
  );
}

/** Key-value rows. */
export function Rows({ rows }: { rows: { k: ReactNode; v: ReactNode }[] }) {
  return (
    <dl className="divide-y divide-separator">
      {rows.map((r, i) => (
        <div key={i} className="flex flex-wrap items-center justify-between gap-2 py-2.5">
          <dt className="text-[15px] text-label-2">{r.k}</dt>
          <dd className="min-w-0 text-right text-[15px] break-all">{r.v}</dd>
        </div>
      ))}
    </dl>
  );
}
