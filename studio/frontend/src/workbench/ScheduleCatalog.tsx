/**
 * [INPUT]: 当前工作区与显式打开或翻页操作。
 * [OUTPUT]: 展示冻结调度登记，区分加载、无登记和读取失败。
 * [POS]: 工作流页只读入口，不提交确认或运行操作。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
import ScheduleDetail from "./ScheduleDetail";
import { desktop } from "../desktop/client";
import type { ScheduleCatalogPage } from "../desktop/types";

/** 读取当前工作区的登记页，离开或切换后丢弃旧请求。 */
export default function ScheduleCatalog({ workspace, onOpenRun }: { workspace: string; onOpenRun: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<ScheduleCatalogPage | null>(null);
  const [cursor, setCursor] = useState<string>();
  const [error, setError] = useState(false);
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    if (!open) return;
    let current = true;
    void desktop.listScheduleRegistrations({ workspace, cursor }).then(
      (result) => {
        if (current) setPage(result);
      },
      () => {
        if (current) setError(true);
      },
    );
    return () => { current = false; };
  }, [workspace, open, cursor, refresh]);

  function reset() {
    setError(false);
    setPage(null);
    setCursor(undefined);
    setRefresh((n) => n + 1);
  }

  return (
    <details className="wb-wf-history-list" onToggle={(event) => {
      const next = event.currentTarget.open;
      setOpen(next);
      if (next) reset();
    }}>
      <summary>调度登记</summary>
      {open && (
        <>
          <p>这里只显示登记时记录的首个时刻，不代表调度已启用，也不显示运行结果。</p>
          {error && <p role="alert">无法读取当前工作区的调度登记。</p>}
          {!page && !error && <p role="status">正在读取调度登记…</p>}
          {page?.registrations.length === 0 && <p>没有更多调度登记。</p>}
          {page && page.registrations.length > 0 && (
            <ul aria-label="当前页调度登记">
              {page.registrations.map((entry) => (
                <li key={entry.id}>
                  <strong>{entry.id}</strong> · 任务 {entry.task_id}（修订 {entry.task_revision}） ·{" "}
                  <time dateTime={entry.first_at}>{entry.first_at}</time>
                  <ScheduleDetail workspace={workspace} scheduleId={entry.id} onOpenRun={onOpenRun} />
                </li>
              ))}
            </ul>
          )}
          <div className="wb-wf-history-actions">
            {page?.next_cursor && (
              <button type="button" onClick={() => {
                setCursor(page.next_cursor);
                setPage(null);
                setError(false);
              }}>下一页</button>
            )}
            <button type="button" onClick={reset}>刷新登记</button>
          </div>
        </>
      )}
    </details>
  );
}
