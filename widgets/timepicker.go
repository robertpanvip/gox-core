package widgets

// TimePicker 时间选择器：把"时/分/(秒)"三段选择封装成一个组件，业务只需提供
// value 与 onChange（BindValue）。每段是一个触发器，点击后用 Popover 浮层列出
// 该段的全部取值，选中即回传完整时间字符串并关闭浮层。
//
// 结构与 Select 同构（Popover + For + OpBranch），因此复用同一套浮层定位与响应式
// 接线，跨后端天然一致；不引入任何原生绘制依赖。
//
// Props:
//   - value        func() string  当前时间（"HH:MM" 或 "HH:MM:SS"）
//   - onChange     Handler        变更回传，用 BindValue 包装
//   - with-seconds bool           是否显示秒段（默认 false）
//   - hour12       bool           12 小时制（默认 24 小时制）
//   - width        string         单段触发器宽度（默认 "56"）
//   - tone         强调色
//   - placeholder  string         空值占位（默认 "--"）
//
// 回传的数据键与 BindValue 一致：ctx.Synthetic.Data["value"] = 新时间字符串。
import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
)

var timePickerSeq atomic.Uint64

type p_TimeSegment int

const (
	segHour p_TimeSegment = iota
	segMinute
	segSecond
)

// TimePicker 构造一个时间选择器实例。
 type TimePickerProps struct {
	 Value any
	 OnChange scene.Handler
	 WithSeconds any
	 Hour12 any
	  Width Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	  Placeholder Signal.Signal[string]  
}

 func TimePicker(props TimePickerProps) *scene.Instance {
	uid := "timepicker-" + strconv.FormatUint(timePickerSeq.Add(1), 10)

	value := stringFrom(props.Value)
	onChange := func() scene.Handler { return props.OnChange }
	withSeconds := boolFrom(props.WithSeconds, false)
	hour12 := boolFrom(props.Hour12, false)
	width := func() string { return props.Width() }
	tone := func() string { return props.Tone() }
	placeholder := func() string { return props.Placeholder() }

	w := width()
	if w == "" {
		w = "56"
	}
	ph := placeholder()
	if ph == "" {
		ph = "--"
	}

	// 当前打开的段（段号+1；0 表示全关）——用 signal 驱动 Branch 切换菜单内容。
	openSeg := Signal.New(0)

	// 解析当前值成时/分/秒（无效片段返回 -1，显示 placeholder）。
	parse := func() [3]int {
		var out [3]int
		out[0], out[1], out[2] = -1, -1, -1
		parts := strings.Split(strings.TrimSpace(value()), ":")
		for i, p := range parts {
			if i > 2 {
				break
			}
			if n, err := strconv.Atoi(p); err == nil {
				out[i] = n
			}
		}
		return out
	}

	// 回传新时间：保留原值的有效片段，仅覆盖被改的段。
	emit := func(ctx scene.EventContext, seg p_TimeSegment, n int) {
		cur := parse()
		cur[int(seg)] = n
		hh, mm, ss := cur[0], cur[1], cur[2]
		if hh < 0 {
			hh = 0
		}
		if mm < 0 {
			mm = 0
		}
		if ss < 0 {
			ss = 0
		}
		var s string
		if withSeconds() {
			s = fmt.Sprintf("%02d:%02d:%02d", hh, mm, ss)
		} else {
			s = fmt.Sprintf("%02d:%02d", hh, mm)
		}
		openSeg(0) // 选中后关闭浮层
		emitValue(onChange(), ctx, s)
	}

	// 段格式：12 小时制对小时取模并补 1..12。
	hourDisplay := func(h int) string {
		if h < 0 {
			return ph
		}
		if !hour12() {
			return fmt.Sprintf("%02d", h)
		}
		v := h % 12
		if v == 0 {
			v = 12
		}
		return fmt.Sprintf("%02d", v)
	}
	segText := func(seg p_TimeSegment) string {
		v := parse()[int(seg)]
		switch seg {
		case segHour:
			return hourDisplay(v)
		case segMinute:
			if v < 0 {
				return ph
			}
			return fmt.Sprintf("%02d", v)
		default:
			if v < 0 {
				return ph
			}
			return fmt.Sprintf("%02d", v)
		}
	}

	// 三段触发器。每段点击切换 openSeg；每段占一个独立 OpComp 插槽（一个 slot
	// 只能挂一个组件实例，共用会互相覆盖）。
	segments := []p_TimeSegment{segHour, segMinute}
	if withSeconds() {
		segments = append(segments, segSecond)
	}
	segNodes := make([]func() any, 0, len(segments))
	accent := toneColor(tone())
	for _, seg := range segments {
		s := seg
		segNodes = append(segNodes, func() any {
			return timeSegmentTrigger(s, func() string { return segText(s) }, w, accent, openSeg, timeSegmentAnchorID(uid, s))
		})
	}

	// 容器：Row + 动态选项菜单（浮层）。菜单用 Branch 按 openSeg 切换内容。
	// 插槽布局：每段一个 OpComp（slot 0..len-1），菜单 Branch 占最后一个。
	menuSlot := len(segments)
	nSlots := menuSlot + 1
	ops := []scene.Op{
		el("div"),
		attr("gx-role", "timepicker"),
		attr("gx-timepicker-id", uid),
		attr("flex-direction", "row"), attr("align-items", "center"), attr("gap", "6"),
	}
	for i := range segments {
		ops = append(ops,
			scene.Op{Code: scene.OpElem, Arg: "div"},
			scene.Op{Code: scene.OpComp, Arg: "TimeSegment", Slot: i},
			scene.Op{Code: scene.OpClose},
		)
		// 段间冒号分隔符（静态节点，不占 getter 插槽）。
		if i < len(segments)-1 {
			ops = append(ops,
				el("span"), attr("color", ThemeMuted),
				attr("font-size", FontBody),
				scene.Op{Code: scene.OpChildText, Arg: ":"}, closeEl(),
			)
		}
	}
	ops = append(ops, scene.Op{Code: scene.OpBranch, Slot: menuSlot})
	ops = append(ops, closeEl())

	// 菜单 Branch 必须是稳定对象（getter 每次返回同一指针），否则 signal 变化时
	// SetPart 会把新 Branch 当新值处理，无法驱动 selector 刷新。
	menu := timePickerMenu(openSeg, uid, emit, hour12(), withSeconds(), tone(), w)
	getters := make([]func() any, 0, nSlots)
	getters = append(getters, segNodes...)
	getters = append(getters, func() any { return menu })

	// 与 Select/Popover 一致：不在此处接线，由 App.Render 或测试显式 BindReactive，
	// 避免 app 场景重复订阅。
	return scene.Render(scene.Template{Ops: ops, N: nSlots}, getters...)
}

// timeSegmentTrigger 一个段触发器：点击时把 openSeg 设为该段(+1)或关闭(0)。
// 视觉对齐 macOS NSDatePicker：输入底 + 细描边 + 常规字重数字 + 控件高度，
// 当前打开的段用强调色描边强调；不像按钮那样用粗重填充块和放大粗体。
func timeSegmentTrigger(seg p_TimeSegment, text func() string, width, tone string, openSeg Signal.Signal[int], anchorID string) *scene.Instance {
	isOpen := func() bool { return openSeg() == int(seg)+1 }
	textColor := tkText()
	onClick := func(scene.EventContext) {
		want := int(seg) + 1
		if openSeg() == want {
			openSeg(0)
		} else {
			openSeg(want)
		}
	}
	// 打开段描边强调色，其余常规细描边；统一用输入底（macOS 字段风格）。
	borderColor := func() string {
		if isOpen() {
			return tone
		}
		return ThemeBorder
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"time-segment",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"gx-anchor-id",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"gx-time-segment",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:6,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:8,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:9,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:10,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:11,},scene.Op{Code:scene.OpDynChild,Slot:12,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:13,},func() any{return anchorID},func() any{return fmt . Sprintf ( "%d" , seg )},func() any{return width},func() any{return ControlHeight},func() any{return HairlineWidth},func() any{return RadiusControl},func() any{return CornerStyleContinuous},func() any{return ThemeInputBg},func() any{return borderColor ( )},func() any{return onClick},func() any{return FontBody},func() any{return textColor ( )},func() any{return text ( )})
}

// timePickerMenu 根据 openSeg 生成选项浮层。selector = openSeg（0 关闭）。
// 菜单走标准浮层协议：gx-role=popover + gx-anchor 指向段触发器，展开时脱流不推动
// 布局；外层再包一层全屏 scrim（onClick 关闭），承接点外部关闭。
func timePickerMenu(openSeg Signal.Signal[int], uid string, emit func(scene.EventContext, p_TimeSegment, int), hour12, withSeconds bool, tone, width string) *scene.Branch {
	closeOnScrim := func(scene.EventContext) { openSeg(0) }
	// menuWithScrim 把选项菜单 + 全屏 scrim 包进一个 #frag 分支。
	menuWithScrim := func(menu *scene.Instance) *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			el("#frag"),
			el("div"), attr("gx-role", "scrim"), event("onClick", 0), closeEl(),
			dynChild(1),
			closeEl(),
		}, N: 2},
			func() any { return closeOnScrim },
			func() any { return menu },
		)
	}
	return scene.NewBranch(
		func() int { return openSeg() },
		// [0] 关闭
		func() *scene.Instance { return nil },
		// [1] 时
		func() *scene.Instance { return menuWithScrim(timeOptionsMenu(segHour, emit, hour12, withSeconds, tone, width, timeSegmentAnchorID(uid, segHour))) },
		// [2] 分
		func() *scene.Instance { return menuWithScrim(timeOptionsMenu(segMinute, emit, hour12, withSeconds, tone, width, timeSegmentAnchorID(uid, segMinute))) },
		// [3] 秒
		func() *scene.Instance { return menuWithScrim(timeOptionsMenu(segSecond, emit, hour12, withSeconds, tone, width, timeSegmentAnchorID(uid, segSecond))) },
	)
}

// timeSegmentAnchorID 返回某段触发器的锚点 id，供浮层 gx-anchor 反向引用。
func timeSegmentAnchorID(uid string, seg p_TimeSegment) string {
	return fmt.Sprintf("%s-seg-%d", uid, int(seg))
}

// timeOptionCols 每行选项数（固定列网格，浮层 absolute 下不依赖 flex-wrap）。
const timeOptionCols = 4

// timeOptionsMenu 某个段的数字选项浮层：popover 角色 + 锚点定位，点击 → emit。
// 显式按行分组为 4 列网格（而非 flex-wrap），规避 absolute 浮层下 wrap 子项
// 坐标累加的边界问题。
func timeOptionsMenu(seg p_TimeSegment, emit func(scene.EventContext, p_TimeSegment, int), hour12, withSeconds bool, tone, width, anchorID string) *scene.Instance {
	values := segmentValues(seg, hour12)
	rowCount := (len(values) + timeOptionCols - 1) / timeOptionCols
	rows := make([]int, rowCount)
	for i := range rows {
		rows[i] = i
	}
	return scene.Render(scene.Template{Ops: []scene.Op{
		el("div"),
		attr("gx-role", "popover"),
		attr("gx-anchor", anchorID),
		attr("gx-placement", "bottom-start"),
		attr("gx-offset", "6"),
		dynAttr("bg", 0),
		dynAttr("border-radius", 1), attr("corner-style", "continuous"),
		dynAttr("border", 2),
		dynAttr("border-width", 3),
		dynAttr("box-shadow", 4),
		attr("padding", "4"),
		attr("flex-direction", "column"),
		dynAttr("width", 5),
		scene.Op{Code: scene.OpFor, Slot: 6},
		closeEl(),
	}, N: 7},
		func() any { return ThemeMaterial }, func() any { return RadiusCard },
		func() any { return ThemeHairline }, func() any { return HairlineWidth },
		func() any { return ShadowFloat }, func() any { return menuWidth(width) },
		scene.ForGetterOfSignal[int](
			func() []int { return rows },
			func(r int) any { return r },
			func(r func() int) *scene.Instance { return timeOptionRow(seg, r(), values, emit, tone) },
		),
	)
}

// timeOptionRow 一行 4 个选项的普通 row 容器（相对定位，坐标累加稳定）。
func timeOptionRow(seg p_TimeSegment, row int, values []int, emit func(scene.EventContext, p_TimeSegment, int), tone string) *scene.Instance {
	rowOps := []scene.Op{el("div"), attr("gx-role", "row"), attr("flex-direction", "row")}
	for j := 0; j < timeOptionCols; j++ {
		rowOps = append(rowOps, dynChild(j))
	}
	rowOps = append(rowOps, closeEl())
	slots := make([]func() any, timeOptionCols)
	for j := 0; j < timeOptionCols; j++ {
		jj := j
		slots[j] = func() any {
			idx := row*timeOptionCols + jj
			if idx >= len(values) {
				return staticEmpty()
			}
			return timeOptionItem(seg, values[idx], emit, tone)
		}
	}
	return scene.Render(scene.Template{Ops: rowOps, N: timeOptionCols}, slots...)
}

// staticEmpty 空白占位单元（保持网格列对齐）。
func staticEmpty() *scene.Instance {
	return scene.Render(scene.Template{Ops: []scene.Op{
		el("div"), attr("width", "40"), attr("padding", "6"), closeEl(),
	}})
}

func menuWidth(segW string) string {
	f, err := strconv.Atoi(segW)
	if err != nil || f <= 0 {
		return "180"
	}
	return strconv.Itoa(f*3 + 12)
}

func timeOptionItem(seg p_TimeSegment, n int, emit func(scene.EventContext, p_TimeSegment, int), tone string) *scene.Instance {
	onClick := func(ctx scene.EventContext) { emit(ctx, seg, n) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"time-option",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"40",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:3,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:4,},scene.Op{Code:scene.OpDynChild,Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,},func() any{return RadiusSmall},func() any{return CornerStyleContinuous},func() any{return ThemeText},func() any{return FontBody},func() any{return onClick},func() any{return fmt . Sprintf ( "%02d" , n )})
}

// segmentValues 返回某段可选值。小时段 12 小时制为 1..12，否则 0..23；分/秒 0..59。
func segmentValues(seg p_TimeSegment, hour12 bool) []int {
	var out []int
	lo, hi := 0, 59
	if seg == segHour {
		if hour12 {
			lo, hi = 1, 12
		} else {
			lo, hi = 0, 23
		}
	}
	for i := lo; i <= hi; i++ {
		out = append(out, i)
	}
	return out
}
