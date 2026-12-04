/**
 * [INPUT]: 当前工作区和操作者明确填写的尝试 ID。
 * [OUTPUT]: 冷读核验后的请求状态与节点摘要，未确认时不推断是否已发送。
 * [POS]: 不调用模型，不恢复或重发。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderModelArtifact, BuilderModelAttemptResult } from "../desktop/types";

const labels: Record<string, string> = {
  completed: "已处理", failed: "处理失败", waiting_human: "等待人工", blocked_by_dependency: "被上游阻断",
};

/** 只有明确查找才读取一次，不把缺少结果解释成尚未发送。 */
export default function BuilderModelAttemptStatus({ workspace }: { workspace: string }) {
  const [artifactID, setArtifactID] = useState("");
  const [artifact, setArtifact] = useState<BuilderModelArtifact | null>(null);
  const [attempt, setAttempt] = useState("");
  const [result, setResult] = useState<BuilderModelAttemptResult | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);

  async function read() {
    const id = attempt.trim();
    if (!id || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setResult(null);
    setArtifact(null);
    setArtifactID("");
    setError("");
    try {
      const value = await desktop.readStudioBuilderModelAttempt({ workspace, attempt_id: id });
      if (value.attempt_id !== id) throw new Error("attempt mismatch");
      setResult(value);
    } catch {
      setError("无法核验该尝试记录。数据不足时，不能据此断定请求没有发出。");
    } finally {
      setBusy(false);
      inFlight.current = false;
    }
  }

  async function readArtifact() {
    const digest = artifactID.trim();
    if (!result || !digest || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setArtifact(null);
    try {
      const value = await desktop.readStudioBuilderModelArtifact({ workspace, attempt_id: result.attempt_id, digest });
      if (value.attempt_id !== result.attempt_id || value.node_id !== result.model_node_id || value.output_format !== result.output_format ||
        !result.nodes?.some((node) => node.node_id === value.node_id && node.output_digest === value.output_digest)) {
        throw new Error("artifact provenance mismatch");
      }
      setArtifact(value);
    } catch {
      setError("找不到与这次尝试匹配的产出制品。");
    } finally {
      setBusy(false);
      inFlight.current = false;
    }
  }

  return <details>
    <summary>模型尝试记录</summary>
    <p>查询同一工作区明确保存的摘要不会向模型发送内容。记录不含原文，不支持补发。</p>
    <label>尝试 ID <input maxLength={128} value={attempt} disabled={busy} onChange={(event) => {
      setAttempt(event.target.value); setResult(null); setArtifact(null); setArtifactID(""); setError("");
    }} /></label>
    <button type="button" disabled={!attempt.trim() || busy} onClick={() => void read()}>查找尝试记录</button>
    {error && <p role="alert">{error}</p>}
    {result && <>
      <p>草案 {result.draft_id}（版本 {result.draft_revision}），模型节点 {result.model_node_id}。{result.output_format === "summary_v1" && "固定 JSON 摘要。"}</p>
      <p>本地记号时间：<time dateTime={result.started_at}>{new Date(result.started_at).toLocaleString()}</time></p>
      {result.state === "outbound_unconfirmed" && <p role="status">已记录发送前的记号，但无法确认是否已发出或返回。相同 ID 不会重发。</p>}
      {result.state === "results_recorded" && <ol aria-label="已核验节点摘要">
        {result.nodes?.map((node) => <li key={node.node_id}>{node.node_id}：{labels[node.state] ?? "状态未知"}
          {node.output_digest && <code>{node.output_digest}</code>}
        </li>)}
      </ol>}
      {result.state === "results_recorded" && <>
        <label>已另存的制品摘要 <input maxLength={72} value={artifactID} disabled={busy} onChange={(event) => {
          setArtifactID(event.target.value); setArtifact(null); setError("");
        }} /></label>
        <button type="button" disabled={busy || !artifactID.trim()} onClick={() => void readArtifact()}>读取本地制品正文</button>
        {artifact && <pre aria-label={artifact.output_format === "summary_v1" ? "已核验的结构化摘要" : "已核验的模型产出"}>{artifact.text}</pre>}
      </>}
    </>}
  </details>;
}
