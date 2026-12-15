// [INPUT]: 精确基线、可见工作区度量、保护清单摘要及有效配置指纹。
// [OUTPUT]: 仅供审阅与持久化的投影基线合同。
// [POS]: 不打开仓库、不授予执行；完整范围和任务来源由外层冻结定义绑定。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"encoding/hex"
	"errors"
	"strings"
)

// ProjectedPlanBaseline 区分实测可见文件与只核对元数据的省略项，不含路径和正文。
type ProjectedPlanBaseline struct {
	Base              string `json:"base"`
	Tree              string `json:"tree"`
	Observation       string `json:"workspace_observation"`
	Files             int    `json:"files"`
	Bytes             int64  `json:"bytes"`
	Projection        string `json:"projection"`
	Omitted           int    `json:"omitted_tracked_files"`
	ProtectedDigest   string `json:"protected_digest"`
	ConfigFingerprint string `json:"config_fingerprint"`
}

// validate 拒绝未知投影规则和宽于本地核验器的范围。
func (baseline ProjectedPlanBaseline) validate() error {
	if baseline.Projection != "protected-absent-v1" || !validProjectedCommitAddress(baseline.Base) || !validProjectedCommitAddress(baseline.Tree) ||
		!validDefinitionDigest(baseline.Observation) || !validDefinitionDigest(baseline.ProtectedDigest) || !validDefinitionDigest(baseline.ConfigFingerprint) ||
		baseline.Files <= 0 || baseline.Files > 2048 || baseline.Bytes < 0 || baseline.Bytes > 24<<20 ||
		baseline.Omitted < 0 || baseline.Omitted > 4096-baseline.Files {
		return errors.New("invalid projected task plan baseline")
	}
	return nil
}

// validProjectedCommitAddress 只接受非零、完整、小写的 Git SHA-1 对象地址。
func validProjectedCommitAddress(value string) bool {
	if len(value) != 40 || value != strings.ToLower(value) || strings.Trim(value, "0") == "" {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
