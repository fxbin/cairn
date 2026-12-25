# internal/config/
> L2 | Parent: ../../AGENTS.md

配置解析、默认值、冻结身份和严格私有夹具配置。不得从配置正文签发执行权限。

runtime_host_fixture_json.go: 原 V2 固定内联 JSON 严格解析，公共解析核仅接受显式闭合固定命令，不加载默认配置、文件提示或凭据。
runtime_host_parallel_batch_fixture_json.go: 批第一/第二项原始配置直接严格解析，只接两种明确固定命令。第二项配置仅供冻结身份核验，不授权运行。
