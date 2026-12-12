// elem_props.go —— 原生元素的「属性契约」（tag 的签名）。
//
// 背景：原生 tag（<div>/<path>…）在 GX 里不是 Go 函数，而是降级成 opcode 的
// Arg 字符串；Node.Props 是 map[string]any（弱类型）。但组件库反复用到的那批
// 基础元素，其属性其实有稳定契约：style 是强类型 Style，事件是 Handler。
// 本文件把这层契约显式声明出来，供 host 侧降级时「从声明读期望类型」——
// 类型真相在声明里，改声明即改产物，不在 compiler/frontast 里手写字段表。
//
// 后端零改动：Node/Kind/Props 协议不变，这些结构体只是 host 侧的契约视图。
package scene

import "reflect"

// ElemProps 是所有原生元素共享的属性契约：强类型 style + 标准事件 handler。
// gx tag 记录 JSX 里的原样属性名（camelCase），既是声明也是反射查询的键。
type ElemProps struct {
	Style Style `gx:"style"`

	// 鼠标
	OnClick       Handler `gx:"onClick"`
	OnDblClick    Handler `gx:"onDblClick"`
	OnAuxClick    Handler `gx:"onAuxClick"`
	OnContextMenu Handler `gx:"onContextMenu"`
	OnMouseEnter  Handler `gx:"onMouseEnter"`
	OnMouseLeave  Handler `gx:"onMouseLeave"`
	OnMouseMove   Handler `gx:"onMouseMove"`
	OnMouseOver   Handler `gx:"onMouseOver"`
	OnMouseOut    Handler `gx:"onMouseOut"`
	OnMouseDown   Handler `gx:"onMouseDown"`
	OnMouseUp     Handler `gx:"onMouseUp"`
	// 键盘
	OnKeyDown  Handler `gx:"onKeyDown"`
	OnKeyUp    Handler `gx:"onKeyUp"`
	OnKeyPress Handler `gx:"onKeyPress"`
	// 滚轮 / 滚动
	OnWheel     Handler `gx:"onWheel"`
	OnScroll    Handler `gx:"onScroll"`
	OnScrollEnd Handler `gx:"onScrollEnd"`
	// 表单
	OnInput       Handler `gx:"onInput"`
	OnBeforeInput Handler `gx:"onBeforeInput"`
	OnChange      Handler `gx:"onChange"`
	OnSubmit      Handler `gx:"onSubmit"`
	OnReset       Handler `gx:"onReset"`
	OnInvalid     Handler `gx:"onInvalid"`
	OnSelect      Handler `gx:"onSelect"`
	OnSearch      Handler `gx:"onSearch"`
	// 焦点
	OnFocus    Handler `gx:"onFocus"`
	OnBlur     Handler `gx:"onBlur"`
	OnFocusIn  Handler `gx:"onFocusIn"`
	OnFocusOut Handler `gx:"onFocusOut"`
	// 触摸 / 指针
	OnTouchStart   Handler `gx:"onTouchStart"`
	OnTouchMove    Handler `gx:"onTouchMove"`
	OnTouchEnd     Handler `gx:"onTouchEnd"`
	OnTouchCancel  Handler `gx:"onTouchCancel"`
	OnPointerDown  Handler `gx:"onPointerDown"`
	OnPointerUp    Handler `gx:"onPointerUp"`
	OnPointerMove  Handler `gx:"onPointerMove"`
	OnPointerEnter Handler `gx:"onPointerEnter"`
	OnPointerLeave Handler `gx:"onPointerLeave"`
	// 媒体
	OnPlay       Handler `gx:"onPlay"`
	OnPause      Handler `gx:"onPause"`
	OnEnded      Handler `gx:"onEnded"`
	OnTimeUpdate Handler `gx:"onTimeUpdate"`
}

// ---------- 组件库统计出的基础元素契约（按依赖度） ----------

// DivProps 是 <div> 的属性契约。
type DivProps struct{ ElemProps }

// SpanProps 是 <span> 的属性契约。
type SpanProps struct{ ElemProps }

// ButtonProps 是 <button> 的属性契约。
type ButtonProps struct{ ElemProps }

// InputProps 是 <input> 的属性契约。
type InputProps struct{ ElemProps }

// VideoProps 是 <video> 的属性契约。
type VideoProps struct {
	ElemProps
	Src string `gx:"src"`
}

// AudioProps 是 <audio> 的属性契约。
type AudioProps struct {
	ElemProps
	Src string `gx:"src"`
}

// SvgProps 是 <svg> 的属性契约。
type SvgProps struct {
	ElemProps
	ViewBox string `gx:"viewBox"`
	Width   string `gx:"width"`
	Height  string `gx:"height"`
	Fill    string `gx:"fill"`
	Stroke  string `gx:"stroke"`
}

// PathProps 是 <path> 的属性契约。
type PathProps struct {
	ElemProps
	D      string `gx:"d"`
	Fill   string `gx:"fill"`
	Stroke string `gx:"stroke"`
}

// CircleProps 是 <circle> 的属性契约。
type CircleProps struct {
	ElemProps
	Cx     string `gx:"cx"`
	Cy     string `gx:"cy"`
	R      string `gx:"r"`
	Fill   string `gx:"fill"`
	Stroke string `gx:"stroke"`
}

// RectProps 是 <rect> 的属性契约。
type RectProps struct {
	ElemProps
	X      string `gx:"x"`
	Y      string `gx:"y"`
	Width  string `gx:"width"`
	Height string `gx:"height"`
	Rx     string `gx:"rx"`
	Fill   string `gx:"fill"`
	Stroke string `gx:"stroke"`
}

// LineProps 是 <line> 的属性契约。
type LineProps struct {
	ElemProps
	X1     string `gx:"x1"`
	Y1     string `gx:"y1"`
	X2     string `gx:"x2"`
	Y2     string `gx:"y2"`
	Stroke string `gx:"stroke"`
}

// elemPropTypes 把原生 tag 名映射到它的契约类型（单一真相：结构体声明本身）。
var elemPropTypes = map[string]reflect.Type{
	"div":    reflect.TypeOf(DivProps{}),
	"span":   reflect.TypeOf(SpanProps{}),
	"button": reflect.TypeOf(ButtonProps{}),
	"input":  reflect.TypeOf(InputProps{}),
	"video":  reflect.TypeOf(VideoProps{}),
	"audio":  reflect.TypeOf(AudioProps{}),
	"svg":    reflect.TypeOf(SvgProps{}),
	"path":   reflect.TypeOf(PathProps{}),
	"circle": reflect.TypeOf(CircleProps{}),
	"rect":   reflect.TypeOf(RectProps{}),
	"line":   reflect.TypeOf(LineProps{}),
}

// IsElemTag 报告 tag 是否有已声明的基础元素契约。
func IsElemTag(tag string) bool {
	_, ok := elemPropTypes[tag]
	return ok
}

// flattenFields 递归展开嵌入字段，返回全部字段（含 ElemProps 内的字段）。
func flattenFields(t reflect.Type) []reflect.StructField {
	var out []reflect.StructField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			out = append(out, flattenFields(f.Type)...)
			continue
		}
		out = append(out, f)
	}
	return out
}

// ElemContractName 返回 tag 对应的属性契约类型名（如 "DivProps"、"PathProps"）。
// 建树期用它给 JSX 元素节点标注「我是哪种 Props」。未声明返回空串。
func ElemContractName(elem string) string {
	t, ok := elemPropTypes[elem]
	if !ok {
		return ""
	}
	return t.Name()
}

// ElemAttrType 返回元素契约里某属性的声明类型文本（如 style→"scene.Style"、
// fill→"string"、onClick→"func(scene.EventContext)"）。未声明的属性返回空串——
// 建树期据此给属性旁挂精确类型；空串表示弱类型透传。
func ElemAttrType(elem, attr string) string {
	t, ok := elemPropTypes[elem]
	if !ok {
		return ""
	}
	for _, f := range flattenFields(t) {
		if f.Tag.Get("gx") == attr {
			return f.Type.String()
		}
	}
	return ""
}

// ElemStyleType 返回元素契约里 style 字段的 Go 类型名（如 "scene.Style"）。
// 未声明的元素返回空串——降级方据此决定是否走强类型路径。
func ElemStyleType(elem string) string {
	t, ok := elemPropTypes[elem]
	if !ok {
		return ""
	}
	for _, f := range flattenFields(t) {
		if f.Tag.Get("gx") == "style" {
			return f.Type.String()
		}
	}
	return ""
}

// ElemEventParamType 返回元素契约里某个事件 handler 的首参类型名
// （eventName 为 JSX 原样名，如 "onClick" → "scene.EventContext"）。
// 未声明的事件返回空串——降级方走 compiler 的不设白名单透传口径。
func ElemEventParamType(elem, eventName string) string {
	t, ok := elemPropTypes[elem]
	if !ok {
		return ""
	}
	for _, f := range flattenFields(t) {
		if f.Tag.Get("gx") != eventName || f.Type.Kind() != reflect.Func {
			continue
		}
		if f.Type.NumIn() >= 1 {
			return f.Type.In(0).String()
		}
	}
	return ""
}
