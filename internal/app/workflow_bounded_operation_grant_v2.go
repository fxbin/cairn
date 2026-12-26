// [INPUT]: 新有界模式的明确原生进程交互与精确审阅坐标。
// [OUTPUT]: 只读状态 DTO、进程私有同意句柄及新 Host 的受控拥有关系。
// [POS]: 不能从序列化回执、模型、普通 CLI 或历史库恢复任何许可。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package app

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/workflow"
)

// NativeBoundedConsentReviewV2 由可信后端生成并由原生窗口完整显示；不接受前端构造授权。
type NativeBoundedConsentReviewV2 struct {
	Scope        workflow.BoundedWorkflowOperationGrantScopeV2 `json:"scope"`
	ReviewDigest string                                        `json:"review_digest"`
	ChallengeID  string                                        `json:"challenge_id"`
	HostID       string                                        `json:"host_id"`
	Workspace    string                                        `json:"workspace"`
	Intent       string                                        `json:"intent"`
}

// NativeBoundedConsentStatusV2 只观察本进程同意的事实；issued 不代表工具已批准或开始。
type NativeBoundedConsentStatusV2 struct {
	ChallengeID  string    `json:"challenge_id"`
	ReviewDigest string    `json:"review_digest"`
	HostID       string    `json:"host_id"`
	State        string    `json:"state"`
	GrantDigest  string    `json:"grant_digest,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// NativeBoundedConsentAuthenticateV2 仅由可信 Darwin 原生 shell 装配；nil 必须表示实际展示及系统当前用户认证完成。
type NativeBoundedConsentAuthenticateV2 func(context.Context, NativeBoundedConsentReviewV2) error

type nativeBoundedConsentHostV2 struct {
	id      string
	root    *os.Root
	gate    *RuntimeHostParallelV2ClaimGate
	scope   TaskScope
	handoff []byte
	launch  WorkerDecisionThroughReviewBoundedLaunchReviewV3
}

type nativeBoundedConsentSessionV2 struct {
	review        NativeBoundedConsentReviewV2
	state         string
	cancel        context.CancelFunc
	deadline      time.Time // 保留原进程 monotonic 时限，不能由墙钟回拨延长。
	authorization *BoundedWorkflowGrantAuthorizationV2
}

// NativeBoundedConsentControllerV2 仅可信进程装配并仅持一个私有候选；不从数据库重建过程许可。
type NativeBoundedConsentControllerV2 struct {
	mu            sync.Mutex
	auth          NativeBoundedConsentAuthenticateV2
	epochDigest   string
	host          *nativeBoundedConsentHostV2
	session       *nativeBoundedConsentSessionV2
	hostAttempted bool
}

// BoundedWorkflowGrantAuthorizationV2 是不可序列化的同进程一次性句柄，只有原生可信交互能构造。
type BoundedWorkflowGrantAuthorizationV2 struct {
	mu           sync.Mutex
	host         *nativeBoundedConsentHostV2
	grant        workflow.BoundedWorkflowOperationGrantV2
	pin          workflow.BoundedWorkflowOperationGrantPinV2
	epochDigest  string
	head         workflow.WorkerDecisionHandoffHeadV1
	path         string
	deadline     time.Time
	handedOut    bool
	hostReturned bool
	started      bool
	burned       bool
	revoking     bool
	revoked      bool
}
