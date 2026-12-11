import {
  Archive, ArrowLeft, Download, Ellipsis, File as FileIcon, Flag, FolderInput, Forward, ImageOff, Mail, MailOpen, OctagonAlert, PencilLine, Reply, ReplyAll, Trash2,
} from "lucide-react";
import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import { Button, Dialog, ErrorText, Spinner, cn } from "@/components/glass";
import { get } from "@/lib/api";
import { bytes } from "@/lib/format";
import { folderLabel, fullDate, qs, shortName, type Addr, type Folder, type Message } from "@/lib/mail";

export type ReaderAction =
  | "reply"
  | "replyAll"
  | "forward"
  | "edit"
  | "delete"
  | "archive"
  | "junk"
  | "notJunk"
  | "toggleSeen"
  | "flag"
  | "unflag";

const REMOTE_KEY = "burrow.mail.remoteImages";

/** Shows one message. */
export function Reader({ folder, uid, folders, mine, onBack, onAction, onMove, onLoaded }: {
  folder: Folder | undefined;
  uid: number;
  folders: Folder[];
  mine: string[];
  onBack: () => void;
  onAction: (a: ReaderAction, m: Message) => void;
  onMove: (to: string, m: Message) => void;
  onLoaded: (m: Message) => void;
}) {
  const [msg, setMsg] = useState<Message | null>(null);
  const [err, setErr] = useState("");
  const [remote, setRemote] = useState(false);
  const [moving, setMoving] = useState(false);
  const folderName = folder?.name ?? "INBOX";

  useEffect(() => {
    let live = true;
    setMsg(null);
    setErr("");
    setRemote(false);
    get<Message>(`/api/mail/message?${qs({ folder: folderName, uid })}`)
      .then((m) => {
        if (!live) return;
        setMsg(m);
        onLoaded(m);
        if (m.from && localStorage.getItem(REMOTE_KEY + ":" + m.from.address) === "1") setRemote(true);
      })
      .catch((e) => live && setErr(e.message));
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [folderName, uid]);

  const role = folder?.role ?? "";
  const back = (
    <Button className="md:hidden" size="md" variant="glass" iconOnly aria-label="返回列表" icon={<ArrowLeft size={18} />} onClick={onBack} />
  );

  if (err) {
    return (
      <div className="flex flex-1 flex-col gap-3 p-4">
        {back}
        <ErrorText>{err}</ErrorText>
      </div>
    );
  }
  if (!msg) {
    return (
      <div className="grid flex-1 place-items-center">
        <Spinner size={22} />
      </div>
    );
  }

  const files = msg.attachments.filter((a) => !a.inline);
  const moveTargets = folders.filter((f) => f.name !== msg.folder && f.role !== "drafts");
  const act = (a: ReaderAction) => () => onAction(a, msg);

  const junk = role === "junk";
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Toolbar: the functional layer. */}
      <div className="glass-tinted m-2 mb-0 flex items-center gap-1 rounded-[14px] p-1.5 sm:gap-2" role="toolbar" aria-label="邮件操作">
        {back}
        {role === "drafts" ? (
          <Button size="sm" variant="primary" icon={<PencilLine size={15} />} onClick={act("edit")}>
            继续编辑
          </Button>
        ) : (
          <>
            <Tool label="回复" icon={<Reply size={16} />} onClick={act("reply")} text />
            <Tool label="全部回复" icon={<ReplyAll size={16} />} onClick={act("replyAll")} />
            <Tool label="转发" icon={<Forward size={16} />} onClick={act("forward")} />
          </>
        )}
        <span className="mx-0.5 h-5 w-px bg-separator max-sm:hidden" aria-hidden />
        {role !== "archive" && role !== "drafts" && role !== "trash" && <Tool label="归档" icon={<Archive size={16} />} onClick={act("archive")} />}
        <Tool label={role === "trash" ? "彻底删除" : "删除"} icon={<Trash2 size={16} />} onClick={act("delete")} />
        <span className="ml-auto flex items-center gap-1">
          <Tool label={msg.seen ? "标为未读" : "标为已读"} icon={msg.seen ? <MailOpen size={16} /> : <Mail size={16} />} onClick={act("toggleSeen")} />
          <Tool
            label={msg.flagged ? "取消旗标" : "加旗标"}
            icon={<Flag size={16} className={msg.flagged ? "fill-warning text-warning" : ""} />}
            onClick={act(msg.flagged ? "unflag" : "flag")}
          />
          <More
            items={[
              ...(role === "drafts" || role === "sent"
                ? []
                : [{ label: junk ? "不是垃圾邮件" : "标为垃圾邮件", icon: junk ? <Mail size={16} /> : <OctagonAlert size={16} />, onClick: act(junk ? "notJunk" : "junk") }]),
              { label: "移动到…", icon: <FolderInput size={16} />, onClick: () => setMoving(true) },
              { label: "下载原始邮件（.eml）", icon: <Download size={16} />, href: `/api/mail/message/raw?${qs({ folder: msg.folder, uid: msg.uid })}` },
            ]}
          />
        </span>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <header className="flex flex-col gap-3 px-5 pt-4 pb-3">
          <h2 className="text-[22px] leading-snug font-semibold tracking-tight break-words">{msg.subject || "（无主题）"}</h2>
          <div className="flex items-start gap-3">
            <Avatar a={msg.from} />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3">
                <p className="min-w-0 text-[15px] font-semibold break-all">
                  {shortName(msg.from)}
                  {msg.from?.name && msg.from.address && <span className="ml-1.5 text-[13px] font-normal text-label-2">{msg.from.address}</span>}
                </p>
                <time className="tabular text-[13px] text-label-2">{fullDate(msg.date)}</time>
              </div>
              <Recipients m={msg} mine={mine} />
            </div>
          </div>
          {msg.has_html && msg.remote_content && !remote && (
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-[12px] bg-fill px-3 py-2 text-[13px] text-label-2">
              <ImageOff size={16} aria-hidden className="shrink-0" />
              <span className="min-w-[180px] flex-1">已阻止远程图片，发件人不会知道你读了这封信。</span>
              <span className="flex flex-wrap gap-1">
                <Button size="sm" variant="plain" onClick={() => setRemote(true)}>
                  显示图片
                </Button>
                {msg.from && (
                  <Button
                    size="sm"
                    variant="plain"
                    onClick={() => {
                      localStorage.setItem(REMOTE_KEY + ":" + msg.from!.address, "1");
                      setRemote(true);
                    }}
                  >
                    总是显示此发件人的
                  </Button>
                )}
              </span>
            </div>
          )}
          {files.length > 0 && (
            <ul className="flex flex-wrap gap-2" aria-label="附件">
              {files.map((a) => (
                <li key={a.part} className="max-w-full">
                  <a
                    href={`/api/mail/message/part?${qs({ folder: msg.folder, uid: msg.uid, part: a.part })}`}
                    download={a.filename}
                    className="flex h-10 max-w-[280px] items-center gap-2 rounded-[12px] border border-separator bg-surface px-3 text-[13px] hover:bg-fill"
                    title={`下载 ${a.filename}`}
                  >
                    <FileIcon size={16} className="shrink-0 text-label-2" aria-hidden />
                    <span className="truncate font-medium">{a.filename}</span>
                    <span className="shrink-0 text-label-2">{bytes(a.size)}</span>
                  </a>
                </li>
              ))}
            </ul>
          )}
        </header>
        <div className="mx-5 border-t border-separator" />
        {msg.has_html ? (
          <HtmlBody key={`${msg.folder}/${msg.uid}/${remote}`} src={`/api/mail/message/html?${qs({ folder: msg.folder, uid: msg.uid, remote: remote ? 1 : undefined })}`} />
        ) : (
          <div className="px-5 py-4">
            <PlainText text={msg.text} />
          </div>
        )}
      </div>

      <Dialog open={moving} onClose={() => setMoving(false)} title="移动到">
        <ul className="flex flex-col gap-1">
          {moveTargets.map((f) => (
            <li key={f.name}>
              <button
                type="button"
                className="flex h-11 w-full items-center gap-3 rounded-[12px] px-3 text-left text-[15px] hover:bg-black/[0.05]"
                onClick={() => {
                  setMoving(false);
                  onMove(f.name, msg);
                }}
              >
                <FolderInput size={16} className="text-label-2" aria-hidden />
                {f.role ? folderLabel(f) : f.name}
              </button>
            </li>
          ))}
        </ul>
      </Dialog>
    </div>
  );
}

/**
 * The HTML body in a sandboxed frame: no scripts, no forms, no plugins
 * (see handleMailHTML). The frame shares our origin only so that its
 * height can follow the content and the whole message scrolls as one.
 */
function HtmlBody({ src }: { src: string }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const ro = useRef<ResizeObserver | null>(null);
  const [h, setH] = useState(320);
  useEffect(() => () => ro.current?.disconnect(), []);
  const measure = () => {
    const doc = ref.current?.contentDocument;
    if (doc?.documentElement) setH(Math.max(120, doc.documentElement.scrollHeight));
  };
  return (
    <iframe
      ref={ref}
      title="邮件正文"
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
      referrerPolicy="no-referrer"
      className="block w-full border-0 bg-white"
      style={{ height: h }}
      src={src}
      onLoad={() => {
        measure();
        const body = ref.current?.contentDocument?.body;
        if (body && "ResizeObserver" in window) {
          ro.current?.disconnect();
          ro.current = new ResizeObserver(measure);
          ro.current.observe(body);
        }
      }}
    />
  );
}

function More({ items }: { items: { label: string; icon: ReactNode; onClick?: () => void; href?: string }[] }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="relative">
      <Tool label="更多" icon={<Ellipsis size={16} />} onClick={() => setOpen((o) => !o)} />
      {open && (
        <>
          <div className="fixed inset-0 z-10" onClick={() => setOpen(false)} />
          <div role="menu" className="glass animate-in absolute top-10 right-0 z-20 flex w-56 flex-col rounded-[14px] !bg-[rgb(250_250_252/0.96)] p-1">
            {items.map((it) =>
              it.href ? (
                <a key={it.label} role="menuitem" href={it.href} download onClick={() => setOpen(false)} className="flex h-10 items-center gap-3 rounded-[10px] px-3 text-[15px] hover:bg-black/[0.05]">
                  {it.icon}
                  {it.label}
                </a>
              ) : (
                <button
                  key={it.label}
                  role="menuitem"
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    it.onClick?.();
                  }}
                  className="flex h-10 items-center gap-3 rounded-[10px] px-3 text-left text-[15px] hover:bg-black/[0.05]"
                >
                  {it.icon}
                  {it.label}
                </button>
              ),
            )}
          </div>
        </>
      )}
    </div>
  );
}

function Tool({ label, icon, onClick, text }: { label: string; icon: ReactNode; onClick: () => void; text?: boolean }) {
  return (
    <Button size="sm" variant="plain" className="!text-label hover:!bg-black/[0.05]" iconOnly={!text} aria-label={label} title={label} icon={icon} onClick={onClick}>
      {text && <span className="hidden lg:inline">{label}</span>}
    </Button>
  );
}

export function Avatar({ a, size = 36 }: { a: Addr | null | undefined; size?: number }) {
  const s = (a?.name || a?.address || "?").trim();
  const ch = [...s][0]?.toUpperCase() ?? "?";
  // A stable hue per address keeps senders recognisable without adding colour noise.
  let h = 0;
  for (const c of a?.address ?? s) h = (h * 31 + c.charCodeAt(0)) % 360;
  return (
    <span
      aria-hidden
      className="grid shrink-0 place-items-center rounded-full font-semibold text-white"
      style={{ width: size, height: size, fontSize: size * 0.42, background: `hsl(${h} 45% 52%)` }}
    >
      {ch}
    </span>
  );
}

function Recipients({ m, mine }: { m: Message; mine: string[] }) {
  const [open, setOpen] = useState(false);
  const me = new Set(mine.map((a) => a.toLowerCase()));
  const name = (a: Addr) => (me.has(a.address.toLowerCase()) ? "我" : shortName(a));
  const rows: [string, Addr[]][] = [
    ["收件人", m.to],
    ["抄送", m.cc],
    ["密送", m.bcc],
  ];
  const all = [...m.to, ...m.cc];
  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className="mt-0.5 max-w-full truncate text-left text-[13px] text-label-2 hover:text-label">
        发给 {all.length ? all.map(name).join("、") : "（未写收件人）"}
        {m.bcc.length > 0 && `，密送 ${m.bcc.length} 人`}
        <span className="ml-1 text-accent-strong">详情</span>
      </button>
    );
  }
  return (
    <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-[13px]">
      {rows
        .filter(([, l]) => l.length)
        .map(([k, l]) => (
          <Fragment key={k}>
            <dt className="text-label-2">{k}</dt>
            <dd className="min-w-0 break-all">{l.map((a) => (a.name ? `${a.name} <${a.address}>` : a.address)).join("，")}</dd>
          </Fragment>
        ))}
      {m.reply_to.length > 0 && (
        <>
          <dt className="text-label-2">回复到</dt>
          <dd className="min-w-0 break-all">{m.reply_to.map((a) => a.address).join("，")}</dd>
        </>
      )}
      <dt className="text-label-2">大小</dt>
      <dd>{bytes(m.size)}</dd>
    </dl>
  );
}

const URL_RE = /(https?:\/\/[^\s<>"'）)】]+)/g;

/** Plain-text body with links and quoted lines set off. */
export function PlainText({ text }: { text: string }) {
  if (!text.trim()) return <p className="text-[15px] text-label-2">（没有正文）</p>;
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  return (
    <div className="text-[15px] leading-relaxed break-words whitespace-pre-wrap">
      {lines.map((line, i) => {
        const quoted = line.startsWith(">");
        return (
          <div key={i} className={cn(quoted && "border-l-2 border-separator pl-3 text-label-2")}>
            {line === "" ? " " : linkify(quoted ? line.replace(/^>+ ?/, "") : line)}
          </div>
        );
      })}
    </div>
  );
}

function linkify(s: string): ReactNode[] {
  const out: ReactNode[] = [];
  let last = 0;
  for (const m of s.matchAll(URL_RE)) {
    const i = m.index ?? 0;
    if (i > last) out.push(s.slice(last, i));
    out.push(
      <a key={i} href={m[0]} target="_blank" rel="noopener noreferrer" className="text-accent-strong underline underline-offset-2">
        {m[0]}
      </a>,
    );
    last = i + m[0].length;
  }
  if (last < s.length) out.push(s.slice(last));
  return out;
}
