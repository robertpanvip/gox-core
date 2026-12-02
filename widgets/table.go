package widgets

// Table 是声明式表格组件。性能核心：行渲染复用 VirtualList —— 场景树里只存在
// 当前视口可见的行（+ overscan），节点数与数据总量解耦，杜绝"镜像树膨胀"。
// 后端只需支持 overflow 容器 + scroll-top（skia / rust 均已实现），无需任何
// 表格专用原生绘制。
//
// 结构：
//
//	div[gx-role=table]
//	├── div[gx-role=table-head]   ← For 列头，可点击排序
//	└── VirtualList               ← 行虚拟化，render-item = tableRow
//	    └── div[gx-role=table-row] ×可见行
//	        └── div[gx-role=table-cell] ×列数（For）
//
// Props:
//   - columns        []TableColumn                 列定义
//   - rows           func() any → []any / []string 行数据（响应式 getter）
//   - row-height     number/string                 行高（默认 40）
//   - viewport-height number/string                视口高（默认 400）
//   - scroll-top     func() any → float64           滚动偏移（响应式 getter）
//   - render-cell    func(row any, col int) string 单元格显示文本（可选；缺省按行类型推断）
//   - on-sort        Handler                       点击表头回传，Data["value"]=列 key（用 BindValue）
//   - on-select      Handler                       点击行回传，Data["value"]=行索引（用 BindValue）
//   - striped        bool                          斑马纹（默认 true）
//   - width          string                        表格宽度
import (
	"fmt"
	"strconv"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// TableColumn 定义一个表格列。
type TableColumn struct {
	Key      string // 业务键（排序回传此值）
	Title    string // 表头显示文本
	Width    string // 列宽（像素字符串，可空）
	Align    string // left/center/right（默认 left）
	Sortable bool   // 是否可点击排序
}

// Table 构造一个表格实例。
func Table(props gxscene.Props) *gxscene.Instance {
	cols := tableColumns(props)
	rowsGet := gxscene.Get[any](props, "rows")
	scrollGet := gxscene.Get[float64](props, "scroll-top")
	onSort := gxscene.Get[gxscene.Handler](props, "on-sort")
	onSelect := gxscene.Get[gxscene.Handler](props, "on-select")
	striped := boolGet(props, "striped", true)
	width := gxscene.Get[string](props, "width")

	rowHeight := propFloat(props, "row-height", 40)
	viewportHeight := propFloat(props, "viewport-height", 400)
	renderCellAny := gxscene.Get[any](props, "render-cell")

	// 单元格文本：优先 render-cell；否则行是 []string / []any 时按列取。
	cellText := func(row any, col int) string {
		if fn, ok := renderCellAny().(func(any, int) string); ok {
			return fn(row, col)
		}
		switch r := row.(type) {
		case []string:
			if col < len(r) {
				return r[col]
			}
		case []any:
			if col < len(r) {
				return valueTextOf(r[col])
			}
		case string:
			if col == 0 {
				return r
			}
		}
		return ""
	}

	rowCount := func() int {
		return tableRowCount(rowsGet())
	}
	rowAt := func(i int) any {
		return tableRowAt(rowsGet(), i)
	}

	// 行渲染：一个 table-row，内含每列一个单元格（For 控制器稳定挂一次）。
	renderRow := func(index int) *gxscene.Instance {
		row := rowAt(index)
		items := make([]int, len(cols))
		for i := range cols {
			items[i] = i
		}
		// 斑马纹：极淡分层（tertiarySystemBackground），不抢主文字层级。
		stripeBg := func() string {
			if striped() && index%2 == 1 {
				return ThemeFill
			}
			return ""
		}
		// 行点击 → on-select（列单元格点击会冒泡到此；事件名相同按命中就近派发）。
		onRowClick := func(ctx gxscene.EventContext) {
			if h := onSelect(); h != nil {
				emitValue(h, ctx, strconv.Itoa(index))
			}
		}
		return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"table-row",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-row-index",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-bottom",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:3,},gxscene.Op{Code:gxscene.OpOptAttr,Key:"bg",Slot:4,},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:5,},gxscene.Op{Code:gxscene.OpFor,Slot:6,},gxscene.Op{Code:gxscene.OpClose,},},N:7,}, func() any{ return strconv.Itoa(index) }, func() any{ return fmt.Sprintf("%g", rowHeight) }, func() any{ return ThemeBorder2 }, func() any{ return HairlineWidth }, func() any{ return stripeBg() }, func() any{ return onRowClick }, gxscene.ForGetterOfSignal[int](func() []int { return items },func(ci int) any { return ci },func(ci func() int) *gxscene.Instance { return tableCell(cellText(row, ci()), cols[ci()], ci()) }))
	}

	list := VirtualList(gxscene.Props{
		"count":           func() any { return rowCount() },
		"item-height":     rowHeight,
		"viewport-height": viewportHeight,
		"scroll-top":      func() any { return scrollGet() },
		"render-item":     func(i int) *gxscene.Instance { return renderRow(i) },
		"width":           width(),
	})
	// OpComp 插槽，语义对齐原 opComp（TableBody）。
	TableBody := func(gxscene.Props) *gxscene.Instance { return list }
	headItems := make([]int, len(cols))
	for i := range cols {
		headItems[i] = i
	}

	// macOS NSTableView：整表是一张带圆角与细描边的平面，overflow=hidden
	// 让表头底与斑马纹都被圆角裁切，避免在四角溢出方角。不套阴影，
	// 外层 group 已提供卡片层次。
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"table",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:3,},gxscene.Op{Code:gxscene.OpAttr,Arg:"hidden",Key:"overflow",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:4,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"table-head",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:6,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-bottom",Slot:7,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:8,},gxscene.Op{Code:gxscene.OpFor,Slot:9,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpComp,Arg:"TableBody",Slot:10,},gxscene.Op{Code:gxscene.OpClose,},},N:11,}, func() any{ return ThemePanel }, func() any{ return RadiusCard }, func() any{ return ThemeBorder2 }, func() any{ return HairlineWidth }, func() any{ return width() }, func() any{ return fmt.Sprintf("%g", rowHeight) }, func() any{ return ThemeFill }, func() any{ return ThemeBorder2 }, func() any{ return HairlineWidth }, gxscene.ForGetterOfSignal[int](func() []int { return headItems },func(ci int) any { return ci },func(ci func() int) *gxscene.Instance { return tableHeadCell(cols[ci()], onSort()) }), func() any{ return TableBody(gxscene.Props{}) })
}

// tableColumns 读取列定义，兼容 []TableColumn / func() []TableColumn / func() any。
func tableColumns(props gxscene.Props) []TableColumn {
	raw, ok := props["columns"]
	if !ok {
		return nil
	}
	v := evalProp(raw)
	switch x := v.(type) {
	case []TableColumn:
		return x
	case []any:
		out := make([]TableColumn, 0, len(x))
		for _, item := range x {
			if c, ok := item.(TableColumn); ok {
				out = append(out, c)
			}
		}
		return out
	}
	return nil
}

func tableRowCount(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case []string:
		return len(x)
	case []TableColumn:
		return len(x)
	case int:
		return x
	}
	return 0
}

func tableRowAt(v any, i int) any {
	switch x := v.(type) {
	case []any:
		if i >= 0 && i < len(x) {
			return x[i]
		}
	case []string:
		if i >= 0 && i < len(x) {
			return x[i]
		}
	}
	return nil
}

func valueTextOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func tableHeadCell(col TableColumn, onSort gxscene.Handler) *gxscene.Instance {
	w := col.Width
	if w == "" {
		w = "120"
	}
	align := col.Align
	if align == "" {
		align = "left"
	}
	ops := []gxscene.Op{
		el("div"), attr("gx-role", "table-head-cell"),
		attr("width", w), attr("padding", "8"),
		attr("flex-direction", "row"), attr("align-items", "center"), attr("gap", "4"),
		attr("font-size", FontSubheadline), attr("color", ThemeMuted),
		attr("text-align", align),
		gxscene.Op{Code: gxscene.OpChildText, Arg: col.Title},
	}
	if col.Sortable {
		// 排序标记用预制矢量 chevron 图标（替代字符 ⇅），次级色跟随主题。
		// slot 0 = onClick Handler，slot 1 = 图标 canvas 子树。
		ops = append(ops,
			gxscene.Op{Code: gxscene.OpComp, Arg: "SortIcon", Slot: 1},
			gxscene.Op{Code: gxscene.OpEvent, Key: "onClick", Slot: 0},
		)
	}
	ops = append(ops, closeEl())
	n := 0
	getters := []func() any{}
	if col.Sortable {
		n = 2
		getters = append(getters,
			func() any {
				key := col.Key
				return gxscene.Handler(func(ctx gxscene.EventContext) {
					if onSort != nil {
						emitValue(onSort, ctx, key)
					}
				})
			},
			func() any { return iconNode("chevron-down", 12, "faint") },
		)
	}
	return gxscene.Render(gxscene.Template{Ops: ops, N: n}, getters...)
}

func tableCell(text string, col TableColumn, colIndex int) *gxscene.Instance {
	align := col.Align
	if align == "" {
		align = "left"
	}
	w := col.Width
	if w == "" {
		w = "120"
	}
	// 首列主文字高亮加粗，其余列次要色——建立阅读层级。
	textColor, weight := ThemeMuted, "normal"
	if colIndex == 0 {
		textColor, weight = ThemeText, "bold"
	}
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"table-cell",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"padding",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"weight",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"text-align",Slot:4,},gxscene.Op{Code:gxscene.OpDynChild,Slot:5,},gxscene.Op{Code:gxscene.OpClose,},},N:6,}, func() any{ return w }, func() any{ return FontBody }, func() any{ return weight }, func() any{ return textColor }, func() any{ return align }, func() any{ return text })
}
