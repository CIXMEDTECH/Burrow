// JSON shapes returned by the Go API (internal/web).

export type CheckStatus = "ok" | "fail" | "warn" | "info";

export type EnvCheck = {
  id: string;
  title: string;
  status: CheckStatus;
  value?: string;
  hint?: string;
};

export type DnsRecord = {
  type: string;
  name: string;
  fqdn: string;
  value: string;
  priority?: number;
  purpose: string;
  required: boolean;
  manual?: boolean;
  status: "ok" | "missing" | "wrong" | "warn" | "unchecked";
  found?: string[];
  hint?: string;
  proxied?: boolean;
  proxy?: boolean;
};

export type ProxyMode = "direct" | "cloudflare" | "proxy";

export type DnsResponse = {
  records: DnsRecord[];
  ok: number;
  problems: number;
  ready: boolean;
  domain?: string;
  cf_token_set?: boolean;
  results?: CfResult[];
};

export type CfResult = {
  type: string;
  name: string;
  action: "created" | "updated" | "unchanged" | "skipped" | "failed";
  detail?: string;
};

export type CertStatus = {
  host: string;
  state: "none" | "obtaining" | "ok" | "failed";
  error?: string;
  /** What to do about the error, in plain words. */
  hint?: string;
  not_after?: string;
  issuer?: string;
};

export type Domain = {
  id: number;
  name: string;
  active: boolean;
  catchall: string;
  mailboxes: number;
  aliases: number;
  created_at: number;
  primary: boolean;
  dkim_selector: string;
};

export type Mailbox = {
  id: number;
  address: string;
  domain_id: number;
  display_name: string;
  role: "admin" | "user";
  quota_bytes: number;
  used_bytes: number;
  active: boolean;
  totp_enabled: boolean;
  created_at: number;
  password?: string;
};

export type Alias = {
  id: number;
  address: string;
  domain_id: number;
  destinations: string[];
  active: boolean;
  created_at: number;
};

export type QueueItem = {
  id: number;
  mail_from: string;
  rcpt_to: string;
  size: number;
  status: "queued" | "sending" | "failed" | "sent";
  attempts: number;
  next_attempt_at: number;
  last_error: string;
  sender_mailbox_id: number;
  created_at: number;
  updated_at: number;
};

export type QueueCounts = { queued: number; sending: number; failed: number; sent: number };

export type LogEvent = {
  id: number;
  ts: number;
  level: "info" | "warn" | "error";
  category: string;
  message: string;
  detail: string;
};

export type Ban = { ip: string; until: string; reason: string; count: number };

export type ClientConfig = {
  address: string;
  username: string;
  needs_app_password: boolean;
  incoming: { protocol: string; host: string; port: number; security: string }[];
  outgoing: { protocol: string; host: string; port: number; security: string }[];
};

export type AppPassword = { id: number; name: string; created_at: number; last_used_at: number };

export type Overview = {
  domains: number;
  mailboxes: number;
  aliases: number;
  used_bytes: number;
  queue: QueueCounts;
  certs: CertStatus[] | null;
  warnings: number;
  errors: number;
  bans: number;
  recent: LogEvent[] | null;
  mail_host: string;
  web_host: string;
  version: string;
  uptime: number;
  /** Set when mail servers connect from a private address (Docker hides their real address). */
  hidden_clients: HiddenClients | null;
};

export type HiddenClients = { private: number; public: number; last_ip: string; gateway: boolean; since: number };

export type Settings = {
  primary_domain: string;
  mail_host: string;
  web_host: string;
  /** Comma-separated old mail hostnames (imap.x, smtp.x) still served with certificates. */
  mail_host_aliases: string;
  acme_ca: "production" | "staging";
  acme_email: string;
  cf_token: string;
  max_message_mb: number;
  default_quota_mb: number;
  ban_threshold: number;
  ban_minutes: number;
  ipv4: string;
  ipv6: string;
  outbound_ipv6: boolean;
  db_driver: string;
  proxy_mode: ProxyMode;
  trusted_proxies: string;
  /** Users see admin visits to their mailbox on their account page. */
  show_admin_access: boolean;
};

export type AuditAction = "enter" | "leave" | "read" | "send" | "draft" | "move" | "delete" | "folder" | "raw";

/** One thing an admin did inside someone else's mailbox. */
export type AuditEntry = {
  id: number;
  ts: number;
  actor_id: number;
  actor: string;
  target_id: number;
  target: string;
  visit: string;
  action: AuditAction;
  detail: string;
  ip: string;
};

export type SystemInfo = {
  version: string;
  go: string;
  uptime: number;
  db_driver: string;
  certs: CertStatus[] | null;
  env: EnvCheck[] | null;
  memory_mb: number;
  goroutines: number;
};
