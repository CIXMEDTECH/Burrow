import { Link } from "react-router";
import { Button, Card, Empty, ErrorText, Spinner, useToast } from "@/components/glass";
import { get, post } from "@/lib/api";
import { relative } from "@/lib/format";
import type { Ban } from "@/lib/types";
import { useAsync, usePoll } from "@/lib/useAsync";
import { PageHeader } from "@/pages/Shell";

export function Security() {
  const toast = useToast();
  const { data, error, reload } = useAsync(() => get<{ bans: Ban[]; ban_threshold: number; ban_minutes: number }>("/api/admin/security"));
  usePoll(reload, 15000);
  return (
    <>
      <PageHeader title="安全" subtitle="密码连续输错的 IP 会被暂时封禁，网页后台、IMAP 和发信登录共用同一套规则。" />
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner size={24} />
      ) : (
        <div className="flex flex-col gap-6">
          <Card title="封禁规则">
            <p className="text-[15px]">
              15 分钟内输错 <span className="font-semibold">{data.ban_threshold}</span> 次，封禁 <span className="font-semibold">{data.ban_minutes}</span> 分钟。
            </p>
            <p className="mt-1 text-[13px] text-label-2">
              内网地址（例如 Docker 网关）不会被封禁。<Link to="/settings" className="font-medium text-accent-strong">在设置里修改</Link>
            </p>
          </Card>
          <Card title="当前封禁" padded={false}>
            {!data.bans.length ? (
              <Empty title="没有被封禁的 IP" />
            ) : (
              <ul className="divide-y divide-separator">
                {data.bans.map((b) => (
                  <li key={b.ip} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
                    <div className="min-w-0">
                      <p className="font-mono text-[15px] break-all">{b.ip}</p>
                      <p className="text-[13px] text-label-2">
                        失败 {b.count} 次 · {b.reason} · {relative(Math.floor(new Date(b.until).getTime() / 1000))}解除
                      </p>
                    </div>
                    <Button
                      size="sm"
                      onClick={async () => {
                        try {
                          await post("/api/admin/security/unban", { ip: b.ip });
                          toast(`已解除 ${b.ip}`);
                          reload();
                        } catch (e: any) {
                          toast(e.message, "fail");
                        }
                      }}
                    >
                      解除封禁
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </div>
      )}
    </>
  );
}
