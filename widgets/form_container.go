package widgets

// Form / FormItem 是声明式表单容器层，与 form.go 里的"表单控件"（Checkbox /
// Switch / RadioGroup / Slider）互补：
//   - FormItem 负责单个字段的排布：label + 必填标记 + 控件子树 + 错误文本；
//   - Form 负责整体：字段列表、错误摘要、提交按钮。
//
// 两者都保持无状态——校验结果由业务用 errors getter 提供（如 signal 持有的
// map[string]string），信号所有权始终在业务侧，与响应式系统契合。Scan 场景树
// 即可验证结构，绘制完全交给后端原生层。
//
//	sig errors = map[string]string{}
//	<Form onSubmit={widgets.BindSubmit(() => { /* 校验 + 提交 */ })}
//	       errors={() => errors} children={() => fieldItems}/>
import (
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

var formSeq atomic.Uint64

// errorMapGet 读取错误集合 getter。兼容 map[string]string / map[string]any /
// []string（下标当字段名），并求值 func() any（signal）。
func errorMapGet(props gxscene.Props, key string) func() map[string]string {
	raw, ok := props[key]
	if !ok {
		return func() map[string]string { return nil }
	}
	return func() map[string]string { return normalizeErrors(evalProp(raw)) }
}

func normalizeErrors(v any) map[string]string {
	switch x := v.(type) {
	case map[string]string:
		return x
	case map[string]any:
		out := make(map[string]string, len(x))
		for k, val := range x {
			if s, ok := val.(string); ok && s != "" {
				out[k] = s
			}
		}
		return out
	case []string:
		out := make(map[string]string, len(x))
		for i, s := range x {
			if s != "" {
				out[strconv.Itoa(i)] = s
			}
		}
		return out
	default:
		return nil
	}
}

// BindSubmit 把 func() 包装成 Form 的 onSubmit Handler。
func BindSubmit(fn func()) gxscene.Handler {
	return gxscene.Handler(func(gxscene.EventContext) { fn() })
}

// Form 表单容器。props:
//
//	children  func() any → 字段子树（FormItem 列表）
//	onSubmit  Handler    提交按钮点击回传（用 BindSubmit 包装）
//	errors    getter     错误集合，渲染为底部错误摘要
//	title     string     可选标题
//	submit-label string  提交按钮文字（默认 "提交"；为空串则不渲染提交按钮）
//	width     string     宽度
//	gap       string     字段间距（默认 "12"）
func Form(props gxscene.Props) *gxscene.Instance {
	uid := "form-" + strconv.FormatUint(formSeq.Add(1), 10)

	childrenGet := gxscene.Get[any](props, "children")
	errorsGet := errorMapGet(props, "errors")
	title := gxscene.Get[string](props, "title")
	width := gxscene.Get[string](props, "width")
	gap := gxscene.Get[string](props, "gap")
	submitLabel := gxscene.Get[string](props, "submit-label")
	onSubmit := gxscene.Get[gxscene.Handler](props, "onSubmit")

	g := gap()
	if g == "" {
		g = "12"
	}
	sl := submitLabel()
	if sl == "" && submitLabelRaw(props) {
		sl = "提交" // 未显式传 submit-label 但传了 onSubmit → 默认按钮
	}

	// OpComp 插槽，语义对齐原 opComp（FormFields）。
	FormFields := func(gxscene.Props) *gxscene.Instance {
		if v, ok := childrenGet().(*gxscene.Instance); ok {
			return v
		}
		return nil
	}
	errorsText := func() string { return errorSummaryText(errorsGet()) }
	onSubmitClick := func(ctx gxscene.EventContext) {
		if h := onSubmit(); h != nil {
			h(ctx)
		}
	}

	// 固定结构标记：gx-widget/gx-form-id 保留（templateKey 防碰撞 + 后端识别）。
	// 条件 title/submit 用 JSX if（生成 OpBranch，模板结构固定），对齐原动态 append 语义。
	// 错误摘要节点始终存在、dynChild 返回标量文本，effect 可刷新。
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form",Key:"gx-widget",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-form-id",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gap",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:3,},gxscene.Op{Code:gxscene.OpAttr,Arg:"16",Key:"padding",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:4,},gxscene.Op{Code:gxscene.OpBranch,Slot:5,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpComp,Arg:"FormFields",Slot:6,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-errors",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"gap",},gxscene.Op{Code:gxscene.OpDynChild,Slot:7,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpBranch,Slot:8,},gxscene.Op{Code:gxscene.OpClose,},},N:9,}, func() any{ return uid }, func() any{ return g }, func() any{ return ThemePanel }, func() any{ return RadiusCard }, func() any{ return width() }, gxscene.BranchGetter(func() int{if title() != "" { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-title",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"bold",Key:"weight",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:1,},gxscene.Op{Code:gxscene.OpDynChild,Slot:2,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:3,}, func() any{ return FontTitle3 }, func() any{ return ThemeText }, func() any{ return title() }) }), func() any{ return FormFields(gxscene.Props{}) }, func() any{ return errorsText() }, gxscene.BranchGetter(func() int{if sl != "" { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-submit-wrap",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpElem,Arg:"button",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-submit",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"primary",Key:"variant",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:4,},gxscene.Op{Code:gxscene.OpAttr,Arg:"10",Key:"padding",},gxscene.Op{Code:gxscene.OpAttr,Arg:"100",Key:"width",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:5,},gxscene.Op{Code:gxscene.OpDynChild,Slot:6,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:7,}, func() any{ return ThemeAccent }, func() any{ return ThemeOnAccent }, func() any{ return RadiusControl }, func() any{ return ControlHeight }, func() any{ return FontBody }, func() any{ return onSubmitClick }, func() any{ return sl }) }))
}

// submitLabelRaw 报告业务是否显式传了 "submit-label" 键（用于决定是否给默认按钮）。
func submitLabelRaw(props gxscene.Props) bool {
	_, ok := props["onSubmit"]
	return ok
}

// errorSummaryText 把错误集合拼成一段文本（标量，走 dynChild 文本节点，可被
// effect 响应式刷新）。稳定排序避免 map 迭代造成镜像树抖动。
func errorSummaryText(errs map[string]string) string {
	if len(errs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(errs))
	for k := range errs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteString("  ")
		}
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(errs[k])
	}
	return b.String()
}

// FormItem 单个表单字段：label + 必填标记 + 控件 + 错误文本。props:
//
//	label    string     字段标题
//	name     string     字段名（用于错误摘要定位，写进 gx-field）
//	required bool       是否显示必填星号
//	error    getter     字段错误文本（string 或 func() any），空则隐藏
//	children func() any 控件子树（*Instance）
//	width    string
//	hint     string     辅助说明（可选）
func FormItem(props gxscene.Props) *gxscene.Instance {
	label := gxscene.Get[string](props, "label")
	name := gxscene.Get[string](props, "name")
	required := boolGet(props, "required", false)
	errorGet := stringGet(props, "error")
	hint := gxscene.Get[string](props, "hint")
	width := gxscene.Get[string](props, "width")
	childrenGet := gxscene.Get[any](props, "children")

	// 错误文本节点始终存在、dynChild 返回标量，effect 可刷新；无错误时为空。
	// OpComp 插槽，语义对齐原 opComp（FormItemControl）。
	FormItemControl := func(gxscene.Props) *gxscene.Instance {
		if v, ok := childrenGet().(*gxscene.Instance); ok {
			return v
		}
		return nil
	}
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-item",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"gap",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpOptAttr,Key:"gx-field",Slot:1,},gxscene.Op{Code:gxscene.OpBranch,Slot:2,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpComp,Arg:"FormItemControl",Slot:3,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpBranch,Slot:4,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-field-error",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:5,},gxscene.Op{Code:gxscene.OpAttr,Arg:"12",Key:"font-size",},gxscene.Op{Code:gxscene.OpDynChild,Slot:6,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:7,}, func() any{ return width() }, func() any{ return name() }, gxscene.BranchGetter(func() int{if label() != "" { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-label",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"gap",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:1,},gxscene.Op{Code:gxscene.OpDynChild,Slot:2,},gxscene.Op{Code:gxscene.OpBranch,Slot:3,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:4,}, func() any{ return FontBody }, func() any{ return ThemeText }, func() any{ return label() }, gxscene.BranchGetter(func() int{if required() { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:0,},gxscene.Op{Code:gxscene.OpChildText,Arg:"*",},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:1,}, func() any{ return toneColor("danger") }) })) }), func() any{ return FormItemControl(gxscene.Props{}) }, gxscene.BranchGetter(func() int{if hint() != "" { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"form-hint",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:1,},gxscene.Op{Code:gxscene.OpDynChild,Slot:2,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:3,}, func() any{ return FontCallout }, func() any{ return ThemeMuted }, func() any{ return hint() }) }), func() any{ return toneColor("danger") }, func() any{ return errorGet() })
}

// stringGet 读取字符串 getter，兼容 string / func() string / func() any(signal)。
func stringGet(props gxscene.Props, key string) func() string {
	raw, ok := props[key]
	if !ok {
		return func() string { return "" }
	}
	return func() string {
		switch v := raw.(type) {
		case string:
			return v
		case func() string:
			return v()
		case func() any:
			if s, ok := v().(string); ok {
				return s
			}
		}
		return ""
	}
}
