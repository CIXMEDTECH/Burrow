// Webmail API shapes (internal/web/mail.go) and helpers.

import { ApiError, api } from "@/lib/api";

export type Role = "inbox" | "drafts" | "sent" | "archive" | "junk" | "trash" | "";

export type Folder = {
  name: string;
  role: Role;
  total: number;
  unread: number;
  uid_next: number;
};

export type FolderList = { folders: Folder[]; used_bytes: number; quota_bytes: number };

export type Addr = { name: string; address: string };

export type Summary = {
  uid: number;
  from: Addr | null;
  to: Addr[];
  subject: string;
  date: number;
  received: number;
  size: number;
  seen: boolean;
  flagged: boolean;
  answered: boolean;
  forwarded: boolean;
  draft: boolean;
  attachments: boolean;
  snippet: string;
};

export type MessageList = { folder: string; total: number; messages: Summary[] };

export type Attachment = {
  part: string;
  filename: string;
  content_type: string;
  size: number;
  content_id?: string;
  inline: boolean;
};

export type Message = {
  folder: string;
  uid: number;
  received: number;
  size: number;
  seen: boolean;
  flagged: boolean;
  answered: boolean;
  forwarded: boolean;
  draft: boolean;
  from: Addr | null;
  to: Addr[];
  cc: Addr[];
  bcc: Addr[];
  reply_to: Addr[];
  subject: string;
  date: number;
  message_id: string;
  in_reply_to: string[];
  references: string[];
  text: string;
  text_from_html: boolean;
  has_html: boolean;
  remote_content: boolean;
  attachments: Attachment[];
  /** How a draft was written ("" for mail from elsewhere). */
  compose_format: ComposeFormat | "";
};

export type ComposeFormat = "markdown" | "plain";

/** The user's own settings for writing mail. */
export type MailPrefs = { signature: string; format: ComposeFormat };

/** An attachment of a message being written: a fresh upload or a part of a stored message. */
export type ComposeAttachment = {
  key: string;
  filename: string;
  size: number;
  upload?: string;
  folder?: string;
  uid?: number;
  part?: string;
  uploading?: boolean;
};

export type MsgRef = { folder: string; uid: number };

export type ComposeInit = {
  mode: "new" | "reply" | "replyAll" | "forward" | "draft";
  format: ComposeFormat;
  from?: string;
  to: string;
  cc: string;
  bcc: string;
  subject: string;
  text: string;
  attachments: ComposeAttachment[];
  replyTo?: MsgRef;
  forward?: MsgRef;
  inReplyTo?: string[];
  references?: string[];
  draftUID?: number;
};

export const roleLabel: Record<Exclude<Role, "">, string> = {
  inbox: "收件箱",
  drafts: "草稿",
  sent: "已发送",
  archive: "归档",
  junk: "垃圾邮件",
  trash: "已删除",
};

export function folderLabel(f: Pick<Folder, "name" | "role">): string {
  if (f.role) return roleLabel[f.role];
  const i = f.name.lastIndexOf("/");
  return i >= 0 ? f.name.slice(i + 1) : f.name;
}

export function folderDepth(name: string): number {
  return name.split("/").length - 1;
}

export const qs = (o: Record<string, string | number | undefined>) =>
  Object.entries(o)
    .filter(([, v]) => v !== undefined && v !== "")
    .map(([k, v]) => `${k}=${encodeURIComponent(String(v))}`)
    .join("&");

export function fmtAddr(a: Addr): string {
  if (!a.address) return a.name;
  if (!a.name) return a.address;
  const name = /[",<>@;:]/.test(a.name) ? `"${a.name.replace(/"/g, "")}"` : a.name;
  return `${name} <${a.address}>`;
}

export function fmtAddrs(list: Addr[]): string {
  return list.map(fmtAddr).join(", ");
}

export function shortName(a: Addr | null | undefined): string {
  if (!a) return "（无发件人）";
  return a.name || a.address || "（无发件人）";
}

/** List dates: time today, 昨天, month/day this year, full date before. */
export function listDate(ts: number): string {
  if (!ts) return "";
  const d = new Date(ts * 1000);
  const now = new Date();
  if (d.toDateString() === now.toDateString()) {
    return d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
  }
  const y = new Date(now);
  y.setDate(now.getDate() - 1);
  if (d.toDateString() === y.toDateString()) return "昨天";
  if (d.getFullYear() === now.getFullYear()) return `${d.getMonth() + 1}月${d.getDate()}日`;
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()}`;
}

export function fullDate(ts: number): string {
  if (!ts) return "";
  const d = new Date(ts * 1000);
  const hm = d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
  return `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日 ${hm}`;
}

/** Uploads one attachment. */
export async function uploadFile(file: File): Promise<{ id: string; filename: string; size: number }> {
  const fd = new FormData();
  fd.append("file", file, file.name);
  let resp: Response;
  try {
    resp = await fetch("/api/mail/uploads", { method: "POST", body: fd, headers: { "X-Burrow-Request": "1" }, credentials: "same-origin" });
  } catch {
    throw new ApiError(0, "连不上服务器，请检查网络");
  }
  const data = await resp.json().catch(() => null);
  if (!resp.ok) throw new ApiError(resp.status, data?.error ?? `上传失败（${resp.status}）`);
  return data;
}

export const mailApi = {
  flags: (folder: string, uids: number[], add: string[], remove: string[] = []) => api("POST", "/api/mail/messages/flags", { folder, uids, add, remove }),
  move: (folder: string, uids: number[], to: string) => api("POST", "/api/mail/messages/move", { folder, uids, to }),
  remove: (folder: string, uids: number[]) => api<{ permanent: boolean }>("POST", "/api/mail/messages/delete", { folder, uids }),
};

const RE = /^\s*(re|回复|答复)\s*[:：]\s*/i;
const FWD = /^\s*(fwd?|转发)\s*[:：]\s*/i;

export function replySubject(s: string): string {
  return RE.test(s) ? s : `Re: ${s}`;
}
export function forwardSubject(s: string): string {
  return FWD.test(s) ? s : `Fwd: ${s}`;
}

function quote(text: string): string {
  const t = text.length > 60000 ? text.slice(0, 60000) + "\n…" : text;
  return t
    .replace(/\r\n/g, "\n")
    .replace(/\n+$/, "")
    .split("\n")
    .map((l) => (l.startsWith(">") ? ">" + l : "> " + l))
    .join("\n");
}

const lower = (s: string) => s.toLowerCase();

/** The signature block, after the standard "-- " separator line. */
export function signatureBlock(sig: string): string {
  return sig.trim() ? `-- \n${sig.trim()}` : "";
}

/** A new, empty message with the user's signature. */
export function newCompose(prefs: MailPrefs): ComposeInit {
  const sig = signatureBlock(prefs.signature);
  return { mode: "new", format: prefs.format, to: "", cc: "", bcc: "", subject: "", text: sig ? `\n\n${sig}` : "", attachments: [] };
}

/** Builds the compose form for a reply, reply-all, forward or an opened draft. */
export function composeFrom(mode: ComposeInit["mode"], m: Message, mine: string[], prefs: MailPrefs): ComposeInit {
  const sig = signatureBlock(prefs.signature);
  const withSig = (rest: string) => (sig ? `\n\n${sig}\n\n${rest}` : `\n\n${rest}`);
  const me = new Set(mine.map(lower));
  const ref = { folder: m.folder, uid: m.uid };
  // Answer from the address the message was sent to, if it is one of ours.
  const to = [...m.to, ...m.cc].find((a) => me.has(lower(a.address)))?.address;
  if (mode === "draft") {
    return {
      mode,
      format: m.compose_format || "plain",
      from: m.from?.address,
      to: fmtAddrs(m.to),
      cc: fmtAddrs(m.cc),
      bcc: fmtAddrs(m.bcc),
      subject: m.subject,
      text: m.text,
      attachments: m.attachments.filter((a) => !a.inline).map((a) => ({ key: `${m.uid}-${a.part}`, filename: a.filename, size: a.size, folder: m.folder, uid: m.uid, part: a.part })),
      inReplyTo: m.in_reply_to,
      references: m.references,
      draftUID: m.uid,
    };
  }
  if (mode === "forward") {
    const head = [
      "---------- 转发的邮件 ----------",
      `发件人：${m.from ? fmtAddr(m.from) : ""}`,
      `日期：${fullDate(m.date)}`,
      `主题：${m.subject}`,
      `收件人：${fmtAddrs(m.to)}`,
      ...(m.cc.length ? [`抄送：${fmtAddrs(m.cc)}`] : []),
    ].join("\n");
    return {
      mode,
      format: prefs.format,
      from: to,
      to: "",
      cc: "",
      bcc: "",
      subject: forwardSubject(m.subject),
      text: withSig(`${head}\n\n${m.text}`),
      attachments: m.attachments.filter((a) => !a.inline).map((a) => ({ key: `${m.uid}-${a.part}`, filename: a.filename, size: a.size, folder: m.folder, uid: m.uid, part: a.part })),
      forward: ref,
    };
  }
  const fromMe = m.from && me.has(lower(m.from.address));
  let primary: Addr[] = fromMe ? m.to : m.reply_to.length ? m.reply_to : m.from ? [m.from] : [];
  let cc: Addr[] = [];
  if (mode === "replyAll") {
    const seen = new Set(primary.map((a) => lower(a.address)));
    const others = (list: Addr[]) =>
      list.filter((a) => {
        const k = lower(a.address);
        if (!k || me.has(k) || seen.has(k)) return false;
        seen.add(k);
        return true;
      });
    if (!fromMe) primary = [...primary, ...others(m.to)];
    cc = others(m.cc);
  }
  return {
    mode,
    format: prefs.format,
    from: to,
    to: fmtAddrs(primary),
    cc: fmtAddrs(cc),
    bcc: "",
    subject: replySubject(m.subject),
    text: withSig(`${fullDate(m.date)}，${m.from ? fmtAddr(m.from) : "对方"} 写道：\n${quote(m.text)}\n`),
    attachments: [],
    replyTo: ref,
  };
}
