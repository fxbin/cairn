// [INPUT]: 显式 PID 和同一系统启动范围内的内核进程出生时间。
// [OUTPUT]: 有界出生身份摘要及保守的存在、缺席、不同主体或未知观察。
// [POS]: 本机只读探测；进程存在不等同于持有执行租约。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
package processowner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
)

// BirthIdentity 是进程号、系统启动范围和内核出生时间的摘要，不是运行授权。
type BirthIdentity struct {
	PID         int    `json:"pid"`
	Scope       string `json:"scope"`
	BirthSHA256 string `json:"birth_sha256"`
}

// BirthObservation 区别同一进程、确定缺席、不同进程及未知。
type BirthObservation string

const (
	BirthPresent   BirthObservation = "present"
	BirthAbsent    BirthObservation = "absent"
	BirthDifferent BirthObservation = "different"
	BirthUnknown   BirthObservation = "unknown"
)

// ErrBirthIdentityUnavailable 表示当前平台或内核证据无法确认出生身份。
var ErrBirthIdentityUnavailable = errors.New("process birth identity unavailable")

// ReadBirthIdentity 双读内核出生时间并核对范围，不从当前时间或 PID 推测。
func ReadBirthIdentity(pid int) (BirthIdentity, error) {
	if pid <= 0 || pid > math.MaxInt32 {
		return BirthIdentity{}, ErrBirthIdentityUnavailable
	}
	scope := Scope()
	if !validBirthDigest(scope) {
		return BirthIdentity{}, ErrBirthIdentityUnavailable
	}
	first, ok := processBirthMaterial(pid)
	second, again := processBirthMaterial(pid)
	if !ok || !again || first == "" || first != second || Scope() != scope {
		return BirthIdentity{}, ErrBirthIdentityUnavailable
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("cairn-process-birth-v1\x00%s\x00%d\x00%s", scope, pid, first)))
	return BirthIdentity{PID: pid, Scope: scope, BirthSHA256: "sha256:" + hex.EncodeToString(digest[:])}, nil
}

// Valid 检查可持久化的身份形状；仅比较形状不证明活性。
func (id BirthIdentity) Valid() bool {
	return id.PID > 0 && id.PID <= math.MaxInt32 && validBirthDigest(id.Scope) && validBirthDigest(id.BirthSHA256)
}

// validBirthDigest 仅接收规范的小写摘要。
func validBirthDigest(s string) bool {
	if len(s) != len("sha256:")+sha256.Size*2 || s[:len("sha256:")] != "sha256:" {
		return false
	}
	raw, e := hex.DecodeString(s[len("sha256:"):])
	return e == nil && hex.EncodeToString(raw) == s[len("sha256:"):]
}

// ObserveBirthIdentity 只在同一已知范围、明确两次 ESRCH 时报告缺席；PID 重用与查询不明均不授权接管。
func ObserveBirthIdentity(expected BirthIdentity) BirthObservation {
	if !expected.Valid() || Scope() != expected.Scope {
		return BirthUnknown
	}
	observed, err := ReadBirthIdentity(expected.PID)
	if err == nil {
		if observed == expected {
			return BirthPresent
		}
		if observed.Scope == expected.Scope {
			return BirthDifferent
		}
		return BirthUnknown
	}
	if absentBirthSupported() && Absent(expected.PID) && Absent(expected.PID) && Scope() == expected.Scope {
		return BirthAbsent
	}
	return BirthUnknown
}
