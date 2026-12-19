// [INPUT]: 2–6 个不同工作区各自已准备的目标下一项、原交接文件及精确扇出确认。
// [OUTPUT]: 固定顺序的首个 Worker 结果；下游验证与人工验收留在原工作流。
// [POS]: 单次本地调用，复用任务/工作流/Run 锁及 Provider 准入；无后台服务、重试或合并权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/ports"
)

const (
	// GoalFanoutMaxLanes 是单次本地扇出审阅和运行的硬上限。
	GoalFanoutMaxLanes     = 6
	goalFanoutRequestLimit = 60
	// goalFanoutNoCredential 是准入身份占位符，扇出运行绝不从该引用读取密钥。
	goalFanoutNoCredential = "CAIRN_LOCAL_FANOUT_NO_KEY"
)

// GoalFanoutItem 指明独立工作区的一个原目标交接。交接本身不授权启动。
type GoalFanoutItem struct {
	Scope   TaskScope
	Handoff []byte
}

// GoalFanoutLane 展示固定的首派发绑定，便于操作者逐项核对状态根和限额。
type GoalFanoutLane struct {
	Workspace        string                   `json:"workspace"`
	StateDir         string                   `json:"state_dir"`
	MaxModelRequests uint64                   `json:"max_model_requests"`
	Location         PreparedGoalTaskLocation `json:"location"`
}

// GoalFanoutReview 是一次性首派发审阅，行顺序也进入摘要。
type GoalFanoutReview struct {
	Lanes            []GoalFanoutLane `json:"lanes"`
	MaxModelRequests uint64           `json:"max_model_requests"`
	Digest           string           `json:"digest"`
}

// GoalFanoutOutcome 保留所有独立结果；单项失败不会假装撤销其他已记录的 Worker。
type GoalFanoutOutcome struct {
	Review GoalFanoutReview `json:"review"`
	Tasks  []TaskView       `json:"tasks"`
}

// goalFanoutRoots 在任务挂接和首派发锁内确认工作区和状态根仍是审阅时的目录对象。
type goalFanoutRoots struct {
	paths [2]string
	files [2]os.FileInfo
}

// verified 检查规范路径及目录对象未被替换；不把符号链接或路径字符串当作身份。
func (roots goalFanoutRoots) verified(workspace, stateDir string) error {
	for i, path := range [2]string{workspace, stateDir} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || resolved != roots.paths[i] {
			return ErrTaskConflict
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() || !os.SameFile(info, roots.files[i]) {
			return ErrTaskConflict
		}
	}
	return nil
}

// goalFanoutScopesConflict 逐级用目录对象判定覆盖，与大小写、符号链接和路径别名无关。
func goalFanoutScopesConflict(left, right goalFanoutRoots) (bool, error) {
	for _, pair := range [][2]goalFanoutRoots{{left, right}, {right, left}} {
		for _, path := range pair[0].paths {
			for current := path; ; current = filepath.Dir(current) {
				info, err := os.Stat(current)
				if err != nil {
					return false, err
				}
				for _, root := range pair[1].files {
					if os.SameFile(info, root) {
						return true, nil
					}
				}
				if current == filepath.Dir(current) {
					break
				}
			}
		}
	}
	return false, nil
}

// goalFanoutScope 只允许本机显式准入 Provider；不装配浏览器、命令、MCP、钩子、技能或回传。
func goalFanoutScope(input TaskScope) (TaskScope, goalFanoutRoots, error) {
	var roots goalFanoutRoots
	cfg := input.Config
	dest, err := url.Parse(cfg.Provider.BaseURL)
	if !filepath.IsAbs(input.Workspace) || !filepath.IsAbs(input.StateDir) || err != nil || dest == nil ||
		dest.Scheme != "http" || !net.ParseIP(dest.Hostname()).IsLoopback() ||
		dest.User != nil || dest.RawQuery != "" || dest.Fragment != "" ||
		cfg.Provider.Admission != config.ProviderAdmissionRequired || cfg.Provider.APIKeyEnv != goalFanoutNoCredential || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions ||
		cfg.Policy.Exec != "deny" || cfg.Policy.Write != "deny" || cfg.Tools != (config.ToolsConfig{}) || cfg.MCP != nil ||
		cfg.Skills != nil || len(cfg.Hooks) != 0 || cfg.Telemetry.Enabled || cfg.Verification.AutoAfterPatch {
		return TaskScope{}, roots, fmt.Errorf("%w: fan-out requires isolated roots and an admitted no-key loopback Worker without external tools, hooks or command execution", ErrTaskTransition)
	}
	for i, path := range [2]string{input.Workspace, input.StateDir} {
		roots.paths[i], err = filepath.EvalSymlinks(path)
		if err != nil {
			return TaskScope{}, roots, err
		}
		roots.files[i], err = os.Stat(roots.paths[i])
		if err != nil || !roots.files[i].IsDir() {
			return TaskScope{}, roots, ErrTaskConflict
		}
	}
	workspace, state := roots.paths[0], roots.paths[1]
	if os.SameFile(roots.files[0], roots.files[1]) || requireStateOutsideWorkspace(workspace, state, "fan-out state must be outside workspace") != nil ||
		requireStateOutsideWorkspace(state, workspace, "fan-out workspace must be outside state") != nil {
		return TaskScope{}, roots, ErrTaskConflict
	}
	input.Workspace, input.StateDir = workspace, state
	return input, roots, nil
}

// PreviewGoalFanout 只读重核全部目标、目录独立性、单次预算及现行准入。
func (service Service) PreviewGoalFanout(ctx context.Context, items []GoalFanoutItem) (GoalFanoutReview, error) {
	review, _, err := service.prepareGoalFanout(ctx, items)
	return review, err
}

// preparedGoalFanoutLane 保留只读核验材料以便逐项走原目标首派发锁。
type preparedGoalFanoutLane struct {
	scope   TaskScope
	handoff []byte
	roots   goalFanoutRoots
}

// prepareGoalFanout 校验完整批次后再形成摘要，不创建任务、工作流、锁或 Run。
func (service Service) prepareGoalFanout(ctx context.Context, items []GoalFanoutItem) (GoalFanoutReview, []preparedGoalFanoutLane, error) {
	if len(items) < 2 || len(items) > GoalFanoutMaxLanes {
		return GoalFanoutReview{}, nil, ErrTaskConflict
	}
	review := GoalFanoutReview{Lanes: make([]GoalFanoutLane, 0, len(items))}
	lanes := make([]preparedGoalFanoutLane, 0, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return GoalFanoutReview{}, nil, err
		}
		scope, roots, err := goalFanoutScope(item.Scope)
		if err != nil {
			return GoalFanoutReview{}, nil, err
		}
		for _, prior := range lanes {
			overlap, err := goalFanoutScopesConflict(prior.roots, roots)
			if err != nil {
				return GoalFanoutReview{}, nil, err
			}
			if overlap {
				return GoalFanoutReview{}, nil, fmt.Errorf("%w: fan-out workspaces and state roots must be disjoint", ErrTaskConflict)
			}
		}
		if len(item.Handoff) == 0 || len(item.Handoff) > GoalHandoffMaxBytes {
			return GoalFanoutReview{}, nil, ErrTaskConflict
		}
		handoff := bytes.Clone(item.Handoff)
		location, err := service.LocatePreparedGoalNext(ctx, scope, handoff)
		if err != nil {
			return GoalFanoutReview{}, nil, err
		}
		if location.AttachedBeforeDispatch {
			return GoalFanoutReview{}, nil, ErrTaskConflict
		}
		view, err := service.GetTask(ctx, scope, location.TaskID)
		if err != nil {
			return GoalFanoutReview{}, nil, err
		}
		_, hash, err := scope.resolve()
		if err != nil {
			return GoalFanoutReview{}, nil, err
		}
		b := view.WorkflowBinding
		if b == nil || b.Attached || b.WorkflowID != location.WorkflowID || view.Revision != location.TaskRevision ||
			b.MaxModelRequests == 0 || b.MaxModelRequests > goalFanoutRequestLimit-review.MaxModelRequests {
			return GoalFanoutReview{}, nil, ErrTaskConflict
		}
		if err := checkManualHostPreparedBinding(scope, hash, view); err != nil {
			return GoalFanoutReview{}, nil, err
		}
		review.MaxModelRequests += b.MaxModelRequests
		review.Lanes = append(review.Lanes, GoalFanoutLane{scope.Workspace, scope.StateDir, b.MaxModelRequests, location})
		lanes = append(lanes, preparedGoalFanoutLane{scope, handoff, roots})
	}
	raw, err := json.Marshal(review)
	if err != nil {
		return GoalFanoutReview{}, nil, err
	}
	review.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("cairn-goal-first-worker-fanout-v1\x00"), raw...)))
	return review, lanes, nil
}

// StartGoalFanout 仅从同一审阅摘要并行首启；每项独立落盘，不自动重试或推进后续步骤。
func (service Service) StartGoalFanout(ctx context.Context, items []GoalFanoutItem, expected string) (GoalFanoutOutcome, error) {
	if !validIssueDigest(expected) {
		return GoalFanoutOutcome{}, ErrTaskConflict
	}
	review, lanes, err := service.prepareGoalFanout(ctx, items)
	if err != nil {
		return GoalFanoutOutcome{}, err
	}
	if review.Digest != expected {
		return GoalFanoutOutcome{}, ErrTaskConflict
	}
	out := GoalFanoutOutcome{Review: review, Tasks: make([]TaskView, len(lanes))}
	failure := make([]error, len(lanes))
	var workers sync.WaitGroup
	for i, lane := range lanes {
		workers.Add(1)
		go func(i int, lane preparedGoalFanoutLane) {
			defer workers.Done()
			if err := ctx.Err(); err != nil {
				failure[i] = err
				return
			}
			p := review.Lanes[i].Location
			out.Tasks[i], failure[i] = service.StartGoalNextTaskWorkflow(ctx, lane.scope, p.TaskID, PreparedTaskFirstStartOptions{
				Revision: p.TaskRevision, WorkflowID: workflow.ID(p.WorkflowID), DefinitionRevision: p.Plan.DefinitionRevision,
				manualHost: true, fanoutRoots: &lane.roots,
			}, lane.handoff, p.SequenceDigest)
			if failure[i] != nil {
				failure[i] = fmt.Errorf("fan-out lane %d: %w", i+1, failure[i])
			}
		}(i, lane)
	}
	workers.Wait()
	return out, errors.Join(failure...)
}

// goalFanoutWorkerProvider 只允许模型看到并提出本地读取，不添加业务工具或绕过本来的 Policy。
type goalFanoutWorkerProvider struct{ ports.Provider }

// Stream 去掉非读工具，并在提交任何未公布的工具建议前失败关闭。
func (worker goalFanoutWorkerProvider) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	request.Tools = slices.DeleteFunc(slices.Clone(request.Tools), func(tool ports.ToolSpec) bool {
		return !goalFanoutReadTool(tool.Name)
	})
	return worker.Provider.Stream(ctx, request, func(event ports.ModelEvent) error {
		if event.ToolCall != nil && !goalFanoutReadTool(event.ToolCall.Name) {
			return fmt.Errorf("%w: fan-out Worker only allows local file reads", ErrTaskTransition)
		}
		return emit(event)
	})
}

// goalFanoutReadTool 明确保留三个已有只读工具，未知或新工具默认不进入扇出。
func goalFanoutReadTool(name string) bool {
	return name == "list_files" || name == "read_file" || name == "search_text"
}
