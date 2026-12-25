//go:build !darwin && !linux

// [INPUT]: 未支持平台上的关闭证据查询。
// [OUTPUT]: 明确失败关闭。
// [POS]: 不接入运行或恢复。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
package app

import (
	"errors"
	"github.com/fxbin/cairn/internal/runtime/lock"
	"os"
)

func acquireRuntimeHostV2EvidenceExistingLock(string) (*lock.Lock, error) {
	return nil, errors.New("manual service is supported on macOS and Linux")
}
func validRuntimeHostV2EvidenceFile(os.FileInfo) bool { return false }
