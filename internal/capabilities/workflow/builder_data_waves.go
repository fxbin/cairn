// [INPUT]: 已编译的纯本地文本 DAG、显式并发上限和取消信号。
// [OUTPUT]: 稳定拓扑顺序的结果及待人工复核标记。
// [POS]: 仅在单进程内运行固定运算；不接模型、工作区、工具、网络或调度。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"context"
	"sync"
)

// BuilderLocalParallelLimit 限制一次显式本地调用的同时执行节点数。
const BuilderLocalParallelLimit = 6

// ExecuteBuilderLocalWaves 按冻结依赖波次运行固定文本运算；同波输入隔离，收束后才发布结果。
func ExecuteBuilderLocalWaves(ctx context.Context, plan BuilderDataPlan, limit int) ([]BuilderDataResult, error) {
	if plan.modelNode || len(plan.steps) == 0 || len(plan.waveSizes) == 0 || limit < 1 || limit > BuilderLocalParallelLimit {
		return nil, ErrConflict
	}
	results := make([]BuilderDataResult, len(plan.steps))
	byID := make(map[string]BuilderDataResult, len(results))
	first := 0
	for _, size := range plan.waveSizes {
		last := first + size
		// 每批宽度有界；只在外层循环更新已发布结果，不把结果表交给 Worker。
		for batch := first; batch < last; batch += limit {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var workers sync.WaitGroup
			for index := batch; index < min(batch+limit, last); index++ {
				step := plan.steps[index]
				result, inputs, runnable := prepareBuilderDataStep(step, byID)
				if !runnable {
					results[index] = result
					continue
				}
				workers.Add(1)
				go func(index int, step BuilderDataStep, result BuilderDataResult, inputs []string) {
					defer workers.Done()
					if ctx.Err() != nil {
						return
					}
					output, reason := runBuilderDataOperation(step, inputs)
					results[index] = completeBuilderDataStep(result, output, reason)
				}(index, step, result, inputs)
			}
			workers.Wait()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		for _, result := range results[first:last] {
			byID[result.NodeID] = result
		}
		first = last
	}
	return results, nil
}
