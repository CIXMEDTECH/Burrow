import { ChevronRight, Plus } from "lucide-react";
import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { Button, Card, Dialog, Empty, ErrorText, Spinner, StatusBadge, TextField, useToast } from "@/components/glass";
import { get, post } from "@/lib/api";
import type { Domain } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";
import { PageHeader } from "@/pages/Shell";

export function Domains() {
  const { data, error } = useAsync(() => get<Domain[]>("/api/admin/domains"));
  const [adding, setAdding] = useState(false);
  return (
    <>
      <PageHeader
        title="域名"
        subtitle="每个域名都可以有自己的邮箱和别名，共用同一台邮件服务器。"
        actions={
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setAdding(true)}>
            添加域名
          </Button>
        }
      />
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner size={24} />
      ) : !data.length ? (
        <Card>
          <Empty title="还没有域名" />
        </Card>
      ) : (
        <Card padded={false}>
          <ul className="divide-y divide-separator">
            {data.map((d) => (
              <li key={d.id}>
                <Link to={`/domains/${d.id}`} className="flex items-center gap-3 px-4 py-3.5 hover:bg-black/[0.02]">
                  <div className="min-w-0 flex-1">
                    <p className="flex flex-wrap items-center gap-2 text-[15px] font-medium">
                      <span className="break-all">{d.name}</span>
                      {d.primary && <span className="rounded-[6px] bg-accent/10 px-1.5 py-0.5 text-[12px] font-semibold text-accent-strong">主域名</span>}
                    </p>
                    <p className="text-[13px] text-label-2">
                      {d.mailboxes} 个邮箱 · {d.aliases} 个别名{d.catchall ? ` · 其他地址转到 ${d.catchall}` : ""}
                    </p>
                  </div>
                  {!d.active && <StatusBadge status="info" label="已停用" />}
                  <ChevronRight size={18} className="text-label-3" aria-hidden />
                </Link>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <AddDomain open={adding} onClose={() => setAdding(false)} />
    </>
  );
}

function AddDomain({ open, onClose }: { open: boolean; onClose: () => void }) {
  const nav = useNavigate();
  const toast = useToast();
  const [name, setName] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="添加域名"
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" type="submit" form="add-domain" loading={busy}>
            添加
          </Button>
        </>
      }
    >
      <form
        id="add-domain"
        className="flex flex-col gap-3"
        onSubmit={async (e) => {
          e.preventDefault();
          setErr("");
          setBusy(true);
          try {
            const r = await post<{ id: number; name: string }>("/api/admin/domains", { name: name.trim() });
            toast(`已添加 ${r.name}，接下来添加 DNS 记录`);
            nav(`/domains/${r.id}`);
          } catch (e: any) {
            setErr(e.message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <TextField label="域名" placeholder="example.org" value={name} onChange={(e) => setName(e.target.value)} autoCapitalize="none" spellCheck={false} required />
        <p className="text-[13px] text-label-2">会自动生成 DKIM 密钥，并把 postmaster@ 和 abuse@ 转到你的邮箱。添加后按提示设置 DNS 记录。</p>
        <ErrorText>{err}</ErrorText>
      </form>
    </Dialog>
  );
}
