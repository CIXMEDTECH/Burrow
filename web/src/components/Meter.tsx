import { bytes } from "@/lib/format";

/** Storage usage: a thin bar plus the numbers in text. */
export function Meter({ used, total }: { used: number; total: number }) {
  if (!total) return <span className="text-[13px] text-label-2">{bytes(used)}，不限额</span>;
  const pct = Math.min(100, (used / total) * 100);
  const color = pct >= 95 ? "bg-critical" : pct >= 80 ? "bg-warning" : "bg-accent";
  return (
    <div className="flex min-w-32 flex-col gap-1">
      <div className="h-1 w-full overflow-hidden rounded-full bg-fill" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(pct)} aria-label="存储用量">
        <div className={`h-full rounded-full ${color}`} style={{ width: `${Math.max(pct, used ? 2 : 0)}%` }} />
      </div>
      <span className="text-[12px] text-label-2">
        {bytes(used)} / {bytes(total)}
      </span>
    </div>
  );
}
