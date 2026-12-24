/**
 * [INPUT]: 用户明确提供的任务目标、自由文本或已配置检查 ID。
 * [OUTPUT]: 单次创建回执；仅在当前目录回读确认身份后提供定位。
 * [POS]: 不创建运行、不保存计划、不执行验证或重新提交未知结果。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { TaskCreateReceipt, TaskCreateRequest, TaskListItem } from "../desktop/types";

const taskID = /^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const checkID = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;
const workspaceHash = /^sha256:[0-9a-f]{64}$/;
const byteLength = (value: string) => new TextEncoder().encode(value).length;

type CriterionInput = { statement: string; checks: string };
type CreationStatus = "idle" | "pending" | "unknown" | "saved";

interface Props {
  workspace: string;
  catalog: TaskListItem[] | null;
  catalogVersion: number;
  onSubmitting: () => void;
  onRefresh: () => void;
  onOpenTask: (id: string) => void;
}

/** 新建持久任务只冻结用户输入；目录核验与显式导航不触发执行。 */
export default function TaskCreatePanel(props: Props) {
  return <CreationPanel key={props.workspace} {...props} />;
}

/** 折叠保持当前提交状态；作用域卸载后不消费迟到回执。 */
function CreationPanel({ workspace, catalog, catalogVersion, onSubmitting, onRefresh, onOpenTask }: Props) {
  const [goal, setGoal] = useState("");
  const [structured, setStructured] = useState(false);
  const [manual, setManual] = useState("");
  const [criteria, setCriteria] = useState<CriterionInput[]>([{ statement: "", checks: "" }]);
  const [status, setStatus] = useState<CreationStatus>("idle");
  const [receipt, setReceipt] = useState<TaskCreateReceipt | null>(null);
  const [error, setError] = useState("");
  const [unknownVersion, setUnknownVersion] = useState<number | null>(null);
  const live = useRef(false);
  const submitted = useRef(false);
  const currentVersion = useRef(catalogVersion);
  currentVersion.current = catalogVersion;
  useEffect(() => {
    live.current = true;
    return () => { live.current = false; };
  }, []);

  const acceptance = manual.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
  const structuredCriteria = criteria.map((item, i) => ({
    id: "criterion-" + (i + 1), statement: item.statement.trim(), required: true,
    checks: item.checks.split(/[,，]/).map((id) => id.trim()),
  }));
  const validGoal = Boolean(goal.trim()) && byteLength(goal) <= 8192;
  const validAcceptance = acceptance.length >= 1 && acceptance.length <= 16 &&
    acceptance.every((line) => byteLength(line) <= 8192);
  const validCriteria = structuredCriteria.length >= 1 && structuredCriteria.length <= 32 &&
    structuredCriteria.every(({ statement, checks }) =>
      Boolean(statement) && byteLength(statement) <= 2048 &&
      checks.length >= 1 && checks.length <= 32 && checks.every((id) => checkID.test(id)) &&
      new Set(checks).size === checks.length);
  const valid = Boolean(workspace) && validGoal && (structured ? validCriteria : validAcceptance);
  const verified = receipt && catalog?.some((task) =>
    task.id === receipt.id && task.source_state === "known" && (task.revision ?? 0) >= receipt.revision);

  function changeCriterion(index: number, value: Partial<CriterionInput>) {
    setCriteria((items) => items.map((item, i) => i === index ? { ...item, ...value } : item));
  }

  async function create() {
    if (!valid || submitted.current || status !== "idle") return;
    const request: TaskCreateRequest = structured
      ? { workspace, goal, acceptance: [], criteria: structuredCriteria }
      : { workspace, goal, acceptance };
    submitted.current = true;
    setStatus("pending");
    setError("");
    onSubmitting();
    try {
      const result = await desktop.createTask(request);
      if (!live.current) return;
      if (!result || typeof result.id !== "string" || !taskID.test(result.id) || result.revision !== 1 || result.state !== "active" ||
        typeof result.workspace_hash !== "string" || !workspaceHash.test(result.workspace_hash) ||
        !result.definition || typeof result.definition.goal !== "string" || !result.definition.goal ||
        !Array.isArray(result.definition.acceptance) || result.definition.acceptance.length === 0 ||
        !result.definition.acceptance.every((item) => typeof item === "string")) {
        throw new Error("未收到有效的新建任务回执。");
      }
      setReceipt(result);
      setStatus("saved");
    } catch (failure) {
      if (!live.current) return;
      setUnknownVersion(null);
      setError(failure instanceof Error ? failure.message : "创建结果未知。");
      setStatus("unknown");
      return;
    }
    onRefresh();
  }

  function reset() {
    submitted.current = false;
    setStatus("idle");
    setReceipt(null);
    setError("");
    setUnknownVersion(null);
  }

  return <details className="wb-task-disclosure">
    <summary>新建持久任务</summary>
    <div className="wb-task-disclosure-body wb-task-create">
      <p>保存目标与验收条件，不启动运行。创建后可在任务中心审阅计划。</p>
      <fieldset disabled={status !== "idle"}>
        <label>任务目标
          <textarea rows={3} value={goal} onChange={(event) => setGoal(event.target.value)} />
        </label>
        {goal && !validGoal && <p role="alert">目标不能为空，最多 8192 个 UTF-8 字节。</p>}
        <label>验收方式
          <select value={structured ? "structured" : "manual"} onChange={(event) => setStructured(event.target.value === "structured")}>
            <option value="manual">手工验收条件</option>
            <option value="structured">绑定已配置的程序检查</option>
          </select>
        </label>
        {structured ? <>
          <p>每条标准均为必需；只引用工作区已有的检查 ID，不添加或运行命令。</p>
          {criteria.map((item, index) => <div className="wb-task-create-criterion" key={index}>
            <label>标准 {index + 1}
              <textarea rows={2} value={item.statement} onChange={(event) => changeCriterion(index, { statement: event.target.value })} />
            </label>
            <label>标准 {index + 1} 检查 ID（逗号分隔）
              <input value={item.checks} onChange={(event) => changeCriterion(index, { checks: event.target.value })} />
            </label>
            {criteria.length > 1 && <button type="button" className="wb-secondary"
              onClick={() => setCriteria((items) => items.filter((_, i) => i !== index))}>移除标准 {index + 1}</button>}
          </div>)}
          <button type="button" className="wb-secondary" disabled={criteria.length >= 32}
            onClick={() => setCriteria((items) => [...items, { statement: "", checks: "" }])}>添加验收标准</button>
          {!validCriteria && <p>每条标准须非空且不超过 2048 字节；每条绑定 1–32 个不重复的有效检查 ID。</p>}
        </> : <>
          <label>手工验收条件（每行一条）
            <textarea rows={4} value={manual} onChange={(event) => setManual(event.target.value)} />
          </label>
          <p>填写 1–16 条条件，每条不超过 8192 字节；不代表已配置自动验收。</p>
        </>}
        <button type="button" className="wb-primary" disabled={!valid} onClick={() => void create()}>确认创建任务</button>
      </fieldset>
      {status === "pending" && <p role="status">正在保存任务，尚未收到回执。离开页面不会取消已经提交的创建请求。</p>}
      {status === "unknown" && <div>
        <p role="alert">创建未获确认，可能已保存。保留草稿，请先刷新并核对任务目录，勿直接重试。{error}</p>
        <button type="button" className="wb-secondary" onClick={() => { setUnknownVersion(currentVersion.current); onRefresh(); }}>重新读取任务目录</button>
        <button type="button" className="wb-secondary" disabled={!catalog || unknownVersion === null || catalogVersion <= unknownVersion}
          onClick={reset}>确认未创建，返回编辑</button>
      </div>}
      {status === "saved" && receipt && <div>
        <p role="status">已获任务创建回执：<code>{receipt.id}</code>。{verified ? "当前目录已核对。" : "等待读取当前目录核对身份。"}未启动运行。</p>
        <p>保存的目标：{receipt.definition.goal}</p>
        <ul>{receipt.definition.acceptance.map((item, i) => <li key={i}>{item}</li>)}</ul>
        <button type="button" className="wb-secondary" onClick={onRefresh}>重新读取任务目录</button>
        <button type="button" className="wb-secondary" disabled={!verified} onClick={() => onOpenTask(receipt.id)}>查看新任务</button>
        <button type="button" className="wb-secondary" onClick={() => {
          setGoal(""); setManual(""); setCriteria([{ statement: "", checks: "" }]); setStructured(false); reset();
        }}>另建任务</button>
      </div>}
    </div>
  </details>;
}
