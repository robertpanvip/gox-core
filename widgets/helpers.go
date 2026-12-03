package widgets

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 这一组小工具把 scene.Op 的构造压缩成一行，控件模板因此能集中在 widgets.go
// 里保持可读。它们只是 Op 字面量的语法糖，不改任何 host 协议。

func el(kind string) scene.Op { return scene.Op{Code: scene.OpElem, Arg: kind} }
func closeEl() scene.Op       { return scene.Op{Code: scene.OpClose} }

func attr(k, v string) scene.Op { return scene.Op{Code: scene.OpAttr, Key: k, Arg: v} }

func dynAttr(k string, slot int) scene.Op {
	return scene.Op{Code: scene.OpDynAttr, Key: k, Slot: slot}
}

func dynChild(slot int) scene.Op { return scene.Op{Code: scene.OpDynChild, Slot: slot} }

func event(name string, slot int) scene.Op {
	return scene.Op{Code: scene.OpEvent, Key: name, Slot: slot}
}

// findByID 在当前场景树里按 host 生成的稳定 ID 找回节点。
// 输入焦点用节点 ID 记录而不是裸指针，因此结构插槽重建子树后仍能定位到新节点。
func findByID(n *scene.Node, id scene.NodeID) *scene.Node {
	if n == nil || id == scene.NoNode {
		return nil
	}
	if n.ID == id {
		return n
	}
	for _, c := range n.Children {
		if hit := findByID(c, id); hit != nil {
			return hit
		}
	}
	return nil
}
