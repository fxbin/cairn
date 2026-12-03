/**
 * [INPUT]: 桌面中明确选定的主 Run 与工作区。
 * [OUTPUT]: 区分回报与估算的可核验证据；不展示历史正文。
 * [POS]: 证据面板，只读且按需请求。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ContextCheckpointInspection, ContextInspection, ContextPromptMeasurement } from "../desktop/types";

type InspectorState = { status: "idle" } | { status: "loading" } | { status: "ready"; value: ContextInspection } | { status: "failed" };

function Measurement({ label, measure }: { label: string; measure?: ContextPromptMeasurement }) {
  return <li>{label}：{measure ? <><strong>{measure.tokens} 输入 token</strong> · <span title={measure.event_hash}>事件 #{measure.seq}</span></> : "未记录"}</li>;
}

function Coverage({ label, checkpoint }: { label: string; checkpoint?: ContextCheckpointInspection }) {
  return <li>{label}：{checkpoint ? <>事件 #{checkpoint.first_seq}–#{checkpoint.last_seq} · 输入估算 {checkpoint.estimated_before} → {checkpoint.estimated_after} · <span title={checkpoint.event_hash}>回执 #{checkpoint.seq}</span></> : "无检查点"}</li>;
}

/** ContextInspectorPanel 展示当前选中运行的历史证据，不向模型发送内容。 */
export default function ContextInspectorPanel({ workspace, runId }: { workspace: string; runId: string }) {
  const [state, setState] = useState<InspectorState>({ status: "idle" });
  const sequence = useRef(0);
  useEffect(() => () => { sequence.current++; }, []);
  const load = async () => {
    const request = ++sequence.current;
    setState({ status: "loading" });
    try {
      const value = await desktop.inspectContext({ workspace, run_id: runId });
      if (sequence.current !== request) return;
      setState(value.run_id === runId ? { status: "ready", value } : { status: "failed" });
    } catch {
      if (sequence.current === request) setState({ status: "failed" });
    }
  };
  return <section className="wb-compaction-card" aria-label="上下文检查">
    <div className="wb-label">上下文检查</div>
    <button type="button" className="wb-secondary" onClick={() => void load()} disabled={state.status === "loading"}>
      {state.status === "loading" ? "正在读取…" : state.status === "ready" ? "刷新上下文证据" : "读取上下文证据"}
    </button>
    {state.status === "failed" && <p role="status">这个运行没有可读取的上下文证据，或读取暂时失败。</p>}
    {state.status === "ready" && <>
      <p className="wb-hint">截至事件 #{state.value.observed_at.seq}。以下是已记录证据，不预测下一次请求。</p>
      <ul>
        <Measurement label="最近 Provider 回报" measure={state.value.last_provider} />
        <Measurement label="最近运行时估算" measure={state.value.last_estimated} />
        <Coverage label="前缀覆盖" checkpoint={state.value.prefix} />
        <Coverage label="区间覆盖" checkpoint={state.value.range} />
        <li>活动 Pin：{state.value.active_pins}</li>
        <li>待压缩：{state.value.pending_compaction_seq ? `事件 #${state.value.pending_compaction_seq}` : "无"}</li>
      </ul>
    </>}
  </section>;
}
