// [INPUT]: 明确给定的 batch-v1 第一或第二项固定内联 JSON 原字节。
// [OUTPUT]: 该项自身规范固定配置；不加载默认、凭据或外部路径。
// [POS]: B 仍仅用于冻结计划身份核验；本解析器不授权运行、也不改写原 B 配置。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package config

// LoadRuntimeHostParallelBatchFixtureJSONV1 仅接闭合的两种固定验收命令。
// 原文件经与单任务 V2 相同的严格解析核直接构造本项配置，不替换成另一项。
func LoadRuntimeHostParallelBatchFixtureJSONV1(raw []byte, ordinal int) (Config, error) {
	switch ordinal {
	case 1:
		return LoadRuntimeHostFixtureJSON(raw)
	case 2:
		return loadRuntimeHostFixtureJSONExact(raw, []string{"/usr/bin/grep", "-x", "fixture-result-next", "answer-next.txt"})
	default:
		return Config{}, ErrRuntimeHostFixtureConfig
	}
}
