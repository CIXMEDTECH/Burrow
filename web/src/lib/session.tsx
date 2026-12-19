import { createContext, useCallback, useContext, useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { ApiError, get } from "@/lib/api";

export type Me = {
  id: number;
  address: string;
  display_name: string;
  role: "admin" | "user";
  is_admin: boolean;
  totp_enabled: boolean;
  quota_bytes: number;
  used_bytes: number;
  active: boolean;
  /** Set while an admin is inside this mailbox from the admin console. */
  impersonation: { actor: string; actor_name: string; expires_at: number } | null;
};

export const MeContext = createContext<{ me: Me; reload: () => void } | null>(null);

export function useMe() {
  const ctx = useContext(MeContext);
  if (!ctx) throw new Error("useMe outside MeContext");
  return ctx;
}

/** Loads the signed-in account; sends the browser to the login page if there is none. */
export function useLoadMe() {
  const [me, setMe] = useState<Me | null>(null);
  const nav = useNavigate();
  const loc = useLocation();
  const reload = useCallback(() => {
    get<Me>("/api/me")
      .then(setMe)
      .catch((e) => {
        if (e instanceof ApiError && e.status === 401) nav("/login", { replace: true, state: { from: loc.pathname + loc.search } });
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(reload, [reload]);
  return { me, reload };
}
