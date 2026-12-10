import { RotateCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { Button, Card, Empty, ErrorText, Segmented, Spinner, StatusBadge, useToast, type Status } from "@/components/glass";
import { del, get, post } from "@/lib/api";
import { bytes, relative, time } from "@/lib/format";
import type { QueueCounts, QueueItem } from "@/lib/types";
import { useAsync, usePoll } from "@/lib/useAsync";
import { PageHeader } from "@/pages/Shell";

type Filter = "" | "failed" | "sent" | "all";

const statusMap: Record<QueueItem["status"], { status: Status; label: string }> = {
  queued: { status: "pending", label: "等待重试" },
  sending: { status: "pending", label: "正在发送" },
  failed: { status: "fail", label: "发送失败" },
  sent: { status: "ok", label: "已送达" },
};

export function Queue() {
  const [filter, setFilter] = useState<Filter>("");
  const toast = useToast();
  const { data, error, reload } = useAsync(() => get<{ items: QueueItem[]; counts: QueueCounts }>(`/api/admin/queue?status=${filter}`), [filter]);
  usePoll(reload, 10000);
  const c = data?.counts;

  async function act(it: QueueItem, kind: "retry" | "delete") {
    try {
      if (kind === "retry") {
        await post(`/api/admin/queue/${it.id}/retry`);
        toast("已安排马上重试");
      } else {
        await del(`/api/admin/queue/${it.id}`);
        toast("已删除");
      }
      reload();
    } catch (e: any) {
      toast(e.message, "fail");
    }
  }

  return (
    <>
      <PageHeader title="发信队列" subtitle="发往外部的邮件先进入队列。对方暂时拒收时会自动重试，最长 5 天，之后退信给发件人。" />
      <div className="mb-4">
        <Segmented
          label="筛选"
          value={filter}
          onChange={setFilter}
          options={[
            { value: "", label: `进行中${c ? ` ${c.queued + c.sending}` : ""}` },
            { value: "failed", label: `失败${c ? ` ${c.failed}` : ""}` },
            { value: "sent", label: "已送达" },
            { value: "all", label: "全部" },
          ]}
        />
      </div>
      <ErrorText>{error}</ErrorText>
      {!data ? (
        <Spinner size={24} />
      ) : (
        <Card padded={false}>
          {!data.items.length ? (
            <Empty title={filter === "" ? "队列是空的" : "没有记录"}>{filter === "" ? "所有邮件都已经发出去了。" : undefined}</Empty>
          ) : (
            <ul className="divide-y divide-separator">
              {data.items.map((it) => {
                const st = statusMap[it.status];
                return (
                  <li key={it.id} className="flex flex-col gap-1.5 px-4 py-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="min-w-0 text-[15px] font-medium break-all">{it.rcpt_to}</span>
                      <StatusBadge status={st.status} label={st.label} />
                    </div>
                    <p className="text-[13px] text-label-2">
                      来自 <span className="break-all">{it.mail_from || "<>"}</span> · {bytes(it.size)} · {time(it.created_at)} 进入队列 · 已尝试 {it.attempts} 次
                      {it.status === "queued" && it.next_attempt_at ? ` · 下次 ${relative(it.next_attempt_at)}` : ""}
                    </p>
                    {it.last_error && it.status !== "sent" && (
                      <p className="rounded-[10px] bg-fill px-2.5 py-1.5 font-mono text-[12px] break-words text-label">{it.last_error}</p>
                    )}
                    {it.status !== "sent" && it.status !== "sending" && (
                      <div className="flex gap-2 pt-1">
                        <Button size="sm" icon={<RotateCw size={14} />} onClick={() => act(it, "retry")}>
                          立即重试
                        </Button>
                        <Button size="sm" variant="plain" className="!text-critical-text" icon={<Trash2 size={14} />} onClick={() => act(it, "delete")}>
                          删除
                        </Button>
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </Card>
      )}
    </>
  );
}
