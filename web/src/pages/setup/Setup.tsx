import { Check, ChevronLeft, ExternalLink, KeyRound, RefreshCw, Terminal } from "lucide-react";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useNavigate } from "react-router";
import type { ServerStatus } from "@/App";
import { AccessMode } from "@/components/AccessMode";
import { CertList } from "@/components/CertList";
import { ClientSetup } from "@/components/ClientSetup";
import { DnsTable } from "@/components/DnsTable";
import { EnvList } from "@/components/EnvList";
import { Button, Card, ErrorText, Segmented, Spinner, StatusBadge, StatusIcon, TextField, cn } from "@/components/glass";
import { ApiError, get, post, setSetupToken, setupToken } from "@/lib/api";
import type { CertStatus, DnsResponse, EnvCheck, ProxyMode } from "@/lib/types";
import { usePoll } from "@/lib/useAsync";
import { Logo } from "@/pages/Shell";

type SetupState = {
  step: number;
  domain: string;
  mail_host: string;
  web_host: string;
  ipv4: string;
  ipv6: string;
  db_driver: string;
  cf_token_set: boolean;
  acme_ca: string;
  env: EnvCheck[] | null;
  https: boolean;
  request_host: string;
  proxy_mode: ProxyMode;
  trusted_proxies: string;
};

const STEPS = ["检查服务器", "域名", "DNS 记录", "HTTPS 证书", "管理员账户", "完成"];

/** Reads ?token= once, keeps it for this tab and removes it from the address bar. */
function takeTokenFromURL(): string {
  const u = new URL(window.location.href);
  const t = u.searchParams.get("token");
  if (t) {
    setSetupToken(t.trim());
    u.searchParams.delete("token");
    window.history.replaceState(null, "", u.pathname + u.search + u.hash);
  }
  return setupToken();
}

export function Setup({ status }: { status: ServerStatus }) {
  const nav = useNavigate();
  const [token, setToken] = useState(takeTokenFromURL);
  const [state, setState] = useState<SetupState | null>(null);
  const [error, setError] = useState("");
  const [step, setStep] = useState(1);
  const [skippedDns, setSkippedDns] = useState(false);

  const load = useCallback(async () => {
    try {
      const s = await get<SetupState>("/api/setup/state");
      setState(s);
      setError("");
      return s;
    } catch (e) {
      if (e instanceof ApiError && e.status === 410) {
        window.location.replace("/");
        return null;
      }
      setError((e as Error).message);
      if (e instanceof ApiError && e.status === 401) setToken("");
      return null;
    }
  }, []);

  useEffect(() => {
    if (status.setup_done && step < 6) {
      nav("/login", { replace: true });
      return;
    }
    if (!token) return;
    load().then((s) => s && setStep(Math.min(Math.max(s.step, 1), 5)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token]);

  let body: ReactNode;
  if (!token) {
    body = (
      <TokenGate
        error={error}
        onToken={(t) => {
          setSetupToken(t);
          setToken(t);
        }}
      />
    );
  } else if (!state) {
    body = error ? <ErrorText>{error}</ErrorText> : <Spinner size={24} />;
  } else {
    const go = (n: number) => {
      setStep(n);
      window.scrollTo({ top: 0, behavior: "smooth" });
    };
    const props = { state, reload: load, next: () => go(step + 1), back: () => go(step - 1) };
    body = (
      <>
        <Stepper current={step} reached={Math.max(state.step, step)} onPick={step < 6 ? go : undefined} />
        <div key={step} className="animate-in">
          {step === 1 && <EnvStep {...props} />}
          {step === 2 && <DomainStep {...props} />}
          {step === 3 && <DnsStep {...props} onSkip={() => setSkippedDns(true)} />}
          {step === 4 && <CertStep {...props} force={skippedDns} />}
          {step === 5 && <AdminStep {...props} />}
          {step === 6 && <DoneStep />}
        </div>
      </>
    );
  }

  return (
    <div className="mx-auto flex min-h-full w-full max-w-3xl flex-col gap-6 px-4 py-8 sm:py-12">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <Logo />
        <span className="text-[13px] text-label-2">初始设置</span>
      </header>
      {body}
    </div>
  );
}

// ---- shared bits ----

type StepProps = {
  state: SetupState;
  reload: () => Promise<SetupState | null>;
  next: () => void;
  back: () => void;
};

function Stepper({ current, reached, onPick }: { current: number; reached: number; onPick?: (n: number) => void }) {
  return (
    <nav aria-label="设置步骤" className="glass rounded-[22px] p-2">
      <ol className="flex gap-1 overflow-x-auto">
        {STEPS.map((label, i) => {
          const n = i + 1;
          const active = n === current;
          const done = n < current || (n <= reached && n !== current && n < 6);
          const clickable = onPick && n <= Math.min(reached, 5) && n !== current;
          return (
            <li key={label} className="min-w-0 flex-1">
              <button
                type="button"
                disabled={!clickable}
                aria-current={active ? "step" : undefined}
                onClick={() => clickable && onPick!(n)}
                className={cn(
                  "flex h-10 w-full items-center justify-center gap-2 rounded-[14px] px-2 text-[13px] font-medium whitespace-nowrap transition-colors",
                  active ? "bg-white text-label shadow-[0_1px_3px_rgb(0_0_0/0.1)]" : "text-label-2",
                  clickable && "hover:bg-black/[0.04] hover:text-label",
                )}
              >
                <span
                  className={cn(
                    "grid h-5 w-5 shrink-0 place-items-center rounded-full text-[11px] font-semibold",
                    active ? "bg-accent text-white" : done ? "bg-good/15 text-good-text" : "bg-black/[0.06] text-label-2",
                  )}
                >
                  {done && !active ? <Check size={12} strokeWidth={3} aria-hidden /> : n}
                </span>
                <span className={cn(!active && "hidden md:inline")}>{label}</span>
              </button>
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

function StepCard({ title, intro, children, footer }: { title: string; intro?: ReactNode; children: ReactNode; footer?: ReactNode }) {
  return (
    <Card>
      <div className="flex flex-col gap-5 sm:p-2">
        <div>
          <h1 className="text-[22px] leading-tight font-semibold tracking-tight sm:text-[28px]">{title}</h1>
          {intro && <div className="mt-1.5 text-[15px] text-label-2">{intro}</div>}
        </div>
        {children}
        {footer && <div className="flex flex-wrap items-center justify-between gap-3 border-t border-separator pt-4">{footer}</div>}
      </div>
    </Card>
  );
}

function BackButton({ onClick }: { onClick: () => void }) {
  return (
    <Button variant="plain" icon={<ChevronLeft size={16} />} onClick={onClick}>
      上一步
    </Button>
  );
}

// ---- no token ----

function TokenGate({ error, onToken }: { error: string; onToken: (t: string) => void }) {
  const [t, setT] = useState("");
  return (
    <StepCard
      title="初始设置还没完成"
      intro="这台 Burrow 还没有任何账号，管理员的邮箱和密码会在设置向导的最后一步由你自己创建，所以现在没有可以登录的账号。为了防止别人抢先设置你的服务器，继续设置需要 Burrow 启动时打印在日志里的一次性设置链接。"
    >
      <div className="flex flex-col gap-2">
        <p className="text-[15px]">在服务器上运行下面这条命令，复制输出里的链接，在浏览器打开：</p>
        <div className="flex items-center gap-2 rounded-[12px] bg-[#1d1d1f] px-4 py-3 font-mono text-[13px] text-white">
          <Terminal size={16} aria-hidden className="shrink-0 opacity-70" />
          <code className="break-all">docker compose logs burrow</code>
        </div>
      </div>
      <form
        className="flex flex-col gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          const m = t.match(/token=([^&\s]+)/);
          onToken((m ? m[1] : t).trim());
        }}
      >
        <p className="text-[13px] text-label-2">也可以把链接或其中的设置码粘贴在这里：</p>
        <div className="flex flex-wrap items-end gap-2">
          <TextField className="min-w-60 flex-1" aria-label="设置码" placeholder="xxxx-xxxx-xxxx-xxxx-xxxx-xxxx" value={t} onChange={(e) => setT(e.target.value)} required />
          <Button type="submit" variant="primary" icon={<KeyRound size={16} />}>
            继续
          </Button>
        </div>
        <ErrorText>{error}</ErrorText>
      </form>
    </StepCard>
  );
}

// ---- step 1: environment ----

function EnvStep({ state, next }: StepProps) {
  const [checks, setChecks] = useState<EnvCheck[] | null>(state.env?.length ? state.env : null);
  const [running, setRunning] = useState(false);
  const [ipv4, setIPv4] = useState(state.ipv4);
  const [ipv6, setIPv6] = useState(state.ipv6);
  const [err, setErr] = useState("");
  const [saving, setSaving] = useState(false);

  const run = useCallback(async () => {
    setRunning(true);
    setErr("");
    try {
      const r = await post<{ checks: EnvCheck[]; ipv4: string; ipv6: string }>("/api/setup/env");
      setChecks(r.checks);
      setIPv4((v) => v || r.ipv4);
      setIPv6((v) => v || r.ipv6);
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setRunning(false);
    }
  }, []);
  useEffect(() => {
    if (!checks) run();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const failures = checks?.filter((c) => c.status === "fail").length ?? 0;

  async function save() {
    setErr("");
    setSaving(true);
    try {
      await post("/api/setup/ip", { ipv4: ipv4.trim(), ipv6: ipv6.trim() });
      next();
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <StepCard
      title="先检查一下服务器"
      intro="邮件服务器对网络环境有要求。这一步会自动检查端口和公网地址，大概需要十几秒。"
      footer={
        <>
          <Button icon={<RefreshCw size={16} />} loading={running} onClick={run}>
            重新检查
          </Button>
          <Button variant="primary" loading={saving} disabled={!ipv4.trim() || !checks} onClick={save}>
            {failures ? "知道了，继续" : "下一步"}
          </Button>
        </>
      }
    >
      {!checks ? (
        <div className="flex items-center gap-3 py-6 text-[15px] text-label-2">
          <Spinner /> 正在检查端口和网络…
        </div>
      ) : (
        <>
          {failures > 0 && (
            <p className="rounded-[12px] bg-critical/10 px-3 py-2 text-[13px] text-critical-text">
              有 {failures} 项检查没通过。可以先继续设置，但在解决之前收信或发信可能不正常，每一项下面写了怎么处理。
            </p>
          )}
          <EnvList checks={checks} />
        </>
      )}
      <div className="flex flex-col gap-3">
        <div>
          <h2 className="text-[17px] font-semibold">服务器的公网 IP</h2>
          <p className="text-[13px] text-label-2">已经自动检测。如果不对（例如服务器有多个 IP），在这里改。DNS 记录会用到它。</p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <TextField label="IPv4 地址" value={ipv4} onChange={(e) => setIPv4(e.target.value)} placeholder="203.0.113.10" inputMode="decimal" />
          <TextField label="IPv6 地址（可选）" value={ipv6} onChange={(e) => setIPv6(e.target.value)} placeholder="留空表示不用 IPv6" hint="服务器有 IPv6 就填上，会生成 AAAA 记录，让别人也能通过 IPv6 投递过来；发信默认仍只用 IPv4。检测不到但服务器确实有时，可以手动填写。" spellCheck={false} />
        </div>
      </div>
      <ErrorText>{err}</ErrorText>
    </StepCard>
  );
}

// ---- step 2: domain ----

function DomainStep({ state, reload, next, back }: StepProps) {
  const [domain, setDomain] = useState(state.domain);
  const [custom, setCustom] = useState(
    !!state.domain && (state.mail_host !== `mail.${state.domain}` || state.web_host !== `mailbox.${state.domain}`),
  );
  const [mailHost, setMailHost] = useState(state.mail_host);
  const [webHost, setWebHost] = useState(state.web_host);
  const [mode, setMode] = useState<ProxyMode>(state.proxy_mode ?? "direct");
  const [trusted, setTrusted] = useState(state.trusted_proxies ?? "");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const d = domain.trim().toLowerCase().replace(/^@/, "") || "example.com";

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setErr("");
    setBusy(true);
    try {
      await post("/api/setup/domain", {
        domain: domain.trim(),
        mail_host: custom ? mailHost.trim() : "",
        web_host: custom ? webHost.trim() : "",
        proxy_mode: mode,
        trusted_proxies: mode === "proxy" ? trusted : undefined,
      });
      await reload();
      next();
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit}>
      <StepCard
        title="你的域名"
        intro="填你已经买好的域名。邮箱地址会是 you@这个域名。以后还可以在后台添加更多域名。"
        footer={
          <>
            <BackButton onClick={back} />
            <Button type="submit" variant="primary" loading={busy}>
              下一步
            </Button>
          </>
        }
      >
        <TextField label="域名" inputSize="lg" placeholder="example.com" value={domain} onChange={(e) => setDomain(e.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} required />
        <div className="rounded-[14px] border border-separator bg-surface p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-[15px] font-semibold">两个主机名</h2>
            <Button type="button" size="sm" variant="plain" onClick={() => {
              if (!custom) {
                setMailHost(`mail.${d}`);
                setWebHost(`mailbox.${d}`);
              }
              setCustom(!custom);
            }}>
              {custom ? "用默认的" : "修改"}
            </Button>
          </div>
          {!custom ? (
            <dl className="mt-2 grid gap-2 text-[15px] sm:grid-cols-2">
              <div>
                <dt className="text-[13px] text-label-2">收发邮件（MX、SMTP、IMAP）</dt>
                <dd className="font-mono break-all">mail.{d}</dd>
              </div>
              <div>
                <dt className="text-[13px] text-label-2">网页后台</dt>
                <dd className="font-mono break-all">mailbox.{d}</dd>
              </div>
            </dl>
          ) : (
            <div className="mt-3 grid gap-3 sm:grid-cols-2">
              <TextField label="收发邮件主机名" value={mailHost} onChange={(e) => setMailHost(e.target.value)} spellCheck={false} />
              <TextField label="网页后台主机名" value={webHost} onChange={(e) => setWebHost(e.target.value)} spellCheck={false} />
            </div>
          )}
          <p className="mt-2 text-[13px] text-label-2">两个主机名都会指向这台服务器，各自申请证书。邮件客户端连 mail，浏览器打开 mailbox。</p>
        </div>
        <ErrorText>{err}</ErrorText>
        <details open={mode !== "direct"} className="rounded-[14px] border border-separator bg-surface">
          <summary className="flex h-12 cursor-pointer list-none items-center justify-between px-4 text-[15px] font-medium">
            网页后台的访问方式
            <span className="text-[13px] font-normal text-label-2">
              {mode === "cloudflare" ? "经过 Cloudflare" : mode === "proxy" ? "自己的反向代理" : "直接访问（默认）"}
            </span>
          </summary>
          <div className="flex flex-col gap-3 border-t border-separator p-4">
            <p className="text-[13px] text-label-2">只影响网页后台。收发邮件的端口总是直连，邮件主机名不能经过任何代理。</p>
            <AccessMode
              mode={mode}
              trusted={trusted}
              onChange={(m, t) => {
                setMode(m);
                setTrusted(t);
              }}
            />
          </div>
        </details>
        <DatabaseChoice state={state} reload={reload} />
      </StepCard>
    </form>
  );
}

function DatabaseChoice({ state, reload }: { state: SetupState; reload: () => Promise<SetupState | null> }) {
  const [open, setOpen] = useState(state.db_driver === "postgres");
  const [kind, setKind] = useState<"sqlite" | "postgres">(state.db_driver === "postgres" ? "postgres" : "sqlite");
  const [dsn, setDsn] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");

  async function switchDB() {
    setErr("");
    setBusy(true);
    try {
      await post("/api/setup/database", { dsn: dsn.trim() });
      setMsg("已经迁移到 PostgreSQL，正在重启…");
      await waitForRestart();
      await reload();
      setMsg("已切换到 PostgreSQL。");
    } catch (e: any) {
      setErr(e.message);
      setMsg("");
    } finally {
      setBusy(false);
    }
  }

  return (
    <details open={open} onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)} className="group rounded-[14px] border border-separator bg-surface">
      <summary className="flex h-12 cursor-pointer list-none items-center justify-between px-4 text-[15px] font-medium">
        高级：数据库
        <span className="text-[13px] font-normal text-label-2">{state.db_driver === "postgres" ? "PostgreSQL" : "SQLite（默认）"}</span>
      </summary>
      <div className="flex flex-col gap-3 border-t border-separator p-4">
        <p className="text-[13px] text-label-2">
          默认用内置的 SQLite，数据都在 /data 里，个人和小团队用足够了。已经有 PostgreSQL 的话可以切换过去，现有数据会自动迁移。
        </p>
        {state.db_driver === "postgres" ? (
          <StatusBadge status="ok" label="正在使用 PostgreSQL" />
        ) : (
          <>
            <Segmented
              label="数据库"
              value={kind}
              onChange={setKind}
              options={[
                { value: "sqlite", label: "SQLite" },
                { value: "postgres", label: "PostgreSQL" },
              ]}
            />
            {kind === "postgres" && (
              <div className="flex flex-col gap-2">
                <TextField
                  label="连接地址"
                  placeholder="postgres://burrow:密码@db:5432/burrow"
                  value={dsn}
                  onChange={(e) => setDsn(e.target.value)}
                  spellCheck={false}
                  hint="它会保存在 /data/burrow.json 里，不需要写进 docker-compose。"
                />
                <div>
                  <Button type="button" loading={busy} disabled={!dsn.trim()} onClick={switchDB}>
                    测试并切换
                  </Button>
                </div>
              </div>
            )}
          </>
        )}
        {msg && <p className="text-[13px] text-label-2">{msg}</p>}
        <ErrorText>{err}</ErrorText>
      </div>
    </details>
  );
}

/** Waits for the server to come back after it restarts itself. */
export async function waitForRestart() {
  await new Promise((r) => setTimeout(r, 1500));
  for (let i = 0; i < 60; i++) {
    try {
      await get("/api/status");
      return;
    } catch {
      await new Promise((r) => setTimeout(r, 1500));
    }
  }
  throw new Error("服务器没有按时重启回来，请查看 docker compose logs burrow");
}

// ---- step 3: DNS ----

function DnsStep({ state, reload, next, back, onSkip }: StepProps & { onSkip: () => void }) {
  const [dns, setDns] = useState<DnsResponse | null>(null);
  const [checking, setChecking] = useState(false);
  const [err, setErr] = useState("");

  const check = useCallback(async () => {
    setChecking(true);
    try {
      setDns(await get<DnsResponse>("/api/setup/dns"));
      setErr("");
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setChecking(false);
    }
  }, []);
  useEffect(() => {
    check();
  }, [check]);
  usePoll(check, 20000, !!dns && !dns.ready);

  const missing = dns ? dns.records.filter((r) => r.required && !r.manual && r.status !== "ok" && r.status !== "warn").length : 0;

  return (
    <StepCard
      title="添加 DNS 记录"
      intro={
        <>
          把下面的记录加到 <span className="font-mono text-label">{state.domain}</span> 的 DNS 里。改完通常几分钟内生效，偶尔要一两个小时。这个页面每 20 秒自动检查一次。
        </>
      }
      footer={
        <>
          <BackButton onClick={back} />
          <div className="flex flex-wrap items-center gap-2">
            {!dns?.ready && (
              <Button
                variant="plain"
                onClick={() => {
                  onSkip();
                  next();
                }}
              >
                先跳过
              </Button>
            )}
            <Button icon={<RefreshCw size={16} />} loading={checking} onClick={check}>
              立即检查
            </Button>
            <Button variant="primary" disabled={!dns?.ready} onClick={next}>
              下一步
            </Button>
          </div>
        </>
      }
    >
      <CloudflareBox
        endpoint="/api/setup/cloudflare"
        tokenSet={state.cf_token_set}
        onResult={(d) => {
          setDns(d);
          reload(); // the token is saved now: certificates will use DNS validation
        }}
      />
      {dns &&
        (dns.ready ? (
          <StatusBadge status="ok" label="必填记录都生效了，可以继续" />
        ) : (
          <StatusBadge status="pending" label={`还有 ${missing} 条必填记录没生效`} />
        ))}
      <ErrorText>{err}</ErrorText>
      {dns ? <DnsTable records={dns.records} domain={state.domain} /> : <Spinner />}
    </StepCard>
  );
}

/** One-click DNS through the Cloudflare API. */
export function CloudflareBox({ endpoint, tokenSet, onResult }: { endpoint: string; tokenSet: boolean; onResult: (d: DnsResponse) => void }) {
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [results, setResults] = useState<DnsResponse["results"]>();
  const actionLabel: Record<string, string> = { created: "已创建", updated: "已更新", unchanged: "无需修改", skipped: "已跳过", failed: "失败" };

  return (
    <details className="rounded-[14px] border border-separator bg-surface">
      <summary className="flex min-h-12 cursor-pointer list-none flex-wrap items-center justify-between gap-2 px-4 py-2 text-[15px] font-medium">
        域名在 Cloudflare？一键写入
        {tokenSet && <StatusBadge status="ok" label="已保存令牌" />}
      </summary>
      <form
        className="flex flex-col gap-3 border-t border-separator p-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setErr("");
          setBusy(true);
          try {
            const r = await post<DnsResponse>(endpoint, { token: token.trim() });
            setResults(r.results);
            onResult(r);
          } catch (e: any) {
            setErr(e.message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <p className="text-[13px] text-label-2">
          在 Cloudflare 创建一个 API 令牌，模板选“编辑区域 DNS”，区域选这个域名。用户令牌和账户令牌（cfat_ 开头）都可以，只填令牌本身，不需要账户 ID。Burrow 只会添加或修正需要的记录，不会删除你已有的记录；令牌也会用来申请证书。
        </p>
        <a
          href="https://dash.cloudflare.com/profile/api-tokens"
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-[13px] font-medium text-accent-strong"
        >
          打开 Cloudflare 令牌页面 <ExternalLink size={13} aria-hidden />
        </a>
        <div className="flex flex-wrap items-end gap-2">
          <TextField
            className="min-w-60 flex-1"
            label="API 令牌"
            type="password"
            autoComplete="off"
            placeholder={tokenSet ? "留空则使用已保存的令牌" : ""}
            value={token}
            onChange={(e) => setToken(e.target.value)}
            required={!tokenSet}
          />
          <Button type="submit" variant="primary" loading={busy}>
            写入 DNS 记录
          </Button>
        </div>
        <ErrorText>{err}</ErrorText>
        {results && (
          <ul className="flex flex-col gap-1 text-[13px]">
            {results.map((r, i) => (
              <li key={i} className="flex flex-wrap items-center gap-2">
                <StatusBadge status={r.action === "failed" ? "fail" : r.action === "skipped" ? "info" : "ok"} label={actionLabel[r.action] ?? r.action} />
                <span className="font-mono">
                  {r.type} {r.name}
                </span>
                {r.detail && <span className="text-label-2">{r.detail}</span>}
              </li>
            ))}
          </ul>
        )}
      </form>
    </details>
  );
}

// ---- step 4: certificates ----

type CertsResp = { certs: CertStatus[] | null; ready: boolean; https_url: string };

function CertStep({ state, next, back, force }: StepProps & { force: boolean }) {
  const [resp, setResp] = useState<CertsResp | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  const start = useCallback(async () => {
    setErr("");
    setBusy(true);
    try {
      setResp(await post<CertsResp>("/api/setup/certs", { force: force || state.step >= 4 }));
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  }, [force, state.step]);
  const poll = useCallback(async () => {
    try {
      const r = await get<CertsResp>("/api/setup/certs");
      setResp(r);
      return r;
    } catch {
      return null; // keep the last state
    }
  }, []);
  useEffect(() => {
    // Coming back (for example after switching to HTTPS): only start
    // again when nothing is issued or in progress.
    if (state.step >= 4) {
      poll().then((r) => {
        const busy = r?.certs?.some((c) => c.state === "obtaining");
        if (r && !r.ready && !busy) start();
      });
    } else start();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const certs = resp?.certs ?? [];
  const ownProxy = state.proxy_mode === "proxy";
  // The browser may already use HTTPS through a proxy that Burrow doesn't
  // recognise (for example Cloudflare in front of Nginx); then there is
  // nothing to switch to.
  const browserHttps = window.location.protocol === "https:";
  const secure = state.https || browserHttps;
  const working = certs.some((c) => c.state === "obtaining" || c.state === "none");
  const failed = certs.some((c) => c.state === "failed");
  usePoll(poll, 3000, !!resp && !resp.ready && working);

  return (
    <StepCard
      title="申请 HTTPS 证书"
      intro={
        ownProxy
          ? "Burrow 会向 Let's Encrypt 免费申请邮件主机名的证书，用来加密收发信。网页后台的 HTTPS 由你的反向代理负责。"
          : "Burrow 会向 Let's Encrypt 免费申请证书，邮件和网页后台都会加密。通常不到一分钟。"
      }
      footer={
        <>
          <BackButton onClick={back} />
          <div className="flex flex-wrap items-center gap-2">
            {!resp?.ready && (
              <Button variant="plain" onClick={next}>
                先跳过（不推荐）
              </Button>
            )}
            {resp?.ready && !secure && !ownProxy ? (
              <Button variant="primary" onClick={() => window.location.assign(resp.https_url)}>
                切换到 HTTPS 继续
              </Button>
            ) : (
              <Button variant="primary" disabled={!resp?.ready} onClick={next}>
                下一步
              </Button>
            )}
          </div>
        </>
      }
    >
      {ownProxy && !secure && (
        <p className="text-[13px] text-label-2">
          你现在是通过 HTTP 打开这个页面的。如果反向代理已经配好了 HTTPS，建议改用 https:// 打开再继续，下一步设置的密码会走加密连接。
        </p>
      )}
      {browserHttps && !state.https && !ownProxy && (
        <div className="flex gap-2 rounded-[12px] bg-warning/10 px-3 py-2 text-[13px] text-warning-text">
          <span className="mt-px shrink-0">
            <StatusIcon status="warn" />
          </span>
          <p>
            浏览器已经是 HTTPS，但 Burrow 收到的是代理转来的普通请求，说明网页后台前面有一层反向代理（比如 Nginx）。可以直接点“下一步”继续。建议回到第 2
            步，把“网页后台的访问方式”改成“放在我自己的反向代理后面”（代理前面还有 Cloudflare 的话再打开对应开关），否则 Burrow 记录和封禁的会是代理的 IP，而不是访客的。
          </p>
        </div>
      )}
      {resp?.ready && !secure && !ownProxy && (
        <p className="rounded-[12px] bg-good/10 px-3 py-2 text-[13px] text-good-text">
          证书已经就绪。点“切换到 HTTPS 继续”，接下来设置的密码会走加密连接。
        </p>
      )}
      {!resp?.ready && !secure && !ownProxy && (
        <p className="text-[13px] text-label-2">
          跳过的话，下一步设置的管理员密码会以明文经过网络。只建议在内网测试时跳过。
        </p>
      )}
      {resp ? <CertList certs={certs} /> : <Spinner />}
      {working && !failed && (
        <p className="flex items-center gap-2 text-[13px] text-label-2">
          <Spinner size={14} /> 正在申请，页面会自动刷新…
        </p>
      )}
      {failed && (
        <div className="flex flex-col gap-2 rounded-[14px] border border-separator bg-surface p-4 text-[13px] text-label-2">
          <p className="text-[15px] font-medium text-label">申请失败时可以检查：</p>
          {state.cf_token_set ? (
            <ul className="list-disc pl-5">
              <li>已经填了 Cloudflare 令牌，所以只用 DNS 验证，不需要 80 和 443 端口。</li>
              <li>域名的 DNS 要托管在这个令牌所属的 Cloudflare 账户里，令牌要有这个域名的“区域 → DNS → 编辑”权限。</li>
            </ul>
          ) : (
            <ul className="list-disc pl-5">
              <li>{ownProxy ? "邮件主机名" : "两个主机名"}的 A 记录已经指向这台服务器，并且没有开 Cloudflare 代理。</li>
              <li>80 端口能从外网访问（防火墙、云服务商安全组都要放行）。</li>
              {ownProxy && <li>80 端口被反向代理占用，要让它把邮件主机名的 /.well-known/acme-challenge/ 转发给 Burrow。README 里有 Nginx 示例。</li>}
              <li>最省事的办法：域名在 Cloudflare 的话，回到上一步填 Cloudflare 令牌，改用 DNS 验证，就不需要 80 和 443 端口了。</li>
            </ul>
          )}
          <div>
            <Button size="sm" icon={<RefreshCw size={14} />} loading={busy} onClick={start}>
              重试
            </Button>
          </div>
        </div>
      )}
      <ErrorText>{err}</ErrorText>
    </StepCard>
  );
}

// ---- step 5: admin ----

function AdminStep({ state, next, back }: StepProps) {
  const [local, setLocal] = useState("");
  const [name, setName] = useState("");
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const short = pw.length > 0 && pw.length < 10;
  const mismatch = pw2.length > 0 && pw !== pw2;

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (short || mismatch) return;
    setErr("");
    setBusy(true);
    try {
      await post("/api/setup/admin", { local_part: local.trim().toLowerCase(), password: pw, display_name: name.trim() });
      sessionStorage.removeItem("burrow.setupToken");
      next();
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit}>
      <StepCard
        title="创建你的邮箱"
        intro="这是第一个邮箱，也是管理员账户。postmaster@ 和 abuse@ 这两个规定要有的地址会自动转到这里。"
        footer={
          <>
            <BackButton onClick={back} />
            <Button type="submit" variant="primary" loading={busy} disabled={short || mismatch}>
              创建并完成设置
            </Button>
          </>
        }
      >
        <TextField
          label="邮箱地址"
          inputSize="lg"
          value={local}
          onChange={(e) => setLocal(e.target.value)}
          suffix={`@${state.domain}`}
          placeholder="you"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          required
        />
        <TextField label="显示名称（可选）" value={name} onChange={(e) => setName(e.target.value)} placeholder="收件人看到的名字" />
        <div className="grid gap-3 sm:grid-cols-2">
          <TextField
            label="密码"
            type="password"
            autoComplete="new-password"
            value={pw}
            onChange={(e) => setPw(e.target.value)}
            error={short ? "至少 10 个字符" : undefined}
            hint="至少 10 个字符。网页后台和邮件 App 都用它登录。"
            required
          />
          <TextField
            label="再输一次"
            type="password"
            autoComplete="new-password"
            value={pw2}
            onChange={(e) => setPw2(e.target.value)}
            error={mismatch ? "两次输入不一样" : undefined}
            required
          />
        </div>
        <ErrorText>{err}</ErrorText>
      </StepCard>
    </form>
  );
}

// ---- step 6: done ----

function DoneStep() {
  return (
    <StepCard
      title="设置完成"
      intro="Burrow 已经可以收发邮件了。下面是邮件 App 的设置，以后也能在“我的账户”里找到。"
      footer={
        <>
          <p className="text-[13px] text-label-2">建议进入后台后，在“我的账户”里开启两步验证。</p>
          <Button variant="primary" size="lg" onClick={() => window.location.assign("/")}>
            进入管理后台
          </Button>
        </>
      }
    >
      <ClientSetup />
    </StepCard>
  );
}
