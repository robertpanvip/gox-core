package gxscene

import "strings"

// ---------------- 统一合成事件（additive 扩展，不改既有透传契约） ----------------
//
// 这一层解决的是「业务 handler 被绑死在具体后端」的问题：
// EventContext.Raw 是平台原生事件，形状由后端决定；同一份 GX 组件换后端就得改
// raw.(xxxEvent) 断言。SyntheticEvent 由 host 定义统一字段，后端把原生事件映射进来，
// handler 只读这个对象即可跨后端移植。
//
// 设计约束（与 backend-integration.md 的黄金规则一致）：
//   - additive：EventContext 只是多一个可选字段，Raw 保留，老后端零改动；
//   - host 只定义形状与规范化逻辑，命中/派发/布局仍归后端；
//   - 不设白名单：任何 on* 事件名都能合成，NormalizeEventName 对表外事件同样工作。

// Modifier 是修饰键位掩码，供各后端把平台修饰键统一映射到位。
type Modifier uint8

const (
	ModShift Modifier = 1 << iota
	ModCtrl
	ModAlt
	ModMeta
)

// Has 报告 m 是否包含指定的修饰键组合（全部置位）。
func (m Modifier) Has(flag Modifier) bool { return m&flag == flag }

// SyntheticEvent 是跨后端一致的合成事件对象。后端在命中并派发时构造它，
// 把平台原生事件映射到统一字段；不能映射的字段留零值，原生对象放 Raw 不丢。
type SyntheticEvent struct {
	Type          Event          // 规范化事件类型，如 EvClick（由事件名推导）
	NativeName    string         // 原 JSX 事件名，如 "onClick"
	Target        *Node          // 命中节点（派发起点，冒泡全程不变）
	CurrentTarget *Node          // 当前正在处理该事件的节点（冒泡/捕获中变化）
	X, Y          float64        // 位置（后端按自己的坐标系填，host 不解释单位）
	Button        int            // 鼠标按键序号
	Key           string         // 按键名（规范化由后端决定）
	Mods          Modifier       // 修饰键位掩码
	Raw           any            // 平台原生事件对象，原样保留
	Data          map[string]any // 后端自定义扩展位，host 不解释

	// 以下为按事件类型约定的高频字段，三端统一映射到 Data 的同名键。用方法读写
	// 而非新增 struct 字段，保持 SyntheticEvent 结构稳定（additive）。
	propagationStopped bool
	defaultPrevented   bool
}

// SetData 惰性初始化 Data 并写入一个键值。
func (e *SyntheticEvent) SetData(key string, value any) {
	if e == nil {
		return
	}
	if e.Data == nil {
		e.Data = make(map[string]any)
	}
	e.Data[key] = value
}

// Value 返回控件的当前值（onInput/onChange），不存在返回空串。
func (e *SyntheticEvent) Value() string {
	if e == nil {
		return ""
	}
	if v, ok := e.Data[EventFieldValue].(string); ok {
		return v
	}
	return ""
}

// ScrollOffset 返回 onScroll 的滚动偏移；不存在返回 (0,0)。
func (e *SyntheticEvent) ScrollOffset() (top, left float64) {
	if e == nil {
		return 0, 0
	}
	if v, ok := e.Data[EventFieldScrollTop].(float64); ok {
		top = v
	}
	if v, ok := e.Data[EventFieldScrollLeft].(float64); ok {
		left = v
	}
	return
}

// ViewSize 返回 onResize 的新视口尺寸；不存在返回 (0,0)。
func (e *SyntheticEvent) ViewSize() (width, height float64) {
	if e == nil {
		return 0, 0
	}
	if v, ok := e.Data[EventFieldWidth].(float64); ok {
		width = v
	}
	if v, ok := e.Data[EventFieldHeight].(float64); ok {
		height = v
	}
	return
}

// dataFloat 从 Data 读一个 float64 字段，不存在返回 0。
func (e *SyntheticEvent) dataFloat(key string) float64 {
	if e == nil {
		return 0
	}
	if v, ok := e.Data[key].(float64); ok {
		return v
	}
	return 0
}

// dataBool 从 Data 读一个 bool 字段，不存在返回 false。
func (e *SyntheticEvent) dataBool(key string) bool {
	if e == nil {
		return false
	}
	if v, ok := e.Data[key].(bool); ok {
		return v
	}
	return false
}

// dataString 从 Data 读一个 string 字段，不存在返回空串。
func (e *SyntheticEvent) dataString(key string) string {
	if e == nil {
		return ""
	}
	if v, ok := e.Data[key].(string); ok {
		return v
	}
	return ""
}

// WheelDelta 返回 wheel 事件的滚动量与单位；不存在返回 (0,0,0)。
// mode: 0=像素 1=行 2=页（与 DOM WheelEvent.deltaMode 一致）。
func (e *SyntheticEvent) WheelDelta() (dx, dy float64, mode int) {
	return e.dataFloat(EventFieldDeltaX), e.dataFloat(EventFieldDeltaY), int(e.dataFloat(EventFieldDeltaMode))
}

// KeyCode 返回键盘物理键码（KeyboardEvent.code），不存在返回空串。
func (e *SyntheticEvent) KeyCode() string { return e.dataString(EventFieldCode) }

// IsRepeat 返回按键是否为长按重复（KeyboardEvent.repeat）。
func (e *SyntheticEvent) IsRepeat() bool { return e.dataBool(EventFieldRepeat) }

// MouseInfo 返回鼠标事件的连击计数与按键位掩码（detail/buttons）。
func (e *SyntheticEvent) MouseInfo() (detail, buttons int) {
	return int(e.dataFloat(EventFieldDetail)), int(e.dataFloat(EventFieldButtons))
}

// RelatedTarget 返回焦点/移入移出事件的相关目标节点 ID，不存在返回空串。
func (e *SyntheticEvent) RelatedTarget() string { return e.dataString(EventFieldRelatedTarget) }

// PointerInfo 返回指针事件的 ID/类型/压力/主指针标记。
func (e *SyntheticEvent) PointerInfo() (id int, typ string, pressure float64, isPrimary bool) {
	return int(e.dataFloat(EventFieldPointerID)), e.dataString(EventFieldPointerType),
		e.dataFloat(EventFieldPressure), e.dataBool(EventFieldIsPrimary)
}

// TouchPoints 返回触摸事件的触点列表（touches / changedTouches）；不存在返回 nil。
func (e *SyntheticEvent) TouchPoints() (touches, changed []TouchPoint) {
	if e == nil {
		return nil, nil
	}
	touches, _ = e.Data[EventFieldTouches].([]TouchPoint)
	changed, _ = e.Data[EventFieldChangedTouches].([]TouchPoint)
	return
}

// InputType 返回 beforeInput/input 的输入类型（InputEvent.inputType）。
func (e *SyntheticEvent) InputType() string { return e.dataString(EventFieldInputType) }

// InputData 返回 beforeInput/input 插入或删除的文本（InputEvent.data）。
func (e *SyntheticEvent) InputData() string { return e.dataString(EventFieldInputData) }

// IsChecked 返回复选框/单选项的选中态（change 事件）。
func (e *SyntheticEvent) IsChecked() bool { return e.dataBool(EventFieldChecked) }

// DataTransfer 返回拖放事件的序列化数据（drag/drop 族），不存在返回空串。
func (e *SyntheticEvent) DataTransfer() string { return e.dataString(EventFieldDataTransfer) }

// AnimationInfo 返回动画事件的名称、已运行秒数、伪元素（animation* 族）。
func (e *SyntheticEvent) AnimationInfo() (name string, elapsed float64, pseudo string) {
	return e.dataString(EventFieldAnimationName), e.dataFloat(EventFieldElapsedTime),
		e.dataString(EventFieldPseudoElement)
}

// TransitionInfo 返回过渡事件的属性名、已运行秒数、伪元素（transition* 族）。
func (e *SyntheticEvent) TransitionInfo() (property string, elapsed float64, pseudo string) {
	return e.dataString(EventFieldPropertyName), e.dataFloat(EventFieldElapsedTime),
		e.dataString(EventFieldPseudoElement)
}

// VisibilityState 返回页面可见性状态（visibilityChange），"visible"/"hidden"。
func (e *SyntheticEvent) VisibilityState() string { return e.dataString(EventFieldVisibilityState) }

// IsPersisted 返回页面是否来自往返缓存 bfcache（pageShow/pageHide）。
func (e *SyntheticEvent) IsPersisted() bool { return e.dataBool(EventFieldPersisted) }

// MediaState 返回媒体事件的当前时间、总时长、音量（媒体族）。
func (e *SyntheticEvent) MediaState() (current, duration, volume float64) {
	return e.dataFloat(EventFieldCurrentTime), e.dataFloat(EventFieldDuration), e.dataFloat(EventFieldVolume)
}

// IsMuted 返回媒体是否静音（媒体族）。
func (e *SyntheticEvent) IsMuted() bool { return e.dataBool(EventFieldMuted) }

// ClipboardData 返回剪贴板事件的文本内容（copy/cut/paste）。
func (e *SyntheticEvent) ClipboardData() string { return e.dataString(EventFieldClipboardData) }

// CompositionData 返回合成输入事件当前正在组合的文本（composition* 族）。
func (e *SyntheticEvent) CompositionData() string { return e.dataString(EventFieldCompositionData) }

// StopPropagation 终止冒泡/捕获：DispatchBubble / DispatchCapture 在此节点处理后停止。
func (e *SyntheticEvent) StopPropagation() {
	if e != nil {
		e.propagationStopped = true
	}
}

// PreventDefault 标记默认动作应被阻止；具体是否执行由后端读取后决定。
func (e *SyntheticEvent) PreventDefault() {
	if e != nil {
		e.defaultPrevented = true
	}
}

// IsPropagationStopped 报告是否已调用 StopPropagation。
func (e *SyntheticEvent) IsPropagationStopped() bool {
	return e != nil && e.propagationStopped
}

// IsDefaultPrevented 报告是否已调用 PreventDefault。
func (e *SyntheticEvent) IsDefaultPrevented() bool {
	return e != nil && e.defaultPrevented
}

// NormalizeEventName 把 JSX 事件名规范化为 Event 类型：去掉 "on" 前缀、
// 首字母小写，**保留内部驼峰**（"onClick"→"click"，"onMouseEnter"→"mouseEnter"，
// "onCustomThing"→"customThing"）。
//
// 保留驼峰是硬要求：自定义事件 onCustomThing 若被拍平成 "customthing"，
// 后端与业务就认不出原名——等于变相拦截，违背「on* 无条件透传」的黄金规则。
// 标准事件表常量（EvMouseEnter 等）同样用驼峰值，与 Type 直接 == 比较即可；
// 需要大小写不敏感时用 Event.Is。表外事件同样适用——规范化不是白名单。
func NormalizeEventName(name string) Event {
	s := name
	if len(s) > 2 && strings.HasPrefix(s, "on") && s[2] >= 'A' && s[2] <= 'Z' {
		s = s[2:]
	}
	if s == "" {
		return Event(name)
	}
	return Event(strings.ToLower(s[:1]) + s[1:])
}

// Is 做大小写不敏感的事件名比较，兼容后端传入小写/驼峰等不同写法。
// 精确比较直接用 ==（Type 与标准常量同为驼峰）：ev.Type == gxscene.EvMouseEnter。
func (e Event) Is(other Event) bool {
	return strings.EqualFold(string(e), string(other))
}

// NewSyntheticEvent 构造合成事件，自动填好 Type / NativeName / Target / CurrentTarget，
// 其余字段后端按需补齐。raw 原样保存在 Raw。
func NewSyntheticEvent(nativeName string, target *Node, raw any) *SyntheticEvent {
	return &SyntheticEvent{
		Type:          NormalizeEventName(nativeName),
		NativeName:    nativeName,
		Target:        target,
		CurrentTarget: target,
		Raw:           raw,
	}
}

// ---------------- 冒泡 / 捕获派发（additive 便利方法，不改命中归属） ----------------
//
// 命中测试与「先冒泡还是先捕获」的调度仍归后端；这里只提供两个沿既有 parent 链
// 走的方法，后端可选调用。两者都只在节点绑定了协议签名的 handler 时触发，
// 自定义签名的 handler 原值始终可经 n.Handler(name) 取得，不被拦截。

// ancestorChain 返回从根到 n（含 n）的节点链。
func ancestorChain(n *Node) []*Node {
	var chain []*Node
	for cur := n; cur != nil; cur = cur.parent {
		chain = append(chain, cur)
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

// ensureSynthetic 保证 ctx 带一个合成事件；Target 固定为命中节点 target，
// 已由后端填好的 Synthetic 原样沿用（不覆盖后端映射的字段）。
func ensureSynthetic(ctx *EventContext, nativeName string, target *Node) {
	if ctx.Synthetic == nil {
		ctx.Synthetic = NewSyntheticEvent(nativeName, target, ctx.Raw)
	} else {
		if ctx.Synthetic.Target == nil {
			ctx.Synthetic.Target = target
		}
		if ctx.Synthetic.NativeName == "" {
			ctx.Synthetic.NativeName = nativeName
		}
		if ctx.Synthetic.Type == "" {
			ctx.Synthetic.Type = NormalizeEventName(nativeName)
		}
	}
}

// DispatchBubble 从命中节点 n 沿 parent 链向根冒泡派发 name：先 n，再父、祖……
// 每步把 ctx.Synthetic.CurrentTarget 更新为当前节点后调用其 handler；任一 handler
// 调 StopPropagation 即停止。返回是否有任一 handler 被触发。
func (n *Node) DispatchBubble(name string, ctx EventContext) bool {
	if n == nil {
		return false
	}
	ensureSynthetic(&ctx, name, n)
	fired := false
	for cur := n; cur != nil; cur = cur.parent {
		ctx.Synthetic.CurrentTarget = cur
		if dispatchLocal(cur, name, ctx) {
			fired = true
		}
		if ctx.Synthetic.IsPropagationStopped() {
			break
		}
	}
	return fired
}

// DispatchCapture 从根向命中节点 n 自顶向下捕获派发 name：先根，再……最后 n。
// 与 DispatchBubble 共用 StopPropagation 语义；CurrentTarget 每步更新。
func (n *Node) DispatchCapture(name string, ctx EventContext) bool {
	if n == nil {
		return false
	}
	ensureSynthetic(&ctx, name, n)
	fired := false
	for _, cur := range ancestorChain(n) {
		ctx.Synthetic.CurrentTarget = cur
		if dispatchLocal(cur, name, ctx) {
			fired = true
		}
		if ctx.Synthetic.IsPropagationStopped() {
			break
		}
	}
	return fired
}
