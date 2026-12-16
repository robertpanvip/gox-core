package widgets

// input_hit.go — 单行 Input 的字级命中控制器（"字级命中 + 跨框定位"落地）。
//
// 职责边界（与 connected_editor.go 对齐）：
//   - Input 的 pointer 命中此前只走 caretPickGlobal 两档估算，且命中函数
//     FocusAt/SelectAtPoint/ExtendSelectionToPoint 在业务装配层从未接线。
//   - 本文件提供中立命令 InputHitCommand + 统一入口 ApplyInputHit：
//     命中节点 id（渲染层 cluster 表回传）沿场景树 Parent 上溯定位到目标 Input 实例
//     （解决多输入框跨框错配），列优先用渲染层 charIndex（字级精准），
//     charIndex<0 时回退几何命中 caretPickGlobal。
//   - InputState 仍是唯一焦点态权威；本控制器只把命中结果写进对应实例的 state。
//
// 纯 Go 控制器（与 connected_editor.go 同类）——命令结构与装配层胶水不进 GX 源；
// 编辑语义（CaretFromCharIndex 的列换算）在 input_state.gx 里，是本控制器调用的权威源。

import (
	"strconv"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// InputHitCommand 是一条 Input 指针命中命令（后端 pointer 事件转来的中立结构）。
 type InputHitCommand struct {
	 Kind string // 见 InputHit* 常量

	// HitNodeID 是渲染层字级命中的文本节点 id（十进制串），用于反查目标 Input 实例。
	// 空串表示未提供（老 wire / 非文本命中）——此时回退到当前聚焦实例。
	 HitNodeID string

	// CharIndex 是渲染层 cluster 表对可见子串二分出的 rune 列；-1=未提供，回退几何命中。
	 CharIndex int

	// X 是点击相对「文本内容起点」的 x 像素，仅在 CharIndex<0 回退几何命中时使用。
	 X float64

	// Shift 表示扩展选区（Shift+点击 / 拖拽），保留锚点。
	 Shift bool

	// Detail 是连击计数：1=单击定位 2=双击选词 3=三击选行。
	// 由装配层的连击 tracker（400ms 同点位）产生；>=3 一律按选行处理。
	 Detail int

	// HitProbed 表示本次 pointer 由渲染层做过字级命中探测（新后端恒 true）。
	// true 且反查不到 Input（命中的是普通 Text/空白）时，ApplyInputHit 返回 false，
	// 不回退当前焦点——避免"点旁边的普通 Text 却改了焦点 Input 光标"。
	// false 表示老 wire 未提供命中信息，才回退到当前焦点 Input（兼容）。
	 HitProbed bool

	// HitInputID 是命中的「Input 容器」节点 id（十进制串，渲染层 Input 命中框，矩形含
	// 尾部空白）。与 HitNodeID（字级命中的文本节点）区分：点击文字右侧空白时字级命中
	// 失败（HitNodeID 空），但容器命中成功——ApplyInputHit 据此仍定位该 Input，用
	// HitInputX 走几何列 clamp 到 [0,runeLen]。空串表示点击不在任何 Input 容器内。
	 HitInputID string

	// HitInputX 是点击相对命中 Input 容器左缘的 x 像素，几何列计算用；-1=未提供。
	// 仅当 HitInputID 非空（容器命中）时使用，替代全局 X 避免坐标系错位。
	 HitInputX float64
}

const (
	 InputHitDown = "input_hit_down" // pointer_down：定位光标 + 起锚
	 InputHitMove = "input_hit_move" // pointer_move：拖拽扩展选区
	 InputHitUp   = "input_hit_up"   // pointer_up：结束拖拽（Input 无状态机，no-op）
)

// InputNodeAtHit 从命中节点 id 沿 Parent() 上溯，返回最近的带 gx-input-id 的 Input 容器节点。
//
// 渲染层字级命中返回的是「文本节点」nid（TextDraw.id=node.nid），而 Input 焦点态绑定在
// 带 gx-input-id 的容器节点上。沿祖先链上溯即可把命中落到正确的 Input 实例——这是解决
// "点 B 框却改了 A 框光标"跨框错配的关键。找不到（命中非 Input 文本 / 老 wire 空 id）返回 nil。
 func InputNodeAtHit(root *scene.Node, hitNodeID string) *scene.Node {
	if root == nil || hitNodeID == "" {
		return nil
	}
	id, err := strconv.ParseUint(hitNodeID, 10, 64)
	if err != nil {
		return nil
	}
	var hit *scene.Node
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if hit != nil || n == nil {
			return
		}
		if n.ID == scene.NodeID(id) {
			hit = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	if hit == nil {
		return nil
	}
	for n := hit; n != nil; n = n.Parent() {
		if IsInput(n) {
			return n
		}
	}
	return nil
}

// InputNodeByContainerID 按渲染层 Input 容器命中框的 node id 直接定位 Input 实例。
// 与 InputNodeAtHit（文本节点沿祖先上溯）互补：容器命中用于「点击文字尾部空白」
// 场景——字级命中失败（无文本节点），但点仍在 Input 容器矩形内。
 func InputNodeByContainerID(root *scene.Node, containerID string) *scene.Node {
	if root == nil || containerID == "" {
		return nil
	}
	id, err := strconv.ParseUint(containerID, 10, 64)
	if err != nil {
		return nil
	}
	n := findByID(root, scene.NodeID(id))
	if n != nil && IsInput(n) {
		return n
	}
	return nil
}

// ApplyInputHit 应用一条 Input 命中命令，返回是否命中了 Input。
//
// 目标实例（三级，优先级递减）：
//   1. HitNodeID 反查（字级命中字形，沿文本节点祖先上溯，跨框安全）；
//   2. HitInputID 反查（容器命中：点击文字尾部空白，字级失败但仍在 Input 矩形内）；
//   3. 仅老 wire（HitProbed=false）才回退当前焦点实例（兼容）。
//   HitProbed=true 且两级都没定位到 Input（普通 Text / 窗口空白）→ 返回 false，
//   绝不回退当前焦点——否则"点旁边的普通文本"会错误改动焦点 Input 光标。
//
// 光标列：优先用 CharIndex（字级精准，经 CaretFromCharIndex 加窗口起点）；
//         charIndex<0 回退 caretPickGlobal 两档几何估算——容器命中时用 HitInputX
//         （相对容器左缘，坐标系一致），老 wire 用命令带的全局 X。
//         caretPickGlobal 内部 clamp 到 [0,runeLen]，尾部空白点自然落到末尾。
 func ApplyInputHit(root *scene.Node, cmd InputHitCommand) bool {
	n := InputNodeAtHit(root, cmd.HitNodeID)
	if n == nil {
		// 二级：容器命中（文字尾部空白 / 拖拽到边界）。
		n = InputNodeByContainerID(root, cmd.HitInputID)
	}
	if n == nil {
		if cmd.HitProbed {
			// 新后端明确做过命中探测却两级都没落到 Input：本次点击不属于任何输入框，
			// 不能回退到焦点框（侧边普通文本 / 窗口空白点击场景）。
			return false
		}
		// 老 wire 未提供命中信息：回退当前聚焦实例（兼容旧后端）。
		n = FocusedInputIn(root)
	}
	if n == nil || !IsInput(n) {
		return false
	}
	Focus(n)
	st := stateOfNode(n)
	value := inputValue(n)

	// 列决策：字级命中优先，否则回退几何。
	var col int
	if cmd.CharIndex >= 0 {
		col = st.CaretFromCharIndex(value, cmd.CharIndex)
	} else {
		// 容器命中时用相对容器左缘的 x（坐标系一致），老 wire 仍用全局 X。
		geoX := cmd.X
		if cmd.HitInputID != "" && cmd.HitInputX >= 0 {
			geoX = cmd.HitInputX
		}
		col = st.CaretPickGlobal(value, geoX)
	}

	switch cmd.Kind {
	case InputHitDown:
		st.SetWindowStart(-1) // 新点击定位：解除上次拖选锁定的窗口
		switch {
		case cmd.Detail >= 3:
			// 三击选行：单行 Input 无换行概念，"整行"即整个 value，等价全选。
			st.SelectAll(value)
		case cmd.Detail == 2:
			// 双击选词：复用 Editor 的词边界（wordRunAt），锚点落词首、光标落词尾。
			start, end := wordRunAt(value, col)
			st.SetSelection(value, start, end)
		case cmd.Shift:
			// Shift+单击：扩展选区，保留锚点。
			a := st.SelAnchor()
			if a < 0 {
				a = st.EffectiveCaret(value)
			}
			st.SetSelection(value, a, col)
		default:
			st.SetCaretColumn(value, col)
			st.SetSelAnchor(-1)
			st.SetCaretPinned(true)
		}
	case InputHitMove:
		// 拖拽扩展：anchor 取最近一次定位的结果（无则取当前光标）。
		a := st.SelAnchor()
		if a < 0 {
			a = st.EffectiveCaret(value)
		}
		st.SetSelection(value, a, col)
	case InputHitUp:
		// Input 无拖拽状态机，pointer_up 无需复位内部态；仍聚焦目标框。
		return true
	default:
		return false
	}
	fireInputSync(value)
	return true
}
