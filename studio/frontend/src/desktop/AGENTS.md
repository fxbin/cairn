# studio/frontend/src/desktop/
> L2 | Parent: ../../../../AGENTS.md

用同一宿主传输连接工作台。演示桥只在显式入口使用。

AGENTS.md: 桥接层成员入口。
client.ts / types.ts / wails-api.ts: 原生关注清单仅取已投影的展示字段。HTTP 和演示桥不提供个人读取。
browserBridge.ts: 显式演示桥使用虚构工作区，禁止从真实宿主回退。
chatBlocks.ts: 将 Journal 回执投影到对话块。
client.ts: 封装宿主绑定和错误传输。Task、Workflow 与旁路直接调用 App 门面；真实宿主才提供显式任务创建。
events.ts: 订阅真实运行事件通道。
timeline.ts: 展示持久运行事件。任务时间线复用运行事件词表。
types.ts: 包含工作流草案来源确认、审阅、显式保存和只读排期、模拟、明确确认的文本运算及Agent 单次启动及有限周期状态；定义宿主传输、目标交接核验、Host 只读观察、冻结工作流核对、并行 typed 状态及保留标识、Task 目录、时间线分页、Workflow 验收报告和旁路回执。
wails-api.ts: 绑定生成方法，并保护原生与 HTTP 传输入口；团队专属验收只接原生显式冻结包和同一已核验的明确决定。
client.ts / types.ts / wails-api.ts: 限定同意只传工作区、冻结包或当前挑战/审阅摘要，不传同意真值或外部 Host；不支持的桥接拒绝，不回退模拟授权，同意桥不启动；专属新原生运行/停止和验收只传原冻结包、宿主定位及当前审阅/签发摘要；重启仅冷读，不恢复授权。

client.ts / types.ts / wails-api.ts: 原生限定任务准备桥仅传既有非密钥包和原审阅摘要；HTTP 拒绝，不恢复历史授权。

[PROTOCOL]: Update this header on change, then check AGENTS.md
