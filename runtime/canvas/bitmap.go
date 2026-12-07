// Package canvas - bitmap.go
//
// 位图命令流协议（v2）：与 v1 的「全量 Op 列表重放」不同，v2 描述对一块
// 持久位图的就地操作。每个 canvas 节点持有一块位图（后端实现为 GPU 纹理
// 或离屏 surface），命令流是**增量**的：后端按 NodeID 维护一个执行游标，
// 只执行新增的命令，已执行的像素保留。这样 Web Canvas 的语义天然成立：
//   - clearRect 只清局部（不是整幅重置）；
//   - transform / globalAlpha / globalCompositeOperation 改变后续命令的
//     落笔方式；
//   - drawImage / getImageData 对像素读写。
//
// 每条命令携带执行时刻的**完整状态快照**（变换矩阵、alpha、混合模式），
// 因此命令可独立执行、不依赖后端重现状态机，也便于增量游标跳过大段旧命令。
//
// v1（Props["canvas-ops"]，声明式 Op 列表）保留给 widgets/icon 等静态矢量
// 场景；v2（Props["canvas-cmds"]）给命令式 getContext() 使用。两者共存，
// 后端按 Props 里出现哪个 key 决定用哪条路径。

package canvas

import (
	"encoding/json"
	"strings"
)

// CmdKind 位图命令类型。
type CmdKind string

const (
	CmdClearRect  CmdKind = "clearRect"  // 清空矩形区域（局部擦除）
	CmdFillRect   CmdKind = "fillRect"   // 填充矩形（含圆角）
	CmdStrokeRect CmdKind = "strokeRect" // 描边矩形
	CmdFill       CmdKind = "fill"       // 填充当前 path
	CmdStroke     CmdKind = "stroke"     // 描边当前 path
	CmdDrawImage  CmdKind = "drawImage"  // 从源位图/画布拷贝像素
)

// Matrix 是 2D 仿射变换 [a,b,c,d,e,f]：
//
//	x' = a*x + c*y + e
//	y' = b*x + d*y + f
//
// 与 SVG/CanvasRenderingContext2D.setTransform 的参数顺序一致。
type Matrix struct {
	A, B, C, D, E, F float32
}

// Identity 返回单位变换。
func Identity() Matrix { return Matrix{A: 1, D: 1} }

// Apply 把点 (x,y) 经变换映射到 (x',y')。
func (m Matrix) Apply(x, y float32) (float32, float32) {
	return m.A*x + m.C*y + m.E, m.B*x + m.D*y + m.F
}

// Mul 返回 m ∘ n（先应用 n，再应用 m），对齐 Web 的 transform 累积语义。
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		A: m.A*n.A + m.C*n.B,
		B: m.B*n.A + m.D*n.B,
		C: m.A*n.C + m.C*n.D,
		D: m.B*n.C + m.D*n.D,
		E: m.A*n.E + m.C*n.F + m.E,
		F: m.B*n.E + m.D*n.F + m.F,
	}
}

// BitmapCmd 是对持久位图的一条就地操作。字段按命令类型取用，零值表示不设置。
type BitmapCmd struct {
	Op CmdKind `json:"op"`

	// 执行时刻的状态快照（每条命令自带，便于独立/增量执行）。
	M         Matrix  `json:"m"`                   // 变换矩阵
	Alpha     float32 `json:"alpha"`               // globalAlpha，1=不透明
	Composite string  `json:"composite,omitempty"` // 混合模式，空=source-over

	// 几何参数。注意：每个字段必须单独 tag——Go 对 "X, Y, W, H float32 `json:"x"`"
	// 这种多字段共享声明只会用同一个 tag 名，导致 y/w/h 无法编码/解码。
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	W      float32 `json:"w"`
	H      float32 `json:"h"`
	Radius float32 `json:"radius"`
	D      string  `json:"d,omitempty"` // path 的 SVG 子集串

	// 样式。
	Fill      string  `json:"fill,omitempty"`
	Stroke    string  `json:"stroke,omitempty"`
	LineWidth float32 `json:"line-width"`

	// drawImage：Src 为源画布节点 ID（空表示同一画布自身），sx/sy/sw/sh 为源矩形。
	Src string  `json:"src,omitempty"`
	SX  float32 `json:"sx"`
	SY  float32 `json:"sy"`
	SW  float32 `json:"sw"`
	SH  float32 `json:"sh"`
}

// BitmapPropKey 是位图命令流在 Node.Props 里的键名。
const BitmapPropKey = "canvas-cmds"

// EncodeBitmap 把命令流编码成放进 Props[BitmapPropKey] 的字符串。
func EncodeBitmap(cmds []BitmapCmd) string {
	if len(cmds) == 0 {
		return "[]"
	}
	b, err := json.Marshal(cmds)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// DecodeBitmap 解析 Props[BitmapPropKey]。空/非法输入返回空列表（安全降级）。
func DecodeBitmap(s string) []BitmapCmd {
	if s == "" {
		return nil
	}
	var cmds []BitmapCmd
	if err := json.Unmarshal([]byte(s), &cmds); err != nil {
		return nil
	}
	return cmds
}

// NormalizeCmd 返回命令的状态快照（当前为恒等：命令生成时状态已完整）。
//
// 旧实现用零值猜测"未提供"：
//
//	if c.Alpha == 0 { c.Alpha = 1 }
//	if c.M == (Matrix{}) { c.M = Identity() }
//
// 这是错的——alpha=0（完全透明）和零矩阵（缩放为零）都是 Canvas 合法状态，
// SetGlobalAlpha(0) / SetTransform(0,0,0,0,0,0) 会被静默改成不透明/单位矩阵。
// BitmapCmd 的 m/alpha 是必填 JSON 字段（无 omitempty），每条命令自带完整状态
// 快照，本来就不存在"未提供"，无需零值补偿。保留此函数是为了调用点稳定。
func NormalizeCmd(c BitmapCmd) BitmapCmd { return c }

// pathCommands 供 path 命令复用：判断一个字符串是否为合法 path 指令序列。
func looksLikePath(s string) bool {
	return strings.ContainsAny(s, "MLHV CQZmlhvcqz")
}
