import { CopyButton, StatusBadge, cn, type Status } from "@/components/glass";
import type { DnsRecord } from "@/lib/types";

function recordStatus(r: DnsRecord): { status: Status; label: string } {
  switch (r.status) {
    case "ok":
      return { status: "ok", label: "已生效" };
    case "warn":
      return { status: "warn", label: "需注意" };
    case "wrong":
      return { status: r.required ? "fail" : "warn", label: "值不一致" };
    case "missing":
      return r.required ? { status: "fail", label: "还没生效" } : { status: "info", label: "可选，未设置" };
    default:
      return { status: "pending", label: "未检查" };
  }
}

/**
 * DNS records the user has to create, one row each, with copy buttons.
 * Laid out as rows rather than a table so long values wrap on phones.
 */
export function DnsTable({ records, domain }: { records: DnsRecord[]; domain: string }) {
  const required = records.filter((r) => r.required && !r.manual);
  const optional = records.filter((r) => !r.required && !r.manual);
  const manual = records.filter((r) => r.manual);
  return (
    <div className="flex flex-col gap-6">
      <Group title="必填记录" note={`在 ${domain} 的 DNS 服务商（例如 Cloudflare、阿里云、DNSPod）里添加。`} records={required} />
      {optional.length > 0 && <Group title="推荐记录" note="不填也能收发信，填了以后邮件客户端能自动找到服务器。" records={optional} />}
      {manual.length > 0 && <Group title="在 VPS 服务商处设置" note="反向解析（PTR）不在 DNS 里设置，要在服务器提供商的控制台里填写，部分服务商需要提工单。" records={manual} />}
    </div>
  );
}

function Group({ title, note, records }: { title: string; note: string; records: DnsRecord[] }) {
  if (!records.length) return null;
  return (
    <section>
      <h3 className="text-[15px] font-semibold">{title}</h3>
      <p className="mb-2 text-[13px] text-label-2">{note}</p>
      <ul className="divide-y divide-separator overflow-hidden rounded-[14px] border border-separator bg-surface">
        {records.map((r, i) => (
          <Row key={`${r.type}-${r.fqdn}-${i}`} r={r} />
        ))}
      </ul>
    </section>
  );
}

function Row({ r }: { r: DnsRecord }) {
  const st = recordStatus(r);
  const showFound = r.found && r.found.length > 0 && r.status !== "ok";
  return (
    <li className="flex flex-col gap-2 p-3 sm:p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <span className="inline-flex h-6 min-w-12 items-center justify-center rounded-[7px] bg-fill px-2 font-mono text-[12px] font-semibold text-label">{r.type}</span>
          <span className="truncate text-[15px] font-medium">{r.purpose}</span>
        </div>
        <StatusBadge status={st.status} label={st.label} />
      </div>
      <dl className="grid grid-cols-[auto_1fr_auto] items-center gap-x-3 gap-y-1.5 text-[13px]">
        <dt className="text-label-2">主机记录</dt>
        <dd className="min-w-0 font-mono break-all">{r.name}</dd>
        <dd>
          <CopyButton text={r.name} />
        </dd>
        <dt className="text-label-2">{r.type === "MX" ? "邮件服务器" : "记录值"}</dt>
        <dd className={cn("min-w-0 font-mono break-all", r.value.length > 80 && "line-clamp-3 hover:line-clamp-none")}>{r.value}</dd>
        <dd>
          <CopyButton text={r.value} />
        </dd>
        {r.priority ? (
          <>
            <dt className="text-label-2">优先级</dt>
            <dd className="col-span-2 font-mono">{r.priority}</dd>
          </>
        ) : null}
      </dl>
      {showFound && (
        <p className="text-[13px] text-label-2">
          现在查到的是：<span className="font-mono break-all text-label">{r.found!.join("；")}</span>
        </p>
      )}
      {r.proxy && r.status !== "ok" && r.status !== "warn" && (
        <p className="text-[13px] text-label-2">在 Cloudflare 里添加这条记录时，打开代理（橙色云朵）。</p>
      )}
      {r.hint && <p className="text-[13px] text-label-2">{r.hint}</p>}
    </li>
  );
}
