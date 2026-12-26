/**
 * [INPUT]: 隔离的个人清单与工作区操作。
 * [OUTPUT]: 核对待决去重、导航以及刷新失败后的个人资料清除。
 * [POS]: 不连接外部服务。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
import { describe, expect, it, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { desktop } from "../desktop/client";
import AttentionHome from "./AttentionHome";

vi.mock("../desktop/client", () => ({ desktop: { readAttention: vi.fn() } }));

describe("个人关注首页", () => {
  it("合并同一运行的审批，刷新失败清除过时材料，不隐藏工作区异常", async () => {
    const onRun = vi.fn(), onWorkflow = vi.fn();
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({
      at: new Date().toISOString(), agenda: [], issues: [], mandates: [], gaps: ["提醒未录入"],
      opportunities: [{id: "study_one", title: "测试机会", detail: "先核对记录", status: "hold"}],
    }).mockRejectedValueOnce(new Error("private detail"));
    const run = {
      state: "waiting", phase: "waiting", task: "核对", created_at: "", updated_at: "",
      pinned: false, archived: false, waiting_approval: false, waiting_reconcile: false,
    };
    render(<AttentionHome workspace="/demo" workflowError={false}
      onRun={onRun} onWorkflow={onWorkflow} onRefresh={async () => {}}
      runs={[
        {...run, run_id: "r1", title: "重复审批", waiting_approval: true},
        {...run, run_id: "r2", title: "失败记录", state: "failed"},
        {...run, run_id: "r3", title: "正在执行", waiting_reconcile: true, operation_liveness: "in_flight"},
      ]}
      instances={[{workflow_id: "wf", definition_name: "发布审批", created_at: "", finished: false, resume_index: 0, steps: [],
        pending_approval: {run_id: "r1", operation_id: "op1", fingerprint: "test"}}]} />);
    fireEvent.click(await screen.findByText("测试机会"));
    expect(screen.getByText(/discover report --id study_one/)).toBeVisible();
    expect(screen.queryByText("重复审批")).toBeNull();
    expect(screen.queryByText("正在执行")).toBeNull();
    fireEvent.click(screen.getByText("发布审批"));
    expect(onWorkflow).toHaveBeenCalledWith("wf");
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByRole("alert")).toHaveTextContent("个人清单读取失败");
    expect(screen.queryByText("测试机会")).toBeNull();
    expect(screen.queryByText("private detail")).toBeNull();
    fireEvent.click(screen.getByText("失败记录"));
    expect(onRun).toHaveBeenCalledWith("r2");
  });
});
