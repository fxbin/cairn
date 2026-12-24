/**
 * [INPUT]: 当前冻结图、未填写或明确清空的所选输入节点与同工作区的制品摘要。
 * [OUTPUT]: 供确认的来源锚点、依赖及实际本地运算。
 * [POS]: 不调用模型、不保存结果、不启动任务或排期。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import WorkflowBuilderArtifactModelInput from "./WorkflowBuilderArtifactModelInput";
import { desktop } from "../desktop/client";
import type { BuilderArtifactInputExecution, BuilderArtifactInputRequest, BuilderArtifactInputReview, BuilderDataRunRequest } from "../desktop/types";

const states: Record<string, string> = {
  completed: "已计算", failed: "校验失败", waiting_human: "等待人工", blocked_by_dependency: "被上游阻断",
};

/** 将用户指定的唯一制品作为普通本地文本，预览后另行确认。 */
export default function WorkflowBuilderArtifactInput({ data, locked, onLock }: {
  data: BuilderDataRunRequest;
  locked: boolean;
  onLock: (locked: boolean) => void;
}) {
  const [modelBusy, setModelBusy] = useState(false);
  const [field, setField] = useState("");
  const [target, setTarget] = useState("");
  const [artifact, setArtifact] = useState("");
  const [review, setReview] = useState<{ request: BuilderArtifactInputRequest; view: BuilderArtifactInputReview } | null>(null);
  const [result, setResult] = useState<BuilderArtifactInputExecution | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const inFlight = useRef(false);
  const inputs = data.bindings.filter((binding) => binding.operation === "normalize_text");
  const ready = !!target && !!artifact.trim() && inputs.every((binding) => binding.node_id === target ? !binding.text : !!binding.text);
  const artifactData = { ...data, bindings: data.bindings.map((binding) =>
    binding.node_id === target && binding.operation === "normalize_text" && binding.text === "" ? { ...binding, text: undefined } : binding) };

  function change(set: (value: string) => void, value: string) {
    set(value);
    setReview(null);
    setResult(null);
    setError("");
  }

  async function submit(run: boolean) {
    if (!ready || locked || modelBusy || inFlight.current || (run && !review)) return;
    inFlight.current = true;
    onLock(true);
    setBusy(true);
    setError("");
    setReview(null);
    setResult(null);
    try {
      if (run && review) {
        const execution = await desktop.runStudioBuilderArtifactInput({ ...review.request, confirmed_digest: review.view.digest });
        if (execution.review_digest !== review.view.digest) throw new Error("unexpected result scope");
        setResult(execution);
      } else {
        const request = { ...artifactData, artifact_digest: artifact.trim(), target_node_id: target, source_field: field || undefined };
        const view = await desktop.previewStudioBuilderArtifactInput(request);
        if (!view.digest || view.target_node_id !== target || view.artifact_digest !== request.artifact_digest || (view.source_field ?? "") !== field ||
          view.data.draft_id !== data.draft_id || view.data.draft_revision !== data.revision || view.data.draft_digest !== data.draft_digest) {
          throw new Error("unexpected review scope");
        }
        setReview({ request, view });
      }
    } catch {
      setError(run ? "本地运算未完成。请重新核对制品摘要和冻结版本。" : "无法核验所选制品或输入。请检查当前工作区、制品摘要，并清空所选根节点的手填文本。");
    } finally {
      inFlight.current = false;
      setBusy(false);
      onLock(false);
    }
  }

  return <details>
    <summary>使用已保存的制品作为本地输入</summary>
    <p>清空要使用制品的那个输入，其他输入仍用上面填写的文本。此处确认本地运行不会向模型发送。</p>
    <fieldset disabled={busy || locked || modelBusy}>
      <label>使用制品的根节点 <select value={target} onChange={(event) => change(setTarget, event.target.value)}>
        <option value="">选择一个没有手填文本的节点</option>
        {inputs.map((input) => <option key={input.node_id} disabled={!!input.text} value={input.node_id}>{input.node_id}</option>)}
      </select></label>
      <label>本地制品摘要 <input maxLength={72} value={artifact} onChange={(event) => change(setArtifact, event.target.value)} /></label>
      <label>使用制品的哪一部分 <select value={field} onChange={(event) => change(setField, event.target.value)}>
        <option value="">完整制品</option>
        <option value="summary">仅摘要</option>
        <option value="key_points">仅要点列表</option>
        <option value="open_questions">仅疑问列表</option>
      </select></label>
      <p>选择单个字段时，需要已保存的固定 JSON 报告，只能本地运算。</p>
      <button type="button" disabled={!ready} onClick={() => void submit(false)}>核对制品来源与本地计划</button>
      {review && <section aria-label="本地制品来源">
        <p>来源尝试 {review.view.source_attempt_id}，草案 {review.view.source_draft_id} 版本 {review.view.source_draft_revision}，
          节点 {review.view.source_node_id}。用作当前节点 {review.view.target_node_id} 的文本。</p>
        <p><code>{review.view.artifact_digest}</code></p>
        {review.view.source_field && <p>所选字段：{review.view.source_field}；输入摘要：<code>{review.view.projected_input_digest}</code></p>}
        <ol>{review.view.data.steps.map((step) => <li key={step.node_id}>
          {step.node_id}：{step.operation || "等待人工"}
          {step.input_bytes !== undefined && <span>，输入 {step.input_bytes} 字节</span>}
        </li>)}</ol>
        <button type="button" onClick={() => void submit(true)}>确认使用该制品，本地运行一次</button>
      </section>}
    </fieldset>
    {ready && !field && <WorkflowBuilderArtifactModelInput key={JSON.stringify([target, artifact.trim()])}
      input={{ ...artifactData, artifact_digest: artifact.trim(), target_node_id: target }} locked={busy || locked}
      onLock={(next) => { setModelBusy(next); onLock(next); }} />}
    {busy && <p role="status">正在核对制品或运行本地流程</p>}
    {error && <p role="alert">{error}</p>}
    {result && <ol aria-label="制品本地运算结果">{result.results.map((step) => <li key={step.node_id}>
      {step.node_id}：{states[step.state] ?? "未知"}
      {step.output !== undefined && <pre>{step.output}</pre>}
    </li>)}</ol>}
  </details>;
}
