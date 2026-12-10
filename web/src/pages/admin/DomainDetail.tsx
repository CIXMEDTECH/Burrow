import { ChevronLeft, RefreshCw, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { DnsTable } from "@/components/DnsTable";
import { Button, Card, Confirm, ErrorText, Spinner, StatusBadge, Switch, TextField, useToast } from "@/components/glass";
import { del, get, patch, post } from "@/lib/api";
import { date } from "@/lib/format";
import type { DnsResponse, Domain } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";
import { CloudflareBox } from "@/pages/setup/Setup";
import { PageHeader } from "@/pages/Shell";

export function DomainDetail() {
  const { id } = useParams();
  const nav = useNavigate();
  const toast = useToast();
  const { data: domains, error, reload } = useAsync(() => get<Domain[]>("/api/admin/domains"), [id]);
  const d = domains?.find((x) => String(x.id) === id);

  const [dns, setDns] = useState<DnsResponse | null>(null);
  const [checking, setChecking] = useState(false);
  const [dnsErr, setDnsErr] = useState("");
  const check = useCallback(async () => {
    setChecking(true);
    try {
      setDns(await get<DnsResponse>(`/api/admin/domains/${id}/dns`));
      setDnsErr("");
    } catch (e: any) {
      setDnsErr(e.message);
    } finally {
      setChecking(false);
    }
  }, [id]);
  useEffect(() => {
    check();
  }, [check]);

  const [catchall, setCatchall] = useState("");
  useEffect(() => setCatchall(d?.catchall ?? ""), [d?.catchall]);
  const [saveErr, setSaveErr] = useState("");
  const [rotating, setRotating] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [busy, setBusy] = useState(false);

  if (error) return <ErrorText>{error}</ErrorText>;
  if (!domains) return <Spinner size={24} />;
  if (!d) return <ErrorText>找不到这个域名</ErrorText>;

  async function update(body: object, msg: string) {
    setSaveErr("");
    try {
      await patch(`/api/admin/domains/${id}`, body);
      toast(msg);
      reload();
    } catch (e: any) {
      setSaveErr(e.message);
    }
  }

  const missing = dns ? dns.records.filter((r) => r.required && !r.manual && r.status !== "ok" && r.status !== "warn").length : 0;

  return (
    <>
      <Link to="/domains" className="mb-3 inline-flex items-center gap-1 text-[13px] font-medium text-accent-strong">
        <ChevronLeft size={14} aria-hidden /> 域名
      </Link>
      <PageHeader title={d.name} subtitle={`${d.mailboxes} 个邮箱 · ${d.aliases} 个别名`} />
      <div className="flex flex-col gap-6">
        <Card
          title="DNS 记录"
          actions={
            <Button size="sm" icon={<RefreshCw size={14} />} loading={checking} onClick={check}>
              重新检查
            </Button>
          }
        >
          <div className="flex flex-col gap-4">
            {dns && (dns.ready ? <StatusBadge status="ok" label="必填记录都已生效" /> : <StatusBadge status="fail" label={`${missing} 条必填记录没生效`} />)}
            <CloudflareBox endpoint={`/api/admin/domains/${id}/cloudflare`} tokenSet={!!dns?.cf_token_set} onResult={setDns} />
            <ErrorText>{dnsErr}</ErrorText>
            {dns ? <DnsTable records={dns.records} domain={d.name} /> : <Spinner />}
          </div>
        </Card>

        <Card title="收信设置">
          <div className="flex flex-col gap-4">
            <div className="flex items-center justify-between gap-4">
              <div>
                <p className="text-[15px] font-medium">启用这个域名</p>
                <p className="text-[13px] text-label-2">停用后，这个域名的地址不再收信，也不能发信。</p>
              </div>
              <Switch label="启用这个域名" checked={d.active} onChange={(v) => update({ active: v }, v ? "已启用" : "已停用")} />
            </div>
            <form
              className="flex flex-col gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                update({ catchall: catchall.trim() }, catchall.trim() ? "已设置全部收取" : "已关闭全部收取");
              }}
            >
              <div className="flex flex-wrap items-end gap-2">
                <TextField
                  className="min-w-60 flex-1"
                  label="发到不存在地址的邮件转给（可选）"
                  placeholder="留空表示直接退信"
                  type="email"
                  value={catchall}
                  onChange={(e) => setCatchall(e.target.value)}
                />
                <Button type="submit">保存</Button>
              </div>
              <p className="text-[13px] text-label-2">也叫 catch-all。开启后垃圾邮件会明显变多，一般不建议开。</p>
            </form>
            <ErrorText>{saveErr}</ErrorText>
          </div>
        </Card>

        <Card title="DKIM 签名密钥">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-[15px] text-label-2">
              当前选择器 <span className="font-mono text-label">{d.dkim_selector}</span> · 创建于 {date(new Date(d.created_at * 1000).toISOString())}
            </p>
            <Button onClick={() => setRotating(true)}>更换密钥</Button>
          </div>
          <p className="mt-2 text-[13px] text-label-2">更换后会用新的选择器，需要把新的 DKIM 记录加到 DNS。旧记录可以保留几天再删。</p>
        </Card>

        {!d.primary && (
          <Card title="删除域名">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-[15px] text-label-2">会删除这个域名下的所有邮箱、邮件和别名，不能恢复。</p>
              <Button variant="destructive" icon={<Trash2 size={16} />} onClick={() => setDeleting(true)}>
                删除域名
              </Button>
            </div>
          </Card>
        )}
      </div>

      <Confirm
        open={rotating}
        onClose={() => setRotating(false)}
        title="更换 DKIM 密钥？"
        confirmLabel="更换"
        loading={busy}
        onConfirm={async () => {
          setBusy(true);
          try {
            const r = await post<{ selector: string }>(`/api/admin/domains/${id}/dkim`);
            toast(`已生成新密钥 ${r.selector}，请更新 DNS`);
            setRotating(false);
            reload();
            check();
          } catch (e: any) {
            toast(e.message, "fail");
          } finally {
            setBusy(false);
          }
        }}
      >
        新密钥立刻开始签名。在新的 DKIM 记录生效之前，发出的邮件签名会验证失败，可能进垃圾箱。建议在 DNS 能马上修改的时候做。
      </Confirm>
      <Confirm
        open={deleting}
        onClose={() => setDeleting(false)}
        title={`删除 ${d.name}？`}
        confirmLabel="删除"
        destructive
        loading={busy}
        onConfirm={async () => {
          setBusy(true);
          try {
            await del(`/api/admin/domains/${id}`);
            toast(`已删除 ${d.name}`);
            nav("/domains", { replace: true });
          } catch (e: any) {
            toast(e.message, "fail");
          } finally {
            setBusy(false);
          }
        }}
      >
        {d.mailboxes} 个邮箱和里面的全部邮件、{d.aliases} 个别名都会被删除，不能恢复。
      </Confirm>
    </>
  );
}
