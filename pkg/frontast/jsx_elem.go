// jsx_elem.go —— JSX 元素的具体节点类型。
//
// 建树期看到 tag 名（字符串）后，查 runtime/scene 的基础元素 Props 契约，
// 当场构造出对应的具体节点类型：div → *DivNode、path → *PathNode …
// 节点本身就是那个类型，属性契约是编译期确定的 Go 字段（Props scene.DivProps），
// 不靠运行时反射查询，也不在统一节点上挂字符串类型名。
//
// 零值 Props 只作类型载体（建树期只识别类型、不求值表达式），不参与打印，
// 也不进主树 Children；保持 Print(Parse(src)) == src 无损。
package frontast

import "github.com/robertpanvip/gox-core/runtime/scene"

// JsxNodeI 是所有 JSX 元素的公共接口。具体节点（*DivNode 等）与基类 *JsxNode
// 都实现它；emit 只依赖接口访问公共信息。
type JsxNodeI interface {
	ElemBase() *JsxNode
	ElemName() string
	ElemAttrs() []JsxAttr
	ElemChildren() []JsxChild
	IsComponent() bool
	IsSelfClose() bool
}

// ---- 公共基类访问器（*JsxNode 实现 JsxNodeI）----

func (n *JsxNode) ElemBase() *JsxNode       { return n }
func (n *JsxNode) ElemName() string         { return n.Name }
func (n *JsxNode) ElemAttrs() []JsxAttr     { return n.Attrs }
func (n *JsxNode) ElemChildren() []JsxChild { return n.Children }
func (n *JsxNode) IsComponent() bool        { return n.Component }
func (n *JsxNode) IsSelfClose() bool        { return n.SelfClose }

// ---- 11 个基础元素的具体节点类型（内嵌公共基类 + 编译期强类型 Props）----

// DivNode 是 <div> 元素节点，Props 类型编译期即 scene.DivProps。
type DivNode struct {
	*JsxNode
	Props scene.DivProps
}

// SpanNode 是 <span> 元素节点。
type SpanNode struct {
	*JsxNode
	Props scene.SpanProps
}

// ButtonNode 是 <button> 元素节点。
type ButtonNode struct {
	*JsxNode
	Props scene.ButtonProps
}

// InputNode 是 <input> 元素节点。
type InputNode struct {
	*JsxNode
	Props scene.InputProps
}

// VideoNode 是 <video> 元素节点。
type VideoNode struct {
	*JsxNode
	Props scene.VideoProps
}

// AudioNode 是 <audio> 元素节点。
type AudioNode struct {
	*JsxNode
	Props scene.AudioProps
}

// SvgNode 是 <svg> 元素节点。
type SvgNode struct {
	*JsxNode
	Props scene.SvgProps
}

// PathNode 是 <path> 元素节点。
type PathNode struct {
	*JsxNode
	Props scene.PathProps
}

// CircleNode 是 <circle> 元素节点。
type CircleNode struct {
	*JsxNode
	Props scene.CircleProps
}

// RectNode 是 <rect> 元素节点。
type RectNode struct {
	*JsxNode
	Props scene.RectProps
}

// LineNode 是 <line> 元素节点。
type LineNode struct {
	*JsxNode
	Props scene.LineProps
}

// newElemNode 在建树期按 tag 名构造具体元素节点类型；复合组件 / 无契约 tag 返回基类。
// 这是"根据字符串拿到真实 Props 类型、构造对应节点"的落点：switch 是编译期穷举，
// 每条分支的 Props 字段类型在编译期就确定，无需 reflect.Type 动态 new。
func newElemNode(base *JsxNode) JsxNodeI {
	if base.Component {
		return base
	}
	switch base.Name {
	case "div":
		return &DivNode{JsxNode: base}
	case "span":
		return &SpanNode{JsxNode: base}
	case "button":
		return &ButtonNode{JsxNode: base}
	case "input":
		return &InputNode{JsxNode: base}
	case "video":
		return &VideoNode{JsxNode: base}
	case "audio":
		return &AudioNode{JsxNode: base}
	case "svg":
		return &SvgNode{JsxNode: base}
	case "path":
		return &PathNode{JsxNode: base}
	case "circle":
		return &CircleNode{JsxNode: base}
	case "rect":
		return &RectNode{JsxNode: base}
	case "line":
		return &LineNode{JsxNode: base}
	default:
		return base
	}
}
