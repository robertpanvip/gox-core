package scene

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeEventName(t *testing.T) {
	cases := map[string]Event{
		"onClick":       EvClick,
		"onMouseEnter":  "mouseEnter", // 保留内部驼峰
		"onMouseLeave":  EvMouseLeave, // 与标准常量直接相等
		"onKeyDown":     EvKeyDown,
		"onFoo":         "foo",
		"onCustomThing": "customThing",   // 自定义事件驼峰不丢
		"click":         "click",         // 已规范化
		"on":            "on",            // 太短，不去前缀
		"onclick":       "onclick",       // on 后小写，不去前缀（避免误伤）
		"CustomerEvent": "customerEvent", // 首字母小写，其余保留
	}
	for in, want := range cases {
		if got := NormalizeEventName(in); got != want {
			t.Errorf("NormalizeEventName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEventIsCaseInsensitive(t *testing.T) {
	// 驼峰 Type 与小写写法应互相匹配（兼容后端传入不同大小写）。
	if !Event("mouseEnter").Is(Event("mouseenter")) || !Event("mouseenter").Is("mouseEnter") {
		t.Fatal("Event.Is 应大小写不敏感")
	}
	if Event("click").Is("mouseEnter") {
		t.Fatal("不同事件名不应匹配")
	}
	// 精确比较仍成立
	if NormalizeEventName("onMouseEnter") != EvMouseEnter {
		t.Fatal("Type 应与标准常量驼峰值直接相等")
	}
}

func TestModifierHas(t *testing.T) {
	m := ModCtrl | ModShift
	if !m.Has(ModCtrl) || !m.Has(ModShift) || m.Has(ModAlt) {
		t.Fatalf("Modifier.Has 错误: %b", m)
	}
	if !(ModCtrl | ModAlt).Has(ModCtrl | ModAlt) {
		t.Fatal("组合判断应全部置位才为真")
	}
}

func TestNewSyntheticEvent(t *testing.T) {
	n := &Node{Kind: "button"}
	raw := "native-click"
	ev := NewSyntheticEvent("onClick", n, raw)
	if ev.Type != EvClick || ev.NativeName != "onClick" {
		t.Fatalf("Type/NativeName: %q / %q", ev.Type, ev.NativeName)
	}
	if ev.Target != n || ev.CurrentTarget != n || ev.Raw != raw {
		t.Fatal("Target/CurrentTarget/Raw 未正确填充")
	}
	if ev.IsPropagationStopped() || ev.IsDefaultPrevented() {
		t.Fatal("初始不应有停止/阻止标记")
	}
	ev.StopPropagation()
	ev.PreventDefault()
	if !ev.IsPropagationStopped() || !ev.IsDefaultPrevented() {
		t.Fatal("StopPropagation/PreventDefault 未生效")
	}
}

// 构造三层树：root(#root) > outer(div) > inner(button)，每层绑定同事件 handler。
// 返回实例与记录调用顺序的切片指针。
func buildBubbleTree(t *testing.T, order *[]string) *Instance {
	t.Helper()
	rec := func(name string) Handler {
		return Handler(func(ctx EventContext) {
			*order = append(*order, name)
			if ctx.Synthetic == nil {
				t.Error("冒泡派发应自动补 Synthetic")
			}
		})
	}
	tpl := Template{Ops: []Op{
		{Code: OpElem, Arg: "div"},
		{Code: OpElem, Arg: "button"},
		{Code: OpEvent, Key: "onClick", Slot: 0},
		{Code: OpClose},
		{Code: OpEvent, Key: "onClick", Slot: 1},
		{Code: OpClose},
	}, N: 2}
	return Render(tpl,
		func() any { return rec("inner") },
		func() any { return rec("outer") },
	)
}

func TestDispatchBubbleOrder(t *testing.T) {
	var order []string
	inst := buildBubbleTree(t, &order)
	inner := inst.Root().Children[0].Children[0]

	if !inner.DispatchBubble("onClick", EventContext{}) {
		t.Fatal("冒泡应触发 handler")
	}
	// inner(button) → outer(div)；#root 无 handler，跳过
	if !reflect.DeepEqual(order, []string{"inner", "outer"}) {
		t.Fatalf("冒泡顺序: %v", order)
	}
}

func TestDispatchBubbleStopPropagation(t *testing.T) {
	var order []string
	inst := Render(Template{Ops: []Op{
		{Code: OpElem, Arg: "div"},
		{Code: OpElem, Arg: "button"},
		{Code: OpEvent, Key: "onClick", Slot: 0},
		{Code: OpClose},
		{Code: OpEvent, Key: "onClick", Slot: 1},
		{Code: OpClose},
	}, N: 2},
		func() any {
			return Handler(func(ctx EventContext) {
				order = append(order, "inner")
				ctx.Synthetic.StopPropagation()
			})
		},
		func() any {
			return Handler(func(EventContext) { order = append(order, "outer") })
		},
	)
	inner := inst.Root().Children[0].Children[0]
	inner.DispatchBubble("onClick", EventContext{})
	if !reflect.DeepEqual(order, []string{"inner"}) {
		t.Fatalf("StopPropagation 后不应到 outer: %v", order)
	}
}

func TestDispatchCaptureOrder(t *testing.T) {
	var order []string
	inst := Render(Template{Ops: []Op{
		{Code: OpElem, Arg: "div"},
		{Code: OpElem, Arg: "button"},
		{Code: OpEvent, Key: "onClick", Slot: 0},
		{Code: OpClose},
		{Code: OpEvent, Key: "onClick", Slot: 1},
		{Code: OpClose},
	}, N: 2},
		func() any {
			return Handler(func(ctx EventContext) { order = append(order, "inner") })
		},
		func() any {
			return Handler(func(ctx EventContext) { order = append(order, "outer") })
		},
	)
	inner := inst.Root().Children[0].Children[0]
	inner.DispatchCapture("onClick", EventContext{})
	if !reflect.DeepEqual(order, []string{"outer", "inner"}) {
		t.Fatalf("捕获顺序: %v", order)
	}
}

// 合成事件不影响自定义事件透传：表外事件照常进 Handlers，且能冒泡。
func TestBubbleCustomEventStillTranspass(t *testing.T) {
	called := 0
	inst := Render(Template{Ops: []Op{
		{Code: OpElem, Arg: "div"},
		{Code: OpElem, Arg: "span"},
		{Code: OpEvent, Key: "onFoo", Slot: 0},
		{Code: OpClose},
		{Code: OpClose},
	}, N: 1}, func() any {
		return Handler(func(ctx EventContext) {
			called++
			if ctx.Synthetic.Type != "foo" {
				t.Errorf("自定义事件应规范化为 foo, got %q", ctx.Synthetic.Type)
			}
		})
	})
	span := inst.Root().Children[0].Children[0]
	if !span.DispatchBubble("onFoo", EventContext{}) || called != 1 {
		t.Fatalf("自定义事件冒泡: called=%d", called)
	}
}

// 后端已构造 Synthetic 时应原样沿用，不被 ensureSynthetic 覆盖。
func TestBubbleRespectsBackendSynthetic(t *testing.T) {
	gotX := 0.0
	inst := Render(Template{Ops: []Op{
		{Code: OpElem, Arg: "button"},
		{Code: OpEvent, Key: "onClick", Slot: 0},
		{Code: OpClose},
	}, N: 1}, func() any {
		return Handler(func(ctx EventContext) { gotX = ctx.Synthetic.X })
	})
	btn := inst.Root().Children[0]
	se := NewSyntheticEvent("onClick", btn, "native")
	se.X = 42.5
	se.Mods = ModCtrl
	btn.DispatchBubble("onClick", EventContext{Synthetic: se})
	if gotX != 42.5 {
		t.Fatalf("后端 Synthetic 被覆盖: X=%v", gotX)
	}
	if !se.Mods.Has(ModCtrl) {
		t.Fatal("后端填的 Mods 丢失")
	}
}

// TestDispatchBareFunctions 守护：onClick 传入的是函数原值（编译器不套包装），
// dispatchLocal 按实际签名分派——func() 无参调用、func(EventContext) 带 ctx 调用。
// 若有人把 Handler 改回具名类型、或派发只认单一签名，这些裸函数会静默失效。
func TestDispatchBareFunctions(t *testing.T) {
	t.Run("func()", func(t *testing.T) {
		called := 0
		inst := Render(Template{Ops: []Op{
			{Code: OpElem, Arg: "button"},
			{Code: OpEvent, Key: "onClick", Slot: 0},
			{Code: OpClose},
		}, N: 1}, func() any {
			return func() { called++ } // 裸无参函数，无 Handler(...) 包装
		})
		if !inst.Root().Children[0].Dispatch("onClick", EventContext{}) {
			t.Fatal("裸 func() 应被 Dispatch 认出")
		}
		if called != 1 {
			t.Fatalf("无参 handler 应被调用一次, got %d", called)
		}
	})
	t.Run("func(EventContext)", func(t *testing.T) {
		called := 0
		inst := Render(Template{Ops: []Op{
			{Code: OpElem, Arg: "button"},
			{Code: OpEvent, Key: "onClick", Slot: 0},
			{Code: OpClose},
		}, N: 1}, func() any {
			return func(ctx EventContext) { called++ } // 裸带 ctx 函数
		})
		if !inst.Root().Children[0].Dispatch("onClick", EventContext{}) {
			t.Fatal("裸 func(EventContext) 应被 Dispatch 认出")
		}
		if called != 1 {
			t.Fatalf("带 ctx handler 应被调用一次, got %d", called)
		}
	})
	t.Run("显式Handler仍兼容", func(t *testing.T) {
		called := 0
		inst := Render(Template{Ops: []Op{
			{Code: OpElem, Arg: "button"},
			{Code: OpEvent, Key: "onClick", Slot: 0},
			{Code: OpClose},
		}, N: 1}, func() any {
			return Handler(func(ctx EventContext) { called++ })
		})
		if !inst.Root().Children[0].Dispatch("onClick", EventContext{}) {
			t.Fatal("显式 Handler 写法应仍被 Dispatch 认出")
		}
		if called != 1 {
			t.Fatalf("Handler 应被调用一次, got %d", called)
		}
	})
}

func TestNewStandardEventConstants(t *testing.T) {
	// 新补的标准事件常量应规范化到预期值，且都在 StandardEvents 表里。
	cases := map[string]Event{
		"onSubmit": EvSubmit, "onScroll": EvScroll, "onResize": EvResize,
		"onKeyPress": EvKeyPress, "onTouchStart": EvTouchStart, "onTouchEnd": EvTouchEnd,
	}
	for name, want := range cases {
		if got := NormalizeEventName(name); got != want {
			t.Errorf("NormalizeEventName(%q)=%q want %q", name, got, want)
		}
		found := false
		for _, e := range StandardEvents {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Errorf("StandardEvents 缺少 %q", want)
		}
	}
}

func TestSyntheticEventDataHelpers(t *testing.T) {
	se := NewSyntheticEvent("onInput", nil, nil)
	if se.Value() != "" {
		t.Fatal("未设置 value 时应返回空串")
	}
	se.SetData(EventFieldValue, "hello")
	if se.Value() != "hello" {
		t.Fatalf("Value()=%q want hello", se.Value())
	}
	se.SetData(EventFieldScrollTop, 42.0)
	se.SetData(EventFieldScrollLeft, 7.0)
	if top, left := se.ScrollOffset(); top != 42.0 || left != 7.0 {
		t.Fatalf("ScrollOffset()=(%v,%v) want (42,7)", top, left)
	}
	se.SetData(EventFieldWidth, 800.0)
	se.SetData(EventFieldHeight, 600.0)
	if w, h := se.ViewSize(); w != 800.0 || h != 600.0 {
		t.Fatalf("ViewSize()=(%v,%v) want (800,600)", w, h)
	}
}

func TestDOMEventName(t *testing.T) {
	// 驼峰 GX 事件名须映射到浏览器真实的全小写 DOM 事件名。
	cases := map[Event]string{
		EvClick: "click", EvDblClick: "dblclick", EvAuxClick: "auxclick",
		EvContextMenu: "contextmenu", EvMouseEnter: "mouseenter", EvMouseLeave: "mouseleave",
		EvMouseMove: "mousemove", EvMouseOver: "mouseover", EvMouseOut: "mouseout",
		EvMouseDown: "mousedown", EvMouseUp: "mouseup", EvKeyDown: "keydown",
		EvKeyUp: "keyup", EvKeyPress: "keypress", EvWheel: "wheel", EvScroll: "scroll",
		EvBeforeInput: "beforeinput", EvFocusIn: "focusin", EvFocusOut: "focusout",
		EvTouchStart: "touchstart", EvTouchCancel: "touchcancel", EvPointerDown: "pointerdown",
		EvPointerEnter: "pointerenter", EvPointerCancel: "pointercancel",
	}
	for ev, want := range cases {
		if got := ev.DOMEventName(); got != want {
			t.Errorf("%q.DOMEventName()=%q want %q", ev, got, want)
		}
	}
	// 表外自定义事件原样透传。
	if got := Event("myCustom").DOMEventName(); got != "myCustom" {
		t.Errorf("自定义事件应原样透传, got %q", got)
	}
}

func TestNewStandardEventConstantsV2(t *testing.T) {
	cases := map[string]Event{
		"onDblClick": EvDblClick, "onContextMenu": EvContextMenu, "onWheel": EvWheel,
		"onFocusIn": EvFocusIn, "onFocusOut": EvFocusOut, "onBeforeInput": EvBeforeInput,
		"onReset": EvReset, "onTouchCancel": EvTouchCancel, "onPointerDown": EvPointerDown,
		"onPointerCancel": EvPointerCancel,
	}
	for name, want := range cases {
		if got := NormalizeEventName(name); got != want {
			t.Errorf("NormalizeEventName(%q)=%q want %q", name, got, want)
		}
		found := false
		for _, e := range StandardEvents {
			if e == want { found = true }
		}
		if !found { t.Errorf("StandardEvents 缺少 %q", want) }
	}
}

func TestSyntheticEventV2Fields(t *testing.T) {
	se := NewSyntheticEvent("onWheel", nil, nil)
	// 滚轮
	se.SetData(EventFieldDeltaX, 10.0)
	se.SetData(EventFieldDeltaY, -20.0)
	se.SetData(EventFieldDeltaMode, 1.0)
	if dx, dy, mode := se.WheelDelta(); dx != 10.0 || dy != -20.0 || mode != 1 {
		t.Fatalf("WheelDelta()=(%v,%v,%d) want (10,-20,1)", dx, dy, mode)
	}
	// 键盘
	se.SetData(EventFieldCode, "KeyA")
	se.SetData(EventFieldRepeat, true)
	if se.KeyCode() != "KeyA" || !se.IsRepeat() {
		t.Fatalf("KeyCode/IsRepeat 错误: %q %v", se.KeyCode(), se.IsRepeat())
	}
	// 鼠标
	se.SetData(EventFieldDetail, 2.0)
	se.SetData(EventFieldButtons, 3.0)
	if detail, buttons := se.MouseInfo(); detail != 2 || buttons != 3 {
		t.Fatalf("MouseInfo()=(%d,%d) want (2,3)", detail, buttons)
	}
	se.SetData(EventFieldRelatedTarget, "42")
	if se.RelatedTarget() != "42" { t.Fatalf("RelatedTarget=%q", se.RelatedTarget()) }
	// 指针
	se.SetData(EventFieldPointerID, 7.0)
	se.SetData(EventFieldPointerType, "pen")
	se.SetData(EventFieldPressure, 0.5)
	se.SetData(EventFieldIsPrimary, true)
	if id, typ, p, primary := se.PointerInfo(); id != 7 || typ != "pen" || p != 0.5 || !primary {
		t.Fatalf("PointerInfo()=(%d,%q,%v,%v)", id, typ, p, primary)
	}
	// 触摸
	touches := []TouchPoint{{ID: 1, X: 10, Y: 20, Force: 0.8, TargetID: "5"}}
	se.SetData(EventFieldTouches, touches)
	gotT, gotC := se.TouchPoints()
	if len(gotT) != 1 || gotT[0].Force != 0.8 || gotC != nil {
		t.Fatalf("TouchPoints()=(%v,%v)", gotT, gotC)
	}
	// 输入类型 / 选中态（新事件用同一 se，覆盖写入不冲突）
	se.SetData(EventFieldInputType, "insertText")
	se.SetData(EventFieldChecked, true)
	if se.InputType() != "insertText" || !se.IsChecked() {
		t.Fatalf("InputType/IsChecked 错误: %q %v", se.InputType(), se.IsChecked())
	}
}

// TestFullEventTable 验证全量事件表：每个标准事件都能被规范化识别、
// DOM 名全小写映射正确、事件名唯一且数量达标。
func TestFullEventTable(t *testing.T) {
	if len(StandardEvents) < 90 {
		t.Fatalf("StandardEvents 只有 %d 个，期望全量 ≥90", len(StandardEvents))
	}
	seen := make(map[Event]bool, len(StandardEvents))
	for _, e := range StandardEvents {
		if seen[e] {
			t.Errorf("StandardEvents 含重复事件 %q", e)
		}
		seen[e] = true
		// 规范化后应还原为自身（onXxx → xxx）
		norm := NormalizeEventName("on" + strings.ToUpper(string(e)[:1]) + string(e)[1:])
		if norm != e {
			t.Errorf("NormalizeEventName(%q)=%q want %q", e, norm, e)
		}
		// DOM 名必须全小写（Web DOM 事件名约定）
		if dom := e.DOMEventName(); dom != strings.ToLower(string(e)) {
			t.Errorf("%q.DOMEventName()=%q 非全小写", e, dom)
		}
	}
	// 表外事件仍原样透传
	if got := Event("onWhatever").DOMEventName(); got != "onWhatever" {
		t.Errorf("表外事件应原样透传, got %q", got)
	}
}

// TestFullEventGetters 验证新增事件族的合成字段 getter。
func TestFullEventGetters(t *testing.T) {
	se := NewSyntheticEvent("onDragStart", nil, nil)
	se.SetData(EventFieldDataTransfer, `{"text":"hello"}`)
	if se.DataTransfer() != `{"text":"hello"}` {
		t.Fatalf("DataTransfer=%q", se.DataTransfer())
	}

	se.SetData(EventFieldAnimationName, "fade")
	se.SetData(EventFieldElapsedTime, 1.5)
	se.SetData(EventFieldPseudoElement, "::before")
	if n, el, p := se.AnimationInfo(); n != "fade" || el != 1.5 || p != "::before" {
		t.Fatalf("AnimationInfo()=(%q,%v,%q)", n, el, p)
	}
	se.SetData(EventFieldPropertyName, "opacity")
	if n, el, _ := se.TransitionInfo(); n != "opacity" || el != 1.5 {
		t.Fatalf("TransitionInfo()=(%q,%v)", n, el)
	}

	se.SetData(EventFieldVisibilityState, "hidden")
	se.SetData(EventFieldPersisted, true)
	if se.VisibilityState() != "hidden" || !se.IsPersisted() {
		t.Fatalf("VisibilityState/Persisted=%q %v", se.VisibilityState(), se.IsPersisted())
	}

	se.SetData(EventFieldCurrentTime, 12.0)
	se.SetData(EventFieldDuration, 100.0)
	se.SetData(EventFieldVolume, 0.7)
	se.SetData(EventFieldMuted, true)
	if cur, dur, vol := se.MediaState(); cur != 12 || dur != 100 || vol != 0.7 || !se.IsMuted() {
		t.Fatalf("MediaState()=(%v,%v,%v) muted=%v", cur, dur, vol, se.IsMuted())
	}

	se.SetData(EventFieldClipboardData, "copy-me")
	se.SetData(EventFieldCompositionData, "你好")
	if se.ClipboardData() != "copy-me" || se.CompositionData() != "你好" {
		t.Fatalf("ClipboardData/CompositionData=%q %q", se.ClipboardData(), se.CompositionData())
	}
}

// 动画/过渡四事件：JSX on* 名必须规范化到对应 Ev* 常量（保留驼峰），
// 这是三端 onTransition*/onAnimation* handler 能被命中派发的前提。
func TestAnimationTransitionEventNames(t *testing.T) {
	cases := []struct {
		jsx  string
		want Event
	}{
		{"onTransitionStart", EvTransitionStart},
		{"onTransitionEnd", EvTransitionEnd},
		{"onAnimationStart", EvAnimationStart},
		{"onAnimationEnd", EvAnimationEnd},
	}
	for _, c := range cases {
		if got := NormalizeEventName(c.jsx); got != c.want {
			t.Errorf("NormalizeEventName(%q)=%q, want %q", c.jsx, got, c.want)
		}
	}
}
