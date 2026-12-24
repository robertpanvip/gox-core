package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	"fmt"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 表单交互组件：Checkbox / Switch / RadioGroup / Slider。
//
// 交互约定与 Input 一致——组件只负责"点击时把新值通过 onChange handler 回传"，
// 业务用 Bind* 包装自己的 setter 接收新值并写回 signal。这样组件保持无状态，
// 信号所有权始终在业务侧，与响应式系统天然契合。
//
//	sig checked = false
//	<Checkbox checked={() => checked} onChange={widgets.BindBool((v) => { checked = v })}
//	          label="我已阅读"/>

const (
	dataChecked = "checked"
	dataValue   = "value"
)

// ---------- 事件绑定辅助（与 BindInput 对称）----------

// BindBool 把 func(bool) 包装成 Checkbox / Switch 的 onChange Handler。
 func BindBool(fn func(bool)) scene.Handler {
	return scene.Handler(func(ctx scene.EventContext) {
		v := false
		if ctx.Synthetic != nil {
			if b, ok := ctx.Synthetic.Data[dataChecked].(bool); ok {
				v = b
			}
		}
		fn(v)
	})
}

// BindValue 把 func(string) 包装成 RadioGroup / Select / Segmented 的 onChange Handler。
 func BindValue(fn func(string)) scene.Handler {
	return scene.Handler(func(ctx scene.EventContext) {
		v := ""
		if ctx.Synthetic != nil {
			if s, ok := ctx.Synthetic.Data[dataValue].(string); ok {
				v = s
			}
		}
		fn(v)
	})
}

// BindNumber 把 func(float64) 包装成 Slider 的 onChange Handler。
 func BindNumber(fn func(float64)) scene.Handler {
	return scene.Handler(func(ctx scene.EventContext) {
		var v float64
		if ctx.Synthetic != nil {
			if f, ok := toFloat(ctx.Synthetic.Data[dataValue]); ok {
				v = f
			}
		}
		fn(v)
	})
}

// withData 在事件上下文里附加数据键，保留原始事件信息（Raw/Synthetic）不丢。
func withData(ctx scene.EventContext, key string, val any) scene.EventContext {
	if ctx.Synthetic == nil {
		ctx.Synthetic = &scene.SyntheticEvent{Data: map[string]any{}}
	}
	if ctx.Synthetic.Data == nil {
		ctx.Synthetic.Data = map[string]any{}
	}
	ctx.Synthetic.Data[key] = val
	return ctx
}

func emitChecked(h scene.Handler, ctx scene.EventContext, v bool) {
	if h != nil {
		h(withData(ctx, dataChecked, v))
	}
}

func emitValue(h scene.Handler, ctx scene.EventContext, v string) {
	if h != nil {
		h(withData(ctx, dataValue, v))
	}
}

func emitNumber(h scene.Handler, ctx scene.EventContext, v float64) {
	if h != nil {
		h(withData(ctx, dataValue, v))
	}
}

// ---------- Checkbox ----------

// Checkbox 复选框。props:
//
//	checked  func() bool      当前是否选中（通常传 signal getter）
//	onChange Handler          变更回传，用 BindBool 包装
//	label    string           右侧文字（可选）
//	tone     强调色（默认 primary）
//	size     方框边长（默认 18）
 type CheckboxProps struct {
	  Checked Signal.Signal[bool]  
	  Label Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	 OnChange scene.Handler
	 Size any
}

 func Checkbox(props CheckboxProps) *scene.Instance {
	checked := func() bool { return props.Checked() }
	label := func() string { return props.Label() }
	tone := func() string { return props.Tone() }
	onChange := func() scene.Handler { return props.OnChange }
	box := fmtNum(numberFrom(props.Size, 16)())

	toneOf := tkTone(tone())
	inputOf := tkInput()
	mutedOf := tkMuted()
	onAccentOf := tkOnAccent()
	textOf := tkText()

	// 派生 getter：事件处理器与动态属性在 JSX 里以函数原值/插值表达。
	onClick := func(ctx scene.EventContext) { emitChecked(onChange(), ctx, !checked()) }
	boxBg := func() string {
		if checked() {
			return toneOf()
		}
		return inputOf()
	}
	boxBorder := func() string {
		if checked() {
			return toneOf()
		}
		return mutedOf()
	}
	markOpacity := func() string {
		if checked() {
			return "1"
		}
		return "0"
	}

	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"checkbox",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:0,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"border-radius",},scene.Op{Code:scene.OpAttr,Arg:"1.5",Key:"border-width",},scene.Op{Code:scene.OpAttr,Arg:"relative",Key:"position",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"bg 160ms ease, border 160ms ease",Key:"transition",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"14",Key:"font-size",},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:6,},scene.Op{Code:scene.OpAttr,Arg:"opacity 140ms ease",Key:"transition",},scene.Op{Code:scene.OpChildText,Arg:"✓",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:8,},scene.Op{Code:scene.OpDynChild,Slot:9,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:10,},func() any{return onClick},func() any{return box},func() any{return box},func() any{return boxBg ( )},func() any{return boxBorder ( )},func() any{return onAccentOf ( )},func() any{return markOpacity ( )},func() any{return FontBody},func() any{return textOf ( )},func() any{return label ( )})
}

// ---------- Switch ----------

// Switch 开关。props: checked, onChange(BindBool), label, tone, width(轨道宽,默认44)。
 type SwitchProps struct {
	  Checked Signal.Signal[bool]  
	  Label Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	 OnChange scene.Handler
	 Width any
}

 func Switch(props SwitchProps) *scene.Instance {
	checked := func() bool { return props.Checked() }
	label := func() string { return props.Label() }
	tone := func() string { return props.Tone() }
	onChange := func() scene.Handler { return props.OnChange }
	trackW := numberFrom(props.Width, 38)()

	// macOS switch：轨道 38×22、滑块 18、内边距 2（绿/强调色=开）。
	const trackH, thumb = 22.0, 18.0
	pad := (trackH - thumb) / 2
	travel := trackW - thumb - 2*pad

	toneOf := tkTone(tone())
	borderOf := tkBorder()
	textOf := tkText()
	// 滑块在明暗主题下都保持白色（macOS thumb 恒为白）。
	thumbColor := "#ffffff"

	onClick := func(ctx scene.EventContext) { emitChecked(onChange(), ctx, !checked()) }
	trackBg := func() string {
		if checked() {
			return toneOf()
		}
		return borderOf()
	}
	thumbLeft := func() string {
		left := pad
		if checked() {
			left = pad + travel
		}
		return fmtNum(left)
	}

	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"switch",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"10",Key:"gap",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:0,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"relative",Key:"position",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:4,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"absolute",Key:"position",},scene.Op{Code:scene.OpDynAttr,Key:"top",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:9,},scene.Op{Code:scene.OpAttr,Arg:"0 1px 3px 0 rgba(0,0,0,0.3)",Key:"box-shadow",},scene.Op{Code:scene.OpAttr,Arg:"left 160ms ease",Key:"transition",},scene.Op{Code:scene.OpDynAttr,Key:"left",Slot:10,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:11,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:12,},scene.Op{Code:scene.OpDynChild,Slot:13,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:14,},func() any{return onClick},func() any{return fmtNum ( trackW )},func() any{return fmtNum ( trackH )},func() any{return fmtNum ( trackH / 2 )},func() any{return trackBg ( )},func() any{return fmtNum ( pad )},func() any{return fmtNum ( thumb )},func() any{return fmtNum ( thumb )},func() any{return fmtNum ( thumb / 2 )},func() any{return thumbColor},func() any{return thumbLeft ( )},func() any{return FontBody},func() any{return textOf ( )},func() any{return label ( )})
}

// ---------- RadioGroup ----------

// RadioGroup 单选组。props:
//
//	value      func() string   当前选中值
//	options    []Option 等     候选项（见 optionsFrom 支持的形态）
//	onChange   Handler         变更回传，用 BindValue 包装
//	direction  "row"/"column"  排列方向（默认 column）
//	tone       强调色
//	gap        间距（默认 10）
 type RadioGroupProps struct {
	  Value Signal.Signal[string]  
	 Options any
	 OnChange scene.Handler
	  Direction Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	  Gap Signal.Signal[string]  
}

 func RadioGroup(props RadioGroupProps) *scene.Instance {
	value := func() string { return props.Value() }
	options := optionsFrom(props.Options)
	onChange := func() scene.Handler { return props.OnChange }
	direction := func() string { return props.Direction() }
	tone := func() string { return props.Tone() }
	gap := func() string { return props.Gap() }

	dir := direction()
	if dir == "" {
		dir = "column"
	}
	g := gap()
	if g == "" {
		g = "10"
	}

	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"radiogroup",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"flex-direction",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"gap",Slot:1,},scene.Op{Code:scene.OpFor,Slot:2,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return dir},func() any{return g},scene.ForGetterOfSignal[Option](func() []Option {return options ( )},func(o Option) any {return o . Value},func(o func() Option) *scene.Instance {return radioItem(o(),value,tone(),onChange())}))
}

func radioItem(o Option, value func() string, tone string, onChange scene.Handler) *scene.Instance {
	selected := func() bool { return value() == o.Value }
	toneOf := tkTone(tone)
	mutedOf := tkMuted()
	inputOf := tkInput()
	textOf := tkText()
	faintOf := tkFaint()

	disabled := o.Disabled
	onClick := func(ctx scene.EventContext) {
		if disabled {
			return
		}
		emitValue(onChange, ctx, o.Value)
	}
	ringBorder := func() string {
		if selected() {
			return toneOf()
		}
		return mutedOf()
	}
	dotBg := func() string {
		if selected() {
			return toneOf()
		}
		return inputOf()
	}
	labelColor := func() string {
		if disabled {
			return faintOf()
		}
		return textOf()
	}

	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"radio",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:0,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"border-radius",},scene.Op{Code:scene.OpAttr,Arg:"1.5",Key:"border-width",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"border 160ms ease",Key:"transition",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"border-radius",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"bg 160ms ease",Key:"transition",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:4,},scene.Op{Code:scene.OpDynChild,Slot:5,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:6,},func() any{return onClick},func() any{return ringBorder ( )},func() any{return dotBg ( )},func() any{return FontBody},func() any{return labelColor ( )},func() any{return optionLabel ( o )})
}

// ---------- Slider ----------

// Slider 滑块。props:
//
//	value    func() float64   当前值
//	min,max  number           范围（默认 0..100）
//	step     number           步长（默认 1）
//	onChange Handler          变更回传，用 BindNumber 包装
//	width    number           轨道宽（默认 260）
//	tone     强调色
//	label    string           顶部标题（可选，显示当前值）
//
// 交互用"分段命中条"：轨道上覆盖若干等宽透明区段，点击某段即把值落到该段，
// 不依赖点击坐标换算，跨后端稳定。视觉层由填充条 + 滑块给出。
 type SliderProps struct {
	  Value Signal.Signal[float64]  
	 OnChange scene.Handler
	  Tone Signal.Signal[string]  
	  Label Signal.Signal[string]  
	 Min any
	 Max any
	 Step any
	 Width any
}

 func Slider(props SliderProps) *scene.Instance {
	value := func() float64 { return props.Value() }
	onChange := func() scene.Handler { return props.OnChange }
	tone := func() string { return props.Tone() }
	label := func() string { return props.Label() }
	min := numberFrom(props.Min, 0)
	max := numberFrom(props.Max, 100)
	step := numberFrom(props.Step, 1)()
	width := numberFrom(props.Width, 260)()

	lo, hi := min(), max()
	if hi <= lo {
		hi = lo + 1
	}
	if step <= 0 {
		step = 1
	}
	segments := int((hi-lo)/step + 0.5)
	if segments < 1 {
		segments = 1
	}
	if segments > 50 {
		segments = 50
	}
	segW := width / float64(segments)
	thumb := 14.0
	trackH := 5.0 // macOS slider 轨道更细

	toneOf := tkTone(tone())
	mutedOf := tkMuted()
	trackOf := tkInput()
	// 滑块恒白（macOS thumb）
	thumbColor := "#ffffff"

	pct := func() float64 { return clamp((value()-lo)/(hi-lo), 0, 1) }
	curValue := func() float64 {
		v := lo + pct()*(hi-lo)
		return lo + float64(int((v-lo)/step+0.5))*step
	}

	segIdx := make([]int, segments)
	for i := range segIdx {
		segIdx[i] = i
	}
	valueText := func() string { return fmt.Sprintf("%s  %s", label(), fmtNum(curValue())) }

	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"slider",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpBranch,Slot:1,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"relative",Key:"position",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:3,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"absolute",Key:"position",},scene.Op{Code:scene.OpDynAttr,Key:"top",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:8,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"absolute",Key:"position",},scene.Op{Code:scene.OpDynAttr,Key:"top",Slot:9,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:10,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:11,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:12,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:13,},scene.Op{Code:scene.OpAttr,Arg:"width 120ms linear",Key:"transition",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"absolute",Key:"position",},scene.Op{Code:scene.OpDynAttr,Key:"top",Slot:14,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:15,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:16,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:17,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:18,},scene.Op{Code:scene.OpAttr,Arg:"0 1px 3px 0 rgba(0,0,0,0.35)",Key:"box-shadow",},scene.Op{Code:scene.OpAttr,Arg:"left 120ms linear",Key:"transition",},scene.Op{Code:scene.OpDynAttr,Key:"left",Slot:19,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpFor,Slot:20,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:21,},func() any{return fmtNum ( width )},scene.BranchGetter(func() int{ if label ( ) != "" {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return FontCallout},func() any{return mutedOf ( )},func() any{return valueText ( )})}),func() any{return fmtNum ( width )},func() any{return fmtNum ( trackH + 16 )},func() any{return fmtNum ( 8 )},func() any{return fmtNum ( width )},func() any{return fmtNum ( trackH )},func() any{return fmtNum ( trackH / 2 )},func() any{return trackOf ( )},func() any{return fmtNum ( 8 )},func() any{return fmtNum ( trackH )},func() any{return fmtNum ( trackH / 2 )},func() any{return toneOf ( )},func() any{return fmtNum ( pct ( ) * width )},func() any{return fmtNum ( 3 )},func() any{return fmtNum ( thumb )},func() any{return fmtNum ( thumb )},func() any{return fmtNum ( thumb / 2 )},func() any{return thumbColor},func() any{return fmtNum ( pct ( ) * ( width - thumb ) )},scene.ForGetterOfSignalTyped[int,int](func() []int {return segIdx},func(i int) int {return i},func(i func() int) *scene.Instance {return sliderHitSegment(i(),segW,trackH,clamp(lo+float64(i())*step,lo,hi),onChange())}))
}

func sliderHitSegment(i int, segW, trackH, target float64, onChange scene.Handler) *scene.Instance {
	left := float64(i) * segW
	onClick := func(ctx scene.EventContext) { emitNumber(onChange, ctx, target) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"slider-hit",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"absolute",Key:"position",},scene.Op{Code:scene.OpAttr,Arg:"0",Key:"top",},scene.Op{Code:scene.OpDynAttr,Key:"left",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"0",Key:"opacity",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:3,},scene.Op{Code:scene.OpClose,},},N:4,},func() any{return fmtNum ( left )},func() any{return fmtNum ( segW )},func() any{return fmtNum ( trackH + 16 )},func() any{return onClick})
}
