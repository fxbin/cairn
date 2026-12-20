/**
 * [INPUT]: 当前工作区、主 Run 身份和桌面旁路门面。
 * [OUTPUT]: 旁路历史、独立运行操作、原文选段和合并回执。
 * [POS]: 伴随工作台的旁路标签。提交使用预览时冻结的身份。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { desktop } from "../desktop/client";
import type {
  RunHistoryView,
  SideDiscussionJob,
  SideDiscussionMergePreview,
  SideDiscussionMergeStatus,
  SideDiscussionRequest,
  SideDiscussionRun,
} from "../desktop/types";
import {
  completedSideQuestionRun,
  locateSideQuestionRun,
  settledSideQuestion,
  sideQuestionDraftLimit,
  type SideQuestionDelivery,
  type SideQuestionDrafts,
  type SideQuestionRun,
} from "./sideQuestionDrafts";
import "./sideDiscussion.css";

interface SideDiscussionPanelProps {
  workspace: string;
  targetRunId: string | null;
  targetState?: string;
  questionDrafts: SideQuestionDrafts;
}

interface MergeDraft {
  request: SideDiscussionRequest;
  preview: SideDiscussionMergePreview;
  excerpts: string[];
}

interface MergeRecord {
  request: SideDiscussionRequest;
  receipt: SideDiscussionMergeStatus;
}

const maxExcerpts = 8;
const terminalStates = new Set(["completed", "failed", "cancelled"]);

const receiptLabels: Record<SideDiscussionMergeStatus["status"], string> = {
  queued: "已排队，等待主 Run 的安全点",
  applied: "已写入主 Run 上下文",
  rejected: "片段未应用",
};

/** 判断桌面进程是否仍持有此次旁路动作。 */
function inProgress(job: SideDiscussionJob | null) {
  return job?.status === "running" || job?.status === "cancelling";
}

/** 将桌面错误呈现给当前标签。 */
function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

/** 显示能识别记录的短标识。完整标识仍在表单标题内。 */
function shortId(id: string) {
  const firstSeparator = id.indexOf("_");
  const secondSeparator = firstSeparator < 0 ? -1 : id.indexOf("_", firstSeparator + 1);
  return secondSeparator < 0 ? id.slice(-8) : id.slice(secondSeparator + 1, secondSeparator + 9);
}

/** 将文本框折叠 CRLF 后的偏移还原为回复原文偏移。 */
function originalOffset(response: string, offset: number) {
  let collapsed = 0;
  for (const match of response.matchAll(/\r\n/g)) {
    if ((match.index ?? 0) - collapsed >= offset) break;
    collapsed += 1;
  }
  return offset + collapsed;
}

/** 按 App 对精确文本的首处定位口径判断候选是否重叠。 */
function selectionIssue(draft: MergeDraft, selection: string) {
  if (draft.excerpts.length >= maxExcerpts) return "已选满 8 段原文。";
  if (!selection.trim()) return "";
  const response = draft.preview.response;
  const start = response.indexOf(selection);
  const end = start + selection.length;
  for (const excerpt of draft.excerpts) {
    const previousStart = response.indexOf(excerpt);
    if (start < previousStart + excerpt.length && previousStart < end) {
      return "此选区与已有片段重叠，请重新选择。";
    }
  }
  return "";
}

/** 保留当前窗口的最新收据定位。合并内容只保存在 App。 */
function receiptKey(workspace: string) {
  return `cairn.side-discussion.receipt:${workspace}`;
}

/** 操作旁路会话。关闭标签后可从宿主重新查询当前动作和已保存历史。 */
export default function SideDiscussionPanel({ workspace, targetRunId, targetState, questionDrafts }: SideDiscussionPanelProps) {
  const [sessions, setSessions] = useState<string[]>([]);
  const [sessionId, setSessionId] = useState("");
  const [runs, setRuns] = useState<RunHistoryView[]>([]);
  const [sideRunId, setSideRunId] = useState("");
  const [detail, setDetail] = useState<SideDiscussionRun | null>(null);
  const [job, setJob] = useState<SideDiscussionJob | null>(null);
  const [localQuestion, setLocalQuestion] = useState<{ key: string; text: string } | null>(null);
  const localDelivery = useRef<{
    snapshot: NonNullable<typeof localQuestion>;
    delivery: SideQuestionDelivery;
    candidate?: SideQuestionRun;
  } | null>(null);
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const [revision, setRevision] = useState(0);
  const [draft, setDraft] = useState<MergeDraft | null>(null);
  const [merge, setMerge] = useState<MergeRecord | null>(null);
  const [mergeBusy, setMergeBusy] = useState(false);
  const [selectedText, setSelectedText] = useState("");
  const launchInFlight = useRef(false);
  const mergeInFlight = useRef(false);
  const busy = starting || inProgress(job);
  const currentParent = useRef({ workspace, targetRunId });
  const interaction = useRef(0);
  const initiatedHere = useRef<{
    workspace: string; targetRunId: string | null; interaction: number;
    jobId: string; action: SideDiscussionRequest["action"];
    sideSessionId: string; sideRunId: string;
  } | null>(null);
  useLayoutEffect(() => {
    currentParent.current = { workspace, targetRunId };
    interaction.current += 1;
  }, [workspace, targetRunId]);

  const mayFollowJob = useCallback((value: SideDiscussionJob) => {
    const origin = initiatedHere.current;
    const parent = currentParent.current;
    return origin && origin.jobId === value.id && origin.action === value.action &&
      origin.workspace === parent.workspace && origin.targetRunId === parent.targetRunId &&
      origin.interaction === interaction.current &&
      (origin.targetRunId !== null || (origin.sideSessionId && origin.sideRunId &&
        value.side_session_id === origin.sideSessionId &&
        (origin.action === "continue" || value.side_run_id === origin.sideRunId)));
  }, []);

  const observeQuestion = useCallback((scope: string, value: SideDiscussionJob) => {
    questionDrafts.observe(scope, value);
    const pending = localDelivery.current;
    if (!pending || !settledSideQuestion(pending.delivery, scope, value)) return;
    const candidate = locateSideQuestionRun(pending.delivery, value);
    localDelivery.current = candidate ? { ...pending, candidate } : null;
  }, [questionDrafts]);

  const observeQuestionHistory = useCallback((scope: string, session: string, history: RunHistoryView[]) => {
    questionDrafts.observeHistory(scope, session, history);
    const pending = localDelivery.current;
    if (pending?.delivery.workspace !== scope || !pending.candidate ||
      !completedSideQuestionRun(pending.candidate, session, history)) return;
    localDelivery.current = null;
    setLocalQuestion((current) => current === pending.snapshot ? null : current);
  }, [questionDrafts]);

  useEffect(() => {
    let current = true;
    void desktop.sideDiscussionJobStatus({ workspace }).then((value) => {
      if (!current || !value.id || launchInFlight.current) return;
      observeQuestion(workspace, value);
      setJob(value);
      // 工作区的最近动作无主 Run 锚点；只同步忙碌和错误，不替用户选择会话。
      if (!inProgress(value) && value.error) setError(value.error);
    }).catch((reason) => { if (current) setError(errorText(reason)); });
    return () => { current = false; };
  }, [workspace, observeQuestion]);

  useEffect(() => {
    let current = true;
    void desktop.listSideDiscussions({ workspace }).then((value) => {
      if (current) setSessions(value || []);
    }).catch((reason) => { if (current) setError(errorText(reason)); });
    return () => { current = false; };
  }, [workspace, revision]);

  const activeJobId = inProgress(job) ? job?.id : undefined;
  useEffect(() => {
    if (!activeJobId) return;
    let current = true;
    let timeout = window.setTimeout(poll, 400);
    async function poll() {
      try {
        const value = await desktop.sideDiscussionJobStatus({ workspace });
        if (!current || value.id !== activeJobId) return;
        observeQuestion(workspace, value);
        setJob(value);
        if (mayFollowJob(value)) {
          if (value.side_session_id) setSessionId(value.side_session_id);
          if (value.side_run_id) setSideRunId(value.side_run_id);
        }
        if (inProgress(value)) {
          timeout = window.setTimeout(poll, 400);
          return;
        }
        if (value.error) setError(value.error);
        setRevision((last) => last + 1);
      } catch (reason) {
        if (!current) return;
        setError(errorText(reason));
        timeout = window.setTimeout(poll, 1200);
      }
    }
    return () => {
      current = false;
      window.clearTimeout(timeout);
    };
  }, [workspace, activeJobId, observeQuestion, mayFollowJob]);

  useEffect(() => {
    if (!sessionId) return;
    let current = true;
    void desktop.sideDiscussionHistory({ workspace, side_session_id: sessionId }).then((value) => {
      if (!current) return;
      observeQuestionHistory(workspace, sessionId, value);
      setRuns(value);
      setSideRunId((previous) => value.some((run) => run.run_id === previous) ? previous : (value[0]?.run_id || ""));
    }).catch((reason) => { if (current) setError(errorText(reason)); });
    return () => { current = false; };
  }, [workspace, sessionId, revision, observeQuestionHistory]);

  useEffect(() => {
    if (!sessionId || !sideRunId) return;
    let current = true;
    void desktop.inspectSideDiscussion({ workspace, side_session_id: sessionId, side_run_id: sideRunId }).then((value) => {
      if (current) setDetail(value);
    }).catch((reason) => { if (current) setError(errorText(reason)); });
    return () => { current = false; };
  }, [workspace, sessionId, sideRunId, revision]);

  useEffect(() => {
    let current = true;
    try {
      const saved = sessionStorage.getItem(receiptKey(workspace));
      if (saved) {
        const [targetRunId, mergeId] = JSON.parse(saved);
        if (typeof targetRunId === "string" && typeof mergeId === "string") {
          const request = { workspace, target_run_id: targetRunId, merge_id: mergeId };
          void desktop.sideDiscussionMergeReceipt(request).then((receipt) => {
            if (current) setMerge((previous) => previous || { request, receipt });
          }).catch((reason) => { if (current) setError(errorText(reason)); });
        }
      }
    } catch {
      // 存储受限时，本次会话仍可通过 App 刷新活动回执。
    }
    return () => { current = false; };
  }, [workspace]);

  const queuedMerge = merge?.receipt.status === "queued" ? merge : null;
  useEffect(() => {
    if (!queuedMerge) return;
    let current = true;
    let timeout = window.setTimeout(poll, 1000);
    async function poll() {
      const queued = queuedMerge;
      if (!queued) return;
      try {
        const receipt = await desktop.sideDiscussionMergeReceipt({ ...queued.request, merge_id: queued.receipt.id });
        if (!current) return;
        if (receipt.status !== "queued") {
          setMerge({ request: queued.request, receipt });
          return;
        }
      } catch (reason) {
        if (!current) return;
        setError(errorText(reason));
      }
      timeout = window.setTimeout(poll, 1000);
    }
    return () => {
      current = false;
      window.clearTimeout(timeout);
    };
  }, [queuedMerge]);

  const startingNewRun = starting || (inProgress(job) && (job?.action === "start" || job?.action === "continue") && job.side_run_id !== sideRunId);
  const currentRun = !startingNewRun && detail?.history.run_id === sideRunId && detail.history.session_id === sessionId ? detail : null;
  const tail = runs[0]?.session_id === sessionId ? runs[0] : undefined;
  const viewingTail = sideRunId === tail?.run_id;
  const canContinue = Boolean(viewingTail && tail && terminalStates.has(tail.state));
  const questionKey = JSON.stringify([workspace, targetRunId, sessionId ? "continue" : "new", sessionId, sideRunId]);
  const scopedQuestion = Boolean(workspace && targetRunId &&
    ((!sessionId && !sideRunId) || (sessionId && sideRunId && canContinue)));
  const storedQuestion = useSyncExternalStore(
    questionDrafts.subscribe, () => scopedQuestion ? questionDrafts.get(questionKey) : null,
  );
  const canRetainQuestion = useSyncExternalStore(
    questionDrafts.subscribe, () => scopedQuestion && questionDrafts.canEdit(questionKey),
  );
  const localSnapshot = localQuestion?.key === questionKey ? localQuestion : null;
  const question = storedQuestion?.text ?? localSnapshot?.text ?? "";

  const changeQuestion = (text: string) => {
    interaction.current += 1;
    if (scopedQuestion && questionDrafts.edit(questionKey, text)) {
      setLocalQuestion(null);
    } else {
      setLocalQuestion(text ? { key: questionKey, text } : null);
    }
  };
  const canResume = viewingTail && tail?.state === "running";
  const canAbort = Boolean(viewingTail && tail && !terminalStates.has(tail.state));
  const canPreview = Boolean(
    currentRun?.history.state === "completed" && currentRun.response && targetRunId &&
    !terminalStates.has(targetState || ""),
  );
  const currentDraft = draft?.request.target_run_id === targetRunId &&
    draft.request.side_run_id === sideRunId && draft.request.side_session_id === sessionId ? draft : null;

  const excerptIssue = currentDraft ? selectionIssue(currentDraft, selectedText) : "";

  const chooseSession = (next: string) => {
    interaction.current += 1;
    setError("");
    setSessionId(next);
    setSideRunId("");
    setRuns([]);
    setDetail(null);
    setLocalQuestion(null);
    setDraft(null);
    setSelectedText("");
  };

  const start = async (action: SideDiscussionRequest["action"]) => {
    if (busy || launchInFlight.current) return;
    const request = {
      workspace, target_run_id: targetRunId || undefined, side_session_id: sessionId || undefined,
      side_run_id: sideRunId || undefined, question: question.trim(), action,
    };
    const origin = { workspace, targetRunId, interaction: interaction.current, sideSessionId: sessionId, sideRunId };
    launchInFlight.current = true;
    setStarting(true);
    setError("");
    try {
      const accepted = await desktop.startSideDiscussion(request);
      if (accepted.id && accepted.action === action) {
        initiatedHere.current = { ...origin, jobId: accepted.id, action };
      }
      setJob(accepted);
      if ((action === "start" || action === "continue") && accepted.id && accepted.action === action) {
        const delivery = { workspace, jobId: accepted.id, action, sideSessionId: sessionId, sideRunId };
        if (storedQuestion) questionDrafts.track(questionKey, storedQuestion, delivery);
        else if (localSnapshot) localDelivery.current = { snapshot: localSnapshot, delivery };
        observeQuestion(workspace, accepted);
      }
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      launchInFlight.current = false;
      setStarting(false);
    }
  };

  const cancel = async () => {
    if (!job || job.status !== "running") return;
    try {
      const value = await desktop.cancelSideDiscussion({ workspace, job_id: job.id });
      setJob((latest) => latest?.id === value.id && inProgress(latest) ? value : latest);
    } catch (reason) {
      setError(errorText(reason));
    }
  };

  const beginMerge = async () => {
    if (!canPreview || !targetRunId || mergeInFlight.current) return;
    const request = { workspace, side_session_id: sessionId, side_run_id: sideRunId, target_run_id: targetRunId };
    mergeInFlight.current = true;
    setMergeBusy(true);
    setError("");
    try {
      const preview = await desktop.previewSideDiscussionMerge(request);
      if (preview.source_run_id !== request.side_run_id || preview.target_run_id !== request.target_run_id || !preview.source_event_hash) {
        throw new Error("合并预览的运行身份已变化，请重新预览。");
      }
      setSelectedText("");
      setDraft({ request: { ...request, source_event_hash: preview.source_event_hash }, preview, excerpts: [] });
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      mergeInFlight.current = false;
      setMergeBusy(false);
    }
  };

  const addExcerpt = () => {
    if (!currentDraft || !selectedText.trim() || excerptIssue) return;
    const response = currentDraft.preview.response;
    const excerpts = [...currentDraft.excerpts, selectedText];
    excerpts.sort((left, right) => response.indexOf(left) - response.indexOf(right));
    setDraft({ ...currentDraft, excerpts });
    setSelectedText("");
  };

  const confirmMerge = async () => {
    if (!currentDraft?.excerpts.length || !canPreview || mergeInFlight.current) return;
    const request = { ...currentDraft.request, excerpts: currentDraft.excerpts };
    mergeInFlight.current = true;
    setMergeBusy(true);
    setError("");
    try {
      const receipt = await desktop.mergeSideDiscussion(request);
      setMerge({ request: { workspace, target_run_id: request.target_run_id }, receipt });
      try {
        sessionStorage.setItem(receiptKey(workspace), JSON.stringify([request.target_run_id, receipt.id]));
      } catch {
        // 当前工作台仍可刷新本次回执。
      }
      setDraft(null);
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      mergeInFlight.current = false;
      setMergeBusy(false);
    }
  };

  return (
    <section className="wb-panel wb-side-discussion" aria-label="旁路讨论">
      <div className="wb-side-discussion-heading">
        <div>
          <h2>旁路讨论</h2>
          <p>从主 Run 的快照单独讨论，确认后可合并选中的回复原文。</p>
        </div>
        {sessionId && (
          <button type="button" className="wb-secondary" onClick={() => chooseSession("")} disabled={busy}>
            新建旁路
          </button>
        )}
      </div>
      {error && <p className="wb-side-discussion-error" role="alert">{error}</p>}
      {busy && (
        <div className="wb-side-discussion-status" role="status">
          <span>{job?.status === "cancelling" ? "旁路正在取消…" : "旁路运行中…"}</span>
          <button type="button" className="wb-secondary" onClick={cancel} disabled={job?.status !== "running"}>
            取消旁路运行
          </button>
        </div>
      )}
      <div className="wb-side-discussion-selectors">
        <label>
          历史旁路
          <select value={sessionId} disabled={busy} onChange={(event) => chooseSession(event.target.value)}>
            <option value="">新建旁路</option>
            {sessionId && !sessions.includes(sessionId) && <option value={sessionId}>{shortId(sessionId)}</option>}
            {sessions.map((id) => <option key={id} value={id} title={id}>旁路 {shortId(id)}</option>)}
          </select>
        </label>
        {sessionId && (
          <label>
            旁路问答
            <select value={sideRunId} disabled={busy || !runs.length} onChange={(event) => {
              interaction.current += 1;
              setSideRunId(event.target.value);
              setDraft(null);
              setSelectedText("");
              setError("");
            }}>
              {sideRunId && !runs.some((run) => run.run_id === sideRunId) && (
                <option value={sideRunId}>当前旁路运行 {shortId(sideRunId)}</option>
              )}
              {runs.map((run) => (
                <option key={run.run_id} value={run.run_id}>{run.task || shortId(run.run_id)}</option>
              ))}
            </select>
          </label>
        )}
      </div>
      {currentRun && (
        <article className="wb-side-discussion-answer">
          <h3>{currentRun.history.task}</h3>
          <p>{currentRun.history.phase_label || currentRun.history.phase}</p>
          {currentRun.response && <div className="wb-side-discussion-text">{currentRun.response}</div>}
          {canResume && (
            <button type="button" className="wb-secondary" disabled={busy} onClick={() => void start("resume")}>
              恢复旁路运行
            </button>
          )}
          {canAbort && (
            <button type="button" className="wb-secondary" disabled={busy} onClick={() => void start("abort")}>
              结束待处理旁路
            </button>
          )}
        </article>
      )}
      {(!sessionId || canContinue) && (
        <form className="wb-side-discussion-question" onSubmit={(event) => {
          event.preventDefault();
          if (question.trim() && (sessionId || targetRunId)) void start(sessionId ? "continue" : "start");
        }}>
          {!sessionId && (
            <p>{targetRunId ? <>快照来源 <code title={targetRunId}>{targetRunId}</code></> : "选择一个主 Run 后可启动旁路。"}</p>
          )}
          <label>
            {sessionId ? "续问" : "旁路问题"}
            <textarea rows={3} value={question} onChange={(event) => changeQuestion(event.target.value)} disabled={busy} />
          </label>
          {scopedQuestion && (!canRetainQuestion || localSnapshot) && (
            <p role="status">本窗口最多暂留 {sideQuestionDraftLimit} 项草稿，不会覆盖其他草稿。当前文字仅留在此面板，切换前可先复制。</p>
          )}
          <button type="submit" className="wb-primary" disabled={busy || !question.trim() || (!sessionId && !targetRunId)}>
            {sessionId ? "发送续问" : "启动旁路"}
          </button>
        </form>
      )}
      {canPreview && !currentDraft && (
        <button type="button" className="wb-secondary" disabled={mergeBusy} onClick={() => void beginMerge()}>
          选择合并片段
        </button>
      )}
      {currentDraft && (
        <section className="wb-side-discussion-merge" aria-label="确认合并片段">
          <h3>合并回复片段</h3>
          <p>目标主 Run <code title={currentDraft.preview.target_run_id}>{currentDraft.preview.target_run_id}</code></p>
          <label>
            在回复原文中选取一段文字
            <textarea
              readOnly
              rows={7}
              value={currentDraft.preview.response}
              onSelect={(event) => {
                const field = event.currentTarget;
                const response = currentDraft.preview.response;
                const from = originalOffset(response, field.selectionStart);
                const to = originalOffset(response, field.selectionEnd);
                setSelectedText(response.slice(from, to));
              }}
            />
          </label>
          <button type="button" className="wb-secondary" disabled={mergeBusy || !selectedText.trim() || Boolean(excerptIssue)} onClick={addExcerpt}>
            添加选段（{currentDraft.excerpts.length}/{maxExcerpts}）
          </button>
          {excerptIssue && <p role="status">{excerptIssue}</p>}
          {currentDraft.excerpts.length > 0 && (
            <ol className="wb-side-discussion-excerpts">
              {currentDraft.excerpts.map((excerpt, index) => (
                <li key={excerpt}>
                  <blockquote>{excerpt}</blockquote>
                  <button type="button" className="wb-secondary" disabled={mergeBusy} onClick={() => {
                    setDraft({ ...currentDraft, excerpts: currentDraft.excerpts.filter((_, item) => item !== index) });
                  }}>移除此段</button>
                </li>
              ))}
            </ol>
          )}
          <div className="wb-side-discussion-actions">
            <button type="button" className="wb-secondary" disabled={mergeBusy} onClick={() => setDraft(null)}>关闭选段</button>
            <button type="button" className="wb-primary" disabled={mergeBusy || !canPreview || !currentDraft.excerpts.length} onClick={() => void confirmMerge()}>
              确认合并
            </button>
          </div>
        </section>
      )}
      {merge && (
        <p className="wb-side-discussion-status" role="status">
          <span>{merge.receipt.reason === "target_closed" && merge.receipt.status === "rejected"
            ? "主 Run 已结束，片段未应用"
            : receiptLabels[merge.receipt.status] || merge.receipt.status}</span>
          <small>主 Run <code title={merge.request.target_run_id}>{shortId(merge.request.target_run_id || "")}</code></small>
        </p>
      )}
    </section>
  );
}
