// [INPUT]: Studio 各平台生产 Go 源文件的 import 声明。
// [OUTPUT]: 与 go list 同形的桌面包依赖，包含原生与 server 路径。
// [POS]: 默认门禁不依赖 Wails、CGO 或未生成的前端嵌入产物。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package arch_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// studioPackages 按目录归并所有生产文件。只解析导入，避免构建标签隐藏平台边界。
func studioPackages(t *testing.T, root, module string) []listedPackage {
	t.Helper()
	dir := filepath.Join(root, "studio")
	groups := map[string][]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if name == "node_modules" || name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := module + "/" + filepath.ToSlash(rel)
		imports := groups[pkg]
		for _, spec := range file.Imports {
			value, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			imports = append(imports, value)
		}
		groups[pkg] = imports
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var result []listedPackage
	for path, imports := range groups {
		result = append(result, listedPackage{ImportPath: path, Imports: uniqueSorted(imports)})
	}
	return result
}

// TestStudioBoundaryWithoutAssets 不需要前端构建，互斥平台文件也必须进入依赖检查。
func TestStudioBoundaryWithoutAssets(t *testing.T) {
	root := t.TempDir()
	const mod = "example.org/agent"
	for name, src := range map[string]string{
		"main.go":                "//go:build server\n\npackage main\nimport _ \"example.org/agent/internal/runtime/credential\"",
		"backend/view_darwin.go": "package backend\nimport _ \"example.org/agent/internal/capabilities/workflow\"",
		"backend/view_test.go":   "package backend\nimport _ \"example.org/agent/internal/core/agent\"",
	} {
		path := filepath.Join(root, "studio", name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"studio": "internal/runtime/credential", "studio/backend": "internal/capabilities/workflow"}
	for _, p := range studioPackages(t, root, mod) {
		src := strings.TrimPrefix(p.ImportPath, mod+"/")
		dst := want[src]
		from, _ := layerOf(src)
		to, _ := layerOf(dst)
		if len(p.Imports) != 1 || p.Imports[0] != mod+"/"+dst || !forbiddenPackageEdge(src, dst, from, to) {
			t.Fatalf("未捕获桌面越层引用 %v", p)
		}
		delete(want, src)
	}
	if len(want) != 0 {
		t.Fatalf("缺少桌面包 %v", want)
	}
}
