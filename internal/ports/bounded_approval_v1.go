// [INPUT]: 单一专属当前 Run 原 Ask 的实际坐标。
// [OUTPUT]: 受信 App 同步短门内的唯一开始回调；没有普通 Approval 或通用授权。
// [POS]: Core 不认证用户、不持有宿主/预授权私库。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package ports

import (
	"context"
	"github.com/fxbin/cairn/internal/domain"
	"time"
)

// BoundedApprovalPendingV1 从真实原 Journal 和现时 Policy ASK 派生。
type BoundedApprovalPendingV1 struct {
	RunID                                                                                                                                                      domain.RunID
	TurnID                                                                                                                                                     domain.TurnID
	OperationID                                                                                                                                                domain.OperationID
	WorkspaceHash, CreationEventHash, RunHeadHash, ConfigFingerprint, ToolName, Fingerprint, ArgumentsSHA256, WorkspaceObservation, VerificationID, PlanSHA256 string
	RunHeadSequence                                                                                                                                            uint64
	ArgumentsBytes                                                                                                                                             int64
	CommandIndex                                                                                                                                               int
}

// BoundedApprovalBeginV1 由受信组合根注入。验证并提交确切已消费槽及工作流
// 意图后，仅在同一短宿主门内同步调用 commit 一次。不得等待用户、运行工具或网络。
// commit 只记录原 Run 授予/策略/启动事实；实际进程单调 deadline 必须与持久 UTC 钉相等。
// 错误或未知永久停止，不能重试。
type BoundedApprovalBeginV1 func(ctx context.Context, pending BoundedApprovalPendingV1, commit func(domain.BoundedApprovalGrantedPayloadV1, time.Time) error) error
