import { Database, RefreshCw } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { AccessMode } from "@/components/AccessMode";
import { CertList } from "@/components/CertList";
import { EnvList } from "@/components/EnvList";
import { Button, Card, Dialog, ErrorText, Rows, Segmented, Spinner, StatusBadge, Switch, TextField, useToast } from "@/components/glass";
import { get, post, put } from "@/lib/api";
import { duration } from "@/lib/format";
import type { CertStatus, EnvCheck, ProxyMode, Settings as SettingsData, SystemInfo } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";
import { waitForRestart } from "@/pages/setup/Setup";
import { PageHeader } from "@/pages/Shell";

export function Settings() {
  const { data, error, setData } = useAsync(() => get<SettingsData>("/api/admin/settings"));
  const sys = useAsync(() => get<SystemInfo>("/api/admin/system"));
  if (error) return <ErrorText>{error}</ErrorText>;
  if (!data) return <Spinner size={24} />;
  const saved = (s: SettingsData) => setData(s);

  return (
    <>
      <PageHeader title="设置" subtitle="所有配置都保存在 /data 里，不需要改 docker-compose。" />
      <div className="flex flex-col gap-6">
        <Hosts s={data} onSaved={saved} />
        <Section
          title="网页后台的访问方式"
          note="只影响网页后台。收发邮件的端口总是直连，邮件主机名不能经过任何代理。"
          initial={{ proxy_mode: data.proxy_mode as string, trusted_proxies: data.trusted_proxies }}
          onSaved={(s) => {
            saved(s);
            setTimeout(sys.reload, 1500);
          }}
        >
          {(v, set) => (
            <AccessMode
              mode={v.proxy_mode as ProxyMode}
              trusted={v.trusted_proxies}
              onChange={(m, t) => set({ proxy_mode: m, trusted_proxies: t })}
            />
          )}
        </Section>
        <Certificates s={data} onSaved={saved} certs={sys.data?.certs ?? []} reloadSys={sys.reload} />
        <Section
          title="Cloudflare"
          note="用于一键写入 DNS 记录，以及用 DNS 验证申请证书（这样 80 端口不开也行）。令牌需要“编辑区域 DNS”权限，用户令牌和账户令牌都可以，不需要账户 ID。保存时会检查令牌能否管理主域名。"
          initial={{ cf_token: data.cf_token }}
          onSaved={saved}
        >
          {(v, set) => (
            <TextField
              label="API 令牌"
              type="password"
              autoComplete="off"
              value={v.cf_token}
              onFocus={() => v.cf_token.includes("••••") && set({ cf_token: "" })}
              onChange={(e) => set({ cf_token: e.target.value })}
              placeholder="未设置"
              hint="清空后保存即可删除令牌。"
            />
          )}
        </Section>
        <Section
          title="公网 IP 和 IPv6"
          note="DNS 检查和推荐记录会用到这些地址，服务器换了 IP 时改这里。"
          initial={{ ipv4: data.ipv4, ipv6: data.ipv6, outbound_ipv6: data.outbound_ipv6 ? "1" : "" }}
          toBody={(v) => ({ ipv4: v.ipv4 || undefined, ipv6: v.ipv6, outbound_ipv6: v.outbound_ipv6 === "1" })}
          onSaved={saved}
        >
          {(v, set) => (
            <>
              <div className="grid gap-3 sm:grid-cols-2">
                <TextField label="IPv4" value={v.ipv4} onChange={(e) => set({ ipv4: e.target.value.trim() })} />
                <TextField
                  label="IPv6（可选）"
                  value={v.ipv6}
                  onChange={(e) => {
                    const ipv6 = e.target.value.trim();
                    set(ipv6 ? { ipv6 } : { ipv6, outbound_ipv6: "" });
                  }}
                  placeholder="不使用"
                  spellCheck={false}
                />
              </div>
              <div className="flex items-center justify-between gap-4 pt-1">
                <div>
                  <p className="text-[15px] font-medium">用 IPv6 发信</p>
                  <p className="text-[13px] text-label-2">
                    默认只用 IPv4 发信，最稳妥。Gmail 等对 IPv6 来信要求更严，打开前要先在服务商后台把这个 IPv6 的反向解析（PTR）设成{" "}
                    <span className="font-mono">{data.mail_host}</span>，并给它加上 AAAA 记录。保存时会自动检查，不通过不会打开。
                  </p>
                </div>
                <Switch label="用 IPv6 发信" checked={v.outbound_ipv6 === "1"} disabled={!v.ipv6} onChange={(on) => set({ outbound_ipv6: on ? "1" : "" })} />
              </div>
            </>
          )}
        </Section>
        <Section
          title="邮件限制"
          initial={{ max_message_mb: String(data.max_message_mb), default_quota_gb: data.default_quota_mb ? String(+(data.default_quota_mb / 1024).toFixed(2)) : "" }}
          toBody={(v) => ({ max_message_mb: parseInt(v.max_message_mb, 10), default_quota_mb: v.default_quota_gb ? Math.round(parseFloat(v.default_quota_gb) * 1024) : 0 })}
          onSaved={saved}
        >
          {(v, set) => (
            <div className="grid gap-3 sm:grid-cols-2">
              <TextField label="单封邮件最大" type="number" min="1" max="200" value={v.max_message_mb} onChange={(e) => set({ max_message_mb: e.target.value })} suffix="MB" hint="含附件。很多邮箱上限是 25 MB。" />
              <TextField label="新邮箱默认存储上限" type="number" min="0" step="0.5" value={v.default_quota_gb} onChange={(e) => set({ default_quota_gb: e.target.value })} suffix="GB" hint="留空表示不限。" />
            </div>
          )}
        </Section>
        <Section
          title="登录保护"
          initial={{ ban_threshold: String(data.ban_threshold), ban_minutes: String(data.ban_minutes) }}
          toBody={(v) => ({ ban_threshold: parseInt(v.ban_threshold, 10), ban_minutes: parseInt(v.ban_minutes, 10) })}
          onSaved={saved}
        >
          {(v, set) => (
            <div className="grid gap-3 sm:grid-cols-2">
              <TextField label="15 分钟内允许输错" type="number" min="3" value={v.ban_threshold} onChange={(e) => set({ ban_threshold: e.target.value })} suffix="次" />
              <TextField label="超过后封禁" type="number" min="1" value={v.ban_minutes} onChange={(e) => set({ ban_minutes: e.target.value })} suffix="分钟" />
            </div>
          )}
        </Section>
        <DatabaseCard driver={data.db_driver} />
        <SystemCard sys={sys.data} />
      </div>
    </>
  );
}

/** A card with its own form that saves only its own fields. */
function Section<T extends Record<string, string>>({ title, note, initial, toBody, onSaved, children, extra }: {
  title: string;
  note?: ReactNode;
  initial: T;
  toBody?: (v: T) => object;
  onSaved: (s: SettingsData) => void;
  children: (v: T, set: (p: Partial<T>) => void) => ReactNode;
  extra?: ReactNode;
}) {
  const toast = useToast();
  const [v, setV] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const key = JSON.stringify(initial);
  useEffect(() => setV(initial), [key]); // eslint-disable-line react-hooks/exhaustive-deps
  const dirty = JSON.stringify(v) !== key;
  return (
    <Card title={title}>
      <form
        className="flex flex-col gap-3"
        onSubmit={async (e) => {
          e.preventDefault();
          setErr("");
          setBusy(true);
          try {
            onSaved(await put<SettingsData>("/api/admin/settings", toBody ? toBody(v) : v));
            toast("已保存");
          } catch (e: any) {
            setErr(e.message);
          } finally {
            setBusy(false);
          }
        }}
      >
        {note && <p className="-mt-1 text-[13px] text-label-2">{note}</p>}
        {children(v, (p) => setV((old) => ({ ...old, ...p })))}
        <ErrorText>{err}</ErrorText>
        <div className="flex flex-wrap items-center justify-end gap-2">
          {extra}
          <Button type="submit" variant="primary" disabled={!dirty} loading={busy}>
            保存
          </Button>
        </div>
      </form>
    </Card>
  );
}

function Hosts({ s, onSaved }: { s: SettingsData; onSaved: (s: SettingsData) => void }) {
  return (
    <Section
      title="主机名"
      note={
        <>
          主域名 <span className="font-mono text-label">{s.primary_domain}</span>。改了主机名之后，要把新主机名的 A 记录指向这台服务器，并更新 MX 记录，证书会自动重新申请。
        </>
      }
      initial={{ mail_host: s.mail_host, web_host: s.web_host, mail_host_aliases: s.mail_host_aliases ?? "" }}
      onSaved={onSaved}
    >
      {(v, set) => (
        <div className="grid gap-3 sm:grid-cols-2">
          <TextField label="收发邮件（MX、SMTP、IMAP）" value={v.mail_host} onChange={(e) => set({ mail_host: e.target.value.trim() })} spellCheck={false} />
          <TextField label="网页后台" value={v.web_host} onChange={(e) => set({ web_host: e.target.value.trim() })} spellCheck={false} />
          <TextField
            className="sm:col-span-2"
            label="旧的邮件主机名（可选）"
            placeholder="imap.example.com, smtp.example.com"
            value={v.mail_host_aliases}
            onChange={(e) => set({ mail_host_aliases: e.target.value })}
            spellCheck={false}
            hint="以前的邮局用 imap.xxx.com、smtp.xxx.com 这样分开的名字的话填在这里，用逗号隔开。Burrow 会给它们申请证书，已经设置好的手机和电脑不用改。新设备统一用上面的邮件主机名就行。记得把这些名字的 A 记录指向这台服务器。"
          />
        </div>
      )}
    </Section>
  );
}

function Certificates({ s, onSaved, certs, reloadSys }: { s: SettingsData; onSaved: (s: SettingsData) => void; certs: CertStatus[]; reloadSys: () => void }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  return (
    <Section
      title="证书"
      note="证书由 Let's Encrypt 免费签发，到期前 30 天自动续期。"
      initial={{ acme_ca: s.acme_ca, acme_email: s.acme_email }}
      onSaved={onSaved}
      extra={
        <Button
          type="button"
          icon={<RefreshCw size={16} />}
          loading={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await post("/api/admin/system/certs/retry");
              toast("已重新开始申请，稍后刷新查看");
              setTimeout(reloadSys, 5000);
            } catch (e: any) {
              toast(e.message, "fail");
            } finally {
              setBusy(false);
            }
          }}
        >
          重新申请
        </Button>
      }
    >
      {(v, set) => (
        <>
          <CertList certs={certs} />
          <div className="flex flex-col gap-1.5">
            <span className="text-[13px] font-medium text-label-2">签发环境</span>
            <div>
              <Segmented
                label="签发环境"
                value={v.acme_ca as "production" | "staging"}
                onChange={(x) => set({ acme_ca: x })}
                options={[
                  { value: "production", label: "正式" },
                  { value: "staging", label: "测试" },
                ]}
              />
            </div>
            <span className="text-[13px] text-label-2">测试环境的证书浏览器不信任，只在反复调试、怕触发频率限制时使用。</span>
          </div>
          <TextField label="到期提醒邮箱（可选）" type="email" value={v.acme_email} onChange={(e) => set({ acme_email: e.target.value })} hint="Let's Encrypt 会在证书出问题时发邮件提醒。" />
        </>
      )}
    </Section>
  );
}

function DatabaseCard({ driver }: { driver: string }) {
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [dsn, setDsn] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const pg = driver === "postgres";
  return (
    <Card title="数据库">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <Database size={18} className="text-label-2" aria-hidden />
          <span className="text-[15px]">{pg ? "PostgreSQL" : "SQLite（内置）"}</span>
        </div>
        {!pg && <Button onClick={() => setOpen(true)}>迁移到 PostgreSQL</Button>}
      </div>
      <p className="mt-2 text-[13px] text-label-2">
        {pg ? "连接信息保存在 /data/burrow.json。" : "数据库文件在 /data/burrow.db。邮件正文以文件形式存放在 /data/mail，备份时把整个 /data 打包即可。"}
      </p>
      <Dialog
        open={open}
        onClose={() => !busy && setOpen(false)}
        title="迁移到 PostgreSQL"
        footer={
          <>
            <Button onClick={() => setOpen(false)} disabled={busy}>
              取消
            </Button>
            <Button
              variant="primary"
              loading={busy}
              disabled={!dsn.trim()}
              onClick={async () => {
                setErr("");
                setBusy(true);
                try {
                  await post("/api/admin/system/postgres", { dsn: dsn.trim() });
                  await waitForRestart();
                  toast("已迁移到 PostgreSQL");
                  window.location.reload();
                } catch (e: any) {
                  setErr(e.message);
                } finally {
                  setBusy(false);
                }
              }}
            >
              迁移并重启
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="text-[15px] text-label-2">会先连接测试，再把所有数据复制过去，然后自动重启。迁移期间收发信会中断几秒钟。原来的 SQLite 文件会改名保留。</p>
          <TextField label="连接地址" placeholder="postgres://burrow:密码@db:5432/burrow" value={dsn} onChange={(e) => setDsn(e.target.value)} spellCheck={false} />
          <p className="text-[13px] text-label-2">目标数据库需要是空的。</p>
          <ErrorText>{err}</ErrorText>
        </div>
      </Dialog>
    </Card>
  );
}

function SystemCard({ sys }: { sys: SystemInfo | null }) {
  const [env, setEnv] = useState<EnvCheck[] | null>(null);
  const [busy, setBusy] = useState(false);
  const checks = env ?? sys?.env ?? [];
  return (
    <Card
      title="系统"
      actions={
        <Button
          size="sm"
          icon={<RefreshCw size={14} />}
          loading={busy}
          onClick={async () => {
            setBusy(true);
            try {
              setEnv((await post<{ checks: EnvCheck[] }>("/api/admin/system/env")).checks);
            } finally {
              setBusy(false);
            }
          }}
        >
          重新检查网络
        </Button>
      }
    >
      {!sys ? (
        <Spinner />
      ) : (
        <div className="flex flex-col gap-4">
          <Rows
            rows={[
              { k: "版本", v: sys.version },
              { k: "已运行", v: duration(sys.uptime) },
              { k: "内存", v: `${sys.memory_mb} MB` },
              { k: "Go", v: sys.go },
            ]}
          />
          {checks.length ? <EnvList checks={checks} /> : <StatusBadge status="info" label="还没有检查过网络" />}
        </div>
      )}
    </Card>
  );
}
