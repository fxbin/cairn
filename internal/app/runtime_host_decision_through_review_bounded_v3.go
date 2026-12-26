// [INPUT]: 宿主控制用例提供本机身份核验。schema7 exact selected private Host for one new bounded mode.
// [OUTPUT]: existing short-dispatch gate with independent exact WID check; never grants.
// [POS]: only explicit new mode, no generic route.
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	hostctrl "github.com/fxbin/cairn/internal/app/internal/host"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// OpenRuntimeHostParallelDecisionDeliveryThroughReviewBoundedClaimGateV3 仅接受新通过审阅实例的 exact WID。
// 复用同一真实 Host 私有目录、选择及 dispatch.lock；实际原 Task/Goal/定义/唯一领取仍须调用方在租约内核验。
func OpenRuntimeHostParallelDecisionDeliveryThroughReviewBoundedClaimGateV3(ctx context.Context, workspace, stateDir, hostID string, selection RuntimeHostSelectedTask, root *os.Root) (*RuntimeHostParallelV2ClaimGate, error) {
	if !decisionDeliveryThroughReviewPlatformSupportedV2() {
		return nil, ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tail, ok := strings.CutPrefix(selection.Workflow, workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV3)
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
