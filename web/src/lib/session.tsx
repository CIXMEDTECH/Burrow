import { createContext, useContext } from "react";

export type Me = {
  id: number;
  address: string;
  display_name: string;
  role: "admin" | "user";
  is_admin: boolean;
  totp_enabled: boolean;
  quota_bytes: number;
  used_bytes: number;
};

export const MeContext = createContext<{ me: Me; reload: () => void } | null>(null);

export function useMe() {
  const ctx = useContext(MeContext);
  if (!ctx) throw new Error("useMe outside MeContext");
  return ctx;
}
