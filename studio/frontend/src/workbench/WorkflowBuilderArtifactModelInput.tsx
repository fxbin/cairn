/**
 * [INPUT]: 明确选择的本地制品、冻结根节点与单一模型汇总节点。
 * [OUTPUT]: 可核对的制品来源、出站消息和实际结果。
 * [POS]: 需要另外明确发送，与本地运算互不授权；不重送或排期。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderArtifactInputRequest, BuilderArtifactModelReview, BuilderModelDataExecution } from "../desktop/types";

const states: Record<string, string> = {
  completed: "已处理", failed: "处理失败", waiting_human: "等待人工", blocked_by_dependency: "被上游阻断",
};

/** 明确选择使制品进入第二阶段，预览完整范围后才能操作。 */
export default function WorkflowBuilderArtifactModelInput({ input, locked, onLock }: {
  input: BuilderArtifactInputRequest;
  locked: boolean;
  onLock: (locked: boolean) => void;
}) {
  const [node, setNode] = useState("");
  const [review, setReview] = useState<{ request: BuilderArtifactInputRequest; view: BuilderArtifactModelReview } | null>(null);
  const [result, setResult] = useState<BuilderModelDataExecution | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const choices = input.bindings.filter((binding) => binding.operation === "join_text");

  async function submit(send: boolean) {
    if (locked || inFlight.current || !choices.some((choice) => choice.node_id === node) || (send && !review)) return;
    inFlight.current = true;
    setBusy(true);
    onLock(true);
    setReview(null);
    setResult(null);
    setError("");
    try {
      if (send && review) {
        const output = await desktop.runStudioBuilderArtifactModelInput({ ...review.request, confirmed_digest: review.view.digest });
        if (output.review_digest !== review.view.digest) throw new Error("scope mismatch");
        setResult(output);
      } else {
        const request = { ...input, bindings: input.bindings.map((binding) =>
          binding.node_id === node && binding.operation === "join_text" ? { ...binding, operation: "summarize_with_model" } : binding) };
        const view = await desktop.previewStudioBuilderArtifactModelInput(request);
        if (!view.digest || !view.destination || !view.payload || view.artifact_digest !== input.artifact_digest ||
          view.target_node_id !== input.target_node_id || view.data.draft_id !== input.draft_id ||
          view.data.draft_revision !== input.revision || view.data.draft_digest !== input.draft_digest ||
          !view.data.steps.some((step) => step.node_id === node && step.operation === "summarize_with_model")) {
          throw new Error("unexpected outgoing scope");
        }
        setReview({ request, view });
      }
    } catch {
      setError(send ? "未能确认本次结果。不要自动重试；重新核对发送范围再决定。" :
        "无法预览。请检查制品是否是该汇总节点的依赖，以及原生宿主是否已明确启用准入模型。");
    } finally {
      inFlight.current = false;
      setBusy(false);
      onLock(false);
    }
  }

  return choices.length > 0 ? <details>
    <summary>另行审阅使用模型汇总该制品</summary>
    <p>与本地运算分开。仅在下面另行确认发送时，模型才会收到所展示的内容。不调用工具或自动重发。</p>
    <fieldset disabled={busy || locked}>
      <label>使用制品的汇总节点 <select value={node} onChange={(event) => {
        setNode(event.target.value); setReview(null); setResult(null); setError("");
      }}>
        <option value="">请选择</option>
        {choices.map((choice) => <option key={choice.node_id} value={choice.node_id}>{choice.node_id}</option>)}
      </select></label>
      <button type="button" disabled={!node} onClick={() => void submit(false)}>预览制品来源与模型消息</button>
      {review && <section aria-label="制品模型发送范围">
        <p>来源尝试 {review.view.source_attempt_id}，草案 {review.view.source_draft_id} 版本 {review.view.source_draft_revision}，
          节点 {review.view.source_node_id}，用于目标输入 {review.view.target_node_id}。</p>
        <p>模型：{review.view.model}；目的地：<code>{review.view.destination}</code></p>
        <h4>固定的汇总要求</h4><pre>{review.view.instruction}</pre>
        <h4>实际将发送的前序文本</h4><pre>{review.view.payload}</pre>
        <button type="button" onClick={() => void submit(true)}>确认按此范围发送并运行一次</button>
      </section>}
    </fieldset>
    {busy && <p role="status">正在核对或处理模型消息</p>}
    {error && <p role="alert">{error}</p>}
    {result && <ol aria-label="制品模型运算结果">{result.results.map((step) => <li key={step.node_id}>
      {step.node_id}：{states[step.state] ?? "未知"}
      {step.output !== undefined && <pre>{step.output}</pre>}
    </li>)}</ol>}
  </details> : null;
}
