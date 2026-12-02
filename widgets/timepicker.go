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

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
)

var timePickerSeq atomic.Uint64

type timeSegment int

const (
	segHour timeSegment = iota
	segMinute
	segSecond
)

// TimePicker 构造一个时间选择器实例。
func TimePicker(props gxscene.Props) *gxscene.Instance {
	uid := "timepicker-" + strconv.FormatUint(timePickerSeq.Add(1), 10)

	value := stringGet(props, "value")
	onChange := gxscene.Get[gxscene.Handler](props, "onChange")
	withSeconds := boolGet(props, "with-seconds", false)
	hour12 := boolGet(props, "hour12", false)
	width := gxscene.Get[string](props, "width")
	tone := gxscene.Get[string](props, "tone")
	placeholder := gxscene.Get[string](props, "placeholder")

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
	emit := func(ctx gxscene.EventContext, seg timeSegment, n int) {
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
	segText := func(seg timeSegment) string {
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
	segments := []timeSegment{segHour, segMinute}
	if withSeconds() {
		segments = append(segments, segSecond)
	}
	segNodes := make([]func() any, 0, len(segments))
	accent := toneColor(tone())
	for _, seg := range segments {
		s := seg
		segNodes = append(segNodes, func() any {
			return timeSegmentTrigger(s, func() string { return segText(s) }, w, accent, openSeg, uid)
		})
	}

	// 容器：Row + 动态选项菜单（浮层）。菜单用 Branch 按 openSeg 切换内容。
	// 插槽布局：每段一个 OpComp（slot 0..len-1），菜单 Branch 占最后一个。
	menuSlot := len(segments)
	nSlots := menuSlot + 1
	ops := []gxscene.Op{
		el("div"),
		attr("gx-role", "timepicker"),
		attr("gx-timepicker-id", uid),
		attr("flex-direction", "row"), attr("align-items", "center"), attr("gap", "6"),
	}
	for i := range segments {
		ops = append(ops,
			gxscene.Op{Code: gxscene.OpElem, Arg: "div"},
			gxscene.Op{Code: gxscene.OpComp, Arg: "TimeSegment", Slot: i},
			gxscene.Op{Code: gxscene.OpClose},
		)
		// 段间冒号分隔符（静态节点，不占 getter 插槽）。
		if i < len(segments)-1 {
			ops = append(ops,
				el("span"), attr("color", ThemeMuted),
				attr("font-size", FontBody),
				gxscene.Op{Code: gxscene.OpChildText, Arg: ":"}, closeEl(),
			)
		}
	}
	ops = append(ops, gxscene.Op{Code: gxscene.OpBranch, Slot: menuSlot})
	ops = append(ops, closeEl())

	// 菜单 Branch 必须是稳定对象（getter 每次返回同一指针），否则 signal 变化时
	// SetPart 会把新 Branch 当新值处理，无法驱动 selector 刷新。
	menu := timePickerMenu(openSeg, onChange, emit, hour12(), withSeconds(), tone(), w)
	getters := make([]func() any, 0, nSlots)
	getters = append(getters, segNodes...)
	getters = append(getters, func() any { return menu })

	// 与 Select/Popover 一致：不在此处接线，由 App.Render 或测试显式 BindReactive，
	// 避免 app 场景重复订阅。
	return gxscene.Render(gxscene.Template{Ops: ops, N: nSlots}, getters...)
}

// timeSegmentTrigger 一个段触发器：点击时把 openSeg 设为该段(+1)或关闭(0)。
// 视觉对齐 macOS NSDatePicker：输入底 + 细描边 + 常规字重数字 + 控件高度，
// 当前打开的段用强调色描边强调；不像按钮那样用粗重填充块和放大粗体。
func timeSegmentTrigger(seg timeSegment, text func() string, width, tone string, openSeg Signal.Signal[int], uid string) *gxscene.Instance {
	isOpen := func() bool { return openSeg() == int(seg)+1 }
	textColor := tkText()
	onClick := func(gxscene.EventContext) {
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
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"time-segment",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-time-segment",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"width",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:4,},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:6,},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:7,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:8,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:9,},gxscene.Op{Code:gxscene.OpDynChild,Slot:10,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:11,}, func() any{ return fmt.Sprintf("%d", seg) }, func() any{ return width }, func() any{ return ControlHeight }, func() any{ return HairlineWidth }, func() any{ return RadiusControl }, func() any{ return ThemeInputBg }, func() any{ return borderColor() }, func() any{ return onClick }, func() any{ return FontBody }, func() any{ return textColor() }, func() any{ return text() })
}

// timePickerMenu 根据 openSeg 生成选项浮层。selector = openSeg（0 关闭）。
func timePickerMenu(openSeg Signal.Signal[int], onChange func() gxscene.Handler, emit func(gxscene.EventContext, timeSegment, int), hour12, withSeconds bool, tone, width string) *gxscene.Branch {
	return gxscene.NewBranch(
		func() int { return openSeg() },
		// [0] 关闭
		func() *gxscene.Instance { return nil },
		// [1] 时
		func() *gxscene.Instance { return timeOptionsMenu(segHour, emit, hour12, withSeconds, tone, width) },
		// [2] 分
		func() *gxscene.Instance { return timeOptionsMenu(segMinute, emit, hour12, withSeconds, tone, width) },
		// [3] 秒
		func() *gxscene.Instance { return timeOptionsMenu(segSecond, emit, hour12, withSeconds, tone, width) },
	)
}

// timeOptionsMenu 某个段的数字选项网格：用 For 列出该段全部取值，点击 → emit。
func timeOptionsMenu(seg timeSegment, emit func(gxscene.EventContext, timeSegment, int), hour12, withSeconds bool, tone, width string) *gxscene.Instance {
	values := segmentValues(seg, hour12)
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"timepicker-menu",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"bottom-start",Key:"gx-placement",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"box-shadow",Slot:4,},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"padding",},gxscene.Op{Code:gxscene.OpAttr,Arg:"wrap",Key:"flex-wrap",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"width",Slot:5,},gxscene.Op{Code:gxscene.OpFor,Slot:6,},gxscene.Op{Code:gxscene.OpClose,},},N:7,}, func() any{ return ThemeMaterial }, func() any{ return RadiusCard }, func() any{ return ThemeHairline }, func() any{ return HairlineWidth }, func() any{ return ShadowFloat }, func() any{ return menuWidth(width) }, gxscene.ForGetterOfSignal[int](func() []int { return values },func(n int) any { return n },func(n func() int) *gxscene.Instance { return timeOptionItem(seg, n(), emit, tone) }))
}

func menuWidth(segW string) string {
	f, err := strconv.Atoi(segW)
	if err != nil || f <= 0 {
		return "180"
	}
	return strconv.Itoa(f*3 + 12)
}

func timeOptionItem(seg timeSegment, n int, emit func(gxscene.EventContext, timeSegment, int), tone string) *gxscene.Instance {
	onClick := func(ctx gxscene.EventContext) { emit(ctx, seg, n) }
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"time-option",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"40",Key:"width",},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"padding",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:2,},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:3,},gxscene.Op{Code:gxscene.OpDynChild,Slot:4,},gxscene.Op{Code:gxscene.OpClose,},},N:5,}, func() any{ return RadiusSmall }, func() any{ return ThemeText }, func() any{ return FontBody }, func() any{ return onClick }, func() any{ return fmt.Sprintf("%02d", n) })
}

// segmentValues 返回某段可选值。小时段 12 小时制为 1..12，否则 0..23；分/秒 0..59。
func segmentValues(seg timeSegment, hour12 bool) []int {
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
