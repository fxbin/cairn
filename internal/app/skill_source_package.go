// [INPUT]: 同一显式目录里的原生技能与声明式内容包；两种读取视图分别重新打开规范源路径。
// [OUTPUT]: 精确路径、资源摘要和包名的覆盖观察，只含计数和标记，不披露内容或路径。
// [POS]: 独立非原子观察的本地作者对照，不持有共同固定句柄或互认安装、运行权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/cairn/internal/capabilities/skills"
	"github.com/fxbin/cairn/internal/runtime/tools"
)

// SkillSourcePackageComparison 仅描述两个已校验来源的覆盖，不代替安装或兼容性检查。
type SkillSourcePackageComparison struct {
	PayloadFilesMatched     int  `json:"payload_files_matched"`
	SourceFilesNotInPayload int  `json:"source_files_not_in_payload"`
	PackageNameMatchesSkill bool `json:"package_name_matches_skill"`
	SkillDocumentExactMatch bool `json:"skill_document_exact_match"`
}

// CompareSkillSourceContentPackage 比较独立读取的同一显式来源，观察到目录身份差异即拒绝。
func (Service) CompareSkillSourceContentPackage(ctx context.Context, source string) (SkillSourcePackageComparison, error) {
	if err := ctx.Err(); err != nil {
		return SkillSourcePackageComparison{}, err
	}
	if strings.TrimSpace(source) == "" {
		return SkillSourcePackageComparison{}, errors.New("explicit local comparison source is required")
	}
	source = filepath.Clean(source)
	original, err := os.Lstat(source)
	if err != nil || !original.IsDir() {
		return SkillSourcePackageComparison{}, errors.New("comparison source must be a real local directory")
	}
	view, err := tools.NewWorkspace(source, nil, skills.SkillMaxResourceBytes, skills.SkillMaxFiles, skills.SkillMaxPackageBytes)
	if err != nil {
		return SkillSourcePackageComparison{}, errors.New("open local comparison source failed")
	}
	identityMatches := func() bool {
		info, statErr := os.Lstat(view.Root)
		return statErr == nil && os.SameFile(original, info)
	}
	if !identityMatches() {
		return SkillSourcePackageComparison{}, errors.New("comparison source directory changed")
	}
	skill, files, err := skills.InspectSkillSourceSnapshot(view.Root, openSkillPackageView)
	if err != nil {
		return SkillSourcePackageComparison{}, err
	}
	if err := ctx.Err(); err != nil {
		return SkillSourcePackageComparison{}, err
	}
	var canonicalManifest bool
	manifestNameErr := errors.New("canonical package.yaml envelope is required for comparison")
	for _, file := range files {
		if !strings.EqualFold(file.Path, tools.PackageManifestFile) {
			continue
		}
		if file.Path != tools.PackageManifestFile {
			return SkillSourcePackageComparison{}, manifestNameErr
		}
		canonicalManifest = true
	}
	if !canonicalManifest {
		return SkillSourcePackageComparison{}, manifestNameErr
	}
	if !identityMatches() {
		return SkillSourcePackageComparison{}, errors.New("comparison source directory changed")
	}
	archive, err := tools.InspectPackage(view.Root)
	if err != nil {
		// 通用内容包命令的错误可能包含素材名，对照模式不回显。
		return SkillSourcePackageComparison{}, errors.New("content package source did not pass manifest and resource checks")
	}
	if err := ctx.Err(); err != nil {
		return SkillSourcePackageComparison{}, err
	}

	if !identityMatches() {
		return SkillSourcePackageComparison{}, errors.New("comparison source directory changed")
	}
	declared := make(map[string]string, len(archive.Resources))
	for _, resource := range archive.Resources {
		declared[resource.Path] = resource.SHA256
	}
	report := SkillSourcePackageComparison{PackageNameMatchesSkill: archive.Name == skill.Name}
	mismatch := errors.New("content package payload did not match exact paths and bytes in the skill source observation")
	for _, file := range files {
		if file.Path == tools.PackageManifestFile {
			continue
		}
		digest, found := declared[file.Path]
		if !found {
			report.SourceFilesNotInPayload++
			continue
		}
		delete(declared, file.Path)
		// 两个来源已各自验证固定格式，摘要编码大小写不改变字节含义。
		if !strings.EqualFold(digest, file.SHA256) {
			return SkillSourcePackageComparison{}, mismatch
		}
		report.PayloadFilesMatched++
		if file.Path == "SKILL.md" {
			report.SkillDocumentExactMatch = true
		}
	}
	if len(declared) != 0 {
		return SkillSourcePackageComparison{}, mismatch
	}
	return report, nil
}
