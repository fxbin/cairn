/**
 * [INPUT]: 当前任务的冻结绑定身份和用户明确发起的核对。
 * [OUTPUT]: 显示该绑定原审阅与当前修订、实例观察与配置变化；当前任务刷新后旧核验失效。
 * [POS]: 不给出启动命令，不提交批准或改变运行状态。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useLayoutEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { PreparedTaskBindingFacts, PreparedTaskBindingReviewRequest } from "../desktop/types";

const instanceLabels: Record<string, string> = {
  not_observed: "未观察到匹配的工作流实例",
  created_unattached: "已观察到实例创建，任务尚未挂接；不要据此重试",
  attached: "已核验任务与工作流挂接，不代表运行已完成",
};

const stageLabels: Record<string, string> = {
  execute: "工作模型", verify: "程序验证", review: "独立模型审查", accept: "人工验收",
};

/** 只展示仍对应选中任务和冻结绑定的答复。 */
export default function PreparedTaskBindingPanel({ request, fresh }: { request: PreparedTaskBindingReviewRequest; fresh: boolean }) {
  const [state, setState] = useState<"idle" | "loading" | "missing" | "stale" | "unavailable" | PreparedTaskBindingFacts>("idle");
  const generation = useRef(0);
  useLayoutEffect(() => {
    generation.current++;
    setState("idle");
    return () => { generation.current++; };
  }, [fresh, request.workspace, request.task_id, request.task_revision, request.workflow_id, request.definition_revision]);

  const inspect = async () => {
    const id = ++generation.current;
    setState("loading");
    try {
      const result = await desktop.readPreparedTaskBinding(request);
      if (id !== generation.current) return;
      if (result.status === "stale" || result.status === "missing") {
        setState(result.status);
        return;
      }
      const facts = result.facts;
      setState(result.status === "verified" && facts &&
        facts.task_id === request.task_id && facts.task_revision === request.task_revision &&
        facts.workflow_id === request.workflow_id && facts.definition_revision === request.definition_revision ? facts : "unavailable");
    } catch {
      if (id === generation.current) setState("unavailable");
    }
  };

  return <div>
    <button type="button" className="wb-secondary" disabled={!fresh || state === "loading"} onClick={() => void inspect()}>
      {state === "loading" ? "正在核对冻结工作流…" : "核对冻结工作流（只读）"}
    </button>
    {state === "missing" && <p role="status">未找到这项任务的已审阅绑定。</p>}
    {state === "stale" && <p role="status">此处的任务或绑定版本已过期。请先刷新任务。</p>}
    {state === "unavailable" && <p role="alert">未能核验冻结定义或实例来源，未显示任何启动条件。</p>}
    {fresh && typeof state === "object" && <BindingFacts facts={state} />}
  </div>;
}

/** 冻结步骤说明谁负责下一环，不代表步骤实际运行或已批准。 */
function BindingFacts({ facts }: { facts: PreparedTaskBindingFacts }) {
  return <section aria-label="已核验的冻结工作流" style={{ overflowWrap: "anywhere" }}>
    <p>工作流 <code>{facts.workflow_id}</code> · {instanceLabels[facts.instance_observation] ?? "实例状态待核验"}</p>
    <p>当前任务修订 {facts.task_revision} · 原审阅任务修订 {facts.reviewed_task_revision} · 定义 <code>{facts.definition_id}</code> 修订 {facts.definition_revision}</p>
    <p>原审阅摘要 <code>{facts.reviewed_plan_digest}</code></p>
    <p>冻结定义摘要 <code>{facts.frozen_artifact_digest}</code></p>
    <p>{facts.config_matches ? "当前配置指纹与准备记录一致。" : "当前配置与冻结绑定不同，请勿按原准备结果直接启动。"}</p>
    {Boolean(facts.max_model_requests) && <p>冻结模型请求上限：{facts.max_model_requests} 次。</p>}
    <ol aria-label="冻结步骤">
      {facts.stages.map((stage) => <li key={stage.id}>{stageLabels[stage.kind] ?? stage.kind} · <code>{stage.id}</code></li>)}
    </ol>
    <p className="wb-hint">只核验绑定和定义。没有核验模型准入，也没有运行或重试授权。</p>
  </section>;
}
