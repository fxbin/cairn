/**
 * [INPUT]: 已选 Run 与工作区；操作者主动触发观察。
 * [OUTPUT]: 运行日志阶段、工作流归属、当前待结算操作及可直接核对的启动事件哈希。
 * [POS]: 不读取 PID 或运行正文，不改变现有运行、审批和对账入口。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { RuntimeHostObservation } from "../desktop/types";

type ObservationState = { status: "idle" | "loading" | "failed" } | { status: "ready"; value: RuntimeHostObservation };

// 只描述已有观察来源；局部操作句柄不能证明独立 Host 活性或副作用结果。
const livenessLabels: Record<string, string> = {
  in_flight: "Studio 进程观察到匹配的操作句柄",
  owner_lost: "同一进程范围未找到操作所有者",
  unknown: "没有足够的证据判断操作状况",
};
const bindingLabels: Record<string, string> = {
  run_creation: "已绑定（运行创建记录）",
  separate_historical_index: "已绑定（独立的历史索引）",
  historical_index_disabled: "未知（当前配置未开启历史索引）",
  run_creation_and_separate_historical_index: "未观察到绑定",
};

/** 只观察当前选中运行；切换工作区或运行后丢弃迟到的响应。 */
export default function RuntimeHostObservationPanel({ workspace, runId }: { workspace: string; runId: string }) {
  const [state, setState] = useState<ObservationState>({ status: "idle" });
  const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, []);

  async function inspect() {
    const id = ++generation.current;
    setState({ status: "loading" });
    try {
      const view = await desktop.inspectRuntimeHost({ workspace, run_id: runId });
      if (id === generation.current) {
        setState(view.run_id === runId && view.journal_sequence > 0 ? { status: "ready", value: view } : { status: "failed" });
      }
    } catch {
      if (id === generation.current) setState({ status: "failed" });
    }
  }

  return <section className="wb-compaction-card" aria-label="运行宿主观察">
    <div className="wb-label">运行宿主观察</div>
    <button type="button" className="wb-secondary" disabled={state.status === "loading"} onClick={() => void inspect()}>
      {state.status === "loading" ? "正在读取…" : state.status === "ready" ? "刷新宿主观察" : "读取宿主观察"}
    </button>
    {state.status === "failed" && <p role="alert">无法核验此工作区中的运行记录。</p>}
    {state.status === "ready" && <HostFacts view={state.value} />}
  </section>;
}

/** 日志终态与独立 Host 活性分开，不把操作缺失当作授权或结果。 */
function HostFacts({ view }: { view: RuntimeHostObservation }) {
  const op = view.pending_operation;
  return <div role="status">
    <p>运行日志 #{view.journal_sequence}：{view.phase_label}{view.run_terminal ? "（已到终态）" : ""}。</p>
    <ul>
      <li>审批：{view.pending_approval ? "日志记录仍待审批" : "未记录待审批"}</li>
      <li>工作流归属：{bindingLabels[view.workflow_basis] ?? "未知"}</li>
      <li>独立 Host：{view.host_liveness === "not_observed" ? "未观察到活性，不能判断是否仍在运行" : "无可展示的独立活性证据"}</li>
      <li>待结算操作：{op ? <><code>{op.id}</code> · {livenessLabels[op.liveness] ?? "状态未知"}</> : "日志未记录待结算操作"}</li>
      {op && <li>启动事件哈希：<code style={{ overflowWrap: "anywhere" }}>{op.started_event_hash}</code></li>}
    </ul>
    <p className="wb-hint">只读快照。不证明副作用是否发生，也不授权重派、接管或重试。</p>
  </div>;
}
