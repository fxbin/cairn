// [INPUT]: 独立用户根和真实编译模式。
// [OUTPUT]: 核对原生读取和服务模式拒绝。
// [POS]: 不连接模型，不使用宿主个人资料。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package desktop

import (
	"github.com/fxbin/cairn/internal/app"
	"testing"
)

func TestReadAttentionBoundary(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_STATE_HOME"} {
		t.Setenv(key, dir)
	}
	svc := NewService(NewAPI(app.Service{}, nil, nil))
	view, err := svc.ReadAttention(t.Context())
	if nativeAttentionEnabled {
		if err != nil || len(view.Gaps) != 4 {
			t.Fatal(view, err)
		}
	} else if err == nil || view.At != "" {
		t.Fatal("server disclosed attention data")
	}
}
