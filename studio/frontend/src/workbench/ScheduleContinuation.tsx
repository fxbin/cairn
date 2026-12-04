/**
 * [INPUT]: 当前工作区内明确选择的已领取登记。
 * [OUTPUT]: 独立续跑授权及另行显式续跑。
 * [POS]: 确认授权不启动任务，另行续跑按钮才启动。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ScheduleContinuationView } from "../desktop/types";

const states: Record<string, string> = {
  preview: "待确认",
  confirmed: "已确认（此处仅显示授权状态）",
  revoked: "已撤销",
  expired: "已过期",
  original_revoked: "原始授权已撤销",
  clock_before_confirmation: "系统时间早于确认时间，授权不可用",
};

const steps: Record<string, string> = { verify: "程序检查", review: "独立审查" };

/** 用户先读取精确范围，再单独确认或撤销；失败后要求重新读回执。 */
export default function ScheduleContinuation({ workspace, scheduleId }: { workspace: string; scheduleId: string }) {
  const [view, setView] = useState<ScheduleContinuationView | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const requestInFlight = useRef(false);
  const request = { workspace, schedule_id: scheduleId };

  async function submit(action: "read" | "confirm" | "revoke" | "run") {
    if (requestInFlight.current) return;
    const digest = view?.digest;
    if (action !== "read" && !digest) return;
    requestInFlight.current = true;
    setBusy(true);
    setMessage("");
    try {
      if (action === "read") {
        setView(await desktop.readScheduleContinuation(request));
      } else if (action === "confirm" && digest && view?.expires_at) {
        setView(await desktop.confirmScheduleContinuation({ ...request, digest, expires_at: view.expires_at }));
        setMessage("授权已确认。要现在续跑，请先重新读取最新状态。");
      } else if (action === "revoke" && digest) {
        setView(await desktop.revokeScheduleContinuation({ ...request, digest }));
      } else if (action === "run" && digest && view?.can_run) {
        const result = await desktop.runScheduleContinuation({ ...request, digest });
        setView({ ...view, can_run: false });
        setMessage(result.error
          ? "续跑未继续推进，请查看工作流的最新状态。"
          : result.view.phase === "waiting_human"
            ? "程序检查和独立审查已通过，等待人工验收。"
            : "续跑已停止，请查看工作流的最新状态。");
      }
    } catch {
      setView(null);
      setMessage(action === "run"
        ? "未能确认续跑结果。请查看工作流，勿重复启动。"
        : "暂不能核验续跑授权，请重新读取。");
    } finally {
      requestInFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <section aria-label="独立续跑授权">
      <button type="button" disabled={busy} onClick={() => void submit("read")}>读取续跑授权</button>
      {message && <p role="status">{message}</p>}
      {view && (
        <>
          <p>续跑授权：{states[view.state] ?? "状态未知"}</p>
          <p>任务 {view.task_id}（修订 {view.task_revision}），来源 Run：{view.first_run_id}</p>
          <p>授权范围：{view.steps?.map((step) => steps[step.kind] ?? step.id).join("、")}。不包含人工验收，也不会自动启动。</p>
          {view.expires_at && <p>截止（UTC）：<time dateTime={view.expires_at}>{view.expires_at}</time></p>}
          {view.state === "preview" && (
            <button type="button" disabled={busy || !view.digest || !view.expires_at} onClick={() => void submit("confirm")}>确认上述续跑范围</button>
          )}
          {view.state === "confirmed" && view.can_run && (
            <button type="button" disabled={busy || !view.digest} onClick={() => void submit("run")}>现在续跑上述两步</button>
          )}
          {view.state === "confirmed" && (
            <button type="button" disabled={busy || !view.digest} onClick={() => void submit("revoke")}>撤销续跑授权</button>
          )}
        </>
      )}
    </section>
  );
}
