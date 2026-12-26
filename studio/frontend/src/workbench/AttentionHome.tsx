/**
 * [INPUT]: 原生个人清单、当前工作区的会话与流程观察。
 * [OUTPUT]: 今日决策、异常、承诺、机会与委托的只读首页。
 * [POS]: 复用工作台导航。外部文本按纯文本显示，不解释为链接或指令。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
import { desktop } from "../desktop/client";
import type { AttentionItem, AttentionView, RunHistoryView, WorkflowInstanceView } from "../desktop/types";
import "./attention.css";

type Props = {
  workspace: string;
  runs: RunHistoryView[];
  instances: WorkflowInstanceView[];
  workflowError: boolean;
  onRun: (id: string) => void;
  onWorkflow: (id: string) => void;
  onRefresh: () => Promise<void>;
};
type Row = AttentionItem & { open?: () => void };

const labels: Record<string, string> = {
  conflict: "时间冲突", overdue: "已逾期", scheduled: "已安排", today: "今天到期",
  undated: "未定日期", due: "已到期", in_progress: "进行中", review: "待核对",
  attention: "需关注", clear: "已核对", unknown: "尚不确定", paused: "已暂停",
  expired: "已过期", exhausted: "次数用完", test: "可试验", hold: "待补证",
  stale: "资料变化", unavailable: "无法读取", check_host: "需检查",
  approval: "待审批", reconcile: "待对账", failed: "失败",
};

function sourceCommand(id: string) {
  if (id.startsWith("study_")) return "cairn assistant discover report --id " + id;
  if (id.startsWith("mandate_")) return "cairn assistant mandate status --id " + id;
  return id;
}

function Section({ title, rows, empty, tone = "neutral" }: {
  title: string; rows: Row[]; empty: string; tone?: "neutral" | "alert" | "opportunity";
}) {
  return (
    <section className={"ah-section ah-" + tone} aria-label={title}>
      <h2>{title} <span>{rows.length}</span></h2>
      {rows.length === 0 && <p className="ah-empty">{empty}</p>}
      {rows.map((row, index) => {
        const content = <>
          <span className="ah-text"><strong>{row.title}</strong><small>{row.detail}</small></span>
          <span className={"ah-label ah-" + row.status}>{labels[row.status] ?? row.status}</span>
        </>;
        const key = row.id + "-" + index;
        return row.open ? (
          <button key={key} className="ah-row" type="button" onClick={row.open}>{content}<span aria-hidden="true">→</span></button>
        ) : (
          <details key={key}>
            <summary className="ah-row">{content}<span className="ah-chevron" aria-hidden="true">⌄</span></summary>
            <code dir="ltr">{sourceCommand(row.id)}</code>
          </details>
        );
      })}
    </section>
  );
}

/** 按操作归属合并重复提醒。进行中的操作不提供对账建议。 */
function workspaceRows({ runs, instances, onWorkflow, onRun }: Props) {
  const decisions: Row[] = [];
  const issues: Row[] = [];
  const covered = new Set<string>();
  for (const wf of instances) {
    if (wf.finished) continue;
    const pending = wf.pending_reconcile ?? wf.pending_approval;
    if (!pending) continue;
    covered.add(pending.run_id);
    if (wf.pending_reconcile && wf.operation_liveness === "in_flight") continue;
    const reconcile = Boolean(wf.pending_reconcile);
    (reconcile ? issues : decisions).push({
      id: wf.workflow_id, title: wf.definition_name || wf.workflow_id, detail: "工作流 · 查看步骤与证据",
      status: reconcile ? "reconcile" : "approval", open: () => onWorkflow(wf.definition?.id || wf.workflow_id),
    });
  }
  for (const run of runs) {
    if (covered.has(run.run_id)) continue;
    if (run.waiting_reconcile && run.operation_liveness === "in_flight") continue;
    const status = run.waiting_reconcile ? "reconcile" : run.waiting_approval ? "approval" : "failed";
    (status === "approval" ? decisions : issues).push({
      id: run.run_id, title: run.title || run.task || run.run_id, detail: "会话 · 查看运行记录",
      status, open: () => onRun(run.run_id),
    });
  }
  return { decisions, issues };
}

export default function AttentionHome(props: Props) {
  const [version, setVersion] = useState(0);
  const [view, setView] = useState<AttentionView>();
  const [error, setError] = useState(false);
  const [workspaceError, setWorkspaceError] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [busy, setBusy] = useState(true);
  useEffect(() => {
    let current = true;
    setBusy(true);
    setError(false);
    setView(undefined);
    void desktop.readAttention().then((next) => {
      if (current) setView(next);
    }).catch(() => {
      if (current) setError(true);
    }).finally(() => {
      if (current) setBusy(false);
    });
    return () => { current = false; };
  }, [version]);

  const { decisions, issues } = workspaceRows(props);
  const refreshed = view && new Date(view.at);
  const refresh = () => {
    setVersion((current) => current + 1);
    setRefreshing(true);
    void props.onRefresh().then(() => setWorkspaceError(false)).catch(() => setWorkspaceError(true)).finally(() => setRefreshing(false));
  };
  const incomplete = workspaceError || props.workflowError;
  return (
    <section className="wb-content-page ah-page" aria-label="今日关注">
      <div className="ah-wrap">
        <header className="ah-header">
          <div>
            <div className="ah-date">{(refreshed || new Date()).toLocaleDateString("zh-CN", {month: "long", day: "numeric", weekday: "long"})}</div>
            <h1>今日关注</h1>
          </div>
          <button type="button" onClick={refresh} disabled={busy || refreshing}>
            <svg aria-hidden="true" viewBox="0 0 20 20" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round"><path d="M17 4v5h-5M3 16v-5h5M16.6 8A7 7 0 0 0 4 6m-.6 6A7 7 0 0 0 16 14"/></svg>
            {busy || refreshing ? "核对中" : "刷新"}
          </button>
        </header>
        {error && <p role="alert">个人清单读取失败。请核对本机资料后刷新。</p>}
        {incomplete && <p role="alert">工作区记录未能全部更新。请在操作前核对原始状态。</p>}
        <div className="ah-grid">
          <div>
            <Section title="等你决定" rows={decisions} empty={!props.workspace ? "选择项目后可在这里查看审批。" : incomplete ? "审批状态待核对。" : "当前工作区暂无待审批事项。"} />
            <Section title="需要核对" tone="alert" rows={[...issues, ...(view?.issues ?? [])]}
              empty={error || incomplete ? "部分记录不可用。" : busy ? "正在核对…" : "已读取的记录中没有待处理异常。"} />
            {view && <Section title="值得探索" tone="opportunity" rows={view.opportunities}
              empty="暂无待选方案。完成探索审查后，可在这里核对实验和证据缺口。" />}
          </div>
          <div>
            {view && <>
              <Section title="今天的安排" rows={view.agenda} empty="本机暂无已录入的今日事项。" />
              <Section title="长期委托" rows={view.mandates} empty="尚无委托。创建后可在这里查看检查次数和下次时间。" />
              <aside className="ah-meta">
                <strong>个人资料 · 本机</strong>
                <span>{refreshed?.toLocaleTimeString("zh-CN", {hour: "2-digit", minute: "2-digit"})} 核对</span>
                {view.gaps.length > 0 && <p>{view.gaps.join(" · ")}</p>}
              </aside>
            </>}
          </div>
        </div>
      </div>
    </section>
  );
}
