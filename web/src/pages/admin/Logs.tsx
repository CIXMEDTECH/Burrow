import { ChevronDown } from "lucide-react";
import { useEffect, useState } from "react";
import { Button, Card, Empty, ErrorText, SearchField, Segmented, Select, Spinner, StatusIcon, cn } from "@/components/glass";
import { get } from "@/lib/api";
import { time } from "@/lib/format";
import type { LogEvent } from "@/lib/types";
import { PageHeader } from "@/pages/Shell";

const categories: Record<string, string> = {
  smtp: "收发信",
  imap: "IMAP",
  queue: "发信队列",
  auth: "登录",
  tls: "证书",
  setup: "设置",
  system: "系统",
};

const levelIcon = { info: "info", warn: "warn", error: "fail" } as const;

export function EventList({ events, compact }: { events: LogEvent[]; compact?: boolean }) {
  const [open, setOpen] = useState<number | null>(null);
  return (
    <ul className={cn("divide-y divide-separator", compact && "-my-2")}>
      {events.map((e) => (
        <li key={e.id} className="py-2.5">
          <div className="flex items-start gap-2.5">
            <span className="mt-[3px]" aria-label={e.level === "error" ? "错误" : e.level === "warn" ? "警告" : "信息"}>
              <StatusIcon status={levelIcon[e.level] ?? "info"} />
            </span>
            <div className="min-w-0 flex-1">
              <p className="text-[15px] break-words">{e.message}</p>
              <p className="text-[12px] text-label-2">
                {time(e.ts)} · {categories[e.category] ?? e.category}
              </p>
              {e.detail && !compact && (
                <>
                  <button type="button" onClick={() => setOpen(open === e.id ? null : e.id)} className="mt-1 inline-flex items-center gap-1 text-[12px] font-medium text-accent-strong">
                    详情 <ChevronDown size={12} className={cn("transition-transform", open === e.id && "rotate-180")} aria-hidden />
                  </button>
                  {open === e.id && <pre className="mt-1.5 overflow-x-auto rounded-[10px] bg-fill p-2.5 font-mono text-[12px] whitespace-pre-wrap">{e.detail}</pre>}
                </>
              )}
            </div>
          </div>
        </li>
      ))}
    </ul>
  );
}

export function Logs() {
  const [level, setLevel] = useState<"" | "warn" | "error">("");
  const [category, setCategory] = useState("");
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [events, setEvents] = useState<LogEvent[] | null>(null);
  const [more, setMore] = useState(false);
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(false);
  const limit = 100;

  useEffect(() => {
    const t = setTimeout(() => setQuery(q.trim()), 300);
    return () => clearTimeout(t);
  }, [q]);

  async function load(before = 0) {
    setLoading(true);
    try {
      const p = new URLSearchParams({ level, category, q: query, limit: String(limit) });
      if (before) p.set("before", String(before));
      const list = await get<LogEvent[]>(`/api/admin/events?${p}`);
      setEvents((prev) => (before && prev ? [...prev, ...list] : list));
      setMore(list.length === limit);
      setErr("");
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [level, category, query]);

  return (
    <>
      <PageHeader title="日志" subtitle="收发信、登录、证书等事件，保留 30 天。" />
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <SearchField className="min-w-60 flex-1" value={q} onChange={setQ} placeholder="搜索地址、IP 或内容" />
        <Segmented
          label="级别"
          value={level}
          onChange={setLevel}
          options={[
            { value: "", label: "全部" },
            { value: "warn", label: "警告" },
            { value: "error", label: "错误" },
          ]}
        />
        <Select aria-label="类别" value={category} onChange={(e) => setCategory(e.target.value)}>
          <option value="">全部类别</option>
          {Object.entries(categories).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </Select>
      </div>
      <ErrorText>{err}</ErrorText>
      <Card>
        {!events ? <Spinner /> : !events.length ? <Empty title="没有符合条件的日志" /> : <EventList events={events} />}
        {more && (
          <div className="mt-3 flex justify-center">
            <Button size="sm" loading={loading} onClick={() => load(events![events!.length - 1].id)}>
              加载更早的
            </Button>
          </div>
        )}
      </Card>
    </>
  );
}
