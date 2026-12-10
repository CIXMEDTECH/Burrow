import { Check } from "lucide-react";
import { useId } from "react";
import { cn, Switch } from "@/components/glass";
import type { ProxyMode } from "@/lib/types";

const options: { value: ProxyMode; title: string; body: string }[] = [
  {
    value: "direct",
    title: "直接访问",
    body: "浏览器直接连到这台服务器。大多数人选这个。",
  },
  {
    value: "cloudflare",
    title: "经过 Cloudflare 代理",
    body: "网页后台的域名在 Cloudflare 开了橙色云朵，Cloudflare 直接连到 Burrow。SSL/TLS 模式请选“完全”或“完全（严格）”。邮件主机名仍然必须是灰色云朵。",
  },
  {
    value: "proxy",
    title: "放在我自己的反向代理后面",
    body: "例如 Nginx、Caddy、Traefik。由反向代理负责网页后台的 HTTPS，也可以只用 HTTP。Burrow 仍然会为邮件主机名申请证书。代理前面还有 Cloudflare 橙色云朵的，也选这个，再打开下面的开关。",
  },
];

const CF = /(^|[\s,，]+)cloudflare(?=$|[\s,，])/i;

/** Adds or removes the "cloudflare" entry (Cloudflare's ranges) in a trusted proxy list. */
function withCloudflare(trusted: string, on: boolean): string {
  const rest = trusted.replace(new RegExp(CF.source, "gi"), "").replace(/^[\s,，]+/, "").trim();
  return on ? (rest ? `${rest}, cloudflare` : "cloudflare") : rest;
}

/** Picks how browsers reach the web console. Only affects the web console. */
export function AccessMode({ mode, trusted, onChange }: {
  mode: ProxyMode;
  trusted: string;
  onChange: (mode: ProxyMode, trusted: string) => void;
}) {
  const name = useId();
  return (
    <div className="flex flex-col gap-3">
      <div role="radiogroup" aria-label="网页后台的访问方式" className="flex flex-col gap-2">
        {options.map((o) => {
          const on = o.value === mode;
          return (
            <label
              key={o.value}
              className={cn(
                "flex cursor-pointer items-start gap-3 rounded-[14px] border p-3 transition-colors",
                on ? "border-accent bg-accent/[0.06]" : "border-separator bg-surface hover:bg-black/[0.02]",
              )}
            >
              <input type="radio" name={name} value={o.value} checked={on} onChange={() => onChange(o.value, trusted)} className="sr-only" />
              <span
                aria-hidden
                className={cn("mt-0.5 grid h-5 w-5 shrink-0 place-items-center rounded-full border", on ? "border-accent bg-accent text-white" : "border-[#c7c7cc] bg-white")}
              >
                {on && <Check size={12} strokeWidth={3} />}
              </span>
              <span className="flex flex-col gap-0.5">
                <span className="text-[15px] font-medium">{o.title}</span>
                <span className="text-[13px] text-label-2">{o.body}</span>
              </span>
            </label>
          );
        })}
      </div>
      {mode === "proxy" && (
        <div className="flex items-center justify-between gap-4 rounded-[14px] border border-separator bg-surface p-3">
          <div>
            <p className="text-[15px] font-medium">代理前面还有 Cloudflare（橙色云朵）</p>
            <p className="text-[13px] text-label-2">打开后，Burrow 会越过 Cloudflare 的节点找到访客的真实 IP，封禁也只针对访客本人。</p>
          </div>
          <Switch label="代理前面还有 Cloudflare" checked={CF.test(trusted)} onChange={(on) => onChange(mode, withCloudflare(trusted, on))} />
        </div>
      )}
      {mode === "proxy" && (
        <div className="flex flex-col gap-1.5">
          <label htmlFor={`${name}-trusted`} className="text-[13px] font-medium text-label-2">
            受信任的反向代理地址
          </label>
          <textarea
            id={`${name}-trusted`}
            rows={2}
            value={trusted}
            onChange={(e) => onChange(mode, e.target.value)}
            spellCheck={false}
            className="rounded-[12px] border border-[#d8d8de] bg-white px-3 py-2 font-mono text-[13px] outline-none focus:border-accent focus:shadow-[0_0_0_3px_rgb(50_145_255/0.2)]"
          />
          <p className="text-[13px] text-label-2">
            只有来自这些地址的请求，Burrow 才会相信其中的 X-Forwarded-For 和 X-Forwarded-Proto。默认是本机和内网地址，反向代理和 Burrow 在同一台机器或同一个 Docker 网络时不用改。写 cloudflare 表示 Cloudflare 的全部节点地址。
          </p>
        </div>
      )}
    </div>
  );
}
