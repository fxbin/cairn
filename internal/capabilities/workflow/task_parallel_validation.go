// [INPUT]: 并行 Task 工作流声明的摘要、Run 锚点与输出制品引用。
// [OUTPUT]: 仅形状/编码/界限验证；不认证实际 Journal、正文或执行授权。
// [POS]: schema2/3/4 共用纯领域验证器；不依赖私有试验模式。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/fxbin/cairn/internal/contract"
)

// parallelMaxOutputArtifact 与原工作流依赖读取的 8*32 KiB 上限一致。
const parallelMaxOutputArtifact = 256 * 1024

// parallelDigest 仅接受明确非零的小写带算法摘要。
func parallelDigest(v string) bool {
	raw, ok := strings.CutPrefix(v, "sha256:")
	return ok && parallelBareHash(raw) && raw != strings.Repeat("0", sha256.Size*2)
}

// parallelBareHash 核对既有事件哈希的 64 位小写编码，GenesisHash 仍可作前链头。
func parallelBareHash(v string) bool {
	raw, err := hex.DecodeString(v)
	return err == nil && len(raw) == sha256.Size && hex.EncodeToString(raw) == v
}

// parallelAnchor 仅核对 Journal 锚点的声明形状；不证明实际 Run。
func parallelAnchor(a RunAnchor) bool {
	return a.Sequence > 0 && parallelBareHash(a.EventHash) && a.EventHash != GenesisHash
}

// parallelOutput 只检查有界制品引用；实际正文由 App 独立核验。
func parallelOutput(v *contract.Ref) bool {
	return v != nil && parallelDigest(v.SHA256) && v.Bytes > 0 && v.Bytes <= parallelMaxOutputArtifact && v.MediaType == "application/json" && v.TruncatedPreview == ""
}
