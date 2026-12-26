// [INPUT]: 专属试点物理请求的 HTTP 回调与上下文。
// [OUTPUT]: 不含正文和地址的连接阶段、超时和关闭证据。
// [POS]: 不持有发送端口，不能发起模型调用或更改结算。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package pilot

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http/httptrace"
	"sync"
)

// Phase 仅记录 httptrace 回调确实观察到的事实。
// 全 false 表示未观察，不能解释为未发生。多地址连接等可同时出现成功和失败回调。
type Phase struct {
	Started         bool `json:"started"`
	Succeeded       bool `json:"succeeded"`
	Failed          bool `json:"failed"`
	TimeoutObserved bool `json:"timeout_observed"`
}

// Diagnostics 是单物理尝试的有界匿名元数据。
// 不含主机/IP、证书、请求头、错误正文或推测的失败阶段；写完请求/首字节不证明服务端接收、执行或计费。
// TerminalOutcome 与既有 HTTP/body 回执并列，ContextState 和 ErrorClass 分别表示实际 context 与错误接口证据。
type Diagnostics struct {
	Version             int          `json:"version"`
	DNS                 Phase        `json:"dns"`
	Connect             Phase        `json:"connect"`
	TLS                 Phase        `json:"tls"`
	RequestWrite        Phase        `json:"request_write"`
	ConnectionRequested bool         `json:"connection_requested"`
	ConnectionAcquired  bool         `json:"connection_acquired"`
	ConnectionReused    bool         `json:"connection_reused"`
	HeadersWritten      bool         `json:"headers_written"`
	FirstResponseByte   bool         `json:"first_response_byte"`
	ContextState        ContextState `json:"context_state"`
	TerminalOutcome     Outcome      `json:"terminal_outcome"`
	ErrorClass          ErrorClass   `json:"error_class"`
	TimeoutObserved     bool         `json:"timeout_observed"`
}

// ContextState 记录采样时刻的上下文状态。
type ContextState string

// Outcome 标识响应体关闭与传输失败。
type Outcome string

// ErrorClass 仅保留稳定类别。
type ErrorClass string

const (
	ContextActive       ContextState = "active"
	ContextCanceled     ContextState = "canceled"
	ContextDeadline     ContextState = "deadline_exceeded"
	ContextUnknown      ContextState = "unknown"
	Pending             Outcome      = "pending"
	ResponseBodyPending Outcome      = "response_body_pending"
	RoundTripError      Outcome      = "roundtrip_error"
	MissingResponse     Outcome      = "missing_response"
	BodyClosed          Outcome      = "body_closed"
	BodyCloseError      Outcome      = "body_close_error"
	ErrorNone           ErrorClass   = "none"
	ErrorCanceled       ErrorClass   = "canceled_error"
	ErrorDeadline       ErrorClass   = "deadline_error"
	ErrorTimeout        ErrorClass   = "timeout_error"
	ErrorOther          ErrorClass   = "other_error"
)

// Observer 隔离可能并行/延迟到达的回调。
// 收束后永不修改最终值；公开 audit 行只保存值副本，避免观察时持有回调的可变引用。
type Observer struct {
	mu     sync.Mutex
	value  Diagnostics
	sealed bool
}

// contextState 区分取消、超时与未知上下文。
func contextState(ctx context.Context) ContextState {
	if ctx == nil {
		return ContextUnknown
	}
	switch ctx.Err() {
	case nil:
		return ContextActive
	case context.Canceled:
		return ContextCanceled
	case context.DeadlineExceeded:
		return ContextDeadline
	default:
		return ContextUnknown
	}
}

// traceError 只比较类型/哨兵，不读取 Error() 字符串；超时不等于 TLS 超时。
func traceError(err error) (ErrorClass, bool) {
	if err == nil {
		return ErrorNone, false
	}
	var typed net.Error
	timedOut := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &typed) && typed.Timeout())
	switch {
	case errors.Is(err, context.Canceled):
		return ErrorCanceled, timedOut
	case errors.Is(err, context.DeadlineExceeded):
		return ErrorDeadline, timedOut
	case timedOut:
		return ErrorTimeout, true
	default:
		return ErrorOther, false
	}
}

// finishPhase 保留同阶段多次连接中实际出现的所有结果。
func finishPhase(phase *Phase, err error) {
	if err == nil {
		phase.Succeeded = true
		return
	}
	phase.Failed = true
	_, timeout := traceError(err)
	phase.TimeoutObserved = phase.TimeoutObserved || timeout
}

// NewObserver 记录尝试开始时的上下文状态。
func NewObserver(ctx context.Context) (*Observer, Diagnostics) {
	start := Diagnostics{Version: 1, ContextState: contextState(ctx), TerminalOutcome: Pending, ErrorClass: ErrorNone}
	return &Observer{value: start}, start
}

// change 将并发的传输回调串行合并至未冻结的观测。
func (o *Observer) change(f func(*Diagnostics)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.sealed {
		f(&o.value)
	}
}

// Hooks 只提取连接阶段和结果，不保存请求正文或地址。
func (o *Observer) Hooks() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) {
			o.change(func(v *Diagnostics) { v.DNS.Started = true })
		},
		DNSDone: func(info httptrace.DNSDoneInfo) {
			o.change(func(v *Diagnostics) {
				finishPhase(&v.DNS, info.Err)
			})
		},
		ConnectStart: func(string, string) {
			o.change(func(v *Diagnostics) { v.Connect.Started = true })
		},
		ConnectDone: func(_, _ string, err error) {
			o.change(func(v *Diagnostics) {
				finishPhase(&v.Connect, err)
			})
		},
		TLSHandshakeStart: func() { o.change(func(v *Diagnostics) { v.TLS.Started = true }) },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			o.change(func(v *Diagnostics) { finishPhase(&v.TLS, err) })
		},
		GetConn: func(string) {
			o.change(func(v *Diagnostics) { v.ConnectionRequested = true })
		},
		GotConn: func(info httptrace.GotConnInfo) {
			o.change(func(v *Diagnostics) {
				v.ConnectionAcquired = true
				v.ConnectionReused = v.ConnectionReused || info.Reused
			})
		},
		// 无独立 request-write start 回调；只记录 headers 已写及 WroteRequest 结果，不伪造 Started。
		WroteHeaders: func() { o.change(func(v *Diagnostics) { v.HeadersWritten = true }) },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			o.change(func(v *Diagnostics) {
				finishPhase(&v.RequestWrite, info.Err)
			})
		},
		GotFirstResponseByte: func() { o.change(func(v *Diagnostics) { v.FirstResponseByte = true }) },
	}
}

// Snapshot 在流关闭或出错后冻结最终观测，忽略迟到回调。
func (o *Observer) Snapshot(ctx context.Context, outcome Outcome, err error, seal bool) Diagnostics {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.sealed {
		o.value.ContextState = contextState(ctx)
		o.value.TerminalOutcome = outcome
		o.value.ErrorClass, o.value.TimeoutObserved = traceError(err)
		o.sealed = seal
	}
	return o.value
}
