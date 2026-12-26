// [INPUT]: 宿主控制用例提供本机身份核验。显式新 schema6 任务选择、受支持的原本机 Host 控制及固定合成 Program 配置。
// [OUTPUT]: 原 Host 的专属入场门和程序沙箱前置核验；不签发执行、批准或恢复。
// [POS]: 当前只允许 macOS 原生 Seatbelt 的隔离通过审阅模式，旧 schema1–5 路径不变。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// ErrDecisionDeliveryThroughReviewPlatformUnavailableV2 表示该新模式缺少本轮要求的原生约束。
var ErrDecisionDeliveryThroughReviewPlatformUnavailableV2 = errors.New("decision delivery through review requires native macOS Seatbelt")

// decisionDeliveryThroughReviewPlatformSupportedV2 限定本次新模式的程序沙箱平台，不改变旧模式。
func decisionDeliveryThroughReviewPlatformSupportedV2() bool {
	return runtime.GOOS == "darwin"
}

// requireDecisionDeliveryThroughReviewProgramConfinementV2 只核固定实际 Program 配置及本机约束；不启动命令。
// 原 coding 档允许工作区写入，但此试点仅准许单一精确 grep 并另核真实结果和前后版本，不能宣称 OS 工作区只读。
func requireDecisionDeliveryThroughReviewProgramConfinementV2(scope TaskScope) error {
	if !decisionDeliveryThroughReviewPlatformSupportedV2() || !tools.OSSandboxAvailable() || tools.HostConfinementName() != "host+seatbelt" {
		return ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
	}
	cfg := scope.Config
	if cfg.Sandbox.Backend != string(tools.ExecBackendHost) || cfg.Sandbox.DockerImage != "" || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || len(cfg.Policy.EnvAllow) != 0 || checkTaskParallelTailFixtureV2(scope) != nil {
		return ErrTaskConflict
	}
	cmd := cfg.Verification.Commands[0]
	if cmd.CWD != "." || cmd.Timeout != "1s" || cmd.MaxOutputBytes != 1024 || len(cmd.Env) != 0 {
		return ErrTaskConflict
	}
	if _, present := os.LookupEnv("GOFLAGS"); present {
		return ErrTaskConflict
	}
	if tools.OSSandboxConfinementReason(tools.SeatbeltOptions{WorkspaceRoot: scope.Workspace, WriteMode: tools.SeatbeltWriteWorkspace, AllowNetwork: false}) != "" {
		return ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
	}
	return nil
}

// OpenRuntimeHostParallelDecisionDeliveryThroughReviewClaimGateV2 仅接受新通过审阅实例的 exact WID。
// 复用同一真实 Host 私有目录、选择及 dispatch.lock；实际原 Task/Goal/定义/唯一领取仍须调用方在租约内核验。
func OpenRuntimeHostParallelDecisionDeliveryThroughReviewClaimGateV2(ctx context.Context, workspace, stateDir, hostID string, selection RuntimeHostSelectedTask, root *os.Root) (*RuntimeHostParallelV2ClaimGate, error) {
	if !decisionDeliveryThroughReviewPlatformSupportedV2() {
		return nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tail, ok := strings.CutPrefix(selection.Workflow, workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV2)
	raw, err := hex.DecodeString(tail)
	if root == nil || !ValidRuntimeHostControlID(hostID) || !hostctrl.ValidSelection(selection) || !ok || err != nil || len(raw) != 32 || hex.EncodeToString(raw) != tail || tail == workflow.GenesisHash {
		return nil, ErrRuntimeHostParallelV2Control
	}
	scope, err := ResolveRuntimeHostControlScope(workspace, stateDir)
	if err != nil || filepath.Clean(root.Name()) != hostctrl.ControlPath(scope, hostID) {
		return nil, ErrRuntimeHostParallelV2Control
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	defer base.Close()
	baseInfo, err := base.Stat(".")
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	rootInfo, err := root.Stat(".")
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode().Perm() != 0700 {
		return nil, ErrRuntimeHostParallelV2Control
	}
	selectionInfo, err := root.Lstat(hostctrl.SelectionFile)
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	lockInfo, err := root.Lstat(HostControlDispatchLock)
	if err != nil {
		return nil, ErrRuntimeHostParallelV2Control
	}
	gate := &RuntimeHostParallelV2ClaimGate{scope: scope, root: root, hostID: hostID, selection: selection, baseInfo: baseInfo, rootInfo: rootInfo, selectionInfo: selectionInfo, lockInfo: lockInfo}
	if err = gate.check(ctx); err != nil {
		return nil, err
	}
	return gate, nil
}
