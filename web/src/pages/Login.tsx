import { useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { Button, ErrorText, TextField } from "@/components/glass";
import { get, post } from "@/lib/api";
import { Logo } from "./Shell";

export function Login() {
  const nav = useNavigate();
  const loc = useLocation();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [ticket, setTicket] = useState("");
  const [code, setCode] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const from = (loc.state as any)?.from ?? "/mail";

  // Already signed in, or an admin's visit to another mailbox just ran out
  // and the admin's own session came back: no need to log in.
  useEffect(() => {
    get("/api/me")
      .then(() => nav(from, { replace: true }))
      .catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setErr("");
    setBusy(true);
    try {
      if (!ticket) {
        const r = await post<{ ok?: boolean; totp_required?: boolean; ticket?: string }>("/api/auth/login", { email, password });
        if (r.totp_required && r.ticket) {
          setTicket(r.ticket);
          return;
        }
      } else {
        await post("/api/auth/totp", { ticket, code });
      }
      nav(from, { replace: true });
    } catch (e: any) {
      setErr(e.message);
      if (ticket && /过期/.test(e.message)) setTicket("");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="grid min-h-full place-items-center px-4 py-10">
      <form onSubmit={submit} className="glass animate-in flex w-full max-w-sm flex-col gap-4 rounded-[26px] p-6">
        <Logo />
        <div>
          <h1 className="text-[22px] font-semibold">{ticket ? "两步验证" : "登录"}</h1>
          <p className="text-[15px] text-label-2">{ticket ? "打开验证器 App，输入 6 位验证码。" : "用你的邮箱地址和密码登录。"}</p>
        </div>
        {!ticket ? (
          <>
            <TextField label="邮箱地址" type="email" autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} required inputSize="lg" />
            <TextField label="密码" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required inputSize="lg" />
          </>
        ) : (
          <TextField
            label="验证码"
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9]{6}"
            maxLength={6}
            value={code}
            onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
            required
            inputSize="lg"
            autoFocus
          />
        )}
        <ErrorText>{err}</ErrorText>
        <Button type="submit" variant="primary" size="lg" loading={busy}>
          {ticket ? "验证" : "登录"}
        </Button>
        {ticket && (
          <Button type="button" variant="plain" size="sm" onClick={() => setTicket("")}>
            返回
          </Button>
        )}
      </form>
    </div>
  );
}
