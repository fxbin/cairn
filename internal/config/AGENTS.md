# internal/config/
> L2 | Parent: ../../AGENTS.md

配置解析、默认值、冻结身份和严格私有夹具配置。不得从配置正文签发执行权限。

runtime_host_fixture_json.go: 原 V2 固定内联 JSON 严格解析，公共解析核仅接受显式闭合固定命令，不加载默认配置、文件提示或凭据。
runtime_host_parallel_batch_fixture_json.go: 批第一/第二项原始配置直接严格解析，只接两种明确固定命令。第二项配置仅供冻结身份核验，不授权运行。
agent_definition.go: 发现用户目录中的单层角色文件。预览和执行共用能力范围。校验独立只读授权。
config.go: 定义执行配置与安全默认值。角色和本次访问权不从连接 YAML 解码。
config_load.go: 合并配置和来源。助手不查找项目配置，不展开提示文件。
config_fingerprint.go: 将助手定义摘要和授权类别纳入运行身份。缺省时沿用旧编码。
config_resolve.go: 解析模型预设与覆盖优先级。工作区预设不开放助手入口。
config_validate.go: 校验连接与预算。隔离宿主禁止工作区工具。个人授权须属于所选角色。
config_test.go: 核对配置装载、校验和指纹兼容。
config_async_delegate_test.go: 验证异步委派开关对配置和指纹的影响。
mcp.go: 校验服务器身份、传输配置和执行边界。
mcp_test.go: 验证服务器配置与指纹。
minimal.go: 拒绝最小预设与可选能力的冲突。
minimal_test.go: 检查最小预设的能力限制。
provider_store.go: 以 YAML 节点更新用户选择的连接预设。
provider_presets_test.go: 测试连接选择、覆盖和保存。
skills.go: 约束技能来源与启用条件。
skills_test.go: 检查技能开关和来源。
task_handoff_test.go: 验证交接默认值、校验与指纹。
telemetry.go: 解析抽样比例并校验观测配置。
telemetry_test.go: 检查观测默认值与非法配置。
thinking_effort.go: 解析并归一推理强度。
thinking_effort_test.go: 回归推理强度词表。
user_paths_test.go: 核对用户配置路径和工作区优先级。
verification_id_test.go: 验证验收命令标识。

[PROTOCOL]: Update this header on change, then check AGENTS.md
