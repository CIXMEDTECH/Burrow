import { File as FileIcon, Paperclip, Send, Trash2, X } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Button, Dialog, ErrorText, Spinner, useToast } from "@/components/glass";
import { del, post } from "@/lib/api";
import { bytes } from "@/lib/format";
import { fmtAddr, mailApi, uploadFile, type Addr, type ComposeAttachment, type ComposeInit } from "@/lib/mail";

const titles: Record<ComposeInit["mode"], string> = {
  new: "写邮件",
  reply: "回复",
  replyAll: "全部回复",
  forward: "转发",
  draft: "编辑草稿",
};

let seq = 0;

/** The message editor, a sheet over the mailbox. */
export function Compose({ init, identities, draftsFolder, onClose, onSent, onSaved }: {
  init: ComposeInit;
  identities: Addr[];
  draftsFolder: string;
  onClose: () => void;
  onSent: (warning: string) => void;
  onSaved: () => void;
}) {
  const toast = useToast();
  const [from, setFrom] = useState(init.from && identities.some((i) => i.address === init.from) ? init.from : identities[0]?.address ?? "");
  const [to, setTo] = useState(init.to);
  const [cc, setCc] = useState(init.cc);
  const [bcc, setBcc] = useState(init.bcc);
  const [showCc, setShowCc] = useState(!!(init.cc || init.bcc));
  const [subject, setSubject] = useState(init.subject);
  const [text, setText] = useState(init.text);
  const [atts, setAtts] = useState<ComposeAttachment[]>(init.attachments);
  const [draftUID, setDraftUID] = useState(init.draftUID ?? 0);
  const [busy, setBusy] = useState<"" | "send" | "draft" | "delete">("");
  const [err, setErr] = useState("");
  const [dirty, setDirty] = useState(false);
  const [ask, setAsk] = useState<"" | "close" | "subject">("");
  const toRef = useRef<HTMLInputElement>(null);
  const bodyRef = useRef<HTMLTextAreaElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    // Replies start above the quote; new mail starts with the recipient.
    const t = setTimeout(() => {
      if (init.mode === "reply" || init.mode === "replyAll") {
        bodyRef.current?.focus();
        bodyRef.current?.setSelectionRange(0, 0);
        bodyRef.current?.scrollTo(0, 0);
      } else if (!init.to) {
        toRef.current?.focus();
      } else {
        bodyRef.current?.focus();
      }
    }, 40);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const change = <T,>(set: (v: T) => void) => (v: T) => {
    set(v);
    setDirty(true);
  };

  const uploading = atts.some((a) => a.uploading);

  function payload() {
    return {
      from,
      to: [to],
      cc: [cc],
      bcc: [bcc],
      subject,
      text,
      attachments: atts.map((a) => (a.upload ? { upload: a.upload } : { folder: a.folder, uid: a.uid, part: a.part })),
      reply_to: init.replyTo,
      forward: init.forward,
      in_reply_to: init.inReplyTo,
      references: init.references,
      draft_uid: draftUID || undefined,
    };
  }

  async function send(force = false) {
    if (busy || uploading) return;
    setErr("");
    if (!to.trim() && !cc.trim() && !bcc.trim()) {
      setErr("请填写收件人");
      toRef.current?.focus();
      return;
    }
    if (!subject.trim() && !force) {
      setAsk("subject");
      return;
    }
    setBusy("send");
    try {
      const r = await post<{ warning: string }>("/api/mail/send", payload());
      onSent(r.warning);
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy("");
    }
  }

  async function saveDraft(): Promise<boolean> {
    if (busy || uploading) return false;
    setErr("");
    setBusy("draft");
    try {
      const r = await post<{ uid: number; folder: string; attachments: { part: string; filename: string; size: number }[] }>("/api/mail/drafts", payload());
      setDraftUID(r.uid);
      setAtts(r.attachments.map((a) => ({ key: `d${r.uid}-${a.part}`, filename: a.filename, size: a.size, folder: r.folder, uid: r.uid, part: a.part })));
      setDirty(false);
      toast("草稿已保存");
      onSaved();
      return true;
    } catch (e: any) {
      setErr(e.message);
      return false;
    } finally {
      setBusy("");
    }
  }

  async function deleteDraft() {
    setBusy("delete");
    try {
      if (draftUID) await mailApi.remove(draftsFolder, [draftUID]);
      discardUploads();
      toast("草稿已删除");
      onSaved();
      onClose();
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy("");
    }
  }

  function discardUploads() {
    for (const a of atts) if (a.upload) del(`/api/mail/uploads/${a.upload}`).catch(() => {});
  }

  function close() {
    if (dirty && (to || subject || text.trim() || atts.length)) setAsk("close");
    else {
      discardUploads();
      onClose();
    }
  }

  async function addFiles(list: FileList | null) {
    if (!list) return;
    for (const f of Array.from(list)) {
      const key = `u${++seq}`;
      setAtts((a) => [...a, { key, filename: f.name, size: f.size, uploading: true }]);
      setDirty(true);
      uploadFile(f)
        .then((r) => setAtts((a) => a.map((x) => (x.key === key ? { ...x, upload: r.id, uploading: false } : x))))
        .catch((e) => {
          setAtts((a) => a.filter((x) => x.key !== key));
          toast(`${f.name}：${e.message}`, "fail");
        });
    }
  }

  // Escape closes (with the draft question); Cmd/Ctrl+Enter sends.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (ask) return;
      if (e.key === "Escape") {
        e.preventDefault();
        close();
      } else if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        send();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  });

  return createPortal(
    <div className="fixed inset-0 z-40 flex items-stretch justify-center sm:items-center sm:p-6">
      <div className="absolute inset-0 bg-black/20" aria-hidden />
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label={titles[init.mode]}
        className="glass animate-in relative flex h-full w-full max-w-3xl flex-col !bg-[rgb(246_246_250/0.92)] sm:h-[min(780px,92vh)] sm:rounded-[22px]"
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          addFiles(e.dataTransfer.files);
        }}
      >
        <div className="flex items-center justify-between gap-3 px-4 pt-3 pb-2">
          <h2 className="text-[17px] font-semibold">{titles[init.mode]}</h2>
          <Button size="sm" variant="glass" iconOnly aria-label="关闭" onClick={close} icon={<X size={16} />} />
        </div>

        <div className="mx-3 flex min-h-0 flex-1 flex-col overflow-hidden rounded-[16px] bg-surface shadow-[0_1px_2px_rgb(0_0_0/0.04),0_0_0_0.5px_rgb(0_0_0/0.04)]">
          {identities.length > 1 ? (
            <Row label="发件人" htmlFor="c-from">
              <select id="c-from" value={from} onChange={(e) => change(setFrom)(e.target.value)} className="h-11 min-w-0 flex-1 bg-transparent text-[15px] !outline-none">
                {identities.map((i) => (
                  <option key={i.address} value={i.address}>
                    {fmtAddr(i)}
                  </option>
                ))}
              </select>
            </Row>
          ) : (
            <Row label="发件人">
              <span className="truncate text-[15px] text-label-2">{identities[0] ? fmtAddr(identities[0]) : from}</span>
            </Row>
          )}
          <Row
            label="收件人"
            htmlFor="c-to"
            extra={
              !showCc && (
                <Button size="sm" variant="plain" onClick={() => setShowCc(true)}>
                  抄送/密送
                </Button>
              )
            }
          >
            <AddrInput id="c-to" ref={toRef} value={to} onChange={change(setTo)} />
          </Row>
          {showCc && (
            <>
              <Row label="抄送" htmlFor="c-cc">
                <AddrInput id="c-cc" value={cc} onChange={change(setCc)} />
              </Row>
              <Row label="密送" htmlFor="c-bcc">
                <AddrInput id="c-bcc" value={bcc} onChange={change(setBcc)} placeholder="其他收件人看不到这里的地址" />
              </Row>
            </>
          )}
          <Row label="主题" htmlFor="c-subject">
            <input
              id="c-subject"
              value={subject}
              onChange={(e) => change(setSubject)(e.target.value)}
              className="h-11 min-w-0 flex-1 bg-transparent text-[15px] font-medium !outline-none"
            />
          </Row>
          <textarea
            ref={bodyRef}
            aria-label="正文"
            value={text}
            onChange={(e) => change(setText)(e.target.value)}
            className="min-h-[160px] w-full flex-1 resize-none bg-transparent px-4 py-3 text-[15px] leading-relaxed !outline-none"
          />
          {atts.length > 0 && (
            <ul className="flex flex-wrap gap-2 border-t border-separator px-4 py-3" aria-label="附件">
              {atts.map((a) => (
                <li key={a.key} className="flex h-9 max-w-[260px] items-center gap-2 rounded-[10px] bg-fill pr-1 pl-3 text-[13px]">
                  {a.uploading ? <Spinner size={14} /> : <FileIcon size={15} className="shrink-0 text-label-2" aria-hidden />}
                  <span className="truncate font-medium">{a.filename}</span>
                  <span className="shrink-0 text-label-2">{bytes(a.size)}</span>
                  <button
                    type="button"
                    aria-label={`移除 ${a.filename}`}
                    className="grid h-7 w-7 shrink-0 place-items-center rounded-full text-label-2 hover:bg-black/[0.06]"
                    onClick={() => {
                      if (a.upload) del(`/api/mail/uploads/${a.upload}`).catch(() => {});
                      setAtts((x) => x.filter((y) => y.key !== a.key));
                      setDirty(true);
                    }}
                  >
                    <X size={14} />
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2 px-3 py-3">
          <input ref={fileRef} type="file" multiple hidden onChange={(e) => (addFiles(e.target.files), (e.target.value = ""))} />
          <Button variant="glass" icon={<Paperclip size={16} />} onClick={() => fileRef.current?.click()}>
            添加附件
          </Button>
          {draftUID > 0 && (
            <Button variant="glass" iconOnly aria-label="删除草稿" title="删除草稿" icon={<Trash2 size={16} />} loading={busy === "delete"} onClick={deleteDraft} />
          )}
          <div className="min-w-0 flex-1">
            <ErrorText>{err}</ErrorText>
          </div>
          <Button variant="glass" loading={busy === "draft"} disabled={uploading} onClick={saveDraft}>
            存草稿
          </Button>
          <Button variant="primary" icon={<Send size={16} />} loading={busy === "send"} disabled={uploading} onClick={() => send()} title="发送（⌘/Ctrl + Enter）">
            发送
          </Button>
        </div>
      </div>

      <Dialog
        open={ask === "close"}
        onClose={() => setAsk("")}
        title="保存草稿？"
        footer={
          <>
            <Button
              variant="plain"
              className="!text-critical-text mr-auto"
              onClick={() => {
                setAsk("");
                if (!draftUID) discardUploads();
                onClose();
              }}
            >
              不保存
            </Button>
            <Button onClick={() => setAsk("")}>继续写</Button>
            <Button
              variant="primary"
              loading={busy === "draft"}
              onClick={async () => {
                if (await saveDraft()) {
                  setAsk("");
                  onClose();
                } else setAsk("");
              }}
            >
              存草稿
            </Button>
          </>
        }
      >
        <p className="text-[15px] text-label-2">存进“草稿”后，网页和手机上都能接着写。</p>
      </Dialog>
      <Dialog
        open={ask === "subject"}
        onClose={() => setAsk("")}
        title="没有主题"
        footer={
          <>
            <Button onClick={() => setAsk("")}>回去写主题</Button>
            <Button
              variant="primary"
              onClick={() => {
                setAsk("");
                send(true);
              }}
            >
              仍然发送
            </Button>
          </>
        }
      >
        <p className="text-[15px] text-label-2">没有主题的邮件更容易被忽略或当成垃圾邮件。</p>
      </Dialog>
    </div>,
    document.body,
  );
}

function Row({ label, htmlFor, children, extra }: { label: string; htmlFor?: string; children: ReactNode; extra?: ReactNode }) {
  return (
    <div className="flex min-h-11 items-center gap-3 border-b border-separator pr-2 pl-4 focus-within:bg-accent/[0.04]">
      <label htmlFor={htmlFor} className="w-14 shrink-0 text-[15px] text-label-2">
        {label}
      </label>
      {children}
      {extra}
    </div>
  );
}

const AddrInput = ({ id, value, onChange, placeholder, ref }: {
  id: string;
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  ref?: React.Ref<HTMLInputElement>;
}) => (
  <input
    id={id}
    ref={ref}
    type="text"
    inputMode="email"
    autoCapitalize="none"
    autoCorrect="off"
    spellCheck={false}
    autoComplete="off"
    placeholder={placeholder ?? "多个地址用逗号隔开"}
    value={value}
    onChange={(e) => onChange(e.target.value)}
    className="h-11 min-w-0 flex-1 bg-transparent text-[15px] !outline-none placeholder:text-label-3"
  />
);
