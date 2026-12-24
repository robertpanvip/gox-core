package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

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

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

var formSeq atomic.Uint64

// errorMapGet 读取错误集合 getter。兼容 map[string]string / map[string]any /
// []string（下标当字段名），并求值 func() any（signal）。
func errorMapFrom(raw any) func() map[string]string {
	if raw == nil {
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
 func BindSubmit(fn func()) scene.Handler {
	return scene.Handler(func(scene.EventContext) { fn() })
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
 type FormProps struct {
	 Children func() any
	 Errors any
	  Title Signal.Signal[string]  
	  Width Signal.Signal[string]  
	  Gap Signal.Signal[string]  
	  SubmitLabel Signal.Signal[string]  
	 OnSubmit scene.Handler
}

 func Form(props FormProps) *scene.Instance {
	uid := "form-" + strconv.FormatUint(formSeq.Add(1), 10)

	childrenGet := func() any {
		if props.Children == nil { return nil }
		return props.Children()
	}
	errorsGet := errorMapFrom(props.Errors)
	title := func() string { return props.Title() }
	width := func() string { return props.Width() }
	gap := func() string { return props.Gap() }
	submitLabel := func() string { return props.SubmitLabel() }
	onSubmit := func() scene.Handler { return props.OnSubmit }

	g := gap()
	if g == "" {
		g = "12"
	}
	sl := submitLabel()
	if sl == "" && props.OnSubmit != nil {
		sl = "提交" // 未显式传 submit-label 但传了 onSubmit → 默认按钮
	}

	// OpComp 插槽，语义对齐原 opComp（FormFields）。
	FormFields := func(scene.Props) *scene.Instance {
		if v, ok := childrenGet().(*scene.Instance); ok {
			return v
		}
		return nil
	}
	errorsText := func() string { return errorSummaryText(errorsGet()) }
	onSubmitClick := func(ctx scene.EventContext) {
		if h := onSubmit(); h != nil {
			h(ctx)
		}
	}

	// 固定结构标记：gx-widget/gx-form-id 保留（templateKey 防碰撞 + 后端识别）。
	// 条件 title/submit 用 JSX if（生成 OpBranch，模板结构固定），对齐原动态 append 语义。
	// 错误摘要节点始终存在、dynChild 返回标量文本，effect 可刷新。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"form",Key:"gx-widget",},scene.Op{Code:scene.OpDynAttr,Key:"gx-form-id",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynAttr,Key:"gap",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"padding",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:5,},scene.Op{Code:scene.OpBranch,Slot:6,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpComp,Arg:"FormFields",Slot:7,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-errors",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"gap",},scene.Op{Code:scene.OpDynChild,Slot:8,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpBranch,Slot:9,},scene.Op{Code:scene.OpClose,},},N:10,},func() any{return uid},func() any{return g},func() any{return ThemePanel},func() any{return RadiusCard},func() any{return CornerStyleContinuous},func() any{return width ( )},scene.BranchGetter(func() int{ if title ( ) != "" {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-title",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return FontTitle3},func() any{return ThemeText},func() any{return title ( )})}),func() any{return FormFields(scene.Props{})},func() any{return errorsText ( )},scene.BranchGetter(func() int{ if sl != "" {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-submit-wrap",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpElem,Arg:"button",},scene.Op{Code:scene.OpAttr,Arg:"form-submit",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"primary",Key:"variant",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:5,},scene.Op{Code:scene.OpAttr,Arg:"10",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"100",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:6,},scene.Op{Code:scene.OpDynChild,Slot:7,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:8,},func() any{return ThemeAccent},func() any{return ThemeOnAccent},func() any{return RadiusControl},func() any{return CornerStyleContinuous},func() any{return ControlHeight},func() any{return FontBody},func() any{return onSubmitClick},func() any{return sl})}))
}

// submitLabelRaw 报告业务是否显式传了 "submit-label" 键（用于决定是否给默认按钮）。
func submitLabelRaw(props FormProps) bool {
	return props.OnSubmit != nil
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
 type FormItemProps struct {
	  Label Signal.Signal[string]  
	  Name Signal.Signal[string]  
	 Required any
	 Error any
	  Hint Signal.Signal[string]  
	  Width Signal.Signal[string]  
	 Children func() any
}

 func FormItem(props FormItemProps) *scene.Instance {
	label := func() string { return props.Label() }
	name := func() string { return props.Name() }
	required := boolFrom(props.Required, false)
	errorGet := stringFrom(props.Error)
	hint := func() string { return props.Hint() }
	width := func() string { return props.Width() }
	childrenGet := func() any {
		if props.Children == nil { return nil }
		return props.Children()
	}

	// 错误文本节点始终存在、dynChild 返回标量，effect 可刷新；无错误时为空。
	// OpComp 插槽，语义对齐原 opComp（FormItemControl）。
	FormItemControl := func(scene.Props) *scene.Instance {
		if v, ok := childrenGet().(*scene.Instance); ok {
			return v
		}
		return nil
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-item",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"gap",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpOptAttr,Key:"gx-field",Slot:1,},scene.Op{Code:scene.OpBranch,Slot:2,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpComp,Arg:"FormItemControl",Slot:3,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpBranch,Slot:4,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-field-error",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:5,},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"font-size",},scene.Op{Code:scene.OpDynChild,Slot:6,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:7,},func() any{return width ( )},func() any{return name ( )},scene.BranchGetter(func() int{ if label ( ) != "" {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-label",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpBranch,Slot:3,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:4,},func() any{return FontBody},func() any{return ThemeText},func() any{return label ( )},scene.BranchGetter(func() int{ if required ( ) {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:0,},scene.Op{Code:scene.OpChildText,Arg:"*",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:1,},func() any{return toneColor ( "danger" )})}))}),func() any{return FormItemControl(scene.Props{})},scene.BranchGetter(func() int{ if hint ( ) != "" {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"form-hint",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return FontCallout},func() any{return ThemeMuted},func() any{return hint ( )})}),func() any{return toneColor ( "danger" )},func() any{return errorGet ( )})
}

// stringGet 读取字符串 getter，兼容 string / func() string / func() any(signal)。
func stringFrom(raw any) func() string {
	if raw == nil {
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
