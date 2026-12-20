/**
 * [INPUT]: 原生 Studio 当前工作区和已有任务目录；操作者固定选择并排列已保存的子计划。
 * [OUTPUT]: App 生成的内存交接及用户另行请求的只读核验；成功后可显式查看未重新编码的原文。
 * [POS]: 不修改任务、计划或文件，不批准、绑定或启动。切换工作区或编辑选择使旧响应失效。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { GoalHandoffInspection, InitialGoalPlanSelection, TaskListItem } from "../desktop/types";
import { GoalFacts } from "./GoalHandoffPanel";

const maxChildren = 8;
const maxHandoffBytes = 16 * 1024;

type Pick = { id: string; revision: number; label: string };
type PinnedChild = InitialGoalPlanSelection & { label: string };

function pickTask(tasks: readonly TaskListItem[], id: string): Pick | null {
  const item = tasks.find((task) => task.id === id);
  if (!item || typeof item.revision !== "number" || !Number.isSafeInteger(item.revision) || item.revision <= 0) return null;
  return { id: item.id, revision: item.revision, label: item.goal || item.id };
}

/** 选择现有任务并在明确重核后生成一份不带任何执行权限的内存交接。 */
export default function GoalHandoffBuilder({ workspace, catalog }: {
  workspace: string;
  catalog: readonly TaskListItem[] | null;
}) {
  const candidates = (catalog ?? []).filter((item) => item.source_state === "known" &&
    item.state === "active" && !item.workflow_id && typeof item.revision === "number" && Number.isSafeInteger(item.revision) && item.revision > 0);
  const [goal, setGoal] = useState<Pick | null>(null);
  const [child, setChild] = useState<Pick | null>(null);
  const [pinned, setPinned] = useState<PinnedChild | null>(null);
  const [children, setChildren] = useState<PinnedChild[]>([]);
  const [handoff, setHandoff] = useState("");
  const [review, setReview] = useState<{ workspace: string; handoff: string; view: GoalHandoffInspection } | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [needsReselection, setNeedsReselection] = useState(false);
  const request = useRef(0);
  const isCurrent = (id: string, revision: string) => candidates.some((item) => item.id === id && String(item.revision) === revision);
  const knownDrift = catalog !== null && Boolean(
    (goal && !isCurrent(goal.id, String(goal.revision))) ||
    (child && !isCurrent(child.id, String(child.revision))) ||
    children.some((item) => !isCurrent(item.task_id, item.task_revision)),
  );
  const available = catalog !== null && !knownDrift && !needsReselection;
  const currentReview = available && review?.workspace === workspace && review.handoff === handoff ? review.view : null;
  const verifiedInitialDraft = currentReview && !pending && handoff !== "" &&
    currentReview.progress.preview.status === "review_required" && currentReview.progress.preview.accepted_prefix === 0 &&
    currentReview.progress.preview.total === children.length && currentReview.progress.preview.task_id === children[0]?.task_id &&
    currentReview.progress.items.length === children.length &&
    currentReview.progress.items.every((item, index) => item.position === index + 1 && item.task_id === children[index].task_id);
  // 只响应可用性或已选锚点的变化，正常目录刷新不丢弃结果。
  useLayoutEffect(() => {
    if (!available) {
      request.current++;
      setPending(false);
      setHandoff("");
      setReview(null);
      setPinned(null);
      if (knownDrift) setNeedsReselection(true);
    }
  }, [available, knownDrift]);
  useEffect(() => {
    return () => { request.current++; };
  }, [workspace]);

  function invalidate() {
    request.current++;
    setPending(false);
    setError("");
    setHandoff("");
    setReview(null);
  }

  function selectGoal(id: string) {
    invalidate();
    setNeedsReselection(false);
    setGoal(pickTask(candidates, id));
    setChild(null);
    setPinned(null);
    setChildren([]);
  }

  function selectChild(id: string) {
    invalidate();
    setChild(pickTask(candidates, id));
    setPinned(null);
  }

  async function readSavedRevision() {
    if (!available || !child || pending || child.id === goal?.id || children.some((item) => item.task_id === child.id)) return;
    const target = child;
    const token = ++request.current;
    setPinned(null);
    setError("");
    setPending(true);
    try {
      const fact = await desktop.previewTaskPlan({ workspace, task_id: target.id, task_revision: target.revision });
      if (token !== request.current) return;
      const saved = fact.expected_definition_revision;
      if (fact.task_id !== target.id || fact.task_revision !== target.revision || !Number.isSafeInteger(saved) || saved <= 0) {
        setError("没有可选的已保存计划修订。请先在任务详情核对并保存计划，或重新选择。");
        return;
      }
      setPinned({ task_id: target.id, task_revision: String(target.revision), definition_revision: String(saved), label: target.label });
    } catch {
      if (token === request.current) setError("无法核对所选任务的已保存计划。请刷新任务后重选。");
    } finally {
      if (token === request.current) setPending(false);
    }
  }

  function addPinned() {
    if (!available || !pinned || children.length >= maxChildren || pinned.task_id === goal?.id ||
        children.some((item) => item.task_id === pinned.task_id)) return;
    invalidate();
    setChildren([...children, pinned]);
    setChild(null);
    setPinned(null);
  }

  function moveChild(index: number, offset: number) {
    const next = [...children];
    const moved = next.splice(index, 1)[0];
    next.splice(index + offset, 0, moved);
    invalidate();
    setChildren(next);
  }

  async function build() {
    if (!available || !goal || !children.length || pending) return;
    const token = ++request.current;
    setPending(true);
    setError("");
    setHandoff("");
    setReview(null);
    try {
      const result = await desktop.buildInitialGoalHandoff({
        workspace, goal_task_id: goal.id, goal_revision: String(goal.revision),
        children: children.map(({ task_id, task_revision, definition_revision }) => ({ task_id, task_revision, definition_revision })),
      });
      if (token !== request.current) return;
      const raw = result.handoff_json;
      // 原生 json.Marshal 不含原始 CR；拒绝 textarea 会自动规范化的非预期正文。
      if (typeof raw !== "string" || !raw.length || raw.includes("\r") || new TextEncoder().encode(raw).length > maxHandoffBytes) {
        setError("宿主未返回有界交接，不能继续核验。");
        return;
      }
      setHandoff(raw);
    } catch {
      if (token === request.current) setError("未生成交接。请检查任务与已保存计划的修订，以及每个子计划是否只匹配一条目标验收标准。");
    } finally {
      if (token === request.current) setPending(false);
    }
  }

  async function inspect() {
    if (!available || !handoff || pending) return;
    const token = ++request.current;
    setPending(true);
    setError("");
    setReview(null);
    try {
      const result = await desktop.inspectGoalHandoff({ workspace, handoff });
      if (token !== request.current) return;
      if (result.progress.preview.review_only !== true || result.progress.preview.goal_task_id !== goal?.id ||
          result.progress.preview.goal_revision !== goal.revision) {
        setHandoff("");
        setError("新核验结果与所选目标不一致，请重新生成交接。");
        return;
      }
      setReview({ workspace, handoff, view: result });
    } catch {
      if (token === request.current) {
        setHandoff("");
        setError("交接已无法核实，请重新核对所选修订并生成交接。");
      }
    } finally {
      if (token === request.current) setPending(false);
    }
  }

  return (
    <details className="wb-wf-history-record">
      <summary>从已有任务组建目标交接</summary>
      <p>选择一个目标及最多八项已保存计划。每项须唯一匹配目标标准；交接仅留在本页，不保存或启动任务。</p>
      <label>目标任务 <select disabled={catalog === null} value={goal?.id ?? ""} onChange={(event) => selectGoal(event.currentTarget.value)}>
        <option value="">选择目标</option>
        {candidates.map((item) => <option key={item.id} value={item.id}>{item.goal || item.id}</option>)}
      </select></label>
      {catalog === null && <p role="status">任务目录暂不可核对，生成和核验已停用。</p>}
      {catalog !== null && (knownDrift || needsReselection) && <p role="alert">
        已选任务未能在当前目录按原修订核对。请重选，不会自动采用更新修订。
        <button type="button" onClick={() => selectGoal("")}>清除选择并重选</button>
      </p>}
      {goal && <>
        <p>已选目标修订 {goal.revision} · <code>{goal.id}</code></p>
        <label>子任务 <select disabled={!available} value={child?.id ?? ""} onChange={(event) => selectChild(event.currentTarget.value)}>
          <option value="">选择已有任务</option>
          {candidates.filter((item) => item.id !== goal.id && children.every((entry) => entry.task_id !== item.id))
            .map((item) => <option key={item.id} value={item.id}>{item.goal || item.id}</option>)}
        </select></label>
        <button type="button" disabled={!available || !child || pending || children.length >= maxChildren} onClick={() => void readSavedRevision()}>核对已保存计划修订</button>
        {available && pinned && <p>{pinned.label} · 任务修订 {pinned.task_revision} · 已保存计划修订 {pinned.definition_revision}
          <button type="button" onClick={addPinned}>添加此修订</button></p>}
        <ol aria-label="已选子计划顺序">{children.map((item, i) => <li key={item.task_id}>
          {item.label} · 任务 {item.task_revision} / 计划 {item.definition_revision}
          <button type="button" aria-label={`上移 ${item.label}`} disabled={i === 0} onClick={() => moveChild(i, -1)}>上移</button>
          <button type="button" aria-label={`下移 ${item.label}`} disabled={i + 1 === children.length} onClick={() => moveChild(i, 1)}>下移</button>
          <button type="button" aria-label={`移除 ${item.label}`} onClick={() => { invalidate(); setChildren(children.filter((entry) => entry !== item)); }}>移除</button>
        </li>)}</ol>
        <button type="button" disabled={!available || !children.length || pending} onClick={() => void build()}>生成待复核交接</button>
      </>}
      {pending && <p role="status">正在核对所选记录。</p>}
      {available && error && <p role="alert">{error}</p>}
      {available && handoff && <p>交接已生成且仅留在本页。
        <button type="button" disabled={pending} onClick={() => void inspect()}>核验新交接</button>
      </p>}
      {currentReview && <GoalFacts view={currentReview} />}
      {verifiedInitialDraft && <details className="wb-task-disclosure">
        <summary>查看交接 JSON</summary>
        <p>包含当前工作区的任务标识和审阅版本。可手动选取原文并保存为本机 JSON 文件；重新打开时，请在原工作区用「目标任务与验收标准」载入并重新核验。交接不是批准或运行授权。</p>
        <label>交接 JSON 原文
          <textarea className="wb-goal-handoff-json" value={handoff} readOnly rows={4} wrap="soft" spellCheck={false} />
        </label>
      </details>}
    </details>
  );
}
