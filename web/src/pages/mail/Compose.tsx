import {
  Bold, Code, File as FileIcon, Heading, Italic, Link2, List, ListChecks, ListOrdered, Minus, Paperclip, Quote, Send, Strikethrough, Trash2, X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Button, Dialog, ErrorText, Segmented, Spinner, cn, useToast } from "@/components/glass";
import { del, get, post } from "@/lib/api";
import { bytes } from "@/lib/format";
import { fmtAddr, mailApi, uploadFile, type Addr, type ComposeAttachment, type ComposeFormat, type ComposeInit } from "@/lib/mail";

const titles: Record<ComposeInit["mode"], string> = {
  new: "写邮件",
  reply: "回复",
  replyAll: "全部回复",
  forward: "转发",
  draft: "编辑草稿",
};

type View = "write" | "split" | "preview";

let seq = 0;

/** Saves the draft this long after the first unsaved change. */
const AUTOSAVE_MS = 30_000;

/** The part the user wrote: without the quoted or forwarded message. */
function ownText(text: string): string {
  const lines = text.split("\n");
  for (let i = 0; i < lines.length; i++) {
    if (/^-{3,}\s*(转发的邮件|原始邮件|Forwarded message|Original Message)\s*-{3,}\s*$/.test(lines[i].trim())) return lines.slice(0, i).join("\n");
    if (!lines[i].startsWith(">") && /(写道|wrote)\s*[:：]\s*$/.test(lines[i]) && lines[i + 1]?.startsWith(">")) return lines.slice(0, i).join("\n");
  }
  return text;
}

const mentionsAttachment = (text: string) => /附件|附上|随信|attach|enclosed/i.test(ownText(text).replace(/^-- \n[\s\S]*$/m, ""));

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
  const [format, setFormat] = useState<ComposeFormat>(init.format);
  const [view, setView] = useState<View>("write");
  const [atts, setAtts] = useState<ComposeAttachment[]>(init.attachments);
  const [draftUID, setDraftUID] = useState(init.draftUID ?? 0);
  const [busy, setBusy] = useState<"" | "send" | "draft" | "delete">("");
  const [err, setErr] = useState("");
  const [dirty, setDirty] = useState(false);
  const [savedAt, setSavedAt] = useState<Date | null>(null);
  const [ask, setAsk] = useState<"" | "close" | "subject" | "attach" | "help">("");
  const [contacts, setContacts] = useState<Addr[]>([]);
  const wide = useWide();
  const toRef = useRef<HTMLInputElement>(null);
  const bodyRef = useRef<HTMLTextAreaElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);

  // Values an autosave in flight changes; read by send() after waiting for it.
  const draftRef = useRef(draftUID);
  const attsRef = useRef(atts);
  draftRef.current = draftUID;
  attsRef.current = atts;
  const version = useRef(0);
  const inflight = useRef<Promise<boolean> | null>(null);

  const markdown = format === "markdown";
  const showEditor = !markdown || view !== "preview";
  const showPreview = markdown && view !== "write";
  const preview = usePreview(text, showPreview);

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
        bodyRef.current?.setSelectionRange(0, 0);
      }
    }, 40);
    get<Addr[]>("/api/mail/contacts").then(setContacts).catch(() => {});
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const touch = () => {
    version.current++;
    setDirty(true);
  };
  const change = <T,>(set: (v: T) => void) => (v: T) => {
    set(v);
    touch();
  };

  const uploading = atts.some((a) => a.uploading);
  const hasContent = !!(to.trim() || cc.trim() || bcc.trim() || subject.trim() || ownText(text).trim() || atts.length);

  function payload(list = attsRef.current) {
    return {
      from,
      to: [to],
      cc: [cc],
      bcc: [bcc],
      subject,
      text,
      format,
      attachments: list.filter((a) => !a.uploading).map((a) => (a.upload ? { upload: a.upload } : { folder: a.folder, uid: a.uid, part: a.part })),
      reply_to: init.replyTo,
      forward: init.forward,
      in_reply_to: init.inReplyTo,
      references: init.references,
      draft_uid: draftRef.current || undefined,
    };
  }

  async function send(opts: { noSubject?: boolean; noAttach?: boolean } = {}) {
    if (busy || uploading) return;
    setErr("");
    if (!to.trim() && !cc.trim() && !bcc.trim()) {
      setErr("请填写收件人");
      toRef.current?.focus();
      return;
    }
    if (!subject.trim() && !opts.noSubject) {
      setAsk("subject");
      return;
    }
    if (!atts.length && !opts.noAttach && mentionsAttachment(text)) {
      setAsk("attach");
      return;
    }
    setBusy("send");
    try {
      if (inflight.current) await inflight.current;
      const r = await post<{ warning: string }>("/api/mail/send", payload());
      onSent(r.warning);
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy("");
    }
  }

  /** Saves to Drafts. Silent saves (autosave) show no toast. */
  async function saveDraft(silent = false): Promise<boolean> {
    if (inflight.current) await inflight.current;
    if (attsRef.current.some((a) => a.uploading)) return false;
    const sent = attsRef.current;
    const ver = version.current;
    const first = !draftRef.current;
    if (!silent) {
      setErr("");
      setBusy("draft");
    }
    const run = (async () => {
      try {
        const r = await post<{ uid: number; folder: string; attachments: { part: string; filename: string; size: number }[] }>("/api/mail/drafts", payload(sent));
        const keys = new Set(sent.map((a) => a.key));
        const stored = r.attachments.map((a) => ({ key: `d${r.uid}-${a.part}`, filename: a.filename, size: a.size, folder: r.folder, uid: r.uid, part: a.part }));
        // Attachments added while saving stay as they are.
        const next = [...stored, ...attsRef.current.filter((a) => !keys.has(a.key))];
        draftRef.current = r.uid;
        attsRef.current = next;
        setDraftUID(r.uid);
        setAtts(next);
        if (version.current === ver) setDirty(false);
        setSavedAt(new Date());
        if (!silent) toast("草稿已保存");
        if (!silent || first) onSaved();
        return true;
      } catch (e: any) {
        if (!silent) setErr(e.message);
        return false;
      }
    })();
    inflight.current = run;
    try {
      return await run;
    } finally {
      if (inflight.current === run) inflight.current = null;
      if (!silent) setBusy("");
    }
  }

  // Autosave: some time after the first unsaved change.
  const latest = useRef({ saveDraft, hasContent, busy });
  latest.current = { saveDraft, hasContent, busy };
  useEffect(() => {
    if (!dirty) return;
    const t = setTimeout(() => {
      const l = latest.current;
      if (l.hasContent && !l.busy) l.saveDraft(true);
    }, AUTOSAVE_MS);
    return () => clearTimeout(t);
  }, [dirty]);

  async function deleteDraft() {
    setBusy("delete");
    try {
      if (inflight.current) await inflight.current;
      if (draftRef.current) await mailApi.remove(draftsFolder, [draftRef.current]);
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
    for (const a of attsRef.current) if (a.upload) del(`/api/mail/uploads/${a.upload}`).catch(() => {});
  }

  function close() {
    if (dirty && hasContent) setAsk("close");
    else {
      if (!draftRef.current) discardUploads();
      onClose();
    }
  }

  function addFiles(list: FileList | File[] | null) {
    if (!list) return;
    for (const f of Array.from(list)) {
      const key = `u${++seq}`;
      setAtts((a) => [...a, { key, filename: f.name || "粘贴的图片.png", size: f.size, uploading: true }]);
      touch();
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

  const edit = useEditor(bodyRef, (v) => {
    setText(v);
    touch();
  });

  const views: { value: View; label: string }[] = wide
    ? [
        { value: "write", label: "编写" },
        { value: "split", label: "并排" },
        { value: "preview", label: "预览" },
      ]
    : [
        { value: "write", label: "编写" },
        { value: "preview", label: "预览" },
      ];
  const curView = !wide && view === "split" ? "write" : view;

  return createPortal(
    <div className="fixed inset-0 z-40 flex items-stretch justify-center sm:items-center sm:p-6">
      <div className="absolute inset-0 bg-black/20" aria-hidden />
      <div
        role="dialog"
        aria-modal="true"
        aria-label={titles[init.mode]}
        className={cn(
          "glass animate-in relative flex h-full w-full flex-col !bg-[rgb(246_246_250/0.92)] sm:h-[min(820px,94vh)] sm:rounded-[22px]",
          markdown && curView === "split" ? "max-w-6xl" : "max-w-3xl",
        )}
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          addFiles(e.dataTransfer.files);
        }}
      >
        <div className="flex items-center justify-between gap-3 px-4 pt-3 pb-2">
          <h2 className="text-[17px] font-semibold">{titles[init.mode]}</h2>
          <div className="flex items-center gap-2">
            {markdown && <Segmented size="sm" label="编写或预览" value={curView} options={views} onChange={setView} />}
            <Button size="sm" variant="glass" iconOnly aria-label="关闭" onClick={close} icon={<X size={16} />} />
          </div>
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
            <AddrInput id="c-to" ref={toRef} value={to} onChange={change(setTo)} contacts={contacts} />
          </Row>
          {showCc && (
            <>
              <Row label="抄送" htmlFor="c-cc">
                <AddrInput id="c-cc" value={cc} onChange={change(setCc)} contacts={contacts} />
              </Row>
              <Row label="密送" htmlFor="c-bcc">
                <AddrInput id="c-bcc" value={bcc} onChange={change(setBcc)} contacts={contacts} placeholder="其他收件人看不到这里的地址" />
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

          <div className="flex items-center gap-2 border-b border-separator px-2 py-1">
            {markdown && showEditor ? (
              <div role="toolbar" aria-label="格式" className="-my-1 flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto py-1">
                <Tool label="加粗（⌘/Ctrl B）" icon={<Bold size={16} />} onClick={() => edit.wrap("**", "**", "粗体")} />
                <Tool label="斜体（⌘/Ctrl I）" icon={<Italic size={16} />} onClick={() => edit.wrap("*", "*", "斜体")} />
                <Tool label="删除线" icon={<Strikethrough size={16} />} onClick={() => edit.wrap("~~", "~~", "删除")} />
                <Sep />
                <Tool label="标题" icon={<Heading size={16} />} onClick={() => edit.lines((l) => "## " + l.replace(/^#+\s*/, ""), (l) => /^#{1,6}\s/.test(l), (l) => l.replace(/^#+\s*/, ""))} />
                <Tool label="引用" icon={<Quote size={16} />} onClick={() => edit.lines((l) => "> " + l, (l) => l.startsWith(">"), (l) => l.replace(/^>\s?/, ""))} />
                <Tool label="列表" icon={<List size={16} />} onClick={() => edit.lines((l) => "- " + l, (l) => /^[-*+] /.test(l), (l) => l.replace(/^[-*+] (\[[ xX]\] )?/, ""))} />
                <Tool label="编号列表" icon={<ListOrdered size={16} />} onClick={() => edit.lines((l, i) => `${i + 1}. ` + l, (l) => /^\d+[.)] /.test(l), (l) => l.replace(/^\d+[.)] /, ""))} />
                <Tool label="待办清单" icon={<ListChecks size={16} />} onClick={() => edit.lines((l) => "- [ ] " + l, (l) => /^[-*+] \[[ xX]\] /.test(l), (l) => l.replace(/^[-*+] \[[ xX]\] /, ""))} />
                <Sep />
                <Tool label="链接（⌘/Ctrl K）" icon={<Link2 size={16} />} onClick={edit.link} />
                <Tool label="代码" icon={<Code size={16} />} onClick={edit.code} />
                <Tool label="分隔线" icon={<Minus size={16} />} onClick={edit.rule} />
              </div>
            ) : (
              <span className="min-w-0 flex-1 truncate px-2 text-[13px] text-label-2">{markdown ? "收件人看到的样子（签名显示为灰色，引用的原文保持原样）" : "纯文本：不排版，所有邮件客户端都显示得一样。"}</span>
            )}
            {markdown && (
              <button type="button" onClick={() => setAsk("help")} className="shrink-0 rounded-[8px] px-2 py-1 text-[13px] font-medium text-accent-strong hover:bg-black/[0.04]">
                语法
              </button>
            )}
            <select
              aria-label="邮件格式"
              value={format}
              onChange={(e) => {
                setFormat(e.target.value as ComposeFormat);
                touch();
              }}
              className="h-8 shrink-0 rounded-[8px] bg-fill px-2 text-[13px] font-medium text-label !outline-none"
            >
              <option value="markdown">Markdown</option>
              <option value="plain">纯文本</option>
            </select>
          </div>

          <div className={cn("flex min-h-0 flex-1", curView === "split" && markdown ? "flex-row divide-x divide-separator" : "flex-col")}>
            {showEditor && (
              <textarea
                ref={bodyRef}
                aria-label="正文"
                value={text}
                onChange={(e) => change(setText)(e.target.value)}
                onKeyDown={(e) => edit.onKeyDown(e, markdown)}
                onPaste={(e) => {
                  const files = Array.from(e.clipboardData.files);
                  if (files.length && !e.clipboardData.getData("text/plain")) {
                    e.preventDefault();
                    addFiles(files);
                  }
                }}
                placeholder={markdown ? "支持 Markdown：**粗体**、*斜体*、- 列表、> 引用、[链接](https://…)。换行就是换行。" : ""}
                spellCheck
                className={cn(
                  "min-h-[160px] w-full flex-1 resize-none bg-transparent px-4 py-3 text-[15px] leading-relaxed !outline-none placeholder:text-label-3",
                  markdown && "font-[450]",
                )}
              />
            )}
            {showPreview && (
              <div className="min-h-[160px] w-full min-w-0 flex-1 overflow-y-auto bg-white px-4 py-3" aria-label="预览">
                {preview.html === null ? <Spinner className="m-2" /> : <PreviewFrame html={preview.html} />}
                {preview.error && <ErrorText>{preview.error}</ErrorText>}
              </div>
            )}
          </div>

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
                      touch();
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
          <Button variant="glass" icon={<Paperclip size={16} />} onClick={() => fileRef.current?.click()} title="也可以把文件拖进来，或直接粘贴截图">
            添加附件
          </Button>
          {draftUID > 0 && (
            <Button variant="glass" iconOnly aria-label="删除草稿" title="删除草稿" icon={<Trash2 size={16} />} loading={busy === "delete"} onClick={deleteDraft} />
          )}
          <div className="min-w-0 flex-1">
            {err ? <ErrorText>{err}</ErrorText> : savedAt && <p className="truncate px-1 text-[13px] text-label-2">{dirty ? "有未保存的修改" : `草稿已保存 ${savedAt.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })}`}</p>}
          </div>
          <Button variant="glass" loading={busy === "draft"} disabled={uploading} onClick={() => saveDraft()}>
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
                if (!draftRef.current) discardUploads();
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
        <p className="text-[15px] text-label-2">{draftUID ? "草稿里是上次保存的内容，之后的修改还没保存。" : "存进“草稿”后，网页和手机上都能接着写。"}</p>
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
                send({ noSubject: true });
              }}
            >
              仍然发送
            </Button>
          </>
        }
      >
        <p className="text-[15px] text-label-2">没有主题的邮件更容易被忽略或当成垃圾邮件。</p>
      </Dialog>
      <Dialog
        open={ask === "attach"}
        onClose={() => setAsk("")}
        title="忘了添加附件？"
        footer={
          <>
            <Button
              onClick={() => {
                setAsk("");
                fileRef.current?.click();
              }}
            >
              添加附件
            </Button>
            <Button
              variant="primary"
              onClick={() => {
                setAsk("");
                send({ noSubject: true, noAttach: true });
              }}
            >
              仍然发送
            </Button>
          </>
        }
      >
        <p className="text-[15px] text-label-2">正文里提到了附件，但这封邮件还没有附件。</p>
      </Dialog>
      <Dialog open={ask === "help"} onClose={() => setAsk("")} title="Markdown 写法" wide>
        <MarkdownHelp />
      </Dialog>
    </div>,
    document.body,
  );
}

function Row({ label, htmlFor, children, extra }: { label: string; htmlFor?: string; children: ReactNode; extra?: ReactNode }) {
  return (
    <div className="relative flex min-h-11 items-center gap-3 border-b border-separator pr-2 pl-4 focus-within:bg-accent/[0.04]">
      <label htmlFor={htmlFor} className="w-14 shrink-0 text-[15px] text-label-2">
        {label}
      </label>
      {children}
      {extra}
    </div>
  );
}

function Tool({ label, icon, onClick }: { label: string; icon: ReactNode; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      // Keep the text selection in the editor.
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className="grid h-8 w-8 shrink-0 place-items-center rounded-[8px] text-label-2 transition-colors hover:bg-black/[0.05] hover:text-label"
    >
      {icon}
    </button>
  );
}

const Sep = () => <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-separator" />;

/** Whether the screen is wide enough to edit and preview side by side. */
function useWide() {
  const q = "(min-width: 1100px)";
  const [wide, setWide] = useState(() => window.matchMedia(q).matches);
  useEffect(() => {
    const m = window.matchMedia(q);
    const on = () => setWide(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return wide;
}

/** Renders the Markdown on the server, as it will be sent, a moment after typing stops. */
function usePreview(text: string, enabled: boolean) {
  const [html, setHtml] = useState<string | null>(null);
  const [error, setError] = useState("");
  const req = useRef(0);
  useEffect(() => {
    if (!enabled) return;
    const id = ++req.current;
    const t = setTimeout(
      () => {
        post<{ html: string }>("/api/mail/preview", { text })
          .then((r) => {
            if (id === req.current) {
              setHtml(r.html);
              setError("");
            }
          })
          .catch((e) => id === req.current && setError(e.message));
      },
      html === null ? 0 : 250,
    );
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, enabled]);
  return { html, error };
}

/** The rendered message in a sandboxed frame: no scripts, sized to its content. */
function PreviewFrame({ html }: { html: string }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const [h, setH] = useState(200);
  const measure = () => {
    const doc = ref.current?.contentDocument;
    if (doc?.documentElement) setH(Math.max(120, doc.documentElement.scrollHeight));
  };
  useEffect(() => {
    const doc = ref.current?.contentDocument;
    if (!doc?.body || !("ResizeObserver" in window)) return;
    const ro = new ResizeObserver(measure);
    ro.observe(doc.body);
    return () => ro.disconnect();
  });
  return (
    <iframe
      ref={ref}
      title="邮件预览"
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
      referrerPolicy="no-referrer"
      className="block w-full border-0 bg-white"
      style={{ height: h }}
      srcDoc={html}
      onLoad={measure}
    />
  );
}

/** Address field with suggestions for the part being typed. */
function AddrInput({ id, value, onChange, placeholder, contacts, ref }: {
  id: string;
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  contacts: Addr[];
  ref?: React.Ref<HTMLInputElement>;
}) {
  const [focused, setFocused] = useState(false);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState("");
  const cut = Math.max(value.lastIndexOf(","), value.lastIndexOf("，"), value.lastIndexOf(";"), value.lastIndexOf("；"));
  const head = value.slice(0, cut + 1);
  const token = value.slice(cut + 1).trim().toLowerCase();
  const list = useMemo(() => {
    if (!token || token.length < 1) return [];
    const taken = new Set(head.toLowerCase().match(/[^\s<>,;，；"]+@[^\s<>,;，；"]+/g) ?? []);
    return contacts.filter((c) => !taken.has(c.address) && (c.address.includes(token) || c.name.toLowerCase().includes(token))).slice(0, 6);
  }, [contacts, token, head]);
  const open = focused && list.length > 0 && dismissed !== value;

  function pick(c: Addr) {
    onChange(`${head ? head.trimEnd() + " " : ""}${fmtAddr(c)}, `);
    setActive(0);
  }

  return (
    <>
      <input
        id={id}
        ref={ref}
        type="text"
        inputMode="email"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        autoComplete="off"
        role="combobox"
        aria-expanded={open}
        aria-controls={`${id}-list`}
        aria-autocomplete="list"
        aria-activedescendant={open ? `${id}-opt-${active}` : undefined}
        placeholder={placeholder ?? "多个地址用逗号隔开"}
        value={value}
        onFocus={() => setFocused(true)}
        onBlur={() => setTimeout(() => setFocused(false), 120)}
        onChange={(e) => {
          onChange(e.target.value);
          setActive(0);
        }}
        onKeyDown={(e) => {
          if (!open || e.nativeEvent.isComposing) return;
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            setActive((a) => (a + (e.key === "ArrowDown" ? 1 : list.length - 1)) % list.length);
          } else if ((e.key === "Enter" && !e.metaKey && !e.ctrlKey) || e.key === "Tab") {
            e.preventDefault();
            pick(list[Math.min(active, list.length - 1)]);
          } else if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            setDismissed(value);
          }
        }}
        className="h-11 min-w-0 flex-1 bg-transparent text-[15px] !outline-none placeholder:text-label-3"
      />
      {open && (
        <ul
          id={`${id}-list`}
          role="listbox"
          className="glass animate-in absolute top-full right-2 left-[84px] z-20 mt-1 flex max-w-md flex-col rounded-[14px] !bg-[rgb(250_250_252/0.97)] p-1"
        >
          {list.map((c, i) => (
            <li
              key={c.address}
              id={`${id}-opt-${i}`}
              role="option"
              aria-selected={i === active}
              onMouseDown={(e) => {
                e.preventDefault();
                pick(c);
              }}
              onMouseEnter={() => setActive(i)}
              className={cn("flex cursor-default flex-col rounded-[10px] px-3 py-1.5", i === active && "bg-accent/10")}
            >
              <span className="truncate text-[15px] font-medium">{c.name || c.address}</span>
              {c.name && <span className="truncate text-[13px] text-label-2">{c.address}</span>}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

/** Markdown editing on a textarea, keeping the browser's undo history. */
function useEditor(ref: React.RefObject<HTMLTextAreaElement | null>, set: (v: string) => void) {
  function replace(start: number, end: number, insert: string, selStart: number, selEnd: number) {
    const ta = ref.current;
    if (!ta) return;
    ta.focus();
    ta.setSelectionRange(start, end);
    // execCommand keeps ⌘Z working; fall back to setting the value.
    if (document.execCommand("insertText", false, insert)) {
      ta.setSelectionRange(selStart, selEnd);
    } else {
      set(ta.value.slice(0, start) + insert + ta.value.slice(end));
      requestAnimationFrame(() => ta.setSelectionRange(selStart, selEnd));
    }
  }

  function wrap(before: string, after: string, placeholder: string) {
    const ta = ref.current;
    if (!ta) return;
    const { selectionStart: s, selectionEnd: e, value } = ta;
    if (value.slice(s - before.length, s) === before && value.slice(e, e + after.length) === after) {
      replace(s - before.length, e + after.length, value.slice(s, e), s - before.length, e - before.length);
      return;
    }
    const sel = value.slice(s, e) || placeholder;
    replace(s, e, before + sel + after, s + before.length, s + before.length + sel.length);
  }

  /** Adds a prefix to every selected line, or removes it if all have it. */
  function lines(add: (l: string, i: number) => string, has: (l: string) => boolean, strip: (l: string) => string) {
    const ta = ref.current;
    if (!ta) return;
    const { selectionStart: s, selectionEnd: e, value } = ta;
    const start = value.lastIndexOf("\n", s - 1) + 1;
    let end = value.indexOf("\n", e === s ? e : e - 1);
    if (end < 0) end = value.length;
    const ls = value.slice(start, end).split("\n");
    const all = ls.every((l) => !l.trim() || has(l));
    let n = 0;
    const out = ls.map((l) => (!l.trim() && ls.length > 1 ? l : all ? strip(l) : add(has(l) ? strip(l) : l, n++))).join("\n");
    replace(start, end, out, ls.length === 1 && !all ? start + out.length : start, start + out.length);
  }

  function link() {
    const ta = ref.current;
    if (!ta) return;
    const { selectionStart: s, selectionEnd: e, value } = ta;
    const sel = value.slice(s, e);
    if (/^https?:\/\/\S+$/.test(sel)) {
      replace(s, e, `[](${sel})`, s + 1, s + 1);
    } else {
      const label = sel || "链接文字";
      const out = `[${label}](https://)`;
      replace(s, e, out, s + label.length + 3, s + out.length - 1);
    }
  }

  function code() {
    const ta = ref.current;
    if (!ta) return;
    const { selectionStart: s, selectionEnd: e, value } = ta;
    const sel = value.slice(s, e);
    if (sel.includes("\n")) {
      const lead = s > 0 && value[s - 1] !== "\n" ? "\n" : "";
      const out = `${lead}\`\`\`\n${sel}\n\`\`\`\n`;
      replace(s, e, out, s + lead.length + 4, s + lead.length + 4 + sel.length);
    } else wrap("`", "`", "代码");
  }

  /** A horizontal rule needs a blank line above it, or the line above becomes a heading. */
  function rule() {
    const ta = ref.current;
    if (!ta) return;
    const { selectionStart: s, value } = ta;
    const before = value.slice(0, s);
    const lead = before === "" || before.endsWith("\n\n") ? "" : before.endsWith("\n") ? "\n" : "\n\n";
    const out = `${lead}---\n\n`;
    replace(s, s, out, s + out.length, s + out.length);
  }

  /** Continues lists on Enter; Enter on an empty item ends the list. */
  function onKeyDown(e: React.KeyboardEvent<HTMLTextAreaElement>, markdown: boolean) {
    if (!markdown || e.nativeEvent.isComposing) return;
    const mod = e.metaKey || e.ctrlKey;
    if (mod && !e.shiftKey && !e.altKey) {
      const k = e.key.toLowerCase();
      if (k === "b" || k === "i" || k === "k") {
        e.preventDefault();
        if (k === "b") wrap("**", "**", "粗体");
        else if (k === "i") wrap("*", "*", "斜体");
        else link();
        return;
      }
    }
    if (e.key !== "Enter" || e.shiftKey || mod || e.altKey) return;
    const ta = e.currentTarget;
    const { selectionStart: s, selectionEnd: end, value } = ta;
    if (s !== end) return;
    const lineStart = value.lastIndexOf("\n", s - 1) + 1;
    const line = value.slice(lineStart, s);
    // Lists only: Enter in a quoted reply starts a plain line for an answer.
    const m = /^(\s*)([-*+] \[[ xX]\] |[-*+] |(\d+)([.)]) )/.exec(line);
    if (!m) return;
    e.preventDefault();
    if (!line.slice(m[0].length).trim()) {
      replace(lineStart, s, "", lineStart, lineStart);
      return;
    }
    let marker = m[0];
    if (m[3]) marker = `${m[1]}${parseInt(m[3], 10) + 1}${m[4]} `;
    else marker = marker.replace(/\[[xX]\]/, "[ ]");
    replace(s, s, "\n" + marker, s + 1 + marker.length, s + 1 + marker.length);
  }

  return { wrap, lines, link, code, rule, onKeyDown };
}

const helpRows: [string, string][] = [
  ["**粗体**", "粗体"],
  ["*斜体*", "斜体"],
  ["~~删除线~~", "删除线"],
  ["## 标题", "小标题（# 越多越小）"],
  ["- 项目", "列表；1. 开头是编号列表"],
  ["- [ ] 待办", "待办清单，[x] 是已完成"],
  ["> 引用", "引用一段话"],
  ["[文字](https://…)", "链接；直接贴网址也会变成链接"],
  ["`代码`", "行内代码；``` 包起来是代码块"],
  ["| 表头 | 表头 |", "表格（第二行写 | --- | --- |）"],
  ["---", "分隔线（上面空一行）"],
  ["-- ", "单独一行，下面是签名，显示为灰色"],
];

function MarkdownHelp() {
  return (
    <div className="flex flex-col gap-3 text-[15px]">
      <p className="text-label-2">直接打字就行：换行就是换行，空一行是新段落。下面这些写法会排版成对应的样子，收件人看到的是排好版的邮件，不支持 HTML 的客户端看到的就是你写的原文。</p>
      <dl className="divide-y divide-separator rounded-[12px] bg-white">
        {helpRows.map(([k, v]) => (
          <div key={k} className="flex items-center gap-4 px-3 py-2">
            <dt className="w-44 shrink-0 font-mono text-[13px]">{k}</dt>
            <dd className="text-label-2">{v}</dd>
          </div>
        ))}
      </dl>
      <p className="text-[13px] text-label-2">回复时引用的原文、转发的邮件会原样显示，不会被当成 Markdown。快捷键：⌘/Ctrl + B 加粗，I 斜体，K 链接，Enter 自动续写列表。</p>
    </div>
  );
}
