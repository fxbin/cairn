//go:build darwin || linux

// [INPUT]: 原明确合成任务、直连 Provider 审阅及已存在私有状态目录。
// [OUTPUT]: 保留原严格路径、所有者和 inode 身份核验。
// [POS]: 专属平台边界；不读取密钥、不执行或授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"errors"
	"path/filepath"
	"syscall"

	"github.com/fxbin/cairn/internal/canonicaljson"
)

// workerDecisionDeliveryPlatformSupportedV1 仅表明已实现原私有本机边界，不承诺实际运行成功。
func workerDecisionDeliveryPlatformSupportedV1() bool { return true }

// workerDecisionDeliveryScopeV1 固定实际私有空合成目录、state inode 和明确直连审阅，不读密钥。
func workerDecisionDeliveryScopeV1(input TaskScope, providerReview TaskParallelModelPilotProviderReviewV1) (TaskScope, string, string, error) {
	if providerReview.Route != TaskParallelModelPilotDirectV1 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	r, err := ReviewTaskParallelModelPilotProviderV1(input, providerReview.Route)
	if err != nil || r != providerReview {
		return TaskScope{}, "", "", errors.Join(ErrTaskConflict, err)
	}
	scope, hash, err := taskParallelDisposableScopeV2(input)
	if err != nil || hash != providerReview.WorkspaceHash {
		return TaskScope{}, "", "", errors.Join(ErrTaskConflict, err)
	}
	cfg := scope.Config
	if len(cfg.Policy.EnvAllow) != 0 || cfg.Sandbox.Backend != "host" || cfg.Sandbox.DockerImage != "" || checkTaskParallelTailFixtureV2(scope) != nil {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	cmd := cfg.Verification.Commands[0]
	if cmd.CWD != "." || cmd.Timeout != "1s" || cmd.MaxOutputBytes != 1024 || len(cmd.Env) != 0 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	info, err := projectVerificationPairPrivateDir(scope.StateDir)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	for _, path := range []string{filepath.Join(scope.StateDir, "workspaces"), filepath.Dir(workflowDBPath(scope.StateDir, hash))} {
		if _, err := projectVerificationPairPrivateDir(path); err != nil {
			return TaskScope{}, "", "", err
		}
	}
	stateHash, err := canonicaljson.Fingerprint("cairn.app.worker-decision-delivery.state.v1", struct {
		Path   string `json:"path"`
		Device uint64 `json:"device"`
		Inode  uint64 `json:"inode"`
	}{scope.StateDir, uint64(st.Dev), uint64(st.Ino)})
	return scope, hash, stateHash, err
}
