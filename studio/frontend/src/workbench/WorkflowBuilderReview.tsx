/**
 * [INPUT]: 当前工作区、固定草案 ID/修订及用户另填的时间规则。
 * [OUTPUT]: 分层依赖、人工节点、时间窗口；无确认或启动。
 * [POS]: 工作流页只读审阅，结果不会自动进入对话或运行。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderReviewView, BuilderTimingReviewView } from "../desktop/types";

/** 先查看冻结版本，再以该版本和摘要预览手填时隙。 */
export default function WorkflowBuilderReview({ workspace }: { workspace: string }) {
  const [draftId, setDraftId] = useState("");
  const [revision, setRevision] = useState("");
  const [first, setFirst] = useState("");
  const [interval, setInterval] = useState("");
  const [window, setWindow] = useState("");
  const [count, setCount] = useState("");
  const [draft, setDraft] = useState<BuilderReviewView | null>(null);
  const [timing, setTiming] = useState<BuilderTimingReviewView | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const version = Number(revision);
  const validVersion = draftId.trim() !== "" && Number.isSafeInteger(version) && version > 0;
  const nodes = new Map(draft?.review.draft.nodes.map((node) => [node.id, node]));
  const labels: Record<string, string> = {
    analyse: "分析", summarize: "整理", verify: "验证", human: "人工审批",
  };

  function clearTiming() {
    setTiming(null);
    setError("");
  }

  function clearDraft() {
    setDraft(null);
    clearTiming();
  }

  async function read() {
    if (!validVersion || busy) return;
    clearDraft();
    setBusy(true);
    try {
      const request = { workspace, draft_id: draftId.trim(), revision: version };
      const result = await desktop.readWorkflowBuilderReview(request);
      if (result.id !== request.draft_id || result.revision !== request.revision || !result.review.review_only) {
        throw new Error("unverified draft");
      }
      setDraft(result);
    } catch {
      setError("未读取到这个冻结版本。请核对当前工作区、草案 ID 和版本号。");
    } finally {
      setBusy(false);
    }
  }

  async function preview() {
    if (!draft || busy) return;
    clearTiming();
    const at = new Date(first);
    if (!Number.isFinite(at.getTime())) {
      setError("请选择有效的本地首次时间。");
      return;
    }
    setBusy(true);
    try {
      setTiming(await desktop.previewWorkflowBuilderTiming({
        workspace, draft_id: draft.id, revision: draft.revision, draft_digest: draft.review.digest,
        first_at: at.toISOString(), interval_minutes: Number(interval), window_minutes: Number(window), count: Number(count),
      }));
    } catch {
      setError("无法预览。请核对时间窗口：最多 8 次，全部须在未来 24 小时内。");
    } finally {
      setBusy(false);
    }
  }

  return (
    <details className="wb-wf-history-record">
      <summary>流程草案与排期预览</summary>
      <p>查看此工作区已保存的固定版本。这里不会注册排期、授予权限或启动任务。</p>
      <fieldset disabled={busy}>
        <label>草案 ID <input value={draftId} onChange={(event) => { setDraftId(event.target.value); clearDraft(); }} /></label>
        <label>版本 <input type="number" min="1" step="1" value={revision} onChange={(event) => { setRevision(event.target.value); clearDraft(); }} /></label>
        <button type="button" disabled={!validVersion} onClick={() => void read()}>查看版本</button>
        {draft && (
          <>
            <h3>{draft.review.draft.name}（版本 {draft.revision}）</h3>
            <ol aria-label="流程依赖层">
              {draft.review.dependency_waves.map((wave, index) => (
                <li key={wave.join(":")}>
                  第 {index + 1} 层
                  <ul>{wave.map((id) => {
                    const node = nodes.get(id);
                    return <li key={id}><strong>{id}</strong> {node && labels[node.kind]}：{node?.goal}
                      {Boolean(node?.depends_on?.length) && <span>（依赖 {node?.depends_on?.join("、")}）</span>}
                    </li>;
                  })}</ul>
                </li>
              ))}
            </ol>
            <label>首次时间（本地） <input type="datetime-local" value={first} onChange={(event) => { setFirst(event.target.value); clearTiming(); }} /></label>
            <label>间隔（分钟） <input type="number" min="1" max="1440" value={interval} onChange={(event) => { setInterval(event.target.value); clearTiming(); }} /></label>
            <label>窗口（分钟） <input type="number" min="1" max="1440" value={window} onChange={(event) => { setWindow(event.target.value); clearTiming(); }} /></label>
            <label>次数 <input type="number" min="2" max="8" value={count} onChange={(event) => { setCount(event.target.value); clearTiming(); }} /></label>
            <button type="button" disabled={!first || !interval || !window || !count} onClick={() => void preview()}>预览时间窗口</button>
            {timing && <ol aria-label="时间窗口（本地）">{timing.slots.map((slot) => (
              <li key={slot.index}><time dateTime={slot.at}>{new Date(slot.at).toLocaleString()}</time> 至 <time dateTime={slot.expires_at}>{new Date(slot.expires_at).toLocaleString()}</time>（不含结束时刻）</li>
            ))}</ol>}
          </>
        )}
      </fieldset>
      {busy && <p role="status">正在读取</p>}
      {error && <p role="alert">{error}</p>}
    </details>
  );
}
