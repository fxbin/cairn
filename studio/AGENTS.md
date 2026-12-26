# studio/
> L2 | Parent: ../AGENTS.md

桌面壳和 Server 共用 App 入口。原生同意只接受 App 已核对的冻结范围。

## 成员

bounded_consent_attach_darwin.go: 单次可信本机同意控制器；认证回调只在 App 已核验挑战后调用。
bounded_consent_attach_unavailable.go: 不安装可信本机同意控制器。
bounded_consent_darwin.go: 系统本机认证成功或有界失败，仅供进程内受信 App 发行者调用。
bounded_consent_review.go: 仅格式化完整原生人读清单及摘要；不认证或签发。
bounded_consent_session.go: 只接收当前一次终态，取消或迟回不得泄漏到后续请求。
bounded_consent_unavailable.go: 明确拒绝本机身份认证，不存在模拟或无头回退。
main.go: 装配 Wails、嵌入前端和后端 API，解析 Server 端口。向首页通知原生就绪。
main_test.go: 核对服务端口的环境输入和错误处理。
workflow_source_native.go: 默认关闭且分别启用的草案来源、模型汇总与 Agent。
workflow_source_server.go: 无命名模型来源的 Studio 服务。
[backend/](backend/AGENTS.md) 负责绑定、UI 事件和本地偏好。
frontend/src/App.tsx: 原生端默认显示今日关注。切回会话继续使用编码工作台。
[desktop/](frontend/src/desktop/AGENTS.md) 封装生成绑定。[workbench/](frontend/src/workbench/AGENTS.md) 展示原生清单。
build/ 与 branding/ 保存桌面构建配置和品牌资源。

[PROTOCOL]: Update this header on change, then check AGENTS.md
