// [INPUT]: 桌面构建模式与默认用户状态。
// [OUTPUT]: 原生个人关注清单。服务模式在读取磁盘前拒绝。
// [POS]: Wails 门面不接受路径、账户或模型参数。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package desktop

import (
	"context"
	"github.com/fxbin/cairn/internal/app"
)

// ReadAttention 不向 HTTP 客户端暴露个人资料。
func (service *Service) ReadAttention(ctx context.Context) (app.AttentionView, error) {
	if !nativeAttentionEnabled {
		return app.AttentionView{}, errInvalid("仅原生桌面可读取个人关注清单")
	}
	v, err := service.api.service.Attention(ctx, "")
	if err != nil {
		return app.AttentionView{}, errInvalid("无法读取本机关注清单")
	}
	return v, nil
}
