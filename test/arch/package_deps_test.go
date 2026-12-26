// [INPUT]: go list 生产依赖、Studio 全平台源码导入与精确层级登记。
// [OUTPUT]: 提供生产依赖与能力单元守卫。
// [POS]: 编码、个人助手工作台与个人资料能力独立。存储叶子仅依赖本能力。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package arch_test 提供 Cairn 的包依赖守卫：按生产 import 边检查，
// 阻止 Core、合同层、Runtime、配置层与 Studio 之间新增越层引用。
//
// 守卫规则（Issue #40 P0）：
//  1. 合同层（domain/canonicaljson/buildinfo/contract/ports）只能依赖合同层。
//  2. Core（internal/core/agent）只能依赖合同层，不得直接持有 Runtime 具体实现。
//  3. Runtime 不得依赖 Core、Application、Studio 与带外工具链；Runtime 内部除
//     adapters 外不得直接 import internal/runtime/tools（授权门禁依赖工具注册表属于反转）。
//  4. 配置层（internal/config）不得依赖 Core、Application、Studio 与带外工具链。
//  5. Studio（studio/tui/cli/cmd）不得直接依赖 Core 与 Runtime，只能经
//     Application、合同层与配置层交互。
//  6. 可选能力消费合同层及本能力子包，不依赖其他能力或入口实现。
//  7. App 子包不能反向引用组合根，应用层不得依赖入口与带外工具链。
//
// 历史越层清单已经清空。
// 新增越层边、未登记分层的新包、以及例外消失后未同步删除，都会让本测试失败。
//
// 本文件只做静态依赖检查，不修改生产代码，也不进入任何构建产物。
// Author: fxbin
package arch_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// packageLayer 是包在目标架构中的分层标识。
type packageLayer string

const (
	// layerContract 是共享合同层：领域事实、事件 schema、窄端口与纯工具。
	layerContract packageLayer = "合同层"
	// layerRuntime 是运行期基础设施与适配器。
	layerRuntime packageLayer = "Runtime"
	// layerConfig 是配置装载与指纹层。
	layerConfig packageLayer = "配置层"
	// layerCore 是 Agent 智能执行核心。
	layerCore packageLayer = "Core"
	// layerCapability 是显式装配的可选能力，消费合同与本能力子包。
	layerCapability packageLayer = "能力层"
	// layerApplication 是用例编排与组合根。
	layerApplication packageLayer = "Application"
	// layerStudio 是 CLI、TUI、Desktop 与 GUI 入口。
	layerStudio packageLayer = "Studio"
	// layerToolchain 是带外评测工具链，不进入生产依赖守卫的可达路径。
	layerToolchain packageLayer = "工具链"
)

// 解耦步骤名称，与 Issue #40 P0 底稿的拆分 PR 顺序一一对应。
// packageLayers 登记 internal 一级包与入口的目标分层。
// 新增 internal 包必须在此登记，否则守卫会把它视为未分类包并失败。
var packageLayers = map[string]packageLayer{
	// 合同层。
	"internal/domain":        layerContract,
	"internal/canonicaljson": layerContract,
	"internal/buildinfo":     layerContract,
	"internal/contract":      layerContract,
	"internal/ports":         layerContract,
	// Runtime 基础能力与适配器（已归位 internal/runtime）。
	"internal/runtime/userdir":      layerRuntime,
	"internal/runtime/lock":         layerRuntime,
	"internal/runtime/processowner": layerRuntime,
	"internal/runtime/credential":   layerRuntime,
	"internal/runtime/artifact":     layerRuntime,
	"internal/runtime/provider":     layerRuntime,
	"internal/runtime/modelcatalog": layerRuntime,
	"internal/runtime/browser":      layerRuntime,
	"internal/runtime/sandboxeval":  layerRuntime,
	"internal/runtime/policy":       layerRuntime,
	"internal/runtime/tools":        layerRuntime,
	// 配置层。
	"internal/config": layerConfig,
	// Core。
	"internal/core/agent": layerCore,
	// 显式可选能力。
	"internal/capabilities/personal":                layerCapability,
	"internal/capabilities/decision":                layerCapability,
	"internal/capabilities/telemetry":               layerCapability,
	"internal/capabilities/skills":                  layerCapability,
	"internal/capabilities/memory":                  layerCapability,
	"internal/capabilities/memory/storage/sqlite":   layerCapability,
	"internal/capabilities/hooks":                   layerCapability,
	"internal/capabilities/mcp":                     layerCapability,
	"internal/capabilities/task":                    layerCapability,
	"internal/capabilities/task/sqlite":             layerCapability,
	"internal/capabilities/workflow":                layerCapability,
	"internal/capabilities/workflow/storage/sqlite": layerCapability,
	"internal/capabilities/workbench/coding":        layerCapability,
	"internal/capabilities/workbench/assistant":     layerCapability,
	// Application。
	"internal/app":                         layerApplication,
	"internal/app/delivery":                layerApplication,
	"internal/app/schedule":                layerApplication,
	"internal/app/review":                  layerApplication,
	"internal/app/internal/goal":           layerApplication,
	"internal/app/internal/taskplan":       layerApplication,
	"internal/app/internal/verification":   layerApplication,
	"internal/app/internal/host":           layerApplication,
	"internal/app/internal/pilot":          layerApplication,
	"internal/app/internal/parallelcompat": layerApplication,
	// Studio 与入口。
	"internal/tui": layerStudio,
	"internal/cli": layerStudio,
	"cmd/cairn":    layerStudio,
	// 带外工具链。
	"internal/benchmark": layerToolchain,
}

// packageLayerPrefixes 登记按前缀归层的目录：Runtime 适配器与 GUI 壳。
var packageLayerPrefixes = []struct {
	prefix string
	layer  packageLayer
}{
	{prefix: "internal/adapters/", layer: layerRuntime},
	{prefix: "studio/backend", layer: layerStudio},
	{prefix: "studio", layer: layerStudio},
}

// knownException 是一条已存在的越层依赖，按解耦步骤逐条登记、逐条删除。
type knownException struct {
	// Importer 是发起 import 的内部包。
	Importer string
	// Imported 是被 import 的内部包。
	Imported string
	// Step 是计划删除该越层边的解耦步骤。
	Step string
	// Reason 说明该边当前为何存在。
	Reason string
}

// knownExceptions 是当前 main 上已存在、尚未解耦的越层边清单。
// 每次解耦 PR 完成后必须同步删除对应条目；例外消失而未删除同样会让测试失败。
// 清单只允许缩短，不允许为新增越层边追加条目。
var knownExceptions = []knownException{}

// listedPackage 是 `go list -json` 中守卫需要的字段投影。
type listedPackage struct {
	// ImportPath 是完整 import 路径。
	ImportPath string
	// Imports 是生产代码的 import 列表，不含测试依赖。
	Imports []string
}

// dependencyEdge 表示一条同模块内的 import 边。
type dependencyEdge struct {
	// Importer 是发起 import 的相对包路径。
	Importer string
	// Imported 是被 import 的相对包路径。
	Imported string
}

// layerOf 返回内部包的目标分层；未登记时第二返回值为 false。
func layerOf(relativePath string) (packageLayer, bool) {
	if layer, ok := packageLayers[relativePath]; ok {
		return layer, true
	}
	for _, entry := range packageLayerPrefixes {
		if strings.HasPrefix(relativePath, entry.prefix) {
			return entry.layer, true
		}
	}
	return "", false
}

// forbiddenEdge 判断 importer 层是否禁止依赖 imported 层。
// 工具链是带外入口。生产装配不能反向依赖交互层或工具链。
func forbiddenEdge(importer, imported packageLayer) bool {
	if importer == layerCapability {
		return imported != layerContract
	}
	if importer == imported {
		return false
	}
	switch importer {
	case layerApplication:
		return imported == layerStudio || imported == layerToolchain
	case layerToolchain:
		return false
	case layerStudio:
		return imported == layerCore || imported == layerRuntime || imported == layerCapability
	case layerCore, layerContract:
		// Core、合同层与可选能力的跨层依赖只允许指向合同层。
		return imported != layerContract
	case layerRuntime, layerConfig:
		return imported == layerCore || imported == layerApplication ||
			imported == layerStudio || imported == layerToolchain || imported == layerCapability
	}
	return true
}

// forbiddenPackageEdge 将能力内部依赖限制在同一能力单元。
// 只有已登记的能力包适用；跨能力仍按原层级规则拒绝。
func forbiddenPackageEdge(importer, imported string, importerLayer, importedLayer packageLayer) bool {
	// 目标清单只复用任务锚点与输入限制，验收只读合同和领域事实。
	switch importer {
	case "internal/app/internal/verification":
		return importedLayer != layerContract
	case "internal/app/internal/goal", "internal/app/internal/taskplan":
		if importer == "internal/app/internal/goal" && imported == "internal/app/internal/taskplan" {
			return false
		}
		return importedLayer != layerContract && imported != "internal/capabilities/task"
	}
	if importerLayer == layerApplication && importedLayer == layerApplication && importer != "internal/app" {
		return !(importer == "internal/app/review" && imported == "internal/app/delivery")
	}
	if importerLayer == layerCapability && importedLayer == layerCapability {
		unit := capabilityUnit(importer)
		if unit != "" && unit == capabilityUnit(imported) {
			return false
		}
	}
	return forbiddenEdge(importerLayer, importedLayer)
}

// capabilityUnit 按能力名隔离依赖。每个工作台都是独立能力。
func capabilityUnit(path string) string {
	const prefix = "internal/capabilities/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	unit := strings.TrimPrefix(path, prefix)
	if name, ok := strings.CutPrefix(unit, "workbench/"); ok {
		return "workbench/" + strings.SplitN(name, "/", 2)[0]
	}
	return strings.SplitN(unit, "/", 2)[0]
}

// toolsRegistryLeak 判断 Runtime 内部是否绕过端口直接依赖工具注册表。
// adapters 作为装配适配器可以引用 tools，其余 Runtime 包必须经端口访问。
func toolsRegistryLeak(importer, imported string, importerLayer packageLayer) bool {
	if importerLayer != layerRuntime || imported != "internal/runtime/tools" || importer == "internal/runtime/tools" {
		return false
	}
	return !strings.HasPrefix(importer, "internal/adapters/")
}

// TestPackageDependencyGuard 校验同模块依赖边符合分层规则，并逐条比对已知例外。
func TestPackageDependencyGuard(t *testing.T) {
	root := moduleRoot(t)
	modulePath := modulePathOf(t, root)
	packages := append(listPackages(t, root), studioPackages(t, root, modulePath)...)

	actual := make(map[dependencyEdge]struct{})
	var unclassified []string
	for _, pkg := range packages {
		importer := strings.TrimPrefix(pkg.ImportPath, modulePath+"/")
		if importer == pkg.ImportPath {
			continue
		}
		importerLayer, ok := layerOf(importer)
		if !ok {
			unclassified = append(unclassified, importer)
			continue
		}
		for _, importedPath := range pkg.Imports {
			imported := strings.TrimPrefix(importedPath, modulePath+"/")
			if imported == importedPath {
				continue
			}
			importedLayer, ok := layerOf(imported)
			if !ok {
				unclassified = append(unclassified, imported)
				continue
			}
			if forbiddenPackageEdge(importer, imported, importerLayer, importedLayer) || toolsRegistryLeak(importer, imported, importerLayer) {
				actual[dependencyEdge{Importer: importer, Imported: imported}] = struct{}{}
			}
		}
	}

	unclassified = uniqueSorted(unclassified)
	for _, path := range unclassified {
		t.Errorf("未登记分层的内部包：%s；请在 packageLayers 或 packageLayerPrefixes 中登记目标层", path)
	}

	expected := make(map[dependencyEdge]knownException, len(knownExceptions))
	for _, exception := range knownExceptions {
		edge := dependencyEdge{Importer: exception.Importer, Imported: exception.Imported}
		if _, duplicated := expected[edge]; duplicated {
			t.Errorf("已知例外重复登记：%s -> %s", exception.Importer, exception.Imported)
		}
		expected[edge] = exception
	}

	for _, edge := range sortedEdges(actual) {
		if _, known := expected[edge]; known {
			continue
		}
		importerLayer, _ := layerOf(edge.Importer)
		importedLayer, _ := layerOf(edge.Imported)
		t.Errorf("新增越层依赖：%s（%s）-> %s（%s）；应改为经端口或 Application 交互，不得直接 import",
			edge.Importer, importerLayer, edge.Imported, importedLayer)
	}
	for _, edge := range sortedExceptionEdges(expected) {
		if _, stillPresent := actual[edge]; stillPresent {
			continue
		}
		exception := expected[edge]
		t.Errorf("例外已消失：%s -> %s（%s，%s）；请从 knownExceptions 删除该条",
			edge.Importer, edge.Imported, exception.Step, exception.Reason)
	}
}

// moduleRoot 从当前工作目录向上查找 go.mod，返回仓库根目录。
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("读取当前目录失败: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("未找到 go.mod，无法确定仓库根目录")
		}
		dir = parent
	}
}

// modulePathOf 读取 go.mod 的 module 声明，避免硬编码模块路径。
func modulePathOf(t *testing.T, root string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("读取 go.mod 失败: %v", err)
	}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	t.Fatalf("go.mod 缺少 module 声明")
	return ""
}

// listPackages 调用 go list 获取 internal 与 cmd 的生产 import 边。
func listPackages(t *testing.T, root string) []listedPackage {
	t.Helper()
	command := exec.Command("go", "list", "-json", "./internal/...", "./cmd/...")
	command.Dir = root
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("go list 失败: %v\n%s", err, stderr.String())
	}
	decoder := json.NewDecoder(&stdout)
	packages := make([]listedPackage, 0, 32)
	for decoder.More() {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatalf("解析 go list 输出失败: %v", err)
		}
		packages = append(packages, pkg)
	}
	return packages
}

// sortedEdges 返回按包名排序的依赖边，保证失败信息稳定可读。
func sortedEdges(edges map[dependencyEdge]struct{}) []dependencyEdge {
	result := make([]dependencyEdge, 0, len(edges))
	for edge := range edges {
		result = append(result, edge)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Importer != result[j].Importer {
			return result[i].Importer < result[j].Importer
		}
		return result[i].Imported < result[j].Imported
	})
	return result
}

// sortedExceptionEdges 返回按包名排序的已知例外边。
func sortedExceptionEdges(edges map[dependencyEdge]knownException) []dependencyEdge {
	result := make([]dependencyEdge, 0, len(edges))
	for edge := range edges {
		result = append(result, edge)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Importer != result[j].Importer {
			return result[i].Importer < result[j].Importer
		}
		return result[i].Imported < result[j].Imported
	})
	return result
}

// uniqueSorted 去重并排序字符串切片。
func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

// TestCapabilityUnitBoundary 允许单元内的存储叶子，保持其他层与能力隔离。
func TestCapabilityUnitBoundary(t *testing.T) {
	cases := []struct {
		name, importer, imported string
		from, to                 packageLayer
		forbidden                bool
	}{
		{"goal_to_anchor", "internal/app/internal/goal", "internal/app/internal/taskplan", layerApplication, layerApplication, false},
		{"anchor_to_goal", "internal/app/internal/taskplan", "internal/app/internal/goal", layerApplication, layerApplication, true},
		{"goal_to_store", "internal/app/internal/goal", "internal/capabilities/task/sqlite", layerApplication, layerCapability, true},
		{"evidence_to_runtime", "internal/app/internal/verification", "internal/runtime/artifact", layerApplication, layerRuntime, true},
		{"evidence_to_domain", "internal/app/internal/verification", "internal/domain", layerApplication, layerContract, false},
		{"usecase_to_root", "internal/app/review", "internal/app", layerApplication, layerApplication, true},
		{"review_to_delivery", "internal/app/review", "internal/app/delivery", layerApplication, layerApplication, false},
		{"host_to_pilot", "internal/app/internal/host", "internal/app/internal/pilot", layerApplication, layerApplication, true},
		{"root_to_host", "internal/app", "internal/app/internal/host", layerApplication, layerApplication, false},
		{"app_to_studio", "internal/app", "studio/backend", layerApplication, layerStudio, true},
		{"storage_to_contract", "internal/capabilities/workflow/storage/sqlite", "internal/capabilities/workflow", layerCapability, layerCapability, false},
		{"parent_to_leaf", "internal/capabilities/workflow", "internal/capabilities/workflow/storage/sqlite", layerCapability, layerCapability, false},
		{"sibling", "internal/capabilities/workflow/storage/sqlite", "internal/capabilities/workflow/other", layerCapability, layerCapability, false},
		{"assistant_to_coding", "internal/capabilities/workbench/assistant", "internal/capabilities/workbench/coding", layerCapability, layerCapability, true},
		{"coding_to_assistant", "internal/capabilities/workbench/coding", "internal/capabilities/workbench/assistant", layerCapability, layerCapability, true},
		{"cross_capability", "internal/capabilities/workflow", "internal/capabilities/mcp", layerCapability, layerCapability, true},
		{"similar_prefix", "internal/capabilities/workflow", "internal/capabilities/workflow_extra", layerCapability, layerCapability, true},
		{"runtime_to_capability", "internal/runtime/tools", "internal/capabilities/workflow", layerRuntime, layerCapability, true},
		{"core_to_capability", "internal/core/agent", "internal/capabilities/workflow", layerCore, layerCapability, true},
		{"config_to_capability", "internal/config", "internal/capabilities/workflow", layerConfig, layerCapability, true},
		{"studio_to_capability", "internal/cli", "internal/capabilities/workflow", layerStudio, layerCapability, true},
		{"capability_to_runtime", "internal/capabilities/workflow", "internal/runtime/tools", layerCapability, layerRuntime, true},
		{"capability_to_app", "internal/capabilities/workflow", "internal/app", layerCapability, layerApplication, true},
		{"shared_contract", "internal/capabilities/workflow", "internal/domain", layerCapability, layerContract, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := forbiddenPackageEdge(c.importer, c.imported, c.from, c.to); got != c.forbidden {
				t.Fatalf("forbidden=%v want %v", got, c.forbidden)
			}
		})
	}
}
