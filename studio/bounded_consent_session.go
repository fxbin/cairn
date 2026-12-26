// [INPUT]: 原生交互等待的同进程序号与专属系统回调。
// [OUTPUT]: 只接收当前一次终态，取消或迟回不得泄漏到后续请求。
// [POS]: 私有进程内运输，不证明授权、不创建持久凭据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package main

import "sync"

// boundedNativeResult 仅为同进程交互传输结果，不是持久授权。
type boundedNativeResult struct {
	outcome int
	uid     uint32
}

// boundedNativeSessions 隔离一次前台系统交互及唯一终态。
type boundedNativeSessions struct {
	mu        sync.Mutex
	sequence  uint64
	active    uint64
	result    chan boundedNativeResult
	delivered bool
}

// begin 保留唯一待决的原生交互。
func (s *boundedNativeSessions) begin() (uint64, <-chan boundedNativeResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != 0 || s.sequence == ^uint64(0) {
		return 0, nil, false
	}
	s.sequence++
	s.active = s.sequence
	s.result = make(chan boundedNativeResult, 1)
	s.delivered = false
	return s.active, s.result, true
}

// deliver 只接收当前交互唯一终态，拒绝重复及错号回调。
func (s *boundedNativeSessions) deliver(id uint64, value boundedNativeResult) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == 0 || id != s.active || s.delivered || s.result == nil {
		return false
	}
	s.delivered = true
	s.result <- value
	return true
}

// retire 撤下当前交互，迟回不能附着到后续请求。
func (s *boundedNativeSessions) retire(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != s.active {
		return
	}
	s.active = 0
	s.result = nil
	s.delivered = false
}
