// [INPUT]: 操作者显式选择的本地技能源目录与受限文件视图。
// [OUTPUT]: 逐文件非原子快照的声明、原生解析提示和规模，不返回正文、路径或资源内容。
// [POS]: 独立校验未安装的作者输入，不读注册目录，不授权安装或激活。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package skills

import (
	"errors"
	"path/filepath"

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
	resources, err := skillResources(view, root)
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
		DeclaredUserInvocable: metadata.UserInvocable,
		UserInvocableHint:     metadata.UserInvocable == nil || *metadata.UserInvocable,
		PackageFiles:          len(resources),
		PackageBytes:          bytes,
	}, resources, nil
}
