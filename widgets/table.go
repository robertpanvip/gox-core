package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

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

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// TableColumn 定义一个表格列。
 type TableColumn struct {
	 Key string // 业务键（排序回传此值）
	 Title string // 表头显示文本
	 Width string // 列宽（像素字符串，可空）
	 Align string // left/center/right（默认 left）
	 Sortable bool   // 是否可点击排序
}

// Table 构造一个表格实例。
 type TableProps struct {
	 Columns any
	 Rows any
	 ScrollTop any
	 OnSort scene.Handler
	 OnSelect scene.Handler
	 Striped any
	  Width Signal.Signal[string]  
	 RowHeight any
	 ViewportHeight any
	 RenderCell any
}

 func Table(props TableProps) *scene.Instance {
	cols := tableColumns(props.Columns)
	rowsGet := func() any { return evalProp(props.Rows) }
	scrollGet := numberFrom(props.ScrollTop, 0)
	onSort := func() scene.Handler { return props.OnSort }
	onSelect := func() scene.Handler { return props.OnSelect }
	striped := boolFrom(props.Striped, true)
	width := func() string { return props.Width() }

	rowHeight := numberFrom(props.RowHeight, 40)()
	viewportHeight := numberFrom(props.ViewportHeight, 400)()
	renderCellAny := func() any { return evalProp(props.RenderCell) }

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
	renderRow := func(index int) *scene.Instance {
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
		onRowClick := func(ctx scene.EventContext) {
			if h := onSelect(); h != nil {
				emitValue(h, ctx, strconv.Itoa(index))
			}
		}
		return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"table-row",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"gx-row-index",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-bottom",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:3,},scene.Op{Code:scene.OpOptAttr,Key:"bg",Slot:4,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:5,},scene.Op{Code:scene.OpFor,Slot:6,},scene.Op{Code:scene.OpClose,},},N:7,},func() any{return strconv . Itoa ( index )},func() any{return fmt . Sprintf ( "%g" , rowHeight )},func() any{return ThemeBorder2},func() any{return HairlineWidth},func() any{return stripeBg ( )},func() any{return onRowClick},scene.ForGetterOfSignalTyped[int,int](func() []int {return items},func(ci int) int {return ci},func(ci func() int) *scene.Instance {return tableCell(cellText(row,ci()),cols[ci()],ci())}))
	}

	list := VirtualList(VirtualListProps{
		Count:           func() any { return rowCount() },
		ItemHeight:      rowHeight,
		ViewportHeight:  viewportHeight,
		ScrollTop:       func() any { return scrollGet() },
		RenderItem:      func(i int) *scene.Instance { return renderRow(i) },
		Width:           width(),
	})
	// OpComp 插槽，语义对齐原 opComp（TableBody）。
	TableBody := func(scene.Props) *scene.Instance { return list }
	headItems := make([]int, len(cols))
	for i := range cols {
		headItems[i] = i
	}

	// macOS NSTableView：整表是一张带圆角与细描边的平面，overflow=hidden
	// 让表头底与斑马纹都被圆角裁切，避免在四角溢出方角。不套阴影，
	// 外层 group 已提供卡片层次。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"table",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"hidden",Key:"overflow",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:5,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"table-head",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"border-bottom",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:9,},scene.Op{Code:scene.OpFor,Slot:10,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpComp,Arg:"TableBody",Slot:11,},scene.Op{Code:scene.OpClose,},},N:12,},func() any{return ThemePanel},func() any{return RadiusCard},func() any{return CornerStyleContinuous},func() any{return ThemeBorder2},func() any{return HairlineWidth},func() any{return width ( )},func() any{return fmt . Sprintf ( "%g" , rowHeight )},func() any{return ThemeFill},func() any{return ThemeBorder2},func() any{return HairlineWidth},scene.ForGetterOfSignalTyped[int,int](func() []int {return headItems},func(ci int) int {return ci},func(ci func() int) *scene.Instance {return tableHeadCell(cols[ci()],onSort())}),func() any{return TableBody(scene.Props{})})
}

// tableColumns 读取列定义，兼容 []TableColumn / func() []TableColumn / func() any。
func tableColumns(raw any) []TableColumn {
	if raw == nil {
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

func tableHeadCell(col TableColumn, onSort scene.Handler) *scene.Instance {
	w := col.Width
	if w == "" {
		w = "120"
	}
	align := col.Align
	if align == "" {
		align = "left"
	}
	ops := []scene.Op{
		el("div"), attr("gx-role", "table-head-cell"),
		attr("width", w), attr("padding", "8"),
		attr("flex-direction", "row"), attr("align-items", "center"), attr("gap", "4"),
		attr("font-size", FontSubheadline), attr("color", ThemeMuted),
		attr("text-align", align),
		scene.Op{Code: scene.OpChildText, Arg: col.Title},
	}
	if col.Sortable {
		// 排序标记用预制矢量 chevron 图标（替代字符 ⇅），次级色跟随主题。
		// slot 0 = onClick Handler，slot 1 = 图标 canvas 子树。
		ops = append(ops,
			scene.Op{Code: scene.OpComp, Arg: "SortIcon", Slot: 1},
			scene.Op{Code: scene.OpEvent, Key: "onClick", Slot: 0},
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
				return scene.Handler(func(ctx scene.EventContext) {
					if onSort != nil {
						emitValue(onSort, ctx, key)
					}
				})
			},
			func() any { return iconNode("chevron-down", 12, "faint") },
		)
	}
	return scene.Render(scene.Template{Ops: ops, N: n}, getters...)
}

func tableCell(text string, col TableColumn, colIndex int) *scene.Instance {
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
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"table-cell",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"weight",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"text-align",Slot:4,},scene.Op{Code:scene.OpDynChild,Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,},func() any{return w},func() any{return FontBody},func() any{return weight},func() any{return textColor},func() any{return align},func() any{return text})
}
