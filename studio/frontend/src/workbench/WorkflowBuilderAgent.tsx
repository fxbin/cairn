/**
 * [INPUT]: 当前工作区的冻结版本及原生宿主返回的审阅。
 * [OUTPUT]: 保留最近一次确认请求的启动标识；持久 Workflow 和 Run 事实独立展示。
 * [POS]: 不自动发送、重试、排期或跳过人工门。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderAgentRequest, BuilderAgentReview, BuilderReviewView, StudioBuilderAgentResult } from "../desktop/types";

export default function WorkflowBuilderAgent({ workspace, draft, onOpenRun, onOutcome }: {
  workspace: string;
  draft: BuilderReviewView;
  onOpenRun?: (id: string) => void;
  onOutcome?: () => void;
}) {
  const [review, setReview] = useState<{ request: BuilderAgentRequest; view: BuilderAgentReview } | null>(null);
  const [result, setResult] = useState<StudioBuilderAgentResult | null>(null);
  const [busy, setBusy] = useState<"preview" | "launch" | null>(null);
  const [message, setMessage] = useState("");
  const [lastLaunchID, setLastLaunchID] = useState("");
  const lock = useRef(false);

  async function preview() {
    if (lock.current) return;
    lock.current = true;
    setBusy("preview"); setMessage(""); setReview(null); setResult(null);
    try {
      const request = { workspace, draft_id: draft.id, revision: draft.revision, launch_id: "studio-" + crypto.randomUUID() };
      const view = await desktop.previewStudioBuilderAgent(request);
      if (!view.digest || view.draft_digest !== draft.review.digest || view.selection.draft_id !== request.draft_id ||
          view.selection.revision !== request.revision || view.selection.launch_id !== request.launch_id) {
        throw new Error("unverified Agent review");
      }
      setReview({ request, view });
    } catch {
      setMessage("无法审阅。请检查原生 Studio 是否单独启用了已准入的 Agent 预设，以及草案是否只含支持的节点和末尾人工门。");
    } finally {
      setBusy(null); lock.current = false;
    }
  }

  async function start() {
    if (!review || lock.current) return;
    lock.current = true;
    setBusy("launch"); setMessage(""); setReview(null);
    setLastLaunchID(review.request.launch_id);
    try {
      const receipt = await desktop.startStudioBuilderAgent({ ...review.request, confirmed_digest: review.view.digest });
      if (!receipt.outcome.view.workflow_id) throw new Error("unverified Agent receipt");
      setResult(receipt);
    } catch {
      setMessage("未能确认本次启动的结果。请先在工作流历史中核对，不要重复提交。");
    } finally {
      setBusy(null); lock.current = false; onOutcome?.();
    }
  }

  const view = result?.outcome.view;
  return <details>
    <summary>运行一次已审阅 Agent 工作流</summary>
    <p>需在原生 Studio 显式启动。预览不会调用模型，也不会启动周期任务。</p>
    <button type="button" disabled={busy !== null} onClick={() => void preview()}>审阅 Agent 的发送范围</button>
    {busy && <p role="status">{busy === "launch" ? "等待运行回执…" : "读取固定版本…"}</p>}
    {message && <p role="alert">{message}</p>}
    {lastLaunchID && <p>本窗口最近一次确认请求的启动标识：<code>{lastLaunchID}</code>（仅请求标识，不证明已启动；可用 <code>cairn workflow builder-agent-status</code> 核对该标识）</p>}
    {review && <div>
      <p>工作区：{review.view.workspace}；草案：{review.request.draft_id} / 版本 {review.request.revision}</p>
      <p>目的地：{review.view.destination}；模型：{review.view.model}；预设：{review.view.selection.preset}</p>
      <p>{review.view.data_scope}</p>
      <p>本次启动标识：<code>{review.request.launch_id}</code></p>
      <ol aria-label="将实际执行的 Agent 节点">{review.view.nodes.map((node) => <li key={node.id}>
        <strong>{node.id}</strong>（{node.kind === "accept" ? "人工验收" : "只读 Agent"}）
        {node.prompt && <p>{node.prompt}</p>}
        {Boolean(node.inputs?.length) && <p>只接收上游：{node.inputs?.join("、")}</p>}
      </li>)}</ol>
      <button type="button" disabled={busy !== null} onClick={() => void start()}>确认范围并启动一次</button>
    </div>}
    {view && <div role="status">
      <p>工作流 <code>{view.workflow_id}</code>：{view.phase === "waiting_human" ? "等待人工验收" : (view.finish_state ?? view.phase ?? "已记录")}</p>
      {result?.interrupted && <p>推进已中断。请在工作流历史中核对现有状态，未自动重试。</p>}
      <ul>{view.steps.map(({ id, state, run_id }) => <li key={id}>{id}：{state}
        {run_id && (onOpenRun
          ? <button type="button" onClick={() => onOpenRun(run_id)}>查看 Run {run_id}</button>
          : <code>{run_id}</code>)}
      </li>)}</ul>
    </div>}
  </details>;
}
