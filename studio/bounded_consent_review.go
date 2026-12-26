// [INPUT]: 原生 App 已冻结的准确本机同意范围及显示坐标。
// [OUTPUT]: 仅格式化完整原生人读清单及摘要；不认证或签发。
// [POS]: 不接受 WebView 的审批值、创建 Host、签发 Grant 或调用模型。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// boundedNativePresentation 只承载完整的审阅显示输入，不表示用户已同意或取得认证。
type boundedNativePresentation struct {
	Scope        workflow.BoundedWorkflowOperationGrantScopeV2
	ReviewDigest string
	ChallengeID  string
	HostID       string
	Workspace    string
	Intent       string
}

// boundedNativeReviewText 只对冻结 scope 和明确身份做纯格式化，不读路径、不签发、不验证实际系统认证。
func boundedNativeReviewText(review boundedNativePresentation) (string, string, bool, error) {
	fail := errors.New("native bounded consent review mismatch")
	digest, err := review.Scope.ReviewDigest()
	challenge, ce := hex.DecodeString(review.ChallengeID)
	if err != nil || ce != nil || len(challenge) != 32 || hex.EncodeToString(challenge) != review.ChallengeID ||
		fmt.Sprintf("sha256:%x", sha256.Sum256(challenge)) != review.Scope.ChallengeSHA256 || digest != review.ReviewDigest ||
		!app.ValidRuntimeHostControlID(review.HostID) ||
		fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("cairn-host-launch-v1:"+review.HostID))) != review.Scope.HostLaunch.LaunchSHA256 ||
		fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(review.Workspace))) != review.Scope.WorkspaceHash ||
		!filepath.IsAbs(review.Workspace) || filepath.Clean(review.Workspace) != review.Workspace ||
		strings.ContainsRune(review.Workspace, 0) || (review.Intent != "grant" && review.Intent != "revoke") {
		return "", "", false, fail
	}
	w, err := workflow.WorkerDecisionDeliveryPatchArgumentsV2()
	p, pe := workflow.WorkerDecisionDeliveryProgramArgumentsV2()
	if err != nil || pe != nil {
		return "", "", false, fail
	}
	for i, raw := range [][]byte{w, p} {
		if fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != review.Scope.Slots[i].ArgumentsSHA256 || int64(len(raw)) != review.Scope.Slots[i].ArgumentsBytes {
			return "", "", false, fail
		}
	}
	exact, err := json.MarshalIndent(review.Scope, "", "  ")
	if err != nil {
		return "", "", false, fail
	}
	revoke := review.Intent == "revoke"
	purpose, reason := "仅授权两项固定操作，各最多一次，15 分钟内同一进程有效。", "确认限定两项团队操作"
	if revoke {
		purpose, reason = "撤销本次限定授权的剩余操作；既有实际效果不会撤回，不允许重试或转普通审批。", "撤销限定团队授权"
	}
	detail := fmt.Sprintf("%s\n\n工作区：%s\n任务：%s（已准备修订 2）\n父目标：%s（修订 1）\n工作流：%s\n原选定 Host：%s\n原审阅摘要：%s\n截止：%s\n\n1. 仅当 answer.txt 不存在时创建该文件，确切 15 字节；不能覆盖、删除或写其他文件。\n参数：%s\n2. 仅在第 1 槽原结果核实后，以原策略及沙箱执行固定 grep；无 shell，超时 1 秒，输出最多 1024 字节。\n参数：%s\n\n此同意不启动模型、不增加其他权限，不接受任务、不推进目标、不写入记忆。撤销、到期、失效或无法核对时停止，不自动退回普通审批。\n\n完整 App 原审阅（仅核验元数据）：\n%s", purpose, strconv.Quote(review.Workspace), review.Scope.Identity.TaskID, review.Scope.Identity.GoalID, review.Scope.WorkflowID, review.HostID, review.ReviewDigest, review.Scope.ExpiresAt.Format("2006-01-02 15:04:05Z07:00"), w, p, exact)
	return detail, reason + " · " + review.ReviewDigest, revoke, nil
}
