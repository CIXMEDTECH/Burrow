import { StatusBadge, type Status } from "@/components/glass";
import type { EnvCheck } from "@/lib/types";

const labels: Record<string, { status: Status; label: string }> = {
  ok: { status: "ok", label: "正常" },
  warn: { status: "warn", label: "需注意" },
  fail: { status: "fail", label: "有问题" },
  info: { status: "info", label: "提示" },
};

export function EnvList({ checks }: { checks: EnvCheck[] }) {
  return (
    <ul className="divide-y divide-separator overflow-hidden rounded-[14px] border border-separator bg-surface">
      {checks.map((c) => {
        const s = labels[c.status] ?? labels.info;
        return (
          <li key={c.id} className="flex flex-col gap-1 p-3 sm:p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[15px] font-medium">{c.title}</span>
              <StatusBadge status={s.status} label={s.label} />
            </div>
            {c.value && <p className="font-mono text-[13px] break-all text-label">{c.value}</p>}
            {c.hint && <p className="text-[13px] text-label-2">{c.hint}</p>}
          </li>
        );
      })}
    </ul>
  );
}
