// [INPUT]: 原探索运行的日志、当前有效资料、用户选项与显式目标工作区。
// [OUTPUT]: 可离线复查的报告，或一项持久实验任务与未执行的工作流预览。
// [POS]: 一次性人审门。先记录创建意图，未确认时不重试。不会启动工作流。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/workbench/assistant"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

// loadDiscovery 在任何读取操作前要求外部编号与存储身份、原输入摘要一致。
func (service Service) loadDiscovery(ctx context.Context, root *os.Root, state, id string) (DiscoveryReport, error) {
	r, err := loadCheckpoint[DiscoveryReceipt](root, id+".json")
	if err != nil {
		return DiscoveryReport{}, err
	}
	if r.ID != id || r.InputDigest != "sha256:"+strings.TrimPrefix(id, "study_") {
		return DiscoveryReport{}, ErrStateCorrupt
	}
	switch r.Phase {
	case "proposal_started", "proposal_complete", "proposal_stopped", "challenge_started", "challenge_complete", "challenge_stopped", "awaiting_choice":
		if r.TaskID != "" || r.Pick != 0 || r.WorkspaceHash != "" {
			return DiscoveryReport{}, ErrStateCorrupt
		}
	case "adopting", "adopted":
		if r.Pick < 1 || r.Pick > assistant.DiscoveryCandidates || !contract.ValidEvidenceDigest(r.WorkspaceHash) || (r.Phase == "adopted") != (r.TaskID != "") {
			return DiscoveryReport{}, ErrStateCorrupt
		}
	default:
		return DiscoveryReport{}, ErrStateCorrupt
	}
	return service.materializeDiscovery(ctx, state, r)
}

// DiscoveryHistory 从原会话重建报告。没有确认的阶段只显示状态。
func (service Service) DiscoveryHistory(ctx context.Context, state, id string) (out DiscoveryReport, err error) {
	if !studyID.MatchString(id) {
		return out, errors.New("invalid study id")
	}
	err = withAssistantState(state, id+".json", false, func(root *os.Root) error {
		var e error
		out, e = service.loadDiscovery(ctx, root, state, id)
		return e
	})
	return out, err
}

// Adoption 指明只创建哪一项实验，不包含工作流执行权限。
type Adoption struct {
	ID        string
	Pick      int
	Confirm   string
	StateDir  string
	Workspace string
}

// ExperimentTask 把已选择的实验与普通持久任务和工作流预览关联。
type ExperimentTask struct {
	StudyID string   `json:"study_id"`
	Task    Task     `json:"task"`
	Plan    TaskPlan `json:"plan"`
}

// AdoptDiscovery 只在资料未漂移且该项通过独立检查时接受用户明确选择。
func (service Service) AdoptDiscovery(ctx context.Context, a Adoption) (out ExperimentTask, err error) {
	if !studyID.MatchString(a.ID) || !contract.ValidEvidenceDigest(a.Confirm) || a.Pick < 1 || a.Pick > assistant.DiscoveryCandidates || strings.TrimSpace(a.Workspace) == "" {
		return out, errors.New("需要核对的报告、选项编号和明确的工作区")
	}
	scope, hash, err := (TaskScope{Workspace: a.Workspace, StateDir: a.StateDir, Config: config.Defaults()}).resolve()
	if err != nil {
		return out, err
	}
	if err = requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return out, err
	}
	name := a.ID + ".json"
	err = withAssistantState(a.StateDir, name, true, func(root *os.Root) error {
		report, err := service.loadDiscovery(ctx, root, a.StateDir, a.ID)
		if err != nil {
			return err
		}
		r := report.DiscoveryReceipt
		if r.Phase != "awaiting_choice" || report.Digest != a.Confirm {
			return errors.New("报告已经处理或摘要不匹配")
		}
		option := report.Options[a.Pick-1]
		review := report.Reviews[a.Pick-1]
		if review.Verdict != "test" {
			return errors.New("该方案仍需补证，不能立项")
		}
		current, err := service.PreviewDiscovery(a.StateDir, report.Input.Trial)
		if err != nil || current.Digest != r.InputDigest {
			return errors.Join(errors.New("资料已撤销、过期或变更，请重新探索"), err)
		}
		definition := TaskDefinition{
			Goal:       fmt.Sprintf("实验 %s｜对象 %s｜假设 %s｜行动 %s｜来源 %s 第 %d 项", option.Title, option.Customer, option.Claim, option.Experiment, a.ID, a.Pick),
			Acceptance: []string{"记录实际结果并对照成功标准 " + option.Success, "核对停止条件 " + option.Stop, "核对反例 " + review.Objection, "补充或明确标记证据缺口 " + review.Gap},
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		r.Phase, r.Pick, r.WorkspaceHash = "adopting", a.Pick, hash
		if err = saveCheckpoint(root, name, r); err != nil {
			return err
		}
		task, err := service.CreateTask(ctx, scope, definition)
		if err != nil {
			return fmt.Errorf("立项状态未确认，请检查任务清单，不自动重试: %w", err)
		}
		r.Phase, r.TaskID = "adopted", task.ID
		if err = saveCheckpoint(root, name, r); err != nil {
			return fmt.Errorf("任务 %s 已创建，回执未确认: %w", task.ID, err)
		}
		plan, err := service.PreviewTaskPlan(ctx, scope, task.ID, 0)
		if err != nil {
			return fmt.Errorf("任务 %s 已创建，计划预览失败: %w", task.ID, err)
		}
		out = ExperimentTask{StudyID: a.ID, Task: task, Plan: plan}
		return nil
	})
	return out, err
}
