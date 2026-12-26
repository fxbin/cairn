# test/arch/
> L2 | Parent: ../../AGENTS.md

go list 检查 internal 和 cmd。Studio 静态检查所有平台的生产导入，不依赖前端构建。边界规则不以例外绕过。

## 成员

AGENTS.md: 模块职责地图与成员入口。
package_deps_test.go: 生产依赖层级与能力单元守卫。个人资料与工作台独立。编码和个人助手工作台禁止互引。验收只依赖合同，目标可引用任务锚点，两者均不得访问存储或组合根。
studio_deps_test.go: 与 go list 同形的桌面包依赖，包含原生与 server 路径。

[PROTOCOL]: Update this header on change, then check AGENTS.md
