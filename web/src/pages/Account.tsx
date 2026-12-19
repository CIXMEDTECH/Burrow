import { DoorOpen, Plus, ShieldCheck, Trash2 } from "lucide-react";
import { useEffect, useState } from "react";
import { ClientSetup } from "@/components/ClientSetup";
import { Meter } from "@/components/Meter";
import { Button, Card, Confirm, CopyButton, Dialog, Empty, ErrorText, Segmented, Spinner, StatusBadge, TextField, useToast } from "@/components/glass";
import { del, get, post, put } from "@/lib/api";
import { relative, time } from "@/lib/format";
import type { ComposeFormat, MailPrefs } from "@/lib/mail";
import { useMe } from "@/lib/session";
import type { AppPassword } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";
import { PageHeader } from "./Shell";

export function Account() {
  const { me } = useMe();
  return (
    <>
      <PageHeader title="我的账户" subtitle={me.address} />
      <div className="flex flex-col gap-6">
        <Profile />
        <Writing />
        <Card title="设置邮件 App">
          <ClientSetup />
        </Card>
        <TwoFactor />
        <AppPasswords />
        <Password />
        <AdminAccess />
      </div>
    </>
  );
}

function Profile() {
  const { me, reload } = useMe();
  const toast = useToast();
  const [name, setName] = useState(me.display_name);
  const [busy, setBusy] = useState(false);
  return (
    <Card title="基本信息">
      <form
        className="flex flex-col gap-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            await post("/api/account/profile", { display_name: name });
            toast("已保存");
            reload();
          } catch (e: any) {
            toast(e.message, "fail");
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="flex flex-wrap items-end gap-2">
          <TextField className="min-w-60 flex-1" label="显示名称" value={name} onChange={(e) => setName(e.target.value)} />
          <Button type="submit" loading={busy} disabled={name === me.display_name}>
            保存
          </Button>
        </div>
        <p className="-mt-2 text-[13px] text-label-2">收件人看到的发件人名字。</p>
        <div className="flex flex-col gap-1.5">
          <span className="text-[13px] font-medium text-label-2">存储</span>
          <Meter used={me.used_bytes} total={me.quota_bytes} />
        </div>
      </form>
    </Card>
  );
}

/** Signature and default format for mail written on the web. */
function Writing() {
  const toast = useToast();
  const { data, error, setData } = useAsync(() => get<MailPrefs>("/api/mail/prefs"));
  const [sig, setSig] = useState("");
  const [format, setFormat] = useState<ComposeFormat>("markdown");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (data) {
      setSig(data.signature);
      setFormat(data.format);
    }
  }, [data]);
  const dirty = !!data && (sig.trim() !== data.signature || format !== data.format);
  return (
    <Card title="写邮件">
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner />
      ) : (
        <form
          className="flex flex-col gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            try {
              const r = await put<MailPrefs>("/api/mail/prefs", { signature: sig, format });
              setData(r);
              toast("已保存");
            } catch (e: any) {
              toast(e.message, "fail");
            } finally {
              setBusy(false);
            }
          }}
        >
          <div className="flex flex-col gap-1.5">
            <span className="text-[13px] font-medium text-label-2">默认格式</span>
            <div>
              <Segmented
                label="默认格式"
                value={format}
                onChange={setFormat}
                options={[
                  { value: "markdown", label: "Markdown" },
                  { value: "plain", label: "纯文本" },
                ]}
              />
            </div>
            <p className="text-[13px] text-label-2">
              {format === "markdown"
                ? "可以用 **粗体**、- 列表、> 引用等写法排版，发出去是排好版的邮件，同时附带原文，老客户端也能看。"
                : "只发纯文本，不排版。写邮件时随时可以切换。"}
            </p>
          </div>
          <div className="flex flex-col gap-1.5">
            <label htmlFor="sig" className="text-[13px] font-medium text-label-2">
              签名
            </label>
            <textarea
              id="sig"
              rows={4}
              value={sig}
              onChange={(e) => setSig(e.target.value)}
              placeholder={"例如：\n小红\n产品部 · 138 0000 0000"}
              className="w-full resize-y rounded-[12px] border border-[#d8d8de] bg-white px-3 py-2 text-[15px] leading-relaxed outline-none placeholder:text-label-3 focus:border-accent focus:shadow-[0_0_0_3px_rgb(50_145_255/0.2)]"
            />
            <p className="text-[13px] text-label-2">新邮件、回复和转发会自动带上，放在引用的原文上面，前面加一行“-- ”。支持 Markdown。</p>
          </div>
          <div>
            <Button type="submit" variant="primary" loading={busy} disabled={!dirty}>
              保存
            </Button>
          </div>
        </form>
      )}
    </Card>
  );
}

/** Admin visits to this mailbox, when the admins show them. */
function AdminAccess() {
  const { data } = useAsync(() => get<{ shown: boolean; visits: { ts: number; actor: string; detail: string }[] }>("/api/account/admin-access"));
  if (!data?.shown) return null;
  return (
    <Card title="管理员访问记录" padded={false}>
      <p className="px-4 pt-1 pb-3 text-[13px] text-label-2">管理员可以从后台进入你的邮箱，每次都会记在这里（显示最近 50 次）。</p>
      {!data.visits.length ? (
        <Empty title="管理员没有进入过你的邮箱" />
      ) : (
        <ul className="divide-y divide-separator border-t border-separator">
          {data.visits.map((v) => (
            <li key={v.ts + v.actor} className="flex items-start gap-3 px-4 py-3">
              <DoorOpen size={16} className="mt-1 shrink-0 text-label-2" aria-hidden />
              <div className="min-w-0">
                <p className="text-[15px]">
                  <span className="font-medium break-all">{v.actor}</span> 进入了你的邮箱
                </p>
                <p className="text-[13px] text-label-2">
                  {time(v.ts)}（{relative(v.ts)}）· {v.detail}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function TwoFactor() {
  const { me, reload } = useMe();
  const toast = useToast();
  const [setup, setSetup] = useState<{ secret: string; qr: string } | null>(null);
  const [code, setCode] = useState("");
  const [disabling, setDisabling] = useState(false);
  const [pw, setPw] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  async function begin() {
    setErr("");
    setBusy(true);
    try {
      setSetup(await post("/api/account/totp/begin"));
    } catch (e: any) {
      toast(e.message, "fail");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="两步验证">
      {me.totp_enabled ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <StatusBadge status="ok" label="已开启" />
          <Button onClick={() => setDisabling(true)}>关闭</Button>
        </div>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-[15px] text-label-2">登录网页后台时，除了密码还要输入手机验证器 App 里的 6 位数字。别人拿到密码也登不进来。</p>
          <Button variant="primary" icon={<ShieldCheck size={16} />} loading={busy} onClick={begin}>
            开启
          </Button>
        </div>
      )}
      <p className="mt-2 text-[13px] text-label-2">开启后，邮件 App 要改用下面的“应用专用密码”。</p>

      <Dialog open={!!setup} onClose={() => setSetup(null)} title="开启两步验证">
        {setup && (
          <form
            className="flex flex-col items-center gap-4 text-center"
            onSubmit={async (e) => {
              e.preventDefault();
              setErr("");
              setBusy(true);
              try {
                await post("/api/account/totp/enable", { code });
                toast("已开启两步验证");
                setSetup(null);
                setCode("");
                reload();
              } catch (e: any) {
                setErr(e.message);
              } finally {
                setBusy(false);
              }
            }}
          >
            <p className="text-[15px] text-label-2">用验证器 App（例如 iPhone 自带的“密码”、Google Authenticator、1Password）扫描二维码：</p>
            <img src={setup.qr} alt="两步验证二维码" className="h-48 w-48 rounded-[12px] bg-white p-2" />
            <div className="flex flex-col items-center gap-1">
              <span className="text-[13px] text-label-2">不能扫码时手动输入这个密钥：</span>
              <span className="flex items-center gap-2">
                <code className="font-mono text-[13px] break-all">{setup.secret}</code>
                <CopyButton text={setup.secret} />
              </span>
            </div>
            <TextField
              className="w-full"
              label="然后输入 App 显示的 6 位数字"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              value={code}
              onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
              required
              inputSize="lg"
            />
            <ErrorText>{err}</ErrorText>
            <Button type="submit" variant="primary" className="w-full" loading={busy} disabled={code.length !== 6}>
              确认开启
            </Button>
          </form>
        )}
      </Dialog>

      <Dialog
        open={disabling}
        onClose={() => setDisabling(false)}
        title="关闭两步验证"
        footer={
          <>
            <Button onClick={() => setDisabling(false)}>取消</Button>
            <Button variant="destructive" type="submit" form="totp-off" loading={busy}>
              关闭
            </Button>
          </>
        }
      >
        <form
          id="totp-off"
          className="flex flex-col gap-3"
          onSubmit={async (e) => {
            e.preventDefault();
            setErr("");
            setBusy(true);
            try {
              await post("/api/account/totp/disable", { password: pw });
              toast("已关闭两步验证");
              setDisabling(false);
              setPw("");
              reload();
            } catch (e: any) {
              setErr(e.message);
            } finally {
              setBusy(false);
            }
          }}
        >
          <TextField label="输入登录密码确认" type="password" autoComplete="current-password" value={pw} onChange={(e) => setPw(e.target.value)} required />
          <ErrorText>{err}</ErrorText>
        </form>
      </Dialog>
    </Card>
  );
}

function AppPasswords() {
  const toast = useToast();
  const { data, error, reload } = useAsync(() => get<AppPassword[]>("/api/account/app-passwords"));
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [created, setCreated] = useState<{ name: string; password: string } | null>(null);
  const [removing, setRemoving] = useState<AppPassword | null>(null);
  const [busy, setBusy] = useState(false);

  return (
    <Card
      title="应用专用密码"
      actions={
        <Button size="sm" icon={<Plus size={14} />} onClick={() => setCreating(true)}>
          生成
        </Button>
      }
    >
      <p className="mb-3 text-[13px] text-label-2">给每个邮件 App 单独生成一个密码。手机丢了只要删掉对应的密码，不用改登录密码。</p>
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner />
      ) : !data.length ? (
        <Empty title="还没有应用专用密码" />
      ) : (
        <ul className="divide-y divide-separator">
          {data.map((p) => (
            <li key={p.id} className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <p className="text-[15px] font-medium break-all">{p.name}</p>
                <p className="text-[13px] text-label-2">
                  创建于 {relative(p.created_at)} · {p.last_used_at ? `${relative(p.last_used_at)}用过` : "还没用过"}
                </p>
              </div>
              <Button size="sm" variant="plain" iconOnly aria-label={`删除 ${p.name}`} icon={<Trash2 size={16} className="text-critical" />} onClick={() => setRemoving(p)} />
            </li>
          ))}
        </ul>
      )}

      <Dialog
        open={creating}
        onClose={() => setCreating(false)}
        title="生成应用专用密码"
        footer={
          <>
            <Button onClick={() => setCreating(false)}>取消</Button>
            <Button variant="primary" type="submit" form="new-app-pw" loading={busy}>
              生成
            </Button>
          </>
        }
      >
        <form
          id="new-app-pw"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            try {
              const r = await post<{ name: string; password: string }>("/api/account/app-passwords", { name });
              setCreating(false);
              setName("");
              setCreated(r);
              reload();
            } catch (e: any) {
              toast(e.message, "fail");
            } finally {
              setBusy(false);
            }
          }}
        >
          <TextField label="名称" placeholder="例如：iPhone 邮件" value={name} onChange={(e) => setName(e.target.value)} hint="方便以后认出是哪台设备。" />
        </form>
      </Dialog>

      <Dialog open={!!created} onClose={() => setCreated(null)} title={created?.name ?? ""} footer={<Button variant="primary" onClick={() => setCreated(null)}>完成</Button>}>
        {created && (
          <div className="flex flex-col gap-3">
            <p className="text-[15px] text-label-2">在邮件 App 的密码栏填这个：</p>
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-[12px] bg-fill px-3 py-2.5">
              <code className="font-mono text-[17px] break-all">{created.password}</code>
              <CopyButton text={created.password} />
            </div>
            <p className="text-[13px] text-label-2">只显示这一次。关掉后就看不到了，忘了的话删掉重新生成。</p>
          </div>
        )}
      </Dialog>

      <Confirm
        open={!!removing}
        onClose={() => setRemoving(null)}
        title={`删除“${removing?.name ?? ""}”？`}
        confirmLabel="删除"
        destructive
        loading={busy}
        onConfirm={async () => {
          if (!removing) return;
          setBusy(true);
          try {
            await del(`/api/account/app-passwords/${removing.id}`);
            toast("已删除");
            setRemoving(null);
            reload();
          } catch (e: any) {
            toast(e.message, "fail");
          } finally {
            setBusy(false);
          }
        }}
      >
        用这个密码登录的邮件 App 会马上收不到信。
      </Confirm>
    </Card>
  );
}

function Password() {
  const toast = useToast();
  const [cur, setCur] = useState("");
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const mismatch = pw2.length > 0 && pw !== pw2;
  return (
    <Card title="修改登录密码">
      <form
        className="flex flex-col gap-3"
        onSubmit={async (e) => {
          e.preventDefault();
          if (mismatch) return;
          setErr("");
          setBusy(true);
          try {
            await post("/api/account/password", { current: cur, new: pw });
            toast("密码已修改");
            setCur("");
            setPw("");
            setPw2("");
          } catch (e: any) {
            setErr(e.message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <input type="text" autoComplete="username" hidden readOnly value={useMe().me.address} />
        <TextField label="当前密码" type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} required />
        <div className="grid gap-3 sm:grid-cols-2">
          <TextField label="新密码" type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} hint="至少 10 个字符" required />
          <TextField label="再输一次" type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} error={mismatch ? "两次输入不一样" : undefined} required />
        </div>
        <ErrorText>{err}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" loading={busy} disabled={mismatch}>
            修改密码
          </Button>
        </div>
      </form>
    </Card>
  );
}
