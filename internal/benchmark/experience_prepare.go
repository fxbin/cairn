// [INPUT]: 已验收任务的显式版本及标准或完整来源文件、案例清单、三个类型的本地输入文件。
// [OUTPUT]: 可原样交给比较器的冻结计划字节和精确摘要，不复制输入内容。
// [POS]: 带外只读准备；不执行两臂，不写入任务状态或记忆。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package benchmark

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/canonicaljson"
)

// ProjectExperiencePreparation 固定来源版本，并要求操作者显式提供本地比较输入。
type ProjectExperiencePreparation struct {
	SourcePath          string
	TaskID              app.TaskID
	TaskRevision        uint64
	CriterionID         string
	CaseManifestPath    string
	EvaluatorPath       string
	AdvicePath          string
	AdviceFromCriterion bool
}

// PreparedProjectExperience 封装比较器能读的准确计划字节，摘要包含结尾换行。
type PreparedProjectExperience struct {
	PlanJSON   []byte
	PlanSHA256 string
}

// projectExperienceCaseManifest 分开记录预定判定与本地输入路径；生成的计划不保留路径。
type projectExperienceCaseManifest struct {
	Version int                         `json:"version"`
	Cases   []projectExperienceCaseFile `json:"cases"`
}

type projectExperienceCaseFile struct {
	ID        string `json:"id"`
	InputPath string `json:"input_path"`
	Expected  string `json:"expected_decision"`
}

// PrepareProjectExperience 核对已有验收，冻结明确指定文件的字节，不解释或运行它们。
func PrepareProjectExperience(ctx context.Context, service app.Service, scope app.TaskScope, input ProjectExperiencePreparation) (PreparedProjectExperience, error) {
	manifestPath, err := filepath.EvalSymlinks(input.CaseManifestPath)
	if err != nil {
		return PreparedProjectExperience{}, fmt.Errorf("resolve experience case manifest: %w", err)
	}
	caseRoot, err := os.OpenRoot(filepath.Dir(manifestPath))
	if err != nil {
		return PreparedProjectExperience{}, fmt.Errorf("open experience case directory: %w", err)
	}
	defer caseRoot.Close()
	manifest, err := readExperienceCaseManifest(caseRoot, filepath.Base(manifestPath))
	if err != nil {
		return PreparedProjectExperience{}, fmt.Errorf("experience case manifest: %w", err)
	}
	if manifest.Version != projectExperienceVersion || len(manifest.Cases) == 0 || len(manifest.Cases) > projectExperienceMaxCases {
		return PreparedProjectExperience{}, fmt.Errorf("experience case manifest must use version %d and contain 1–%d cases", projectExperienceVersion, projectExperienceMaxCases)
	}
	// 来源文件只提供定位与对照，不是验收凭证；从当前作用域再读完整来源。
	var exported ProjectExperienceSource
	if input.SourcePath != "" {
		if input.TaskID != "" || input.TaskRevision != 0 || input.CriterionID != "" {
			return PreparedProjectExperience{}, fmt.Errorf("choose an exported source or explicit task coordinates, not both")
		}
		if _, err := readProjectExperienceJSON(input.SourcePath, &exported); err != nil {
			return PreparedProjectExperience{}, fmt.Errorf("exported experience source: %w", err)
		}
		input.TaskID, input.TaskRevision, input.CriterionID = exported.TaskID, exported.TaskRevision, exported.CriterionID
	}
	source, definition, err := readAcceptedExperienceSource(ctx, service, scope, input.TaskID, input.TaskRevision, input.CriterionID)
	if err != nil {
		return PreparedProjectExperience{}, err
	}
	if input.SourcePath != "" && source != exported {
		return PreparedProjectExperience{}, fmt.Errorf("exported experience source does not match the current accepted task")
	}
	cases, err := projectExperienceCasesFromFiles(ctx, caseRoot, manifest.Cases)
	if err != nil {
		return PreparedProjectExperience{}, err
	}
	evaluator, err := digestExplicitExperienceFile(input.EvaluatorPath)
	if err != nil {
		return PreparedProjectExperience{}, fmt.Errorf("experience evaluator: %w", err)
	}
	version, adviceSource := projectExperienceVersion, ""
	var advice string
	switch {
	case input.AdviceFromCriterion && input.AdvicePath == "":
		version, adviceSource = projectExperienceCriterionPlanVersion, projectExperienceCriterionAdvice
		advice, err = acceptedCriterionAdviceDigest(source, definition)
	case !input.AdviceFromCriterion && input.AdvicePath != "":
		advice, err = digestExplicitExperienceFile(input.AdvicePath)
	default:
		return PreparedProjectExperience{}, fmt.Errorf("choose exactly one advice file or accepted criterion")
	}
	if err != nil {
		return PreparedProjectExperience{}, fmt.Errorf("experience advice: %w", err)
	}
	raw, err := canonicaljson.Marshal(projectExperiencePlan{
		Version: version, AdviceSource: adviceSource, Source: source, EvaluatorSHA256: evaluator, AdviceSHA256: advice, Cases: cases,
	})
	if err != nil {
		return PreparedProjectExperience{}, fmt.Errorf("encode comparison plan: %w", err)
	}
	raw = append(raw, '\n')
	if len(raw) > projectExperienceMaxBytes {
		return PreparedProjectExperience{}, fmt.Errorf("comparison plan exceeds 1 MiB")
	}
	return PreparedProjectExperience{PlanJSON: raw, PlanSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw))}, nil
}

// readExperienceCaseManifest 使用与计划相同的严格语法，清单和案例同用一个目录根。
func readExperienceCaseManifest(root *os.Root, name string) (projectExperienceCaseManifest, error) {
	var content bytes.Buffer
	var manifest projectExperienceCaseManifest
	if err := streamExperienceFile(root, name, &content); err != nil {
		return projectExperienceCaseManifest{}, err
	}
	if !utf8.Valid(content.Bytes()) {
		return projectExperienceCaseManifest{}, fmt.Errorf("case manifest must use valid UTF-8")
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(content.Bytes()))
	if err != nil {
		return projectExperienceCaseManifest{}, err
	}
	if err := decodeStrictSandboxJSON(canonical, &manifest); err != nil {
		return projectExperienceCaseManifest{}, err
	}
	typed, err := canonicaljson.Marshal(manifest)
	if err != nil || !bytes.Equal(canonical, typed) {
		return projectExperienceCaseManifest{}, fmt.Errorf("case manifest does not match the exact versioned field schema")
	}
	return manifest, nil
}

// projectExperienceCasesFromFiles 将清单路径限在同一目录树，按原顺序冻结不同输入。
func projectExperienceCasesFromFiles(ctx context.Context, root *os.Root, inputs []projectExperienceCaseFile) ([]projectExperienceCase, error) {
	cases := make([]projectExperienceCase, 0, len(inputs))
	ids := make(map[string]bool, len(inputs))
	digests := make(map[string]bool, len(inputs))
	for i, input := range inputs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if input.ID == "" || input.ID != strings.TrimSpace(input.ID) || !validExperienceDecision(input.Expected) || ids[input.ID] {
			return nil, fmt.Errorf("experience case %d has an invalid or duplicate ID or decision", i+1)
		}
		local, err := filepath.Localize(input.InputPath)
		if err != nil || local == "." {
			return nil, fmt.Errorf("experience case %d input_path must be a relative slash-separated file path", i+1)
		}
		digest, err := digestExperienceFile(root, local)
		if err != nil {
			return nil, fmt.Errorf("experience case %d input: %w", i+1, err)
		}
		if digests[digest] {
			return nil, fmt.Errorf("experience case %d duplicates an earlier input digest", i+1)
		}
		ids[input.ID], digests[digest] = true, true
		cases = append(cases, projectExperienceCase{ID: input.ID, InputSHA256: digest, Expected: input.Expected})
	}
	return cases, nil
}

// digestExplicitExperienceFile 只读取本次显式指定的普通文件。
func digestExplicitExperienceFile(path string) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer root.Close()
	return digestExperienceFile(root, filepath.Base(path))
}

// digestExperienceFile 以原始字节计算摘要。
func digestExperienceFile(root *os.Root, path string) (string, error) {
	digest := sha256.New()
	if err := streamExperienceFile(root, path, digest); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", digest.Sum(nil)), nil
}

// streamExperienceFile 校验普通文件、读取大小和读取期间的身份。
func streamExperienceFile(root *os.Root, path string, target io.Writer) error {
	before, err := root.Stat(path)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() > projectExperienceMaxBytes {
		return fmt.Errorf("experience input must be a regular file no larger than 1 MiB")
	}
	file, err := root.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return fmt.Errorf("experience input changed while opening")
	}
	n, err := io.Copy(target, io.LimitReader(file, projectExperienceMaxBytes+1))
	if err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if n > projectExperienceMaxBytes {
		return fmt.Errorf("experience input exceeds 1 MiB")
	}
	if n != before.Size() || after.Size() != n || !after.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("experience input changed while reading")
	}
	return nil
}
