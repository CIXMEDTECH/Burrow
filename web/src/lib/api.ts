// Thin wrapper around fetch for Burrow's JSON API.

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

const SETUP_TOKEN_KEY = "burrow.setupToken";

export function setupToken(): string {
  return sessionStorage.getItem(SETUP_TOKEN_KEY) ?? "";
}
export function setSetupToken(t: string) {
  sessionStorage.setItem(SETUP_TOKEN_KEY, t);
}

export async function api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { "X-Burrow-Request": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const tok = setupToken();
  if (tok && path.startsWith("/api/setup")) headers["X-Setup-Token"] = tok;
  let resp: Response;
  try {
    resp = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: "same-origin",
    });
  } catch {
    throw new ApiError(0, "连不上服务器，请检查网络");
  }
  const text = await resp.text();
  let data: any = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = null;
  }
  if (!resp.ok) {
    throw new ApiError(resp.status, data?.error ?? `服务器返回 ${resp.status}`);
  }
  return data as T;
}

export const get = <T = any>(p: string) => api<T>("GET", p);
export const post = <T = any>(p: string, b: unknown = {}) => api<T>("POST", p, b);
export const put = <T = any>(p: string, b: unknown) => api<T>("PUT", p, b);
export const patch = <T = any>(p: string, b: unknown) => api<T>("PATCH", p, b);
export const del = <T = any>(p: string) => api<T>("DELETE", p);
