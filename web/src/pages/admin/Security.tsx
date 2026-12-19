import { ChevronDown, DoorOpen } from "lucide-react";
import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { Button, Card, Empty, ErrorText, Select, Spinner, Switch, cn, useToast } from "@/components/glass";
import { get, post, put } from "@/lib/api";
import { relative, time } from "@/lib/format";
import type { AuditAction, AuditEntry, Ban, Settings } from "@/lib/types";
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
          <AdminAccess />
        </div>
      )}
    </>
  );
}

export const auditLabel: Record<AuditAction, string> = {
  enter: "进入邮箱",
  leave: "返回管理后台",
  read: "打开邮件",
  send: "发信",
  draft: "存草稿",
  move: "移动邮件",
  delete: "删除邮件",
  folder: "文件夹",
  raw: "下载",
};

type Visit = { key: string; enter?: AuditEntry; entries: AuditEntry[] };

/** Groups entries (newest first) into visits, each in time order. */
function visits(list: AuditEntry[]): Visit[] {
  const out: Visit[] = [];
  const by = new Map<string, Visit>();
  for (const e of list) {
    const key = e.visit || `#${e.id}`;
    let v = by.get(key);
    if (!v) {
      v = { key, entries: [] };
      by.set(key, v);
      out.push(v);
    }
    v.entries.unshift(e);
    if (e.action === "enter") v.enter = e;
  }
  return out;
}

const PAGE = 300;

/** What admins did inside other people's mailboxes. */
function AdminAccess() {
  const toast = useToast();
  const [params, setParams] = useSearchParams();
  const mailbox = params.get("mailbox") ?? "";
  const [extra, setExtra] = useState<AuditEntry[]>([]);
  const [more, setMore] = useState(false);
  const [tailFull, setTailFull] = useState<boolean | null>(null);
  const { data, error } = useAsync(async () => {
    setExtra([]);
    setTailFull(null);
    const [list, settings] = await Promise.all([
      get<AuditEntry[]>(`/api/admin/audit?limit=${PAGE}${mailbox ? `&mailbox=${mailbox}` : ""}`),
      get<Settings>("/api/admin/settings"),
    ]);
    return { list, show: settings.show_admin_access };
  }, [mailbox]);
  const [show, setShow] = useState<boolean | null>(null);
  const all = useMemo(() => [...(data?.list ?? []), ...extra], [data, extra]);
  const groups = useMemo(() => visits(all), [all]);
  const targets = useMemo(() => {
    const m = new Map<number, string>();
    for (const e of all) m.set(e.target_id, e.target);
    return [...m];
  }, [all]);
  const shown = show ?? data?.show ?? true;
  const last = all[all.length - 1];
  const canMore = !!last && (tailFull ?? data?.list.length === PAGE);

  return (
    <Card
      title="管理员进入邮箱的记录"
      actions={
        targets.length > 1 || mailbox ? (
          <Select
            aria-label="按邮箱筛选"
            value={mailbox}
            onChange={(e) => setParams(e.target.value ? { mailbox: e.target.value } : {}, { replace: true })}
          >
            <option value="">全部邮箱</option>
            {targets.map(([id, addr]) => (
              <option key={id} value={id}>
                {addr}
              </option>
            ))}
          </Select>
        ) : undefined
      }
      padded={false}
    >
      <div className="flex flex-wrap items-center justify-between gap-4 px-4 pt-2 pb-3">
        <p className="max-w-[640px] text-[13px] text-label-2">
          管理员在“邮箱”页进入别人的邮箱后，打开、下载、发送、移动和删除邮件都会记在这里，保留一年。打开邮件不会把它标为已读。
        </p>
        <label className="flex items-center gap-3 text-[15px]">
          <span>让用户看到谁进过他们的邮箱</span>
          <Switch
            label="让用户看到谁进过他们的邮箱"
            checked={shown}
            onChange={async (on) => {
              setShow(on);
              try {
                await put("/api/admin/settings", { show_admin_access: on });
                toast(on ? "用户会在“我的账户”里看到访问记录" : "已对用户隐藏访问记录");
              } catch (e: any) {
                setShow(!on);
                toast(e.message, "fail");
              }
            }}
          />
        </label>
      </div>
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner className="m-4" />
      ) : !groups.length ? (
        <Empty title="还没有管理员进入过别人的邮箱" />
      ) : (
        <ul className="divide-y divide-separator border-t border-separator">
          {groups.map((v) => (
            <VisitRow key={v.key} v={v} />
          ))}
          {canMore && (
            <li className="flex justify-center p-3">
              <Button
                size="sm"
                loading={more}
                onClick={async () => {
                  setMore(true);
                  try {
                    const next = await get<AuditEntry[]>(`/api/admin/audit?limit=${PAGE}&before=${last.id}${mailbox ? `&mailbox=${mailbox}` : ""}`);
                    setExtra((x) => [...x, ...next]);
                    setTailFull(next.length === PAGE);
                  } catch (e: any) {
                    toast(e.message, "fail");
                  } finally {
                    setMore(false);
                  }
                }}
              >
                加载更早的记录
              </Button>
            </li>
          )}
        </ul>
      )}
    </Card>
  );
}

function VisitRow({ v }: { v: Visit }) {
  const [open, setOpen] = useState(false);
  const first = v.enter ?? v.entries[0];
  const actions = v.entries.filter((e) => e.action !== "enter" && e.action !== "leave");
  const reason = v.enter?.detail.startsWith("原因：") ? v.enter.detail.slice(3) : "";
  return (
    <li>
      <button type="button" onClick={() => setOpen((o) => !o)} aria-expanded={open} className="flex w-full items-start gap-3 px-4 py-3 text-left hover:bg-black/[0.02]">
        <span aria-hidden className="mt-0.5 grid h-8 w-8 shrink-0 place-items-center rounded-full bg-warning/15 text-warning-text">
          <DoorOpen size={16} />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block text-[15px]">
            <span className="font-medium break-all">{first.actor}</span>
            <span className="text-label-2"> 进入了 </span>
            <span className="font-medium break-all">{first.target}</span>
          </span>
          <span className="block text-[13px] text-label-2">
            {time(first.ts)}（{relative(first.ts)}）· IP {first.ip || "未知"} · {reason ? `原因：${reason}` : "未填写原因"} · {actions.length ? `${actions.length} 项操作` : "没有其他操作"}
          </span>
        </span>
        <ChevronDown size={16} aria-hidden className={cn("mt-2 shrink-0 text-label-2 transition-transform", open && "rotate-180")} />
      </button>
      {open && (
        <ol className="mx-4 mb-3 ml-[60px] flex flex-col gap-1.5 border-l-2 border-separator pl-3">
          {v.entries.map((e) => (
            <li key={e.id} className="text-[13px]">
              <span className="tabular text-label-2">{time(e.ts)}</span>
              <span className="mx-2 font-medium">{auditLabel[e.action] ?? e.action}</span>
              <span className="break-all text-label-2">{e.detail}</span>
            </li>
          ))}
        </ol>
      )}
    </li>
  );
}
