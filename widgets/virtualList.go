package widgets

import (
	"fmt"
	"strconv"
	"strings"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
)

func parseFloat(s string) (float64, error) {
	return strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "px"), 64)
}

// debugLastWindow 记录最近一次窗口计算的输入（E2E 诊断用）。
var debugLastWindow = ""

// VirtualList 虚拟滚动列表。核心性能约定：无论数据总量多大，场景树里只存在
// 当前视口可见的项（+ overscan 缓冲），节点数与数据量解耦——这才是"虚拟滚动"。
//
// 分工：
//   - 组件层（此处）：根据 scrollTop 计算可见索引区间，只渲染这些项；
//     用第一个「撑高 spacer」把可见项推到全局位置。
//   - 后端：overflow 容器读 scroll-top，把子树坐标整体减去 scrollTop 并按容器
//     矩形裁剪（见 style.go / layout.go / paint.go 与 rust 端同构实现）。
//
// 高度来源（两种模式，自动选择）：
//   - 显式：传 height(i)。精确、零回流，适合高度可提前算出的场景。
//   - 自动测量：不传 height，由框架在布局后把每项真实高度回填。适合高度依赖内容
//     （多行文本/图片）调用方无法预知的场景。回填走 scene 回流总线（见 measure.go），
//     并用 VIRTUA 风格锚定补偿消除跳动，见下方「自动测量与锚定」。
//
// Props:
//   - count            int 或 func() any→int，总项数
//   - item-height      number/string，等高档的单项高度（默认 40）
//   - viewport-height  number/string，视口高度（默认 400）
//   - scroll-top       func() any → float64，当前滚动偏移（响应式 getter）
//   - overscan         视口上下额外渲染的项数（默认 3）
//   - render-item      func(int) *Instance，渲染第 index 项
//   - height           可选 func(int) float64 / func(int) any —— 第 i 项真实高度。
//                      提供后启用显式模式，关闭自动测量。
//   - estimate-height  可选 number，自动测量模式下高度未知项的估算高度（默认 item-height）
//   - on-scroll        可选 func(float64)：锚定补偿写回 scrollTop 的回调（见下）
//   - width / bg       容器样式
//
// 自动测量与锚定（对齐 virtua/src/core/store.ts 的 ACTION_ITEM_RESIZE 流程）：
//
//	anchor := 当前视口顶部项
//	oldOff := offsets[anchor]          // 回填前
//	measured[index] = 真实高度          // → offsets 重算
//	jump += offsets[anchor] - oldOff   // 视口上方项变高 → 补偿，视觉不动
//
// 只有落在锚点**之前**的项变高才会改变 offsets[anchor]，从而产生 jump——这正是
// virtua 的 shouldKeep 判定用 offset 差自动表达的等价形式。jump 通过 on-scroll
// 写回外部 scrollTop 并清零（virtua 的 _flushJump），避免回顶时残留偏移。
// 未提供 on-scroll 时退化为内部累积，回顶可能有少量偏差——文档已如实说明。
 type VirtualListProps struct {
	 Count any
	 ScrollTop any
	 ItemHeight any
	 ViewportHeight any
	 Overscan any
	 RenderItem any
	 Height any
	 EstimateHeight any
	 OnScroll any
	 Width any
	 Bg any
}

 func VirtualList(props VirtualListProps) *scene.Instance {
	countGet := intGetFrom(props.Count, 0)
	scrollGet := numberFrom(props.ScrollTop, 0)

	itemHeight := floatFrom(props.ItemHeight, 40)
	viewportHeight := floatFrom(props.ViewportHeight, 400)
	overscan := intFrom(props.Overscan, 3)
	renderItemAny := func() any { return evalProp(props.RenderItem) }

	// 高度来源：
	//   - Height           func(int) float64 / func(int) any —— 显式高度，关闭自动测量
	//   - EstimateHeight  自动测量模式下未知项的估算高度（默认 item-height）
	heightAny := func() any { return evalProp(props.Height) }
	estimate := floatFrom(props.EstimateHeight, itemHeight)
	explicitHeight := heightAny() != nil

	// on-scroll：把锚定补偿后的 scrollTop 写回外部（受控滚动推荐提供）。
	onScrollAny := func() any { return evalProp(props.OnScroll) }

	// ---- 自动测量状态（仅 !explicitHeight 时使用）----
	// measured[i] > 0 表示第 i 项已被后端实测；未测量项用 estimate。
	measured := make(map[int]float64)
	// itemRootID → index：把后端回流的节点 ID 映射回列表索引。
	itemRootID := make(map[scene.NodeID]int)
	// measureSeq 是回填版本号：每次回填 +1，作为信号驱动窗口重算（融入 app 帧边界）。
	var measureSeq = Signal.New(0.0)
	// jump 是 VIRTUA 风格锚定补偿，累积后经 on-scroll flush 回外部并清零。
	var jump float64

	// itemHeightAt 返回第 i 项当前采用的高度。
	itemHeightAt := func(i int) float64 {
		if explicitHeight {
			switch fn := heightAny().(type) {
			case func(int) float64:
				if h := fn(i); h > 0 {
					return h
				}
			case func(int) any:
				switch h := fn(i).(type) {
				case float64:
					if h > 0 {
						return h
					}
				case int:
					if h > 0 {
						return float64(h)
					}
				}
			}
			return estimate
		}
		if h, ok := measured[i]; ok && h > 0 {
			return h
		}
		return estimate
	}

	// offsets[i] = 第 0..i-1 项累计高度；offsets[n] = 总高度。
	// 显式模式读 height(i)；自动测量模式读 measured[i]（未测为 estimate）。
	buildOffsets := func(n int) []float64 {
		off := make([]float64, n+1)
		for i := 0; i < n; i++ {
			off[i+1] = off[i] + itemHeightAt(i)
		}
		return off
	}

	// firstIndexAt 用二分查找 scrollTop 落在哪一项（offsets[k] <= st < offsets[k+1]）。
	firstIndexAt := func(off []float64, st float64) int {
		lo, hi := 0, len(off)-1
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			if off[mid+1] <= st {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		return lo
	}

	// effectiveScroll = 外部 scrollTop + 未 flush 的锚定补偿。
	effectiveScroll := func() float64 {
		st := scrollGet() + jump
		if st < 0 {
			st = 0
		}
		return st
	}

	// flushJump 把累积补偿写回外部 scrollTop（virtua _flushJump），随后清零。
	flushJump := func() {
		if jump == 0 || onScrollAny == nil || onScrollAny() == nil {
			return
		}
		target := effectiveScroll()
		switch fn := onScrollAny().(type) {
		case func(float64):
			fn(target)
		case func(any):
			fn(target)
		}
		jump = 0
	}

	// onItemMeasured 是单个列表项的回流回调：写入实测高度 + VIRTUA 锚定补偿。
	onItemMeasured := func(index int, m scene.Measured) {
		if m.H <= 0 {
			return
		}
		oldH := itemHeightAt(index)
		if mabs(m.H-oldH) < measureSnap { // 与总线去重呼应，二次防抖
			return
		}
		n := countGet()
		if n <= 0 || index >= n {
			return
		}

		// 回填前的锚点偏移。锚点取当前视口顶部项（effectiveScroll 所在项）。
		before := buildOffsets(n)
		anchor := firstIndexAt(before, effectiveScroll())
		if anchor >= n {
			anchor = n - 1
		}
		oldAnchorOff := before[anchor]

		// 写入实测高度 → offsets 重算。
		measured[index] = m.H
		after := buildOffsets(n)

		// 只有锚点上方的项变高才会改变 offsets[anchor]；offset 差天然表达 shouldKeep。
		jump += after[anchor] - oldAnchorOff
		flushJump()

		// 触发窗口重算（登记了 measureSeq 依赖的 effect 会在帧边界重绘画）。
		measureSeq(measureSeq() + 1)
	}

	// ---- 可见窗口 ----
	windowAt := func() (first, last int, spacer float64) {
		count := countGet()
		if count <= 0 {
			return 0, 0, 0
		}
		st := effectiveScroll()
		debugLastWindow = "st=" + strconv.FormatFloat(st, 'f', 1, 64) + " count=" + strconv.Itoa(count) + " vp=" + strconv.FormatFloat(viewportHeight, 'f', 0, 64)
		off := buildOffsets(count)
		first = firstIndexAt(off, st) - overscan
		if first < 0 {
			first = 0
		}
		bottom := st + viewportHeight
		last = firstIndexAt(off, bottom) + 1 + overscan
		if last > count {
			last = count
		}
		if last < first {
			last = first
		}
		spacer = off[first]
		return
	}

	visibleIndices := func() []int {
		// 登记对回填版本的依赖：measureSeq 变化 → 本 getter 所在的 effect 重跑。
		_ = measureSeq()
		first, last, _ := windowAt()
		out := make([]int, 0, last-first)
		for i := first; i < last; i++ {
			out = append(out, i)
		}
		return out
	}

	render := func(index int) *scene.Instance {
		var child *scene.Instance
		switch fn := renderItemAny().(type) {
		case func(int) *scene.Instance:
			child = fn(index)
		case func(int) any:
			if inst, ok := fn(index).(*scene.Instance); ok {
				child = inst
			}
		}
		if child == nil {
			child = scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"100",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:0,},scene.Op{Code:scene.OpClose,},},N:1,},func() any{return fmt . Sprintf ( "%g" , itemHeight )})
		}

		// 自动测量：订阅该项根节点的回流。For 在 per-item Owner 下调 render，
		// Signal.onCleanup 保证项滚出窗口销毁时退订 + 清理映射，防止注册表膨胀。
		if !explicitHeight && child.Root() != nil {
			root := child.Root()
			id := root.ID
			if id != scene.NoNode {
				itemRootID[id] = index
				unsub := scene.SubscribeMeasured(id, func(m scene.Measured) {
					onItemMeasured(index, m)
				})
				Signal.OnCleanup(func() {
					unsub()
					delete(itemRootID, id)
					scene.ForgetMeasured(id)
				})
			}
		}
		return child
	}

	// 外层 width/bg：创建时从 props 静态读取，有才写（对齐原 if append）。
	vpWidth, _ := stringOpt(props.Width)
	vpBg, _ := stringOpt(props.Bg)
	scrollTop := func() string { return fmt.Sprintf("%g", effectiveScroll()) } // 含 jump
	spacerHeight := func() string {
		_, _, spacer := windowAt()
		return fmt.Sprintf("%g", spacer)
	}

	// 外层：固定视口高度 + overflow:scroll；scroll-top 用 effectiveScroll（含锚定补偿）。
	// spacer：高度 = 可见首项之前的累计高度（自动测量下随实测收敛）。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"scroll",Key:"overflow",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpOptAttr,Key:"bg",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"scroll-top",Slot:3,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:4,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpFor,Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,},func() any{return fmt . Sprintf ( "%g" , viewportHeight )},func() any{return vpWidth},func() any{return vpBg},func() any{return scrollTop ( )},func() any{return spacerHeight ( )},scene.ForGetterOfSignalTyped[int,int](func() []int {return visibleIndices ( )},func(i int) int {return i},func(i func() int) *scene.Instance {return render(i())}))
}

// measureSnap 与 scene.measureEpsilon 对齐：小于此高度的回填变化视为无变化。
const measureSnap = 0.5

func mabs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func floatFrom(v any, def float64) float64 {
	v = evalProp(v)
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		if f, err := parseFloat(x); err == nil {
			return f
		}
	}
	return def
}

func intGetFrom(v any, def int) func() int {
	return func() int { return intFrom(v, def) }
}

func intFrom(v any, def int) int {
	v = evalProp(v)
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return def
}

func stringOpt(v any) (string, bool) {
	if s, ok := v.(string); ok {
		return s, true
	}
	return "", false
}
