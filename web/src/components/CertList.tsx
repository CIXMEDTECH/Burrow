import { StatusBadge, type Status } from "@/components/glass";
import { date } from "@/lib/format";
import type { CertStatus } from "@/lib/types";

const states: Record<CertStatus["state"], { status: Status; label: string }> = {
  ok: { status: "ok", label: "已签发" },
  obtaining: { status: "pending", label: "申请中" },
  failed: { status: "fail", label: "申请失败" },
  none: { status: "pending", label: "还没申请" },
};

export function CertList({ certs }: { certs: CertStatus[] }) {
  if (!certs.length) return <p className="text-[13px] text-label-2">还没有设置主机名。</p>;
  return (
    <ul className="divide-y divide-separator overflow-hidden rounded-[14px] border border-separator bg-surface">
      {certs.map((c) => {
        const s = states[c.state] ?? states.none;
        return (
          <li key={c.host} className="flex flex-col gap-1 p-3 sm:p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-mono text-[15px] break-all">{c.host}</span>
              <StatusBadge status={s.status} label={s.label} />
            </div>
            {c.state === "ok" && (
              <p className="text-[13px] text-label-2">
                {c.issuer ? `${c.issuer} 签发，` : ""}有效期到 {date(c.not_after ?? "")}，到期前会自动续期。
              </p>
            )}
            {c.state === "failed" && c.hint && <p className="text-[13px] text-critical-text">{c.hint}</p>}
            {c.state === "failed" && c.error &&
              (c.hint ? (
                <details className="text-[12px] text-label-2">
                  <summary className="cursor-pointer select-none">Let's Encrypt 的原始错误</summary>
                  <p className="mt-1 font-mono break-words">{c.error}</p>
                </details>
              ) : (
                <p className="text-[13px] break-words text-critical-text">{c.error}</p>
              ))}
          </li>
        );
      })}
    </ul>
  );
}
