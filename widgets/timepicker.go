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

type timeSegment int

const (
	segHour timeSegment = iota
	segMinute
	segSecond
)

// TimePicker 构造一个时间选择器实例。
func TimePicker(props scene.Props) *scene.Instance {
	uid := "timepicker-" + strconv.FormatUint(timePickerSeq.Add(1), 10)

	value := stringGet(props, "value")
	onChange := scene.Get[scene.Handler](props, "onChange")
	withSeconds := boolGet(props, "with-seconds", false)
	hour12 := boolGet(props, "hour12", false)
	width := scene.Get[string](props, "width")
	tone := scene.Get[string](props, "tone")
	placeholder := scene.Get[string](props, "placeholder")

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
	emit := func(ctx scene.EventContext, seg timeSegment, n int) {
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
func timeSegmentTrigger(seg timeSegment, text func() string, width, tone string, openSeg Signal.Signal[int], anchorID string) *scene.Instance {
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
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"time-segment",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:anchorID,Key:"gx-anchor-id",},scene.Op{Code:scene.OpDynAttr,Key:"gx-time-segment",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"continuous",Key:"corner-style",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:6,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:7,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:9,},scene.Op{Code:scene.OpDynChild,Slot:10,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:11,}, func() any{ return fmt.Sprintf("%d", seg) }, func() any{ return width }, func() any{ return ControlHeight }, func() any{ return HairlineWidth }, func() any{ return RadiusControl }, func() any{ return ThemeInputBg }, func() any{ return borderColor() }, func() any{ return onClick }, func() any{ return FontBody }, func() any{ return textColor() }, func() any{ return text() })
}

// timePickerMenu 根据 openSeg 生成选项浮层。selector = openSeg（0 关闭）。
//
// 每个打开的分支都包一层全屏 scrim（gx-role=scrim, onClick→关闭），与 Select/Popover
// 的「点外部关闭」契约一致。旧实现只挂 gx-role=popover 菜单而无 scrim，点菜单外
// 任何地方都不关闭（用户反馈「下拉框弹出后点其他地方没消失」）。scrim 与菜单同挂
// 在 #frag 下：scrim 承接全画布点击，菜单项因面积小、浮层优先级高而优先命中，
// 选中仍走 emit 回传（与 SelectOption 同构）。
func timePickerMenu(openSeg Signal.Signal[int], uid string, emit func(scene.EventContext, timeSegment, int), hour12, withSeconds bool, tone, width string) *scene.Branch {
	closeOnScrim := func(scene.EventContext) { openSeg(0) }
	// menuWithScrim 把选项菜单 + 全屏 scrim 包进一个 #frag 分支。
	menuWithScrim := func(menu *scene.Instance) *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			scene.Op{Code: scene.OpElem, Arg: "#frag"},
			scene.Op{Code: scene.OpElem, Arg: "div"},
			scene.Op{Code: scene.OpAttr, Arg: "scrim", Key: "gx-role"},
			scene.Op{Code: scene.OpEvent, Key: "onClick", Slot: 0},
			scene.Op{Code: scene.OpClose},
			scene.Op{Code: scene.OpDynChild, Slot: 1},
			scene.Op{Code: scene.OpClose},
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
func timeSegmentAnchorID(uid string, seg timeSegment) string {
	return fmt.Sprintf("%s-seg-%d", uid, int(seg))
}

// timeOptionsMenu 某个段的数字选项网格：用 For 列出该段全部取值，点击 → emit。
const timeOptionCols = 4 // 每行选项数（固定列网格，浮层 absolute 下不依赖 flex-wrap）

func timeOptionsMenu(seg timeSegment, emit func(scene.EventContext, timeSegment, int), hour12, withSeconds bool, tone, width, anchorID string) *scene.Instance {
	values := segmentValues(seg, hour12)
	// 显式按行分组：每 timeOptionCols 个一行。浮层用 absolute 定位，后端对
	// absolute + flex-wrap 的平铺子项坐标累加存在边界问题；改成普通 row 容器
	// 的确定性网格，规避 wrap，同时保持 4 列整齐布局。
	rowCount := (len(values) + timeOptionCols - 1) / timeOptionCols
	rows := make([]int, rowCount)
	for i := range rows { rows[i] = i }
	// 菜单根：popover 浮层 + column，width 固定。
	return scene.Render(scene.Template{Ops:[]scene.Op{
		scene.Op{Code:scene.OpElem,Arg:"div"},
		scene.Op{Code:scene.OpAttr,Arg:"popover",Key:"gx-role"},
		scene.Op{Code:scene.OpAttr,Arg:anchorID,Key:"gx-anchor"},
		scene.Op{Code:scene.OpAttr,Arg:"bottom-start",Key:"gx-placement"},
		scene.Op{Code:scene.OpAttr,Arg:"6",Key:"gx-offset"},
		scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0},
		scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:1},scene.Op{Code:scene.OpAttr,Arg:"continuous",Key:"corner-style",},
		scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:2},
		scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:3},
		scene.Op{Code:scene.OpDynAttr,Key:"box-shadow",Slot:4},
		scene.Op{Code:scene.OpAttr,Arg:"4",Key:"padding"},
		scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction"},
		scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:5},
		scene.Op{Code:scene.OpFor,Slot:6},
		scene.Op{Code:scene.OpClose},
	},N:7},
		func() any{ return ThemeMaterial }, func() any{ return RadiusCard },
		func() any{ return ThemeHairline }, func() any{ return HairlineWidth },
		func() any{ return ShadowFloat }, func() any{ return menuWidth(width) },
		scene.ForGetterOfSignal[int](
			func() []int { return rows },
			func(r int) any { return r },
			func(r func() int) *scene.Instance { return timeOptionRow(seg, r(), values, emit, tone) },
		),
	)
}

// timeOptionRow 一行 4 个选项的普通 row 容器（相对定位，坐标累加稳定）。
func timeOptionRow(seg timeSegment, row int, values []int, emit func(scene.EventContext, timeSegment, int), tone string) *scene.Instance {
	rowOps := []scene.Op{
		scene.Op{Code:scene.OpElem,Arg:"div"},
		scene.Op{Code:scene.OpAttr,Arg:"row",Key:"gx-role"},
		scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction"},
	}
	for j := 0; j < timeOptionCols; j++ { rowOps = append(rowOps, scene.Op{Code:scene.OpDynChild,Slot:j}) }
	rowOps = append(rowOps, scene.Op{Code:scene.OpClose})
	slots := make([]func() any, timeOptionCols)
	for j := 0; j < timeOptionCols; j++ {
		jj := j
		slots[j] = func() any {
			idx := row*timeOptionCols + jj
			if idx >= len(values) { return staticEmpty() }
			return timeOptionItem(seg, values[idx], emit, tone)
		}
	}
	return scene.Render(scene.Template{Ops:rowOps, N:timeOptionCols}, slots...)
}

// staticEmpty 空白占位单元（保持网格列对齐）。
func staticEmpty() *scene.Instance {
	return scene.Render(scene.Template{Ops:[]scene.Op{
		scene.Op{Code:scene.OpElem,Arg:"div"},
		scene.Op{Code:scene.OpAttr,Arg:"40",Key:"width"},
		scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding"},
		scene.Op{Code:scene.OpClose},
	}})
}

func menuWidth(segW string) string {
	f, err := strconv.Atoi(segW)
	if err != nil || f <= 0 {
		return "180"
	}
	return strconv.Itoa(f*3 + 12)
}

func timeOptionItem(seg timeSegment, n int, emit func(scene.EventContext, timeSegment, int), tone string) *scene.Instance {
	onClick := func(ctx scene.EventContext) { emit(ctx, seg, n) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"time-option",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"40",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"continuous",Key:"corner-style",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:2,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:3,},scene.Op{Code:scene.OpDynChild,Slot:4,},scene.Op{Code:scene.OpClose,},},N:5,}, func() any{ return RadiusSmall }, func() any{ return ThemeText }, func() any{ return FontBody }, func() any{ return onClick }, func() any{ return fmt.Sprintf("%02d", n) })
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
