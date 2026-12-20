/**
 * [INPUT]: 工作区与用户选择的登记。
 * [OUTPUT]: 分别展示一次性确认、领取和对账事实，提供已核验 Run 的只读入口。
 * [POS]: 只读明细，不提供启用、重试或授权动作。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useEffect, useState } from "react";
import { desktop } from "../desktop/client";
import ScheduleContinuation from "./ScheduleContinuation";
import type { ScheduleDetailView } from "../desktop/types";

const confirmationLabels: Record<string, string> = {
  confirmed: "已记录一次性确认，不代表已开始等待",
  revoked: "已撤销",
  expired: "已过期",
};

const dispatchLabels: Record<string, string> = {
  needs_reconciliation: "待对账",
  workflow_verified: "工作流归属已核验",
};

interface DetailProps {
  workspace: string;
  scheduleId: string;
  onOpenRun: (id: string) => void;
}

/** 仅打开明细时读取一次，合上再打开可刷新。 */
export default function ScheduleDetail(props: DetailProps) {
  const [open, setOpen] = useState(false);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>查看确认与运行记录</summary>
      {open && <DetailFacts key={JSON.stringify([props.workspace, props.scheduleId])} {...props} />}
    </details>
  );
}

/** 读取并分行展示独立事实，切换或关闭后不把旧回执写入新选择。 */
function DetailFacts({ workspace, scheduleId, onOpenRun }: DetailProps) {
  const [detail, setDetail] = useState<ScheduleDetailView | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let current = true;
    void desktop.readScheduleDetail({ workspace, schedule_id: scheduleId }).then(
      (result) => {
        if (current) setDetail(result);
      },
      () => {
        if (current) setFailed(true);
      },
    );
    return () => { current = false; };
  }, [workspace, scheduleId]);

  if (failed) return <p role="alert">无法核验这条调度的详情。</p>;
  if (!detail) return <p role="status">正在读取详情…</p>;

  const { confirmation, dispatch } = detail;
  const scheduledRunID = dispatch?.first_run_id;
  const currentRunID = dispatch?.run_id;
  return (
    <>
      <dl>
        <dt>确认</dt>
        <dd>{confirmation ? (confirmationLabels[confirmation.state] ?? "状态未知") : "未发现确认记录"}</dd>
        {confirmation && (
          <>
            <dt>确认截止（UTC）</dt><dd><time dateTime={confirmation.expires_at}>{confirmation.expires_at}</time></dd>
            {confirmation.revoked_at && <><dt>撤销时间（UTC）</dt><dd><time dateTime={confirmation.revoked_at}>{confirmation.revoked_at}</time></dd></>}
          </>
        )}
        <dt>领取</dt>
        <dd>{dispatch ? <time dateTime={dispatch.claimed_at}>{dispatch.claimed_at}</time> : "未发现领取记录"}</dd>
        {dispatch && (
          <>
            <dt>对账</dt><dd>{dispatchLabels[dispatch.state] ?? "状态未知"}</dd>
            <dt>定时首步</dt>
            <dd>{scheduledRunID
              ? scheduledRunID === currentRunID
                ? "与当前步骤是同一次运行"
                : <button type="button" className="wb-ghost" onClick={() => onOpenRun(scheduledRunID)}>查看原始运行</button>
              : "未核验到首步 Run"}</dd>
            <dt>当前步骤 Run</dt>
            <dd>{currentRunID ? (
              <>
                <button type="button" className="wb-ghost" onClick={() => onOpenRun(currentRunID)}>查看当前步骤运行</button>
                {" · "}<code>{currentRunID}</code>（{dispatch.run_phase ?? "阶段未知"}）
              </>
            ) : "未核验到当前 Run"}</dd>
          </>
        )}
      </dl>
      {dispatch?.state === "workflow_verified" && scheduledRunID && (
        <ScheduleContinuation workspace={workspace} scheduleId={scheduleId} />
      )}
    </>
  );
}
