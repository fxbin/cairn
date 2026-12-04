/**
 * [INPUT]: 当前工作区内明确选择的已领取登记。
 * [OUTPUT]: 续跑范围预览、独立授权的确认与撤销。
 * [POS]: 不启动任务；用户必须逐次查看并确认范围。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 * Author: fxbin
 */
import { useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { ScheduleContinuationView } from "../desktop/types";

const states: Record<string, string> = {
  preview: "待确认",
  confirmed: "已确认，未由此启动",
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
  const [error, setError] = useState(false);
  const requestInFlight = useRef(false);
  const request = { workspace, schedule_id: scheduleId };

  async function submit(action: "read" | "confirm" | "revoke") {
    if (requestInFlight.current) return;
    const digest = view?.digest;
    if (action !== "read" && !digest) return;
    requestInFlight.current = true;
    setBusy(true);
    setError(false);
    try {
      if (action === "read") {
        setView(await desktop.readScheduleContinuation(request));
      } else if (action === "confirm" && digest && view?.expires_at) {
        setView(await desktop.confirmScheduleContinuation({ ...request, digest, expires_at: view.expires_at }));
      } else if (action === "revoke" && digest) {
        setView(await desktop.revokeScheduleContinuation({ ...request, digest }));
      }
    } catch {
      setView(null);
      setError(true);
    } finally {
      requestInFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <section aria-label="独立续跑授权">
      <button type="button" disabled={busy} onClick={() => void submit("read")}>读取续跑授权</button>
      {error && <p role="alert">暂不能核验续跑授权。请重新读取；此处未启动任何运行。</p>}
      {view && (
        <>
          <p>续跑授权：{states[view.state] ?? "状态未知"}</p>
          <p>任务 {view.task_id}（修订 {view.task_revision}），来源 Run：{view.first_run_id}</p>
          <p>授权范围：{view.steps?.map((step) => steps[step.kind] ?? step.id).join("、")}。不包含人工验收，也不会自动启动。</p>
          {view.expires_at && <p>截止（UTC）：<time dateTime={view.expires_at}>{view.expires_at}</time></p>}
          {view.state === "preview" && (
            <button type="button" disabled={busy || !view.digest || !view.expires_at} onClick={() => void submit("confirm")}>确认上述续跑范围</button>
          )}
          {view.state === "confirmed" && (
            <button type="button" disabled={busy || !view.digest} onClick={() => void submit("revoke")}>撤销续跑授权</button>
          )}
        </>
      )}
    </section>
  );
}
