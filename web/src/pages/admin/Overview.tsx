import { Link } from "react-router";
import { CertList } from "@/components/CertList";
import { Card, ErrorText, Spinner, StatTile, StatusBadge, StatusIcon } from "@/components/glass";
import { get } from "@/lib/api";
import { bytes, compact, duration } from "@/lib/format";
import type { HiddenClients, Overview as OverviewData } from "@/lib/types";
import { useAsync, usePoll } from "@/lib/useAsync";
import { PageHeader } from "@/pages/Shell";
import { EventList } from "./Logs";

export function Overview() {
  const { data, error, reload } = useAsync(() => get<OverviewData>("/api/admin/overview"));
  usePoll(reload, 30000);
  if (error) return <ErrorText>{error}</ErrorText>;
  if (!data) return <Spinner size={24} />;
  const q = data.queue;
  const certs = data.certs ?? [];
  const certProblem = certs.some((c) => c.state !== "ok");

  return (
    <>
      <PageHeader
        title="概览"
        subtitle={
          <>
            邮件主机 <span className="font-mono">{data.mail_host}</span> · 后台 <span className="font-mono">{data.web_host}</span>
          </>
        }
      />
      {data.hidden_clients && <HiddenClientsCard r={data.hidden_clients} />}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Link to="/domains" className="block h-full rounded-[18px] focus-visible:outline-2">
          <StatTile label="域名" value={compact(data.domains)} />
        </Link>
        <Link to="/mailboxes" className="block h-full rounded-[18px]">
          <StatTile label="邮箱" value={compact(data.mailboxes)} note={`${compact(data.aliases)} 个别名`} />
        </Link>
        <StatTile label="已用存储" value={bytes(data.used_bytes)} />
        <Link to="/queue" className="block h-full rounded-[18px]">
          <StatTile
            label="待发邮件"
            value={compact(q.queued + q.sending)}
            note={q.failed ? <StatusBadge status="fail" label={`${q.failed} 封发送失败`} /> : "没有失败"}
          />
        </Link>
      </div>

      <div className="mt-6 grid gap-6 lg:grid-cols-[1fr_340px]">
        <Card title="最近动态" actions={<Link to="/logs" className="text-[13px] font-medium text-accent-strong">查看全部</Link>}>
          {data.recent?.length ? <EventList events={data.recent} compact /> : <p className="text-[13px] text-label-2">还没有动态。</p>}
        </Card>
        <div className="flex flex-col gap-6">
          <Card title="健康状况">
            <ul className="flex flex-col gap-2.5 text-[15px]">
              <li className="flex items-center justify-between gap-2">
                <span>过去 24 小时错误</span>
                <StatusBadge status={data.errors ? "fail" : "ok"} label={data.errors ? `${data.errors} 条` : "没有"} />
              </li>
              <li className="flex items-center justify-between gap-2">
                <span>过去 24 小时警告</span>
                <StatusBadge status={data.warnings ? "warn" : "ok"} label={data.warnings ? `${data.warnings} 条` : "没有"} />
              </li>
              <li className="flex items-center justify-between gap-2">
                <Link to="/security" className="hover:underline">被封禁的 IP</Link>
                <StatusBadge status={data.bans ? "warn" : "ok"} label={data.bans ? `${data.bans} 个` : "没有"} />
              </li>
              <li className="flex items-center justify-between gap-2">
                <span>证书</span>
                <StatusBadge status={certProblem ? "warn" : "ok"} label={certProblem ? "需要处理" : "正常"} />
              </li>
            </ul>
            <p className="mt-3 text-[13px] text-label-2">
              版本 {data.version} · 已运行 {duration(data.uptime)}
            </p>
          </Card>
          {certProblem && (
            <Card title="证书">
              <CertList certs={certs} />
              <Link to="/settings" className="mt-3 inline-block text-[13px] font-medium text-accent-strong">
                去设置里重试
              </Link>
            </Card>
          )}
        </div>
      </div>
    </>
  );
}

/** Mail servers seem to connect from a private address: Docker is hiding their real address. */
function HiddenClientsCard({ r }: { r: HiddenClients }) {
  const who = r.gateway ? " Docker 网关" : "内网地址";
  return (
    <Card className="mb-6">
      <div className="flex gap-3">
        <span className="mt-0.5">
          <StatusIcon status="warn" />
        </span>
        <div className="flex flex-col gap-1.5">
          <h2 className="text-[15px] font-semibold">看不到部分发件服务器的真实地址</h2>
          <p className="text-[13px] text-label-2">
            过去 24 小时有 {r.private} 次收信连接来自{who} <span className="font-mono">{r.last_ip}</span>
            {r.public ? `（另有 ${r.public} 次来自公网地址）` : ""}。这通常是因为服务器有 IPv6、容器却没有：Docker 会把 IPv6 来信转成网关地址。邮件照样能收到，但对这些来信做不了 SPF 检查，也没法封禁暴力破解的 IP。
          </p>
          <p className="text-[13px] text-label-2">
            解决办法：在 docker-compose.yml 里给网络打开 <span className="font-mono">enable_ipv6</span>（Docker 27 或更新），或者改用{" "}
            <span className="font-mono">network_mode: host</span>，具体写法见 README 的 IPv6 一节。改完重建容器后，这条提醒会在 24 小时内消失。
          </p>
        </div>
      </div>
    </Card>
  );
}
