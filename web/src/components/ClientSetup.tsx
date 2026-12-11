import { Download, QrCode, Send } from "lucide-react";
import { useState } from "react";
import { Button, CopyButton, ErrorText, Spinner, TextField, useToast } from "@/components/glass";
import { get, post } from "@/lib/api";
import type { ClientConfig } from "@/lib/types";
import { useAsync } from "@/lib/useAsync";

/** Settings for mail apps, an Apple profile download, and a test message. */
export function ClientSetup() {
  const { data: cfg, error } = useAsync(() => get<ClientConfig>("/api/account/client-config"));
  if (error) return <ErrorText>{error}</ErrorText>;
  if (!cfg) return <Spinner />;
  const servers = [
    ...cfg.incoming.map((s) => ({ ...s, dir: "收信" })),
    ...cfg.outgoing.map((s) => ({ ...s, dir: "发信" })),
  ];
  return (
    <div className="flex flex-col gap-5">
      <div>
        <p className="text-[15px] text-label-2">
          大多数邮件 App 输入邮箱地址和密码后会自动找到下面的设置。如果需要手动填写：
        </p>
        <ul className="mt-3 divide-y divide-separator overflow-hidden rounded-[14px] border border-separator bg-surface">
          <li className="flex flex-wrap items-center justify-between gap-2 p-3">
            <span className="text-[13px] text-label-2">用户名</span>
            <span className="flex items-center gap-2">
              <span className="font-mono text-[15px] break-all">{cfg.username}</span>
              <CopyButton text={cfg.username} />
            </span>
          </li>
          {servers.map((s, i) => (
            <li key={i} className="flex flex-wrap items-center justify-between gap-2 p-3">
              <span className="text-[13px] text-label-2">
                {s.dir}（{s.protocol}）
              </span>
              <span className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-[15px] break-all">{s.host}</span>
                <span className="rounded-[7px] bg-fill px-2 py-0.5 font-mono text-[12px]">
                  {s.port} · {s.security}
                </span>
              </span>
            </li>
          ))}
        </ul>
        {new Set(servers.map((s) => s.host)).size === 1 && (
          <p className="mt-2 text-[13px] text-label-2">
            收信和发信用的是同一个服务器名 {servers[0]?.host}，这是正常的，不需要另外的 imap. 或 smtp. 地址。
          </p>
        )}
        <p className="mt-1 text-[13px] text-label-2">
          {cfg.needs_app_password
            ? "你开启了两步验证，邮件 App 里不能用登录密码，请在“我的账户”里生成应用专用密码。"
            : "密码就是你登录这个后台的密码。"}
        </p>
      </div>
      <PhoneProfile />
      <TestMail />
    </div>
  );
}

/** iPhone/Mac profile: scan a short-lived QR code on the phone, or download on this computer. */
function PhoneProfile() {
  const [link, setLink] = useState<{ url: string; qr: string; expires_at: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const show = async () => {
    setErr("");
    setBusy(true);
    try {
      setLink(await post("/api/account/mobileconfig/link", {}));
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  };
  const until = link ? new Date(link.expires_at * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
  return (
    <div className="flex flex-col gap-3">
      <p className="text-[15px] font-medium">iPhone、iPad、Mac 一键配置</p>
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="glass" icon={<QrCode size={16} />} loading={busy} onClick={show}>
          {link ? "重新生成二维码" : "用 iPhone 扫码安装"}
        </Button>
        <a
          href="/api/account/mobileconfig"
          download
          className="glass-tinted inline-flex h-10 items-center gap-2 rounded-[12px] px-4 text-[15px] font-medium text-label"
        >
          <Download size={16} aria-hidden />
          在这台 Mac 上下载描述文件
        </a>
      </div>
      {link && (
        <div className="flex flex-wrap items-center gap-4 rounded-[14px] border border-separator bg-surface p-4">
          <img src={link.qr} alt="安装描述文件的二维码" className="h-44 w-44 rounded-[12px] bg-white p-2" />
          <ol className="flex min-w-56 flex-1 list-decimal flex-col gap-1 pl-5 text-[15px]">
            <li>用 iPhone 相机扫这个二维码，在 Safari 里打开。</li>
            <li>点“允许”下载，然后打开“设置”，点顶部的“已下载描述文件”安装。</li>
            <li>安装时会问邮箱密码（开了两步验证就填应用专用密码），填好后打开“邮件”就能收发了。</li>
            <li className="list-none text-[13px] text-label-2">二维码 {until} 前有效，只能给你自己的邮箱用。重复安装不会多出一个账户。</li>
          </ol>
        </div>
      )}
      <ErrorText>{err}</ErrorText>
      <p className="text-[13px] text-label-2">安卓手机和其他邮件 App：添加账户时选“其他”或“IMAP”，按上面的设置填写。</p>
    </div>
  );
}

function TestMail() {
  const toast = useToast();
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={async (e) => {
        e.preventDefault();
        setErr("");
        setBusy(true);
        try {
          await post("/api/account/test-mail", { to });
          toast("测试邮件已发出，去对方邮箱看看是否收到");
        } catch (e: any) {
          setErr(e.message);
        } finally {
          setBusy(false);
        }
      }}
    >
      <p className="text-[15px] font-medium">发一封测试邮件</p>
      <p className="text-[13px] text-label-2">
        发到你在 Gmail、QQ 邮箱或 Outlook 的地址，看看会不会进垃圾箱。想要详细评分，可以发到 mail-tester.com 给出的地址。
      </p>
      <div className="flex flex-wrap items-end gap-2">
        <TextField className="min-w-60 flex-1" type="email" placeholder="someone@gmail.com" aria-label="收件地址" value={to} onChange={(e) => setTo(e.target.value)} required />
        <Button type="submit" icon={<Send size={16} />} loading={busy}>
          发送
        </Button>
      </div>
      <ErrorText>{err}</ErrorText>
    </form>
  );
}
