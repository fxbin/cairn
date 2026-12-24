/**
 * [INPUT]: 用户选择的主 Run、明确关键词与查询范围。
 * [OUTPUT]: 脱敏历史片段、本页来源筛选和可展开的事件锚点；翻页失败保留当前已核验页，成功时接续仍在翻页按钮上的焦点。
 * [POS]: 证据面板中的显式搜索，不会将片段发送给模型。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ContextRecallCursor, ContextRecallHit, ContextRecallPage } from "../desktop/types";

const queryLimit = 128;

/** ContextRecallPanel 保持查询、分页和运行选择绑定，并忽略过期响应。 */
export default function ContextRecallPanel({ workspace, runId }: { workspace: string; runId: string }) {
  const [keyword, setKeyword] = useState("");
  const [chain, setChain] = useState(false);
  const [page, setPage] = useState<ContextRecallPage | null>(null);
  const [status, setStatus] = useState<"idle" | "loading" | "failed">("idle");
  const [source, setSource] = useState<"all" | ContextRecallHit["source"]>("all");
  const requests = useRef({ generation: 0, pending: false });
  const nextButton = useRef<HTMLButtonElement>(null);
  const pageSummary = useRef<HTMLParagraphElement>(null);
  const nextFocus = useRef<HTMLButtonElement | null>(null);
  useEffect(() => () => { requests.current.generation++; }, []);
  useLayoutEffect(() => {
    const previous = nextFocus.current;
    nextFocus.current = null;
    if (!previous) return;
    const ownerDocument = previous.ownerDocument;
    if (ownerDocument.activeElement === previous || (!previous.isConnected && ownerDocument.activeElement === ownerDocument.body)) {
      pageSummary.current?.focus();
    }
  }, [page]);

  const invalidate = () => {
    requests.current.generation++;
    requests.current.pending = false;
    nextFocus.current = null;
    setSource("all");
    setPage(null);
    setStatus("idle");
  };
  const query = keyword.trim();
  const queryValid = query.length > 0 && Array.from(query).length <= queryLimit;
  const search = async (cursor?: ContextRecallCursor) => {
    if (!queryValid || requests.current.pending) return;
    nextFocus.current = null;
    const request = ++requests.current.generation;
    requests.current.pending = true;
    // 翻页时保留原证据和按钮，只有新的一页核对成功才替换。
    if (!cursor) setPage(null);
    setStatus("loading");
    try {
      const value = await desktop.recallContext({ workspace, run_id: runId, query, include_chain: chain, cursor });
      if (requests.current.generation !== request) return;
      if (value.run_id !== runId) {
        setStatus("failed");
        return;
      }
      nextFocus.current = cursor && nextButton.current && nextButton.current.ownerDocument.activeElement === nextButton.current ? nextButton.current : null;
      setPage(value);
      setStatus("idle");
    } catch {
      if (requests.current.generation === request) setStatus("failed");
    } finally {
      if (requests.current.generation === request) requests.current.pending = false;
    }
  };

  const hits = page?.hits.filter((hit) => source === "all" || hit.source === source) ?? [];

  return <section className="wb-compaction-card" aria-label="历史搜索">
    <div className="wb-label">历史搜索</div>
    <p>检索任务和可见答复。结果不会自动送给模型。</p>
    <form onSubmit={(event) => { event.preventDefault(); void search(); }}>
      <label>历史关键词 <input value={keyword} onChange={(event) => { invalidate(); setKeyword(event.target.value); }} /></label>
      <label><input type="checkbox" checked={chain} onChange={(event) => { invalidate(); setChain(event.target.checked); }} /> 包含同会话的近期前驱</label>
      <button type="submit" className="wb-secondary" disabled={!queryValid || status === "loading"}>搜索历史</button>
    </form>
    {status === "loading" && <p role="status">{page ? "正在读取下一页…" : "正在搜索…"}</p>}
    {status === "failed" && <p role="status">{page ? "无法读取下一页，已保留当前页。" : "暂时无法读取所选范围的历史。"}</p>}
    {page && <>
      <label>本页来源 <select value={source} onChange={(event) => {
        const value = event.currentTarget.value;
        if (value === "all" || value === "task" || value === "assistant") setSource(value);
      }}>
        <option value="all">全部</option><option value="task">用户任务</option><option value="assistant">助手答复</option>
      </select></label>
      <p ref={pageSummary} role="status" tabIndex={-1}>{page.hits.length === 0 ? "本页没有匹配记录。" : `本页显示 ${hits.length} / ${page.hits.length} 条。`}</p>
      <ul>{hits.map((hit) => <li key={JSON.stringify([hit.run_id, hit.seq])}>
        <strong>{hit.source === "task" ? "用户任务" : "助手答复"}</strong>
        <p>{hit.excerpt}</p>
        <details>
          <summary>{hit.run_id === runId ? "当前运行" : "前驱运行"} · 事件 #{hit.seq} 来源</summary>
          <dl>
            <dt>运行 ID</dt><dd><code>{hit.run_id}</code></dd>
            <dt>事件哈希</dt><dd><code style={{ overflowWrap: "anywhere" }}>{hit.event_hash}</code></dd>
          </dl>
        </details>
      </li>)}</ul>
      {page.next && <button ref={nextButton} type="button" className="wb-secondary" aria-disabled={status === "loading" || undefined}
        onClick={() => void search(page.next)}>{status === "failed" ? "重试下一页" : "下一页"}</button>}
      {page.chain_limited && <p>仅搜索了近期会话前驱，较早的运行未包含在内。</p>}
    </>}
  </section>;
}
