import {
  Archive, DoorOpen, Ellipsis, FileText, Flag, Folder as FolderIcon, FolderPlus, Forward, Inbox, LayoutGrid, LogOut, Mail, MailOpen, Menu, OctagonAlert, Paperclip, PencilLine, Plus, RefreshCw, Reply, Send, Trash2, Undo2, UserRound, X,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { Meter } from "@/components/Meter";
import { Button, Confirm, Dialog, Empty, ErrorText, SearchField, Spinner, TextField, cn, useToast } from "@/components/glass";
import { get, post } from "@/lib/api";
import {
  composeFrom, folderDepth, folderLabel, listDate, mailApi, newCompose, qs, shortName,
  type Addr, type ComposeInit, type FolderList, type MailPrefs, type Message, type MessageList, type Role, type Summary,
} from "@/lib/mail";
import { MeContext, useLoadMe, useMe, type Me } from "@/lib/session";
import { usePoll } from "@/lib/useAsync";
import { Logo } from "@/pages/Shell";
import { Compose } from "./Compose";
import { Avatar, Reader, type ReaderAction } from "./Reader";

const PAGE = 50;

export function MailApp() {
  const { me, reload } = useLoadMe();
  if (!me) {
    return (
      <div className="grid h-full place-items-center">
        <Spinner size={24} />
      </div>
    );
  }
  return (
    <MeContext.Provider value={{ me, reload }}>
      <Mailbox />
    </MeContext.Provider>
  );
}

const roleIcon: Record<Exclude<Role, "">, typeof Inbox> = {
  inbox: Inbox,
  drafts: FileText,
  sent: Send,
  archive: Archive,
  junk: OctagonAlert,
  trash: Trash2,
};

function Mailbox() {
  const { me } = useMe();
  const toast = useToast();
  const nav = useNavigate();
  const [params, setParams] = useSearchParams();
  const folderName = params.get("folder") || "INBOX";
  const uid = Number(params.get("uid")) || 0;

  const [fl, setFl] = useState<FolderList | null>(null);
  const [list, setList] = useState<MessageList | null>(null);
  const [listErr, setListErr] = useState("");
  const [more, setMore] = useState(false);
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [checked, setChecked] = useState<Set<number>>(new Set());
  const [compose, setCompose] = useState<ComposeInit | null>(null);
  const [identities, setIdentities] = useState<Addr[]>([]);
  const [prefs, setPrefs] = useState<MailPrefs>({ signature: "", format: "markdown" });
  const inside = !!me.impersonation;
  const [drawer, setDrawer] = useState(false);
  const [dialog, setDialog] = useState<"" | "new" | "rename" | "delete" | "empty">("");
  const reqID = useRef(0);
  const shown = useRef(PAGE);
  const sig = useRef("");

  const folders = fl?.folders ?? [];
  const folder = folders.find((f) => f.name === folderName);
  const byRole = (r: Role) => folders.find((f) => f.role === r);

  const loadFolders = useCallback(async () => {
    try {
      const f = await get<FolderList>("/api/mail/folders");
      setFl(f);
      return f;
    } catch {
      return null;
    }
  }, []);

  const loadList = useCallback(
    async (count = PAGE) => {
      const id = ++reqID.current;
      setListErr("");
      try {
        const r = await get<MessageList>(`/api/mail/messages?${qs({ folder: folderName, limit: Math.min(count, 200), q: query })}`);
        if (id !== reqID.current) return;
        shown.current = Math.max(PAGE, r.messages.length);
        setList(r);
      } catch (e: any) {
        if (id === reqID.current) setListErr(e.message);
      }
    },
    [folderName, query],
  );

  const refresh = useCallback(() => {
    loadFolders();
    loadList(shown.current);
  }, [loadFolders, loadList]);

  useEffect(() => {
    loadFolders();
    get<Addr[]>("/api/mail/identities").then(setIdentities).catch(() => {});
    get<MailPrefs>("/api/mail/prefs").then(setPrefs).catch(() => {});
  }, [loadFolders]);

  useEffect(() => {
    setList(null);
    setChecked(new Set());
    shown.current = PAGE;
    loadList(PAGE);
  }, [loadList]);

  // Search as you type, a moment after typing stops.
  useEffect(() => {
    const t = setTimeout(() => setQuery(q.trim()), 300);
    return () => clearTimeout(t);
  }, [q]);

  // New mail: the folder list is cheap to poll; the message list only
  // reloads when the open folder changed.
  const poll = useCallback(async () => {
    const f = await loadFolders();
    const cur = f?.folders.find((x) => x.name === folderName);
    if (!cur) return;
    const s = `${cur.name}:${cur.total}:${cur.uid_next}:${cur.unread}`;
    if (sig.current && sig.current !== s && !query) loadList(shown.current);
    sig.current = s;
  }, [loadFolders, loadList, folderName, query]);
  usePoll(poll, 20000);
  useEffect(() => {
    if (folder) sig.current = `${folder.name}:${folder.total}:${folder.uid_next}:${folder.unread}`;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [folderName, fl === null]);

  const inbox = byRole("inbox");
  useEffect(() => {
    document.title = inbox?.unread ? `(${inbox.unread}) 收件箱 · Burrow` : "邮件 · Burrow";
    return () => {
      document.title = "Burrow";
    };
  }, [inbox?.unread]);

  function go(f: string, u = 0) {
    const p: Record<string, string> = { folder: f };
    if (u) p.uid = String(u);
    setParams(p);
    setDrawer(false);
  }
  function openFolder(f: string) {
    if (f !== folderName) {
      setQ("");
      setQuery("");
    }
    go(f);
  }

  const messages = list?.messages ?? [];

  /** After the open message left the folder: show the next one (or none). */
  function afterRemove(uids: number[]) {
    const gone = new Set(uids);
    if (uid && gone.has(uid)) {
      const i = messages.findIndex((m) => m.uid === uid);
      const rest = messages.filter((m) => !gone.has(m.uid));
      const next = window.matchMedia("(min-width: 768px)").matches ? rest[Math.min(i, rest.length - 1)] : undefined;
      go(folderName, next?.uid ?? 0);
    }
    setList((l) => (l ? { ...l, total: l.total - uids.length, messages: l.messages.filter((m) => !gone.has(m.uid)) } : l));
    setChecked(new Set());
    loadFolders();
  }

  async function run(fn: () => Promise<unknown>, ok?: string) {
    try {
      await fn();
      if (ok) toast(ok);
    } catch (e: any) {
      toast(e.message, "fail");
      refresh();
    }
  }

  function patch(uids: number[], p: Partial<Summary>) {
    const set = new Set(uids);
    setList((l) => (l ? { ...l, messages: l.messages.map((m) => (set.has(m.uid) ? { ...m, ...p } : m)) } : l));
  }

  async function moveTo(uids: number[], to: string, ok: string) {
    await run(async () => {
      await mailApi.move(folderName, uids, to);
      afterRemove(uids);
    }, ok);
  }

  async function remove(uids: number[]) {
    await run(async () => {
      const r = await mailApi.remove(folderName, uids);
      afterRemove(uids);
      toast(r.permanent ? `已彻底删除 ${uids.length} 封` : `已移到“已删除”`);
    });
  }

  async function setSeen(uids: number[], seen: boolean) {
    patch(uids, { seen });
    await run(async () => {
      await mailApi.flags(folderName, uids, seen ? ["seen"] : [], seen ? [] : ["seen"]);
      loadFolders();
    });
  }

  const mine = identities.map((i) => i.address).concat(me.address);

  async function onAction(a: ReaderAction, m: Message) {
    const one = [m.uid];
    switch (a) {
      case "reply":
      case "replyAll":
      case "forward":
        setCompose(composeFrom(a, m, mine, prefs));
        return;
      case "edit":
        setCompose(composeFrom("draft", m, mine, prefs));
        return;
      case "delete":
        return remove(one);
      case "archive": {
        const ar = byRole("archive");
        if (ar) return moveTo(one, ar.name, "已归档");
        return;
      }
      case "junk": {
        const j = byRole("junk");
        if (j) return moveTo(one, j.name, "已移到“垃圾邮件”");
        return;
      }
      case "notJunk":
        return moveTo(one, "INBOX", "已移回收件箱");
      case "toggleSeen":
        await setSeen(one, !m.seen);
        if (m.seen) go(folderName); // marked unread: back to the list
        return;
      case "flag":
      case "unflag":
        patch(one, { flagged: a === "flag" });
        return run(() => mailApi.flags(folderName, one, a === "flag" ? ["flagged"] : [], a === "flag" ? [] : ["flagged"]));
    }
  }

  const sidebar = (
    <nav aria-label="邮件文件夹" className="flex h-full flex-col gap-1 p-3">
      <div className="flex items-center justify-between px-2 pt-1 pb-3">
        <Logo />
        <Button className="lg:hidden" size="sm" variant="glass" iconOnly aria-label="关闭菜单" icon={<X size={16} />} onClick={() => setDrawer(false)} />
      </div>
      <Button
        variant="primary"
        size="lg"
        className="mb-2 w-full"
        icon={<PencilLine size={18} />}
        onClick={() => {
          setDrawer(false);
          setCompose(newCompose(prefs));
        }}
      >
        写邮件
      </Button>
      <div className="-mx-1 min-h-0 flex-1 overflow-y-auto px-1">
        {!fl ? (
          <Spinner className="m-3" />
        ) : (
          folders.map((f) => {
            const Icon = f.role ? roleIcon[f.role] : FolderIcon;
            const count = f.role === "drafts" ? f.total : f.role === "sent" || f.role === "trash" || f.role === "archive" ? 0 : f.unread;
            const active = f.name === folderName;
            return (
              <button
                key={f.name}
                type="button"
                onClick={() => openFolder(f.name)}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "flex min-h-10 w-full items-center gap-3 rounded-[12px] px-3 py-1.5 text-left text-[15px] font-medium transition-colors",
                  active ? "bg-white/85 text-label shadow-[0_1px_3px_rgb(0_0_0/0.08)]" : "text-label-2 hover:bg-black/[0.04] hover:text-label",
                )}
                style={{ paddingLeft: 12 + folderDepth(f.name) * 14 }}
              >
                <Icon size={18} aria-hidden className="shrink-0" />
                <span className="min-w-0 flex-1 truncate">{folderLabel(f)}</span>
                {count > 0 && (
                  <span className={cn("tabular text-[13px]", f.role === "inbox" ? "font-semibold text-accent-strong" : "text-label-2")} aria-label={`${count} 封${f.role === "drafts" ? "" : "未读"}`}>
                    {count}
                  </span>
                )}
              </button>
            );
          })
        )}
        <button
          type="button"
          onClick={() => setDialog("new")}
          className="mt-1 flex h-9 w-full items-center gap-3 rounded-[12px] px-3 text-[13px] text-label-2 hover:bg-black/[0.04] hover:text-label"
        >
          <FolderPlus size={16} aria-hidden />
          新建文件夹
        </button>
      </div>
      <div className="flex flex-col gap-1 border-t border-separator pt-3">
        {fl && (
          <div className="px-3 pb-2">
            <Meter used={fl.used_bytes} total={fl.quota_bytes} />
          </div>
        )}
        {inside ? (
          <button
            type="button"
            onClick={leaveMailbox}
            className="flex min-h-10 items-center gap-3 rounded-[12px] px-3 py-1.5 text-left text-[15px] font-medium text-label-2 hover:bg-black/[0.04] hover:text-label"
          >
            <Undo2 size={18} aria-hidden />
            <span className="flex min-w-0 flex-col leading-tight">
              <span>返回管理后台</span>
              <span className="truncate text-[12px] font-normal text-label-2">{me.impersonation!.actor}</span>
            </span>
          </button>
        ) : (
          <>
        <Link to="/account" className="flex min-h-10 items-center gap-3 rounded-[12px] px-3 py-1.5 text-[15px] font-medium text-label-2 hover:bg-black/[0.04] hover:text-label">
          <UserRound size={18} aria-hidden />
          <span className="flex min-w-0 flex-col leading-tight">
            <span>我的账户</span>
            <span className="truncate text-[12px] font-normal text-label-2">{me.address}</span>
          </span>
        </Link>
        {me.is_admin && (
          <Link to="/" className="flex h-10 items-center gap-3 rounded-[12px] px-3 text-[15px] font-medium text-label-2 hover:bg-black/[0.04] hover:text-label">
            <LayoutGrid size={18} aria-hidden />
            管理后台
          </Link>
        )}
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
          </>
        )}
      </div>
    </nav>
  );

  const title = folder ? folderLabel(folder) : folderName;
  const custom = folder && !folder.role;
  const sel = [...checked];

  return (
    <div className="flex h-full flex-col">
      {inside && <InsideBanner me={me} />}
    <div className="relative flex min-h-0 flex-1">
      <aside className="glass absolute inset-y-3 left-3 z-30 hidden w-[232px] rounded-[22px] lg:block">{sidebar}</aside>
      {drawer && (
        <div className="fixed inset-0 z-40 lg:hidden" onClick={() => setDrawer(false)}>
          <div className="absolute inset-0 bg-black/15" />
          <aside className="glass animate-in absolute inset-y-3 left-3 w-[260px] rounded-[22px]" onClick={(e) => e.stopPropagation()}>
            {sidebar}
          </aside>
        </div>
      )}

      <div className="flex h-full min-w-0 flex-1 flex-col lg:pl-[256px]">
        {/* Phone and tablet top bar. */}
        <div className={cn("glass sticky top-0 z-20 flex h-14 shrink-0 items-center gap-3 rounded-none border-x-0 border-t-0 px-3 lg:hidden", uid ? "max-md:hidden" : "")}>
          <Button size="md" variant="glass" iconOnly aria-label="打开文件夹" icon={<Menu size={18} />} onClick={() => setDrawer(true)} />
          <span className="min-w-0 flex-1 truncate text-[17px] font-semibold">{title}</span>
          <Button
            size="md"
            variant="primary"
            iconOnly
            aria-label="写邮件"
            icon={<PencilLine size={18} />}
            onClick={() => setCompose(newCompose(prefs))}
          />
        </div>

        <div className="flex min-h-0 flex-1 gap-3 md:p-3 lg:py-3 lg:pr-3 lg:pl-0">
          {/* Message list (content layer). */}
          <section
            aria-label={`${title}邮件列表`}
            className={cn(
              "flex min-h-0 w-full flex-col bg-surface md:w-[340px] md:shrink-0 md:rounded-[18px] md:shadow-[0_1px_2px_rgb(0_0_0/0.04),0_0_0_0.5px_rgb(0_0_0/0.04)] xl:w-[400px]",
              uid ? "max-md:hidden" : "",
            )}
          >
            <div className="flex flex-col gap-3 px-4 pt-4 pb-3">
              <div className="flex items-center gap-2">
                <h1 className="min-w-0 flex-1 truncate text-[22px] leading-tight font-semibold tracking-tight max-lg:hidden">{title}</h1>
                <span className="text-[13px] text-label-2 lg:hidden">{list ? `${list.total} 封` : ""}</span>
                <span className="flex-1 lg:hidden" />
                {(folder?.role === "trash" || folder?.role === "junk") && (folder?.total ?? 0) > 0 && (
                  <Button size="sm" variant="plain" onClick={() => setDialog("empty")}>
                    清空
                  </Button>
                )}
                {custom && <FolderMenu onRename={() => setDialog("rename")} onDelete={() => setDialog("delete")} />}
                <Button size="sm" variant="plain" className="!text-label-2" iconOnly aria-label="刷新" title="刷新" icon={<RefreshCw size={16} />} onClick={refresh} />
              </div>
              <SearchField value={q} onChange={setQ} placeholder="搜索发件人、收件人或主题" />
            </div>

            {checked.size > 0 && (
              <div className="glass-tinted mx-3 mb-2 flex flex-wrap items-center gap-1 rounded-[14px] p-1.5" role="toolbar" aria-label="批量操作">
                <span className="px-2 text-[13px] font-medium">已选 {checked.size} 封</span>
                <span className="flex-1" />
                <Button size="sm" variant="plain" className="!text-label" iconOnly aria-label="标为已读" title="标为已读" icon={<MailOpen size={16} />} onClick={() => setSeen(sel, true)} />
                <Button size="sm" variant="plain" className="!text-label" iconOnly aria-label="标为未读" title="标为未读" icon={<Mail size={16} />} onClick={() => setSeen(sel, false)} />
                {byRole("archive") && folder?.role !== "archive" && (
                  <Button size="sm" variant="plain" className="!text-label" iconOnly aria-label="归档" title="归档" icon={<Archive size={16} />} onClick={() => moveTo(sel, byRole("archive")!.name, `已归档 ${sel.length} 封`)} />
                )}
                <Button size="sm" variant="plain" className="!text-label" iconOnly aria-label="删除" title="删除" icon={<Trash2 size={16} />} onClick={() => remove(sel)} />
                <Button size="sm" variant="plain" className="!text-label" iconOnly aria-label="取消选择" title="取消选择" icon={<X size={16} />} onClick={() => setChecked(new Set())} />
              </div>
            )}

            <div className="min-h-0 flex-1 overflow-y-auto">
              <ErrorText>{listErr}</ErrorText>
              {!list ? (
                <div className="grid place-items-center py-16">
                  <Spinner size={22} />
                </div>
              ) : !messages.length ? (
                <Empty title={query ? "没有找到相关邮件" : emptyTitle(folder?.role)}>{query ? "只搜索当前文件夹的发件人、收件人和主题。" : emptyHint(folder?.role)}</Empty>
              ) : (
                <ul className="pb-2">
                  {messages.map((m) => (
                    <MessageRow
                      key={m.uid}
                      m={m}
                      role={folder?.role ?? ""}
                      active={m.uid === uid}
                      checked={checked.has(m.uid)}
                      selecting={checked.size > 0}
                      onOpen={() => {
                        if (folder?.role === "drafts") {
                          get<Message>(`/api/mail/message?${qs({ folder: folderName, uid: m.uid, peek: 1 })}`)
                            .then((full) => setCompose(composeFrom("draft", full, mine, prefs)))
                            .catch((e) => toast(e.message, "fail"));
                          return;
                        }
                        go(folderName, m.uid);
                      }}
                      onCheck={(v) =>
                        setChecked((c) => {
                          const n = new Set(c);
                          if (v) n.add(m.uid);
                          else n.delete(m.uid);
                          return n;
                        })
                      }
                    />
                  ))}
                  {!query && messages.length < (list?.total ?? 0) && (
                    <li className="flex justify-center p-3">
                      <Button
                        size="sm"
                        loading={more}
                        onClick={async () => {
                          setMore(true);
                          await loadList(messages.length + PAGE);
                          setMore(false);
                        }}
                      >
                        加载更多（还有 {(list?.total ?? 0) - messages.length} 封）
                      </Button>
                    </li>
                  )}
                </ul>
              )}
            </div>
          </section>

          {/* Reading pane (content layer). */}
          <section
            aria-label="邮件内容"
            className={cn(
              "flex min-h-0 min-w-0 flex-1 flex-col bg-surface md:rounded-[18px] md:shadow-[0_1px_2px_rgb(0_0_0/0.04),0_0_0_0.5px_rgb(0_0_0/0.04)]",
              uid ? "" : "max-md:hidden",
            )}
          >
            {uid ? (
              <Reader
                folder={folder}
                uid={uid}
                folders={folders}
                mine={mine}
                onBack={() => go(folderName)}
                onAction={onAction}
                onMove={(to, m) => moveTo([m.uid], to, `已移到“${folderLabel(folders.find((f) => f.name === to) ?? { name: to, role: "" })}”`)}
                onLoaded={(m) => {
                  // An admin inside the mailbox leaves messages unread.
                  if (!inside && !list?.messages.find((x) => x.uid === m.uid)?.seen) {
                    patch([m.uid], { seen: true });
                    loadFolders();
                  }
                }}
              />
            ) : (
              <div className="grid flex-1 place-items-center p-6 text-center">
                <div className="flex flex-col items-center gap-2 text-label-2">
                  <Mail size={40} strokeWidth={1.4} aria-hidden />
                  <p className="text-[15px]">选择一封邮件来阅读</p>
                </div>
              </div>
            )}
          </section>
        </div>
      </div>

      {compose && (
        <Compose
          init={compose}
          identities={identities.length ? identities : [{ name: me.display_name, address: me.address }]}
          draftsFolder={byRole("drafts")?.name ?? "Drafts"}
          onClose={() => setCompose(null)}
          onSaved={refresh}
          onSent={(warning) => {
            setCompose(null);
            if (warning) toast(warning, "fail");
            else toast("已发送");
            refresh();
          }}
        />
      )}

      <FolderDialog
        mode={dialog === "new" || dialog === "rename" ? dialog : ""}
        current={folderName}
        onClose={() => setDialog("")}
        onDone={(name) => {
          setDialog("");
          loadFolders();
          if (name) openFolder(name);
        }}
      />
      <Confirm
        open={dialog === "delete"}
        onClose={() => setDialog("")}
        title={`删除文件夹“${title}”？`}
        confirmLabel="删除"
        destructive
        onConfirm={() =>
          run(async () => {
            await post("/api/mail/folders/delete", { name: folderName });
            setDialog("");
            await loadFolders();
            openFolder("INBOX");
          }, "文件夹已删除")
        }
      >
        里面的邮件（包括子文件夹）会一起删除，不能恢复。
      </Confirm>
      <Confirm
        open={dialog === "empty"}
        onClose={() => setDialog("")}
        title={`清空“${title}”？`}
        confirmLabel="清空"
        destructive
        onConfirm={() =>
          run(async () => {
            await post("/api/mail/folders/empty", { name: folderName });
            setDialog("");
            go(folderName);
            refresh();
          }, "已清空")
        }
      >
        {folder?.total ?? 0} 封邮件会被彻底删除，不能恢复。
      </Confirm>
    </div>
    </div>
  );
}

/** Ends an admin's visit to this mailbox and goes back to the admin console. */
async function leaveMailbox() {
  try {
    const r = await post<{ restored: boolean; is_admin?: boolean }>("/api/auth/leave");
    window.location.assign(r.restored ? (r.is_admin ? "/mailboxes" : "/mail") : "/login");
  } catch {
    window.location.assign("/login");
  }
}

/** Always on screen while an admin is inside someone else's mailbox. */
function InsideBanner({ me }: { me: Me }) {
  const imp = me.impersonation!;
  const [now, setNow] = useState(() => Date.now() / 1000);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now() / 1000), 20000);
    return () => clearInterval(t);
  }, []);
  const left = Math.max(0, Math.round((imp.expires_at - now) / 60));
  const remain = left <= 0 ? "已到期" : left >= 60 ? `还剩 ${Math.floor(left / 60)} 小时 ${left % 60} 分` : `还剩 ${left} 分钟`;
  return (
    <div role="status" className="relative z-30 flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-warning/40 bg-[#fff6e0] px-4 py-2 text-[13px] text-warning-text">
      <DoorOpen size={16} aria-hidden className="shrink-0" />
      <p className="min-w-0 flex-1">
        <span className="font-semibold">你正在查看 {me.address} 的邮箱</span>
        <span className="max-sm:hidden">（管理员 {imp.actor}）· 打开邮件不会标为已读 · 所有操作都会记录</span> · {remain}
        {!me.active && " · 这个邮箱已停用"}
      </p>
      <Button size="sm" variant="glass" icon={<Undo2 size={14} />} onClick={leaveMailbox}>
        返回管理后台
      </Button>
    </div>
  );
}

function emptyTitle(role: Role | undefined) {
  switch (role) {
    case "inbox":
      return "收件箱是空的";
    case "drafts":
      return "没有草稿";
    case "sent":
      return "还没有发过邮件";
    case "junk":
      return "没有垃圾邮件";
    case "trash":
      return "没有删除的邮件";
    default:
      return "这个文件夹是空的";
  }
}

function emptyHint(role: Role | undefined): ReactNode {
  if (role === "inbox") return "新邮件到达后会自动出现在这里。";
  if (role === "trash") return "删除的邮件会先放在这里。";
  return null;
}

function MessageRow({ m, role, active, checked, selecting, onOpen, onCheck }: {
  m: Summary;
  role: Role;
  active: boolean;
  checked: boolean;
  selecting: boolean;
  onOpen: () => void;
  onCheck: (v: boolean) => void;
}) {
  // In Sent and Drafts the interesting name is the recipient.
  const outgoing = role === "sent" || role === "drafts";
  const who = outgoing ? (m.to.length ? m.to.map((a) => shortName(a)).join("、") : "（未写收件人）") : shortName(m.from);
  const unread = !m.seen && !outgoing;
  return (
    <li className="group relative px-2">
      <div
        className={cn(
          "relative flex items-start gap-3 rounded-[14px] py-2.5 pr-3 pl-2 transition-colors",
          active ? "bg-accent/10" : checked ? "bg-black/[0.04]" : "hover:bg-black/[0.03]",
        )}
      >
        <div className="relative flex w-9 shrink-0 flex-col items-center gap-1.5 pt-0.5">
          <span className={cn(selecting || checked ? "hidden" : "group-hover:hidden max-md:block")}>
            <Avatar a={outgoing ? m.to[0] : m.from} size={34} />
          </span>
          <input
            type="checkbox"
            checked={checked}
            onChange={(e) => onCheck(e.target.checked)}
            aria-label={`选择：${m.subject || "（无主题）"}`}
            className={cn("relative z-[1] m-2 h-[18px] w-[18px] accent-[#3291ff]", selecting || checked ? "block" : "hidden group-hover:block max-md:hidden")}
          />
        </div>
        <button type="button" onClick={onOpen} className="min-w-0 flex-1 text-left after:absolute after:inset-0 after:content-['']" aria-current={active ? "true" : undefined}>
          <span className="flex items-baseline gap-2">
            {unread && <span className="h-2 w-2 shrink-0 -translate-y-[1px] rounded-full bg-accent" aria-label="未读" />}
            <span className={cn("min-w-0 flex-1 truncate text-[15px]", unread ? "font-semibold" : "font-medium")}>{who}</span>
            <time className={cn("tabular shrink-0 text-[12px]", unread ? "font-semibold text-accent-strong" : "text-label-2")}>{listDate(m.date)}</time>
          </span>
          <span className="mt-0.5 flex items-center gap-1.5">
            <span className={cn("min-w-0 flex-1 truncate text-[14px]", unread ? "font-medium text-label" : "text-label")}>{m.subject || "（无主题）"}</span>
            {m.answered && <Reply size={13} className="shrink-0 text-label-2" aria-label="已回复" />}
            {m.forwarded && <Forward size={13} className="shrink-0 text-label-2" aria-label="已转发" />}
            {m.attachments && <Paperclip size={13} className="shrink-0 text-label-2" aria-label="有附件" />}
            {m.flagged && <Flag size={13} className="shrink-0 fill-warning text-warning" aria-label="有旗标" />}
          </span>
          {m.snippet && <span className="mt-0.5 line-clamp-2 text-[13px] leading-snug [overflow-wrap:anywhere] text-label-2">{m.snippet}</span>}
        </button>
      </div>
    </li>
  );
}

function FolderMenu({ onRename, onDelete }: { onRename: () => void; onDelete: () => void }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="relative">
      <Button size="sm" variant="plain" className="!text-label-2" iconOnly aria-label="文件夹操作" aria-expanded={open} icon={<Ellipsis size={16} />} onClick={() => setOpen((o) => !o)} />
      {open && (
        <>
          <div className="fixed inset-0 z-10" onClick={() => setOpen(false)} />
          <div role="menu" className="glass animate-in absolute top-9 right-0 z-20 flex w-36 flex-col rounded-[14px] !bg-[rgb(250_250_252/0.96)] p-1">
            <button role="menuitem" type="button" className="h-9 rounded-[10px] px-3 text-left text-[15px] hover:bg-black/[0.05]" onClick={() => (setOpen(false), onRename())}>
              重命名
            </button>
            <button role="menuitem" type="button" className="h-9 rounded-[10px] px-3 text-left text-[15px] text-critical-text hover:bg-black/[0.05]" onClick={() => (setOpen(false), onDelete())}>
              删除文件夹
            </button>
          </div>
        </>
      )}
    </div>
  );
}

function FolderDialog({ mode, current, onClose, onDone }: {
  mode: "" | "new" | "rename";
  current: string;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const [name, setName] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setName(mode === "rename" ? current : "");
    setErr("");
  }, [mode, current]);
  const isNew = mode === "new";
  return (
    <Dialog
      open={!!mode}
      onClose={onClose}
      title={isNew ? "新建文件夹" : "重命名文件夹"}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" type="submit" form="folder-form" loading={busy} icon={isNew ? <Plus size={16} /> : undefined}>
            {isNew ? "新建" : "保存"}
          </Button>
        </>
      }
    >
      <form
        id="folder-form"
        className="flex flex-col gap-3"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setErr("");
          try {
            if (isNew) await post("/api/mail/folders", { name });
            else await post("/api/mail/folders/rename", { name: current, new_name: name });
            onDone(name.trim());
          } catch (e: any) {
            setErr(e.message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <TextField label="名称" value={name} onChange={(e) => setName(e.target.value)} hint="用 / 分隔可以建子文件夹，例如“工作/2026”。手机上的邮件 App 也会看到它。" required />
        <ErrorText>{err}</ErrorText>
      </form>
    </Dialog>
  );
}
