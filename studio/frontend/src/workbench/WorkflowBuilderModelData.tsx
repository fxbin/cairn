/**
 * [INPUT]: 已冻结版本、手工文本和单一汇总节点。
 * [OUTPUT]: 目的地、实际发出的两条消息及运算结果。
 * [POS]: 单独确认才发送，无工具、回执、任务或排期。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderDataRunRequest, BuilderModelDataExecution, BuilderModelDataReview } from "../desktop/types";

const labels: Record<string, string> = {
  completed: "已处理", failed: "处理失败", waiting_human: "等待人工", blocked_by_dependency: "被上游阻断",
};

/** 模型处理与本地计算分开审阅；父组件在输入变化时重建本组件。 */
export default function WorkflowBuilderModelData({ data, availableNodes, locked, onLock }: {
  data: BuilderDataRunRequest;
  availableNodes: string[];
  locked: boolean;
  onLock: (locked: boolean) => void;
}) {
  const [node, setNode] = useState("");
  const [review, setReview] = useState<{ request: BuilderDataRunRequest; view: BuilderModelDataReview } | null>(null);
  const [result, setResult] = useState<BuilderModelDataExecution | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);

  async function submit(send: boolean) {
    if (locked || inFlight.current || !availableNodes.includes(node) || (send && !review)) return;
    inFlight.current = true;
    onLock(true);
    setBusy(true);
    setError("");
    setReview(null);
    setResult(null);
    try {
      if (send && review) {
        const execution = await desktop.runStudioBuilderModelData({ ...review.request, confirmed_digest: review.view.digest });
        if (execution.review_digest !== review.view.digest) throw new Error("scope mismatch");
        setResult(execution);
      } else {
        const request = { ...data, bindings: data.bindings.map((binding) =>
          binding.node_id === node && binding.operation === "join_text" ? { ...binding, operation: "summarize_with_model" } : binding) };
        const view = await desktop.previewStudioBuilderModelData(request);
        if (!view.digest || !view.destination || !view.payload || view.data.draft_id !== request.draft_id ||
          view.data.draft_revision !== request.revision || view.data.draft_digest !== request.draft_digest ||
          !view.data.steps.some((step) => step.node_id === node && step.operation === "summarize_with_model")) {
          throw new Error("scope mismatch");
        }
        setReview({ request, view });
      }
    } catch {
      setError(send ? "未能确认本次处理结果。不要自动重试；重新预览后再决定。" :
        "未能预览。请确认原生宿主已独立启用已准入的 Chat Completions 模型，以及前序输入有效。");
    } finally {
      inFlight.current = false;
      setBusy(false);
      onLock(false);
    }
  }

  return <details>
    <summary>使用模型汇总（可选）</summary>
    <p>只替换一个汇总步骤。模型仅接收该步骤的前序文本，不读取项目、不开工具、不保存内容或启动排期。</p>
    <fieldset disabled={busy || locked}>
      <label>使用模型的汇总节点 <select value={node} onChange={(event) => {
        setNode(event.target.value);
        setReview(null); setResult(null); setError("");
      }}>
        <option value="">选择一个</option>
        {availableNodes.map((id) => <option key={id} value={id}>{id}</option>)}
      </select></label>
      <button type="button" disabled={!node} onClick={() => void submit(false)}>预览确切发送内容</button>
      {review && <section aria-label="模型发送范围">
        <p>目的地：<code>{review.view.destination}</code>，模型：{review.view.model}。下方是仅有的两条文本消息。</p>
        <h4>固定的汇总要求</h4><pre>{review.view.instruction}</pre>
        <h4>实际发送的前序文本（JSON）</h4><pre>{review.view.payload}</pre>
        <button type="button" onClick={() => void submit(true)}>确认向该模型发送并运行一次</button>
      </section>}
    </fieldset>
    {busy && <p role="status">正在处理模型汇总请求</p>}
    {error && <p role="alert">{error}</p>}
    {result && <ol aria-label="模型流程实际结果">{result.results.map((step) => <li key={step.node_id}>
      <strong>{step.node_id}</strong>：{labels[step.state] ?? "未知"}
      {step.blocked_by?.length ? <span>（{step.blocked_by.join("、")}）</span> : null}
      {step.output !== undefined && <pre>{step.output}</pre>}
    </li>)}</ol>}
  </details>;
}
