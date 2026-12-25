//go:build darwin

// [INPUT]: 原明确合成任务、冻结直连 Provider 及本阶段私有工作区状态。
// [OUTPUT]: 完整原私有路径、所有者/inode、空目录或唯一准确标记核验。
// [POS]: 不读取密钥，不执行，不授予权限；只 Darwin 原 Seatbelt 路径。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// decisionDeliveryMarkerIdentityV2 验证每次已取得的文件信息仍是同一私有单链接普通标记。
func decisionDeliveryMarkerIdentityV2(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 15 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}

// decisionDeliveryWorkspaceMarkerV2 确保明确阶段空或唯一固定15字节标记，拒绝链接、漂移和额外路径。
func decisionDeliveryWorkspaceMarkerV2(scope TaskScope, afterWrite bool) error {
	entries, err := os.ReadDir(scope.Workspace)
	if err != nil {
		return err
	}
	if !afterWrite {
		if len(entries) != 0 {
			return ErrTaskConflict
		}
		return nil
	}
	if len(entries) != 1 || entries[0].Name() != "answer.txt" {
		return ErrTaskConflict
	}
	path := filepath.Join(scope.Workspace, "answer.txt")
	before, err := os.Lstat(path)
	if err != nil || !decisionDeliveryMarkerIdentityV2(before) {
		return errors.Join(ErrTaskConflict, err)
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	opened, statErr := file.Stat()
	raw, readErr := io.ReadAll(io.LimitReader(file, 16))
	end, endErr := file.Stat()
	closeErr := file.Close()
	after, afterErr := os.Lstat(path)
	if statErr != nil || readErr != nil || endErr != nil || closeErr != nil || afterErr != nil || !decisionDeliveryMarkerIdentityV2(opened) || !decisionDeliveryMarkerIdentityV2(end) || !decisionDeliveryMarkerIdentityV2(after) || !os.SameFile(before, opened) || !os.SameFile(before, end) || !os.SameFile(before, after) || before.Mode() != opened.Mode() || before.Mode() != end.Mode() || before.Mode() != after.Mode() || before.ModTime() != opened.ModTime() || before.ModTime() != end.ModTime() || before.ModTime() != after.ModTime() || before.Size() != opened.Size() || before.Size() != end.Size() || before.Size() != after.Size() || string(raw) != "fixture-result\n" {
		return ErrTaskConflict
	}
	final, err := os.ReadDir(scope.Workspace)
	if err != nil || len(final) != 1 || final[0].Name() != "answer.txt" {
		return ErrTaskConflict
	}
	last, err := os.Lstat(path)
	if err != nil || !decisionDeliveryMarkerIdentityV2(last) || !os.SameFile(before, last) || before.Mode() != last.Mode() || before.ModTime() != last.ModTime() || before.Size() != last.Size() {
		return ErrTaskConflict
	}
	return nil
}

// workerDecisionDeliveryScopeV2 独立复核同一明确审阅/物理私有状态，写后不调用要求空的旧入口。
func workerDecisionDeliveryScopeV2(input TaskScope, providerReview TaskParallelModelPilotProviderReviewV1, afterWrite bool) (TaskScope, string, string, error) {
	if !decisionDeliveryThroughReviewPlatformSupportedV2() {
		return TaskScope{}, "", "", ErrDecisionDeliveryThroughReviewPlatformUnavailableV2
	}
	if providerReview.Route != TaskParallelModelPilotDirectV1 && providerReview.Route != TaskParallelDecisionThroughReviewDirectV2 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	cfg := input.Config
	if cfg.Preset != config.PresetCoding || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.Tools != (config.ToolsConfig{}) || cfg.MCP != nil || cfg.Skills != nil || len(cfg.Hooks) != 0 || cfg.Telemetry.Enabled || cfg.Context.TaskHandoff != nil || cfg.Prompt != (config.PromptConfig{}) || cfg.Verification.AutoAfterPatch || len(cfg.Verification.VolatilePaths) != 0 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	scope, hash, err := taskParallelDisposableScopeV2(input)
	if err != nil || hash != providerReview.WorkspaceHash {
		return TaskScope{}, "", "", errors.Join(ErrTaskConflict, err)
	}
	review, err := taskParallelDecisionThroughReviewProviderFactsV2(cfg, providerReview.Route)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	review.WorkspaceHash, review.StateScopeSHA256, review.ConfigFingerprint = hash, taskParallelEvidenceDigestV2([]byte(scope.StateDir)), cfg.Fingerprint()
	review.Digest, err = taskParallelModelPilotProviderDigestV1(review)
	if err != nil || review != providerReview {
		return TaskScope{}, "", "", errors.Join(ErrTaskConflict, err)
	}
	if len(cfg.Policy.EnvAllow) != 0 || cfg.Sandbox.Backend != "host" || cfg.Sandbox.DockerImage != "" || checkTaskParallelTailFixtureV2(scope) != nil || !tools.OSSandboxAvailable() {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	cmd := cfg.Verification.Commands[0]
	if cmd.CWD != "." || cmd.Timeout != "1s" || cmd.MaxOutputBytes != 1024 || cmd.Env != nil {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	if err = decisionDeliveryWorkspaceMarkerV2(scope, afterWrite); err != nil {
		return TaskScope{}, "", "", err
	}
	state, err := projectVerificationPairPrivateDir(scope.StateDir)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	work, err := projectVerificationPairPrivateDir(scope.Workspace)
	if err != nil {
		return TaskScope{}, "", "", err
	}
	st, ok := state.Sys().(*syscall.Stat_t)
	wt, wok := work.Sys().(*syscall.Stat_t)
	if !ok || !wok || st.Ino == 0 || wt.Ino == 0 {
		return TaskScope{}, "", "", ErrTaskConflict
	}
	for _, p := range []string{filepath.Join(scope.StateDir, "workspaces"), filepath.Dir(workflowDBPath(scope.StateDir, hash))} {
		if _, err := projectVerificationPairPrivateDir(p); err != nil {
			return TaskScope{}, "", "", err
		}
	}
	stateHash, err := canonicaljson.Fingerprint("cairn.app.worker-decision-delivery.state.v2", struct {
		StatePath       string `json:"state_path"`
		StateDevice     uint64 `json:"state_device"`
		StateInode      uint64 `json:"state_inode"`
		WorkspacePath   string `json:"workspace_path"`
		WorkspaceDevice uint64 `json:"workspace_device"`
		WorkspaceInode  uint64 `json:"workspace_inode"`
	}{scope.StateDir, uint64(st.Dev), uint64(st.Ino), scope.Workspace, uint64(wt.Dev), uint64(wt.Ino)})
	return scope, hash, stateHash, err
}
