# internal/adapters/provider/
> L2 | Parent: [Cairn](../../../AGENTS.md)

由 App 装配内置客户端。Core 通过 ports 传递剩余输出额度。适配器不分配尝试编号。
跨协议发送验证见 [model_send_test.go](../../app/model_send_test.go)。

- [Chat Completions](openaicompat/AGENTS.md) 使用 `max_tokens`。
- [Responses](openairesponses/AGENTS.md) 使用 `max_output_tokens`。
- [Anthropic Messages](anthropicmessages/AGENTS.md) 使用 `max_tokens`。
- [Gemini GenerateContent](geminigen/AGENTS.md) 使用 `generationConfig.maxOutputTokens`。

[PROTOCOL]: Update this header on change, then check AGENTS.md
