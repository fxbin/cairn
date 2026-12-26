# Cairn 开发指南

Go 事件溯源 Agent 引擎。版本见 `go.mod`，用法见 `README.md` 和 `cairn --help`。

## 协作

- 中文沟通、注释和提交。先查 Git 状态与模块指南。保留无关修改。变更同步文件头和模块地图。
- **测试无需单独确认。** 随实现直接新增、调整和运行回归测试。不得削弱断言或跳过失败。
- 重要操作按系统时间记入 `.vidt/operation-log.jsonl`，不记录密钥、提示词或源码。提交只含本次内容，格式为 `<type>(<scope>): <中文说明>`。忽略本地文档、评测资产、配置和构建产物。
- 对外发布、真实模型调用、扩大权限及不可逆操作遵守用户授权与预算。

## 架构

- [CLI](internal/cli/AGENTS.md)、TUI 和 [Studio](studio/AGENTS.md) 经 [App](internal/app/AGENTS.md) 调用业务。App 装配资源，子包不得反向引用。JSON 标准输出只写 NDJSON。
- [Core](internal/core/agent/AGENTS.md) 只依赖共享合同。宿主注入角色和执行环境。[编码](internal/capabilities/workbench/coding/AGENTS.md)与[个人助手](internal/capabilities/workbench/assistant/AGENTS.md)工作台独立。助手不加载项目规约、配置或凭据。[个人资料](internal/capabilities/personal/AGENTS.md)按角色隔离，模型仅读取本次授权的类别。
- [Journal](internal/adapters/journal/sqlite/AGENTS.md) 是运行事实源。回放只用冻结材料。维护事件兼容、哈希链和配置指纹。运行完成、可信验证、工作流批准和任务验收分开判断。
- 工具依次经过提议、策略、必要审批、启动记录、结果或对账。未知结果不重派。写入和命令默认询问。遵守路径、沙箱与凭据边界。角色、记忆、规约和扩展不能授予权限。长期委托只读。独立值守沿用原期限和次数，控制变更使旧宿主失效。公开取材与模型授权分开，确认摘录后才入库。个人关注清单仅供原生 Studio。探索立项需明确选择，不自动执行。
- 密钥只用环境引用或私有凭据文件。遥测默认关闭，不参与判定。评测隔离工作区、配置和验证器。具体合同查各模块 `AGENTS.md`。

## 验证

文档核对事实和链接。Go 代码执行 `gofmt`、`git diff --check` 和受影响测试。核心、跨模块或发布改动运行完整矩阵。桌面改动另验绑定、类型、前端测试、构建和原生端。交付时区分离线、真实运行和发布证据。

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/cairn
go test ./internal/adapters/provider/openaicompat -run Contract -count=1
go test ./test/fault -tags=faultinject -count=1
go test ./test/e2e -tags=e2e -count=1
```
