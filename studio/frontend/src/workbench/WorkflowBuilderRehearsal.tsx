/**
 * [INPUT]: 已展示的时隙、固定草案和显式模拟结果。
 * [OUTPUT]: 依赖阻断或待人工的虚拟结果，不记录任何实际执行。
 * [POS]: 不提供人工结果选项，不启动任务。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useState } from "react";
import { desktop } from "../desktop/client";
import type { BuilderCandidateView, BuilderRehearsalView, BuilderTimingReviewRequest, BuilderTimingReviewView } from "../desktop/types";

const labels: Record<string, string> = {
  simulated_passed: "模拟通过",
  simulated_failed: "模拟失败",
  waiting_human: "等待人工审批",
  blocked_by_dependency: "被上游步骤阻断",
};

interface RehearsalProps {
  graph: BuilderCandidateView;
  request: BuilderTimingReviewRequest;
  timing: BuilderTimingReviewView;
}

/** 仅用已展示的窗口起点做虚拟观察，且逐步骤输入假结果。 */
export default function WorkflowBuilderRehearsal({ graph, request, timing }: RehearsalProps) {
  const [slot, setSlot] = useState("");
  const [outcomes, setOutcomes] = useState(new Map<string, "passed" | "failed">());
  const [result, setResult] = useState<BuilderRehearsalView | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const eligible = graph.draft.nodes.filter((node) => node.kind !== "human");
  const selected = timing.slots.find((window) => String(window.index) === slot);
  const ready = selected && eligible.every((node) => outcomes.has(node.id));

  function resetResult() {
    setResult(null);
    setError("");
  }

  async function rehearse() {
    if (!ready || !selected || busy) return;
    resetResult();
    const results = eligible.flatMap((node) => {
      const outcome = outcomes.get(node.id);
      return outcome ? [{ node_id: node.id, outcome }] : [];
    });
    setBusy(true);
    try {
      const next = await desktop.rehearseWorkflowBuilderTiming({
        ...request, preview_digest: timing.digest, observe_at: selected.at, results,
      });
      if (!next.graph.simulated || next.slot_index !== selected.index) throw new Error("unexpected rehearsal scope");
      setResult(next);
    } catch {
      setError("未能完成模拟。请检查假结果，或重新预览该时间窗口。");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div>
      <h4>虚拟时隙演练</h4>
      <p>在所选窗口起点模拟依赖传播。下方结果都是手填假设，不能代替人工审批。</p>
      <label>所选窗口 <select disabled={busy} value={slot} onChange={(event) => { setSlot(event.target.value); resetResult(); }}>
        <option value="">请选择</option>
        {timing.slots.map((window) => <option key={window.index} value={window.index}>第 {window.index} 个窗口</option>)}
      </select></label>
      {eligible.map((node) => (
        <label key={node.id}>{node.id} 的假结果 <select disabled={busy} value={outcomes.get(node.id) ?? ""} onChange={(event) => {
          const value = event.target.value;
          setOutcomes((previous) => {
            const next = new Map(previous);
            if (value === "passed" || value === "failed") next.set(node.id, value);
            else next.delete(node.id);
            return next;
          });
          resetResult();
        }}>
          <option value="">请选择</option>
          <option value="passed">通过</option>
          <option value="failed">失败</option>
        </select></label>
      ))}
      <button type="button" disabled={!ready || busy} onClick={() => void rehearse()}>模拟试跑（不启动）</button>
      {busy && <p role="status">正在演练</p>}
      {error && <p role="alert">{error}</p>}
      {result && <ul aria-label="模拟步骤结果">{result.graph.nodes.map((node) => (
        <li key={node.id}>{node.id}：{labels[node.state] || "未知状态"}{node.blocked_by && `（${node.blocked_by.join("、")}）`}</li>
      ))}</ul>}
    </div>
  );
}
