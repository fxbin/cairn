//go:build !darwin && !linux

// [INPUT]: 非受支持本机平台。
// [OUTPUT]: 专用 detached V2 读取明确拒绝。
// [POS]: 不降级为普通文件读取。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import "os"

func detachedTaskParallelObservationPlatform() bool     { return false }
func detachedObservationDirectoryInfo(os.FileInfo) bool { return false }
func detachedObservationFileInfo(os.FileInfo) bool      { return false }
