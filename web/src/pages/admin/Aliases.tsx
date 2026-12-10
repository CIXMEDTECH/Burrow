import { ArrowRight, Plus, Trash2 } from "lucide-react";
import { useMemo, useState } from "react";
import { Button, Card, Confirm, Dialog, Empty, ErrorText, SearchField, Select, Spinner, Switch, TextField, useToast } from "@/components/glass";
import { del, get, patch, post } from "@/lib/api";
import type { Alias, Domain } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";
import { PageHeader } from "@/pages/Shell";

const splitDests = (s: string) =>
  s
    .split(/[\s,;，；]+/)
    .map((x) => x.trim())
    .filter(Boolean);

export function Aliases() {
  const { data, error, reload } = useAsync(() => Promise.all([get<Alias[]>("/api/admin/aliases"), get<Domain[]>("/api/admin/domains")]));
  const [q, setQ] = useState("");
  const [editing, setEditing] = useState<Alias | "new" | null>(null);
  const toast = useToast();
  const [aliases, domains] = data ?? [[], []];
  const list = useMemo(() => {
    const s = q.trim().toLowerCase();
    return aliases.filter((a) => !s || a.address.includes(s) || a.destinations.some((d) => d.includes(s)));
  }, [aliases, q]);

  return (
    <>
      <PageHeader
        title="别名与转发"
        subtitle="别名本身没有收件箱，发给它的邮件会转到一个或多个地址，可以是本服务器的邮箱，也可以是外部邮箱。"
        actions={
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setEditing("new")} disabled={!domains.length}>
            新建别名
          </Button>
        }
      />
      <SearchField className="mb-4" value={q} onChange={setQ} placeholder="搜索别名或转发目标" />
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner size={24} />
      ) : (
        <Card padded={false}>
          {!list.length ? (
            <Empty title={q ? "没有符合条件的别名" : "还没有别名"}>例如把 hello@ 和 support@ 都转到你的邮箱。</Empty>
          ) : (
            <ul className="divide-y divide-separator">
              {list.map((a) => (
                <li key={a.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                  <button type="button" onClick={() => setEditing(a)} className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1 text-left">
                    <span className={`text-[15px] font-medium break-all ${a.active ? "" : "text-label-2 line-through"}`}>{a.address}</span>
                    <ArrowRight size={14} className="shrink-0 text-label-3" aria-label="转到" />
                    <span className="text-[13px] break-all text-label-2">{a.destinations.join("、")}</span>
                  </button>
                  <Switch
                    size="sm"
                    label={`启用 ${a.address}`}
                    checked={a.active}
                    onChange={async (v) => {
                      try {
                        await patch(`/api/admin/aliases/${a.id}`, { active: v });
                        reload();
                      } catch (e: any) {
                        toast(e.message, "fail");
                      }
                    }}
                  />
                </li>
              ))}
            </ul>
          )}
        </Card>
      )}
      {editing && (
        <AliasDialog
          alias={editing === "new" ? null : editing}
          domains={domains}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            reload();
          }}
        />
      )}
    </>
  );
}

function AliasDialog({ alias, domains, onClose, onDone }: { alias: Alias | null; domains: Domain[]; onClose: () => void; onDone: () => void }) {
  const toast = useToast();
  const [local, setLocal] = useState("");
  const [domainID, setDomainID] = useState(String((domains.find((d) => d.primary) ?? domains[0])?.id ?? ""));
  const [dests, setDests] = useState(alias ? alias.destinations.join("\n") : "");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const dom = domains.find((d) => String(d.id) === domainID);

  return (
    <>
      <Dialog
        open={!deleting}
        onClose={onClose}
        title={alias ? alias.address : "新建别名"}
        footer={
          <>
            {alias && (
              <Button variant="plain" className="mr-auto !text-critical-text" icon={<Trash2 size={16} />} onClick={() => setDeleting(true)}>
                删除
              </Button>
            )}
            <Button onClick={onClose}>取消</Button>
            <Button variant="primary" type="submit" form="alias-form" loading={busy}>
              保存
            </Button>
          </>
        }
      >
        <form
          id="alias-form"
          className="flex flex-col gap-3"
          onSubmit={async (e) => {
            e.preventDefault();
            setErr("");
            setBusy(true);
            try {
              const destinations = splitDests(dests);
              if (alias) await patch(`/api/admin/aliases/${alias.id}`, { destinations });
              else await post("/api/admin/aliases", { address: `${local.trim().toLowerCase()}@${dom?.name}`, destinations });
              toast("已保存");
              onDone();
            } catch (e: any) {
              setErr(e.message);
            } finally {
              setBusy(false);
            }
          }}
        >
          {!alias && (
            <div className="flex flex-wrap items-end gap-2">
              <TextField className="min-w-40 flex-1" label="别名地址" value={local} onChange={(e) => setLocal(e.target.value)} placeholder="hello" autoCapitalize="none" spellCheck={false} required />
              {domains.length > 1 ? (
                <Select aria-label="域名" value={domainID} onChange={(e) => setDomainID(e.target.value)}>
                  {domains.map((d) => (
                    <option key={d.id} value={d.id}>
                      @{d.name}
                    </option>
                  ))}
                </Select>
              ) : (
                <span className="pb-2 text-[15px] text-label-2">@{dom?.name}</span>
              )}
            </div>
          )}
          <div className="flex flex-col gap-1.5">
            <label htmlFor="alias-dests" className="text-[13px] font-medium text-label-2">
              转到这些地址（每行一个）
            </label>
            <textarea
              id="alias-dests"
              rows={4}
              value={dests}
              onChange={(e) => setDests(e.target.value)}
              required
              spellCheck={false}
              className="rounded-[12px] border border-[#d8d8de] bg-white px-3 py-2 font-mono text-[15px] outline-none focus:border-accent focus:shadow-[0_0_0_3px_rgb(50_145_255/0.2)]"
              placeholder={"you@example.com\nfriend@gmail.com"}
            />
            <p className="text-[13px] text-label-2">转到外部邮箱时，对方可能因为 SPF 检查不通过把邮件放进垃圾箱，这是邮件转发的普遍问题。</p>
          </div>
          <ErrorText>{err}</ErrorText>
        </form>
      </Dialog>
      {alias && (
        <Confirm
          open={deleting}
          onClose={() => setDeleting(false)}
          title={`删除 ${alias.address}？`}
          confirmLabel="删除"
          destructive
          loading={busy}
          onConfirm={async () => {
            setBusy(true);
            try {
              await del(`/api/admin/aliases/${alias.id}`);
              toast(`已删除 ${alias.address}`);
              onDone();
            } catch (e: any) {
              toast(e.message, "fail");
              setDeleting(false);
            } finally {
              setBusy(false);
            }
          }}
        >
          以后发到这个地址的邮件会被退回。
        </Confirm>
      )}
    </>
  );
}
