import { useEffect, useState } from "react";
import { BrowserRouter, Navigate, Route, Routes, useLocation, useNavigate } from "react-router";
import { Spinner, ToastProvider } from "@/components/glass";
import { get } from "@/lib/api";
import { Shell } from "@/pages/Shell";
import { Login } from "@/pages/Login";
import { Setup } from "@/pages/setup/Setup";
import { Overview } from "@/pages/admin/Overview";
import { Domains } from "@/pages/admin/Domains";
import { DomainDetail } from "@/pages/admin/DomainDetail";
import { Mailboxes } from "@/pages/admin/Mailboxes";
import { Aliases } from "@/pages/admin/Aliases";
import { Queue } from "@/pages/admin/Queue";
import { Logs } from "@/pages/admin/Logs";
import { Security } from "@/pages/admin/Security";
import { Settings } from "@/pages/admin/Settings";
import { Account } from "@/pages/Account";

export type ServerStatus = {
  setup_done: boolean;
  web_host: string;
  mail_host: string;
  https: boolean;
  web_cert: boolean;
  version: string;
};

function Boot() {
  const [status, setStatus] = useState<ServerStatus | null>(null);
  const nav = useNavigate();
  const loc = useLocation();
  useEffect(() => {
    get<ServerStatus>("/api/status").then((s) => {
      setStatus(s);
      if (!s.setup_done && !loc.pathname.startsWith("/setup")) nav("/setup" + loc.search, { replace: true });
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  if (!status) {
    return (
      <div className="grid h-full place-items-center">
        <Spinner size={24} />
      </div>
    );
  }
  return (
    <Routes>
      <Route path="/setup" element={<Setup status={status} />} />
      <Route path="/login" element={<Login />} />
      <Route element={<Shell />}>
        <Route index element={<Overview />} />
        <Route path="domains" element={<Domains />} />
        <Route path="domains/:id" element={<DomainDetail />} />
        <Route path="mailboxes" element={<Mailboxes />} />
        <Route path="aliases" element={<Aliases />} />
        <Route path="queue" element={<Queue />} />
        <Route path="logs" element={<Logs />} />
        <Route path="security" element={<Security />} />
        <Route path="settings" element={<Settings />} />
        <Route path="account" element={<Account />} />
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}

export function App() {
  return (
    <ToastProvider>
      <BrowserRouter>
        <Boot />
      </BrowserRouter>
    </ToastProvider>
  );
}
