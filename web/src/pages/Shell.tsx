import {
  Activity, AtSign, Globe, Inbox, LayoutGrid, LogOut, Mail, Menu, Send, Settings as SettingsIcon, ShieldCheck, UserRound, X,
} from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { NavLink, Navigate, Outlet, useLocation, useNavigate } from "react-router";
import { Button, Spinner, cn } from "@/components/glass";
import { post } from "@/lib/api";
import { MeContext, useLoadMe } from "@/lib/session";

const adminNav = [
  { to: "/", label: "概览", icon: LayoutGrid, end: true },
  { to: "/domains", label: "域名", icon: Globe },
  { to: "/mailboxes", label: "邮箱", icon: Inbox },
  { to: "/aliases", label: "别名与转发", icon: AtSign },
  { to: "/queue", label: "发信队列", icon: Send },
  { to: "/logs", label: "日志", icon: Activity },
  { to: "/security", label: "安全", icon: ShieldCheck },
  { to: "/settings", label: "设置", icon: SettingsIcon },
];

export function Logo() {
  return (
    <div className="flex items-center gap-2.5">
      <img src="/favicon.svg" alt="" className="h-8 w-8" />
      <span className="text-[17px] font-semibold tracking-tight">Burrow</span>
    </div>
  );
}

export function Shell() {
  const { me, reload } = useLoadMe();
  const [open, setOpen] = useState(false);
  const nav = useNavigate();
  const loc = useLocation();
  useEffect(() => setOpen(false), [loc.pathname]);

  if (!me) {
    return (
      <div className="grid h-full place-items-center">
        <Spinner size={24} />
      </div>
    );
  }
  // An admin inside someone else's mailbox only has the mail there.
  if (me.impersonation) {
    return <Navigate to="/mail" replace />;
  }
  // Regular users only have their mail and their account page here.
  if (!me.is_admin && loc.pathname !== "/account") {
    return <Navigate to="/mail" replace />;
  }
  const items = me.is_admin ? adminNav : [];

  const sidebar = (
    <nav aria-label="主导航" className="flex h-full flex-col gap-1 p-3">
      <div className="flex items-center justify-between px-2 pt-1 pb-4">
        <Logo />
        <Button className="lg:hidden" size="sm" variant="glass" iconOnly aria-label="关闭菜单" icon={<X size={16} />} onClick={() => setOpen(false)} />
      </div>
      <SideLink to="/mail" icon={<Mail size={18} aria-hidden />}>
        邮件
      </SideLink>
      {items.length > 0 && <p className="px-3 pt-3 pb-1 text-[12px] font-semibold text-label-2">管理</p>}
      {items.map((it) => (
        <SideLink key={it.to} to={it.to} end={it.end} icon={<it.icon size={18} aria-hidden />}>
          {it.label}
        </SideLink>
      ))}
      <div className="mt-auto flex flex-col gap-1 border-t border-separator pt-3">
        <SideLink to="/account" icon={<UserRound size={18} aria-hidden />}>
          <span className="flex min-w-0 flex-col leading-tight">
            <span>我的账户</span>
            <span className="truncate text-[12px] font-normal text-label-2">{me.address}</span>
          </span>
        </SideLink>
        <button
          type="button"
          onClick={async () => {
            await post("/api/auth/logout");
            nav("/login", { replace: true });
          }}
          className="flex h-10 items-center gap-3 rounded-[12px] px-3 text-[15px] text-label-2 hover:bg-black/[0.04] hover:text-label"
        >
          <LogOut size={18} aria-hidden />
          退出登录
        </button>
      </div>
    </nav>
  );

  return (
    <MeContext.Provider value={{ me, reload }}>
      <div className="flex h-full">
        <aside className="glass fixed inset-y-3 left-3 z-30 hidden w-[232px] rounded-[22px] lg:block">{sidebar}</aside>
        {open && (
          <div className="fixed inset-0 z-40 lg:hidden" onClick={() => setOpen(false)}>
            <div className="absolute inset-0 bg-black/15" />
            <aside className="glass animate-in absolute inset-y-3 left-3 w-[260px] rounded-[22px]" onClick={(e) => e.stopPropagation()}>
              {sidebar}
            </aside>
          </div>
        )}
        <div className="flex min-w-0 flex-1 flex-col lg:pl-[256px]">
          <div className="glass sticky top-0 z-20 flex h-14 items-center gap-3 rounded-none border-x-0 border-t-0 px-4 lg:hidden">
            <Button size="md" variant="glass" iconOnly aria-label="打开菜单" icon={<Menu size={18} />} onClick={() => setOpen(true)} />
            <Logo />
          </div>
          <main className="mx-auto w-full max-w-[1120px] px-4 py-6 lg:px-8 lg:py-8">
            <Outlet />
          </main>
        </div>
      </div>
    </MeContext.Provider>
  );
}

function SideLink({ to, end, icon, children }: { to: string; end?: boolean; icon: ReactNode; children: ReactNode }) {
  return (
    <NavLink
      to={to}
      end={end}
      className={({ isActive }) =>
        cn(
          "flex min-h-10 items-center gap-3 rounded-[12px] px-3 py-1.5 text-[15px] font-medium transition-colors",
          isActive ? "bg-white/85 text-label shadow-[0_1px_3px_rgb(0_0_0/0.08)]" : "text-label-2 hover:bg-black/[0.04] hover:text-label",
        )
      }
    >
      {icon}
      {children}
    </NavLink>
  );
}

/** Page title row. */
export function PageHeader({ title, subtitle, actions }: { title: string; subtitle?: ReactNode; actions?: ReactNode }) {
  return (
    <header className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1 className="text-[22px] leading-tight font-semibold tracking-tight lg:text-[28px]">{title}</h1>
        {subtitle && <p className="mt-1 text-[15px] text-label-2">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </header>
  );
}
