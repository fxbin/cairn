// [INPUT]: 操作者显式选择的本地技能源、受限文件视图与可选的精确文本资源键。
// [OUTPUT]: 逐文件非原子观察的显式声明、兼容解析提示、规模或聚合文本核验，不返回正文、路径或资源内容。
// [POS]: 独立校验未安装的作者输入，不读注册目录，不授权安装或激活。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package skills

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/fxbin/cairn/internal/contract"
)

// SkillSourceInspection 是逐文件非原子核对的作者视图；提示不是安装、激活或运行权限。
type SkillSourceInspection struct {
	Name                  string `json:"name"`
	CompatibilityDeclared bool   `json:"compatibility_declared"`
	ManualOnlyHint        bool   `json:"manual_only_hint"`
	DeclaredUserInvocable *bool  `json:"declared_user_invocable,omitempty"`
	UserInvocableHint     bool   `json:"user_invocable_hint"`
	PackageFiles          int    `json:"package_files"`
	PackageBytes          int64  `json:"package_bytes"`
}

// InspectSkillSource 用原生技能的正文、路径和资源限制校验显式来源，不创建目录或写入状态。
func InspectSkillSource(source string, factory PackageViewFactory) (SkillSourceInspection, error) {
	report, _, err := InspectSkillSourceSnapshot(source, factory)
	return report, err
}

// InspectSkillSourceSnapshot 供本地比较层消费同次校验的清单，不扩展 CLI 的披露范围。
func InspectSkillSourceSnapshot(source string, factory PackageViewFactory) (SkillSourceInspection, []contract.SkillResource, error) {
	return inspectSkillSourceSnapshot(source, factory, nil)
}

// inspectSkillSourceSnapshot 共享普通检查与文本合同的单次资源遍历；只在全部校验成功后返回结果。
func inspectSkillSourceSnapshot(source string, factory PackageViewFactory, observe func(string, []byte)) (SkillSourceInspection, []contract.SkillResource, error) {
	view, root, err := openPackageView(factory, source)
	if err != nil {
		return SkillSourceInspection{}, nil, errors.New("open local skill source failed")
	}
	raw, err := view.ReadBoundedFile("SKILL.md", SkillMaxInstructionsBytes)
	if err != nil {
		return SkillSourceInspection{}, nil, err
	}
	metadata, _, err := parseSkill(raw, filepath.Base(root))
	if err != nil {
		return SkillSourceInspection{}, nil, err
	}
	resources, err := scanSkillResources(view, root, observe)
	if err != nil {
		return SkillSourceInspection{}, nil, err
	}
	var bytes int64
	var instructionsMatch bool
	digest := skillDigest(raw)
	for _, resource := range resources {
		bytes += resource.Bytes
		if resource.Path == "SKILL.md" {
			instructionsMatch = resource.SHA256 == digest
		}
	}
	if !instructionsMatch {
		return SkillSourceInspection{}, nil, errors.New("skill instructions changed during inspection")
	}
	return SkillSourceInspection{
		Name:                  metadata.Name,
		CompatibilityDeclared: metadata.Compatibility != "",
		ManualOnlyHint:        metadata.ManualOnly,
		DeclaredUserInvocable: metadata.declaredUserInvocable,
		UserInvocableHint:     metadata.UserInvocable == nil || *metadata.UserInvocable,
		PackageFiles:          len(resources),
		PackageBytes:          bytes,
	}, resources, nil
}

const (
	// SkillMaxRequiredTextResources 约束作者单次提交的精确资源键数。
	SkillMaxRequiredTextResources     = 32
	skillMaxRequiredResourcePathBytes = 4096
)

// ErrSkillTextRequirementsInvalid 表示输入没有提供有界、唯一的规范相对路径。
var ErrSkillTextRequirementsInvalid = errors.New("require 1 to 32 unique exact relative resource paths")

// SkillSourceTextCheck 只统计要求项在本次非原子资源观察内的存在性和文本格式。
type SkillSourceTextCheck struct {
	Required int `json:"required_text_resources"`
	Matched  int `json:"matched_text_resources"`
	Missing  int `json:"missing_resources"`
	NonText  int `json:"non_text_resources"`
}

// CheckSkillSourceTextResources 仅匹配已核验清单的原样键；不按请求路径另行读文件。
func CheckSkillSourceTextResources(source string, required []string, factory PackageViewFactory) (SkillSourceTextCheck, error) {
	if len(required) == 0 || len(required) > SkillMaxRequiredTextResources {
		return SkillSourceTextCheck{}, ErrSkillTextRequirementsInvalid
	}
	if strings.TrimSpace(source) == "" {
		return SkillSourceTextCheck{}, errors.New("explicit local skill source is required")
	}
	wanted := make(map[string]struct{}, len(required))
	for _, key := range required {
		if len(key) > skillMaxRequiredResourcePathBytes || key == "." || !fs.ValidPath(key) ||
			strings.ContainsRune(key, '\\') || strings.IndexFunc(key, unicode.IsControl) >= 0 {
			return SkillSourceTextCheck{}, ErrSkillTextRequirementsInvalid
		}
		if _, duplicate := wanted[key]; duplicate {
			return SkillSourceTextCheck{}, ErrSkillTextRequirementsInvalid
		}
		wanted[key] = struct{}{}
	}
	report := SkillSourceTextCheck{Required: len(required)}
	_, _, err := inspectSkillSourceSnapshot(source, factory, func(key string, raw []byte) {
		if _, match := wanted[key]; !match {
			return
		}
		delete(wanted, key)
		if isSkillResourceText(raw) {
			report.Matched++
		} else {
			report.NonText++
		}
	})
	if err != nil {
		// 不向此作者合同输出底层诊断或部分匹配，以免泄露路径或产生错误判断。
		return SkillSourceTextCheck{}, errors.New("skill source did not pass manifest and resource checks")
	}
	report.Missing = len(wanted)
	return report, nil
}
