// [INPUT]: 固定摘要的计划、操作者映射，以及操作者声明已去标识的虚构双臂纯文本。
// [OUTPUT]: 按随机票号索引的本地审阅文本，不含计划、参考答案或分组字段。
// [POS]: 不取外部文件或 URL，不自动脱敏、分发、归因或执行。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

// fictionalReviewPair 是一个案例的两份独立提交文本；独立性由操作者声明。
type fictionalReviewPair struct {
	Baseline string `json:"baseline"`
	Variant  string `json:"variant"`
}

// fictionalReviewSource 通过固定类型显式声明输入是已去标识的虚构材料，不作为运行凭证。
type fictionalReviewSource struct {
	Kind       string                         `json:"kind"`
	Version    int                            `json:"version"`
	PlanSHA256 string                         `json:"plan_sha256"`
	Cases      map[string]fictionalReviewPair `json:"cases"`
}

// maskedReviewMaterials 仅暴露票号和文字；不能代替空白决策表或直接用于计分。
type maskedReviewMaterials struct {
	Kind      string            `json:"kind"`
	Version   int               `json:"version"`
	Materials map[string]string `json:"materials"`
}

// BuildMaskedReviewMaterials 将指定文本匹配到同一批随机票号，不嵌入密钥或任何归因声明。
func BuildMaskedReviewMaterials(planPath, expectedDigest, keyPath, expectedKeyDigest, materialPath, expectedMaterialDigest string) (json.RawMessage, error) {
	plan, digest, err := loadExperienceReviewPlan(planPath, expectedDigest)
	if err != nil {
		return nil, err
	}
	key, err := loadReviewAssignments(plan, digest, keyPath, expectedKeyDigest)
	if err != nil {
		return nil, err
	}
	var source fictionalReviewSource
	materialDigest, err := readProjectExperienceJSON(materialPath, &source)
	if err != nil {
		return nil, fmt.Errorf("fictional materials: %w", err)
	}
	if materialDigest != expectedMaterialDigest || source.Kind != "caller_declared_deidentified_fiction" || source.Version != 1 || source.PlanSHA256 != digest || len(source.Cases) != len(plan.Cases) {
		return nil, errors.New("fictional materials do not match the pinned file, declaration, plan or case count")
	}
	packet := maskedReviewMaterials{"masked_fictional_review_materials", 1, make(map[string]string, len(key.Assignments))}
	for ticket, a := range key.Assignments {
		pair, ok := source.Cases[a.CaseID]
		body := pair.Baseline
		if a.Arm == sandboxeval.ArmVariant {
			body = pair.Variant
		}
		if !ok || strings.TrimSpace(body) == "" || strings.ContainsFunc(body, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
			return nil, errors.New("missing or invalid plain text for a required case/arm")
		}
		packet.Materials[ticket] = body
	}
	raw, err := canonicaljson.Marshal(packet)
	if err == nil && len(raw)+1 > projectExperienceMaxBytes {
		return nil, errors.New("masked material packet exceeds 1 MiB")
	}
	return raw, err
}
