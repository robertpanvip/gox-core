package probe

import (
	"strconv"
	"strings"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// FindSceneNode 在真实 gxscene 树中按选择器定位节点，供各后端 probe.Driver.Apply
// 共用，保证三端（Skia/Rust/GPUI）对同一选择器语义一致。
//
// 选择器语法（与 FindNodes 对齐）：
//   - "" 空：返回 nil（调用方按需回退到坐标命中）
//   - id=N / gx-name=xx / class=xx / data-action=xx / data-index=N / text=xx
//   - 裸串：依次按 gx-name、节点 ID、text 精确、kind 兜底匹配
//
// n.Match 传入候选节点判定是否命中（通常是 "第一个匹配"）；返回首个命中节点。
func FindSceneNode(root *gxscene.Node, selector string) *gxscene.Node {
	if root == nil || strings.TrimSpace(selector) == "" {
		return nil
	}
	key, value, isAttr := ParseSelector(selector)
	var found *gxscene.Node
	var walk func(*gxscene.Node)
	walk = func(n *gxscene.Node) {
		if found != nil || n == nil {
			return
		}
		if isAttr {
			if sceneNodeAttrMatch(n, key, value) {
				found = n
				return
			}
		} else {
			// 裸串：gx-name > id > text > kind，逐节点按优先级尝试。
			// 由于 DFS 顺序优先，这里对单节点按“任一匹配”命中，语义与 FindNodes
			// 的“全局分组优先级”略有差异；选择器的权威语义以 FindNodes 为准，
			// 此函数面向交互定位，按 DFS 首个命中即可满足真实应用场景。
			if propString(n.Props, "gx-name") == selector ||
				n.ID.String() == selector ||
				n.Text == selector ||
				n.Kind == selector {
				found = n
				return
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return found
}

// DispatchDeepest 把事件派发到 target 及其子树中“真正持有 handler”的节点。
//
// 真实应用常把稳定选择器（data-action/class）标在容器上，而 onClick handler
// 挂在内部按钮（如 playground 的 toolButton：外层 div 带 data-action，内层
// widgets.Button 才有 handler）。直接对容器 DispatchBubble 会“未被消费”。
// 本函数先尝试 target 冒泡；若无人消费，再 DFS 找子树中首个持有该事件 handler
// 的节点并从其冒泡，模拟 AI 点击容器视觉区域时命中内部按钮的真实语义。
//
// 返回是否有人消费事件。
func DispatchDeepest(target *gxscene.Node, native string, ctx gxscene.EventContext) bool {
	if target == nil {
		return false
	}
	if target.DispatchBubble(native, ctx) {
		return true
	}
	var hit *gxscene.Node
	var walk func(*gxscene.Node)
	walk = func(n *gxscene.Node) {
		if hit != nil || n == nil {
			return
		}
		if _, ok := n.Handlers[native]; ok && n.Handlers[native] != nil {
			hit = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(target)
	if hit == nil {
		return false
	}
	return hit.DispatchBubble(native, ctx)
}

func sceneNodeAttrMatch(n *gxscene.Node, key, value string) bool {
	switch strings.ToLower(key) {
	case "text":
		return n.Text == value
	case "id":
		return n.ID.String() == value
	case "gx-name", "name":
		return propString(n.Props, "gx-name") == value
	case "kind":
		return n.Kind == value || (n.Kind == "" && value == "div")
	default:
		got, ok := n.Props[key]
		if !ok || got == nil {
			return false
		}
		switch v := got.(type) {
		case string:
			return v == value
		case int:
			return strconv.Itoa(v) == value
		case float64:
			return strconv.FormatFloat(v, 'g', -1, 64) == value
		default:
			return propString(n.Props, key) == value
		}
	}
}
