# test/arch/
> L2 | Parent: ../../AGENTS.md

go list 检查 internal 和 cmd。Studio 静态检查所有平台的生产导入，不依赖前端构建。边界规则不以例外绕过。

## 成员

AGENTS.md: 模块职责地图与成员入口。
package_deps_test.go: go list 依赖分层、应用子包方向、同能力单元边界与未知包拒绝。遥测与决策账本登记为能力层。
studio_deps_test.go: 与 go list 同形的桌面包依赖，包含原生与 server 路径。

[PROTOCOL]: Update this header on change, then check AGENTS.md
