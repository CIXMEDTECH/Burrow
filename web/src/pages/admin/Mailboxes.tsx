import { DoorOpen, KeyRound, Plus, ShieldCheck, ShieldOff, Trash2 } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import { Meter } from "@/components/Meter";
import { Button, Card, Confirm, CopyButton, Dialog, Empty, ErrorText, SearchField, Select, Spinner, StatusBadge, Switch, TextField, useToast } from "@/components/glass";
import { del, get, patch, post } from "@/lib/api";
import { bytes, relative } from "@/lib/format";
import { useMe } from "@/lib/session";
import type { Domain, Mailbox } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";
import { PageHeader } from "@/pages/Shell";

const GB = 1024;

export function Mailboxes() {
  const { data, error, reload } = useAsync(() => Promise.all([get<Mailbox[]>("/api/admin/mailboxes"), get<Domain[]>("/api/admin/domains")]));
  const [q, setQ] = useState("");
  const [domain, setDomain] = useState("");
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Mailbox | null>(null);
  const [shownPassword, setShownPassword] = useState<{ address: string; password: string } | null>(null);

  const [mailboxes, domains] = data ?? [[], []];
  const list = useMemo(() => {
    const s = q.trim().toLowerCase();
    return mailboxes.filter(
      (m) => (!domain || String(m.domain_id) === domain) && (!s || m.address.includes(s) || m.display_name.toLowerCase().includes(s)),
    );
  }, [mailboxes, q, domain]);

  return (
    <>
      <PageHeader
        title="邮箱"
        subtitle="每个邮箱都能登录邮件 App 和这个后台。"
        actions={
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)} disabled={!domains.length}>
            新建邮箱
          </Button>
        }
      />
      <div className="mb-4 flex flex-wrap gap-3">
        <SearchField className="min-w-60 flex-1" value={q} onChange={setQ} placeholder="搜索地址或名字" />
        {domains.length > 1 && (
          <Select aria-label="按域名筛选" value={domain} onChange={(e) => setDomain(e.target.value)} className="justify-center">
            <option value="">全部域名</option>
            {domains.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name}
              </option>
            ))}
          </Select>
        )}
      </div>
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner size={24} />
      ) : (
        <Card padded={false}>
          {!list.length ? (
            <Empty title={q || domain ? "没有符合条件的邮箱" : "还没有邮箱"} />
          ) : (
            <ul className="divide-y divide-separator">
              {list.map((m) => (
                <li key={m.id}>
                  <button type="button" onClick={() => setEditing(m)} className="flex w-full flex-wrap items-center gap-3 px-4 py-3 text-left hover:bg-black/[0.02]">
                    <span aria-hidden className="grid h-9 w-9 shrink-0 place-items-center rounded-full bg-accent/12 text-[15px] font-semibold text-accent-strong uppercase">
                      {(m.display_name || m.address)[0]}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-2 text-[15px] font-medium">
                        <span className="break-all">{m.address}</span>
                        {m.role === "admin" && <span className="rounded-[6px] bg-accent/10 px-1.5 py-0.5 text-[12px] font-semibold text-accent-strong">管理员</span>}
                        {m.totp_enabled && <ShieldCheck size={15} className="text-good" aria-label="已开启两步验证" />}
                      </span>
                      <span className="block text-[13px] text-label-2">{m.display_name || "未设置显示名称"}</span>
                    </span>
                    {!m.active && <StatusBadge status="info" label="已停用" />}
                    <span className="w-40">
                      <Meter used={m.used_bytes} total={m.quota_bytes} />
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>
      )}
      {creating && (
        <CreateMailbox
          domains={domains}
          onClose={() => setCreating(false)}
          onCreated={(m) => {
            setCreating(false);
            reload();
            if (m.password) setShownPassword({ address: m.address, password: m.password });
          }}
        />
      )}
      {editing && (
        <EditMailbox
          mb={editing}
          onClose={() => setEditing(null)}
          onChanged={() => {
            setEditing(null);
            reload();
          }}
          onPassword={(p) => setShownPassword({ address: editing.address, password: p })}
        />
      )}
      <PasswordShown value={shownPassword} onClose={() => setShownPassword(null)} />
    </>
  );
}

function CreateMailbox({ domains, onClose, onCreated }: { domains: Domain[]; onClose: () => void; onCreated: (m: Mailbox) => void }) {
  const [local, setLocal] = useState("");
  const [domainID, setDomainID] = useState(String((domains.find((d) => d.primary) ?? domains[0]).id));
  const [name, setName] = useState("");
  const [pw, setPw] = useState("");
  const [admin, setAdmin] = useState(false);
  const [quota, setQuota] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const dom = domains.find((d) => String(d.id) === domainID)!;

  return (
    <Dialog
      open
      onClose={onClose}
      title="新建邮箱"
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" type="submit" form="new-mailbox" loading={busy}>
            创建
          </Button>
        </>
      }
    >
      <form
        id="new-mailbox"
        className="flex flex-col gap-3"
        onSubmit={async (e) => {
          e.preventDefault();
          setErr("");
          setBusy(true);
          try {
            const m = await post<Mailbox>("/api/admin/mailboxes", {
              address: `${local.trim().toLowerCase()}@${dom.name}`,
              display_name: name.trim(),
              password: pw,
              role: admin ? "admin" : "user",
              quota_mb: quota ? Math.round(parseFloat(quota) * GB) : 0,
            });
            onCreated(m);
          } catch (e: any) {
            setErr(e.message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="flex flex-wrap items-end gap-2">
          <TextField className="min-w-40 flex-1" label="地址" value={local} onChange={(e) => setLocal(e.target.value)} placeholder="name" autoCapitalize="none" spellCheck={false} required />
          {domains.length > 1 ? (
            <Select aria-label="域名" value={domainID} onChange={(e) => setDomainID(e.target.value)}>
              {domains.map((d) => (
                <option key={d.id} value={d.id}>
                  @{d.name}
                </option>
              ))}
            </Select>
          ) : (
            <span className="pb-2 text-[15px] text-label-2">@{dom.name}</span>
          )}
        </div>
        <TextField label="显示名称（可选）" value={name} onChange={(e) => setName(e.target.value)} />
        <TextField label="密码" type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} hint="留空会自动生成一个，创建后显示给你。" />
        <TextField label="存储上限（可选）" type="number" min="0" step="0.5" inputMode="decimal" value={quota} onChange={(e) => setQuota(e.target.value)} suffix="GB" hint="留空使用设置里的默认值。" />
        <div className="flex items-center justify-between gap-4">
          <div>
            <p className="text-[15px] font-medium">管理员</p>
            <p className="text-[13px] text-label-2">可以管理所有域名、邮箱和设置。</p>
          </div>
          <Switch label="管理员" checked={admin} onChange={setAdmin} />
        </div>
        <ErrorText>{err}</ErrorText>
      </form>
    </Dialog>
  );
}

function EditMailbox({ mb, onClose, onChanged, onPassword }: { mb: Mailbox; onClose: () => void; onChanged: () => void; onPassword: (p: string) => void }) {
  const toast = useToast();
  const { me } = useMe();
  const self = me.id === mb.id;
  const [name, setName] = useState(mb.display_name);
  const [admin, setAdmin] = useState(mb.role === "admin");
  const [active, setActive] = useState(mb.active);
  const [quota, setQuota] = useState(mb.quota_bytes ? String(+(mb.quota_bytes / 2 ** 30).toFixed(2)) : "");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState<"" | "delete" | "password" | "2fa" | "enter">("");
  const [reason, setReason] = useState("");

  async function action(kind: "delete" | "password" | "2fa" | "enter") {
    setBusy(true);
    try {
      if (kind === "enter") {
        await post(`/api/admin/mailboxes/${mb.id}/enter`, { reason });
        // A full page load: everything on screen belongs to the other mailbox now.
        window.location.assign("/mail");
        return;
      }
      if (kind === "delete") {
        await del(`/api/admin/mailboxes/${mb.id}`);
        toast(`已删除 ${mb.address}`);
      } else if (kind === "password") {
        const r = await post<{ password: string }>(`/api/admin/mailboxes/${mb.id}/password`, {});
        onPassword(r.password);
      } else {
        await post(`/api/admin/mailboxes/${mb.id}/reset-2fa`);
        toast("已关闭两步验证");
      }
      setConfirm("");
      onChanged();
    } catch (e: any) {
      setConfirm("");
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Dialog
        open={!confirm}
        onClose={onClose}
        title={mb.address}
        footer={
          <>
            <Button onClick={onClose}>取消</Button>
            <Button variant="primary" type="submit" form="edit-mailbox" loading={busy}>
              保存
            </Button>
          </>
        }
      >
        <form
          id="edit-mailbox"
          className="flex flex-col gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            setErr("");
            setBusy(true);
            try {
              await patch(`/api/admin/mailboxes/${mb.id}`, {
                display_name: name,
                role: admin ? "admin" : "user",
                active,
                quota_mb: quota ? Math.round(parseFloat(quota) * GB) : 0,
              });
              toast("已保存");
              onChanged();
            } catch (e: any) {
              setErr(e.message);
            } finally {
              setBusy(false);
            }
          }}
        >
          <p className="text-[13px] text-label-2">
            创建于 {relative(mb.created_at)} · 已用 {bytes(mb.used_bytes)}
          </p>
          <TextField label="显示名称" value={name} onChange={(e) => setName(e.target.value)} />
          <TextField label="存储上限" type="number" min="0" step="0.5" inputMode="decimal" value={quota} onChange={(e) => setQuota(e.target.value)} suffix="GB" hint="留空表示不限。" />
          <div className="flex items-center justify-between gap-4">
            <p className="text-[15px] font-medium">管理员</p>
            <Switch label="管理员" checked={admin} onChange={setAdmin} disabled={self} />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div>
              <p className="text-[15px] font-medium">启用</p>
              <p className="text-[13px] text-label-2">停用后不能登录，也不再收信，邮件会保留。</p>
            </div>
            <Switch label="启用" checked={active} onChange={setActive} disabled={self} />
          </div>
          <div className="flex flex-wrap gap-2 border-t border-separator pt-4">
            {!self && (
              <Button type="button" size="sm" icon={<DoorOpen size={14} />} onClick={() => setConfirm("enter")}>
                进入邮箱
              </Button>
            )}
            <Button type="button" size="sm" icon={<KeyRound size={14} />} onClick={() => setConfirm("password")}>
              重置密码
            </Button>
            {mb.totp_enabled && (
              <Button type="button" size="sm" icon={<ShieldOff size={14} />} onClick={() => setConfirm("2fa")}>
                关闭两步验证
              </Button>
            )}
            {!self && (
              <Button type="button" size="sm" variant="destructive" icon={<Trash2 size={14} />} onClick={() => setConfirm("delete")}>
                删除邮箱
              </Button>
            )}
          </div>
          <ErrorText>{err}</ErrorText>
        </form>
      </Dialog>
      <Confirm open={confirm === "enter"} onClose={() => setConfirm("")} title={`进入 ${mb.address}？`} confirmLabel="进入邮箱" loading={busy} onConfirm={() => action("enter")}>
        <div className="flex flex-col gap-3">
          <p>你会看到 {mb.address} 的全部邮件，也可以用 TA 的身份发信。</p>
          <ul className="list-disc space-y-1 pl-5 text-[13px]">
            <li>打开邮件不会标为已读，对方的未读状态不变。</li>
            <li>不能改 TA 的密码、两步验证等账户设置。</li>
            <li>每次打开、下载、发送、移动、删除都会记进<Link to={`/security?mailbox=${mb.id}`} className="font-medium text-accent-strong">访问记录</Link>。</li>
            <li>2 小时后自动退出，随时可以点顶部的“返回管理后台”。</li>
          </ul>
          <TextField label="原因（可选，会写进访问记录）" value={reason} onChange={(e) => setReason(e.target.value)} placeholder="例如：员工离职交接" maxLength={200} />
        </div>
      </Confirm>
      <Confirm
        open={confirm === "password"}
        onClose={() => setConfirm("")}
        title="重置密码？"
        confirmLabel="生成新密码"
        loading={busy}
        onConfirm={() => action("password")}
      >
        会生成一个新密码并显示给你，{mb.address} 在所有设备上都要用新密码重新登录。
      </Confirm>
      <Confirm open={confirm === "2fa"} onClose={() => setConfirm("")} title="关闭两步验证？" confirmLabel="关闭" loading={busy} onConfirm={() => action("2fa")}>
        用户丢了手机时用。关闭后只用密码就能登录，建议让对方尽快重新开启。
      </Confirm>
      <Confirm
        open={confirm === "delete"}
        onClose={() => setConfirm("")}
        title={`删除 ${mb.address}？`}
        confirmLabel="删除"
        destructive
        loading={busy}
        onConfirm={() => action("delete")}
      >
        邮箱里的全部邮件都会被删除，不能恢复。
      </Confirm>
    </>
  );
}

function PasswordShown({ value, onClose }: { value: { address: string; password: string } | null; onClose: () => void }) {
  return (
    <Dialog open={!!value} onClose={onClose} title="新密码" footer={<Button variant="primary" onClick={onClose}>完成</Button>}>
      {value && (
        <div className="flex flex-col gap-3">
          <p className="text-[15px] text-label-2">{value.address} 的密码是：</p>
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[12px] bg-fill px-3 py-2.5">
            <code className="font-mono text-[17px] break-all">{value.password}</code>
            <CopyButton text={value.password} />
          </div>
          <p className="text-[13px] text-label-2">这个密码只显示这一次，请现在复制并安全地交给对方。</p>
        </div>
      )}
    </Dialog>
  );
}
