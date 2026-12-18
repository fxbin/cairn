// [INPUT]: 已冻结计划、显式保存在复核者之外的分配表，以及人工填写的匿名条目。
// [OUTPUT]: 只有随机编号的复核表，或供操作者使用的已还原双臂表。均不证明执行。
// [POS]: 带外隐藏分组和参考答案；复用冻结映射进行本地材料投影，不验证外部材料去标识化，不调用模型或写任务状态。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/runtime/sandboxeval"
)

type maskedReview struct {
	Kind            string            `json:"kind"`
	Version         int               `json:"version"`
	DecisionChoices []string          `json:"decision_choices"`
	Decisions       map[string]string `json:"decisions"`
}

type reviewAssignment struct {
	CaseID string               `json:"case_id"`
	Arm    sandboxeval.SuiteArm `json:"arm"`
}

type privateReviewKey struct {
	Kind        string                      `json:"kind"`
	Version     int                         `json:"version"`
	PlanSHA256  string                      `json:"plan_sha256"`
	Assignments map[string]reviewAssignment `json:"assignments"`
}

const maskedReviewKind = "masked_reviewer_decisions"
const privateReviewKeyKind = "private_operator_assignments"

// ExportMaskedExperienceReview 为每个案例的每个臂独立分配随机编号。映射绝不能随复核表分发。
// 复核表只有编号和空槽；操作者需另行按编号提供删除分组线索的待审材料。
func ExportMaskedExperienceReview(planPath, expectedDigest, keyPath string) (json.RawMessage, error) {
	plan, digest, err := loadExperienceReviewPlan(planPath, expectedDigest)
	if err != nil {
		return nil, err
	}
	sheet := maskedReview{maskedReviewKind, 1, []string{projectExperienceHold, projectExperienceRecommend}, map[string]string{}}
	key := privateReviewKey{privateReviewKeyKind, 1, digest, map[string]reviewAssignment{}}
	for _, c := range plan.Cases {
		for _, arm := range []sandboxeval.SuiteArm{sandboxeval.ArmBaseline, sandboxeval.ArmVariant} {
			var id [16]byte
			if _, err := rand.Read(id[:]); err != nil {
				return nil, err
			}
			token := hex.EncodeToString(id[:])
			if _, exists := key.Assignments[token]; exists {
				return nil, errors.New("duplicate review ticket; regenerate both outputs")
			}
			key.Assignments[token] = reviewAssignment{c.ID, arm}
			sheet.Decisions[token] = ""
		}
	}
	reviewer, err := canonicaljson.Marshal(sheet)
	if err != nil {
		return nil, err
	}
	operatorKey, err := canonicaljson.Marshal(key)
	if err != nil {
		return nil, err
	}
	if len(operatorKey)+1 > projectExperienceMaxBytes || len(reviewer)+1 > projectExperienceMaxBytes {
		return nil, errors.New("masked review exceeds 1 MiB")
	}
	if err := commitJSON(keyPath, filepath.Dir(keyPath), append(operatorKey, '\n'), true); err != nil {
		return nil, err
	}
	return reviewer, nil
}

// UnmaskProjectExperienceReview 只重新标注显式声明，不核验评审者身份、运行来源或因果收益。
func UnmaskProjectExperienceReview(planPath, expectedDigest, keyPath, expectedKeyDigest, filledPath string) (json.RawMessage, error) {
	plan, digest, err := loadExperienceReviewPlan(planPath, expectedDigest)
	if err != nil {
		return nil, err
	}
	key, err := loadReviewAssignments(plan, digest, keyPath, expectedKeyDigest)
	if err != nil {
		return nil, err
	}
	if filledPath == "" {
		// 上次 stdout 中断时，依据原始密钥重建同一批空表，不重新随机分配。
		filled := maskedReview{maskedReviewKind, 1, []string{projectExperienceHold, projectExperienceRecommend}, map[string]string{}}
		for ticket := range key.Assignments {
			filled.Decisions[ticket] = ""
		}
		return canonicaljson.Marshal(filled)
	}
	sheet, err := restoreFilledMaskedExperienceSheet(plan, digest, key, filledPath)
	if err != nil {
		return nil, err
	}
	raw, err := canonicaljson.Marshal(sheet)
	if err == nil && len(raw)+1 > projectExperienceMaxBytes {
		return nil, errors.New("restored review sheet exceeds 1 MiB")
	}
	return raw, err
}

// restoreFilledMaskedExperienceSheet 用已核验的映射还原完整声明，不写中间文件。
func restoreFilledMaskedExperienceSheet(plan projectExperiencePlan, digest string, key privateReviewKey, filledPath string) (projectExperienceReviewSheet, error) {
	var filled maskedReview
	if _, err := readProjectExperienceJSON(filledPath, &filled); err != nil {
		return projectExperienceReviewSheet{}, fmt.Errorf("masked reviewer sheet: %w", err)
	}
	sheet := blankProjectExperienceReviewSheet(plan, digest)
	sheet.Variant.Decisions = maps.Clone(sheet.Baseline.Decisions)
	if filled.Kind != maskedReviewKind || filled.Version != 1 || !slices.Equal(filled.DecisionChoices, sheet.DecisionChoices) || len(filled.Decisions) != len(key.Assignments) {
		return projectExperienceReviewSheet{}, errors.New("reviewer sheet header or ticket count mismatch")
	}
	for ticket, a := range key.Assignments {
		decision := filled.Decisions[ticket]
		if !validExperienceDecision(decision) {
			return projectExperienceReviewSheet{}, errors.New("missing or invalid caller-declared decision for a review ticket")
		}
		target := sheet.Baseline.Decisions
		if a.Arm == sandboxeval.ArmVariant {
			target = sheet.Variant.Decisions
		}
		target[a.CaseID] = decision
	}
	return sheet, nil
}

// loadReviewAssignments 一次读取操作者密钥并检查每个冻结案例恰有两张不同的合法票。
func loadReviewAssignments(plan projectExperiencePlan, digest, keyPath, expectedKeyDigest string) (privateReviewKey, error) {
	var key privateReviewKey
	keyDigest, err := readProjectExperienceJSON(keyPath, &key)
	if err != nil {
		return privateReviewKey{}, fmt.Errorf("operator key: %w", err)
	}
	if keyDigest != expectedKeyDigest || key.Kind != privateReviewKeyKind || key.Version != 1 || key.PlanSHA256 != digest || len(key.Assignments) != len(plan.Cases)*2 {
		return privateReviewKey{}, errors.New("operator key does not match the pinned key, plan or assignment count")
	}
	remaining := make(map[reviewAssignment]bool, len(key.Assignments))
	for _, c := range plan.Cases {
		remaining[reviewAssignment{c.ID, sandboxeval.ArmBaseline}] = true
		remaining[reviewAssignment{c.ID, sandboxeval.ArmVariant}] = true
	}
	for ticket, a := range key.Assignments {
		token, err := hex.DecodeString(ticket)
		if err != nil || len(token) != 16 || hex.EncodeToString(token) != ticket {
			return privateReviewKey{}, errors.New("invalid review ticket")
		}
		if !remaining[a] {
			return privateReviewKey{}, errors.New("operator key repeats or adds a case/arm assignment")
		}
		delete(remaining, a)
	}
	return key, nil
}
