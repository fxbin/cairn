/**
 * [INPUT]: 用户选择的主 Run、明确关键词与查询范围。
 * [OUTPUT]: 当前或同会话前驱中的脱敏历史片段和来源位置。
 * [POS]: 证据面板中的显式搜索，不会将片段发送给模型。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ContextRecallCursor, ContextRecallPage } from "../desktop/types";

const queryLimit = 128;

/** ContextRecallPanel 保持查询、分页和运行选择绑定，并忽略过期响应。 */
export default function ContextRecallPanel({ workspace, runId }: { workspace: string; runId: string }) {
  const [keyword, setKeyword] = useState("");
  const [chain, setChain] = useState(false);
  const [page, setPage] = useState<ContextRecallPage | null>(null);
  const [status, setStatus] = useState<"idle" | "loading" | "failed">("idle");
  const requests = useRef(0);
  useEffect(() => () => { requests.current++; }, []);

  const invalidate = () => {
    requests.current++;
    setPage(null);
    setStatus("idle");
  };
  const query = keyword.trim();
  const queryValid = query.length > 0 && Array.from(query).length <= queryLimit;
  const search = async (cursor?: ContextRecallCursor) => {
    if (!queryValid) return;
    const request = ++requests.current;
    setPage(null);
    setStatus("loading");
    try {
      const value = await desktop.recallContext({ workspace, run_id: runId, query, include_chain: chain, cursor });
      if (requests.current !== request) return;
      if (value.run_id !== runId) {
        setStatus("failed");
        return;
      }
      setPage(value);
      setStatus("idle");
    } catch {
      if (requests.current === request) setStatus("failed");
    }
  };

  return <section className="wb-compaction-card" aria-label="历史搜索">
    <div className="wb-label">历史搜索</div>
    <p>检索任务和可见答复。结果不会自动送给模型。</p>
    <form onSubmit={(event) => { event.preventDefault(); void search(); }}>
      <label>历史关键词 <input value={keyword} onChange={(event) => { invalidate(); setKeyword(event.target.value); }} /></label>
      <label><input type="checkbox" checked={chain} onChange={(event) => { invalidate(); setChain(event.target.checked); }} /> 包含同会话的近期前驱</label>
      <button type="submit" className="wb-secondary" disabled={!queryValid || status === "loading"}>搜索历史</button>
    </form>
    {status === "loading" && <p role="status">正在搜索…</p>}
    {status === "failed" && <p role="status">暂时无法读取所选范围的历史。</p>}
    {page && <>
      {page.hits.length === 0 && <p role="status">本页没有匹配记录。</p>}
      <ul>{page.hits.map((hit) => <li key={JSON.stringify([hit.run_id, hit.seq])}>
        <span title={hit.event_hash}>运行 {hit.run_id} · 事件 #{hit.seq} · {hit.source === "task" ? "任务" : "答复"}</span>
        <p>{hit.excerpt}</p>
      </li>)}</ul>
      {page.next && <button type="button" className="wb-secondary" onClick={() => void search(page.next)}>下一页</button>}
      {page.chain_limited && <p>仅搜索了近期会话前驱，较早的运行未包含在内。</p>}
    </>}
  </section>;
}
