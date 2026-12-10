import { Download, Send } from "lucide-react";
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
        <p className="mt-2 text-[13px] text-label-2">
          {cfg.needs_app_password
            ? "你开启了两步验证，邮件 App 里不能用登录密码，请在“我的账户”里生成应用专用密码。"
            : "密码就是你登录这个后台的密码。"}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <a
          href="/api/account/mobileconfig"
          download
          className="glass-tinted inline-flex h-10 items-center gap-2 rounded-[12px] px-4 text-[15px] font-medium text-label"
        >
          <Download size={16} aria-hidden />
          下载 iPhone / Mac 描述文件
        </a>
        <span className="text-[13px] text-label-2">在 iPhone 或 Mac 上打开它，按提示安装，邮箱就配置好了。</span>
      </div>
      <TestMail />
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
