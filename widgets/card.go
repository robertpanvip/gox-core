package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

// Card 预制卡片：深色面板 + 细描边 + 柔和阴影 + 可选标题与任意子节点。
// 本组件用 GX 语言（JSX）编写，经 gox build 转译为 card.go 后供 Go 工具链编译。
// 这是 widgets 标准库"用 GX 自身书写"的样板组件。
//
// props:
//
//	title    标题文本（可传 getter）
//	width    宽度
//	padding  内边距（默认 16）
//	tone     标题强调色
//	children 子节点（scene.Child）
import scene "github.com/robertpanvip/gox-core/runtime/scene"

 type CardProps struct {
	 Title Signal.Signal[string]
	 Width Signal.Signal[string]
	 Padding string 
	 Tone Signal.Signal[string]
	 Children *scene.Instance
}

 func Card(props CardProps) *scene.Instance {
	// 标题行 + 内容区。标题为空时仍保留空 span 占位，维持稳定的插槽结构。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"card",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"border-width",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"box-shadow",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"padding",Slot:5,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:6,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:7,},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"font-size",},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynChild,Slot:8,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynChild,Slot:9,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:10,}, func() any{ return ThemePanel }, func() any{ return ThemeBorder }, func() any{ return RadiusCard }, func() any{ return CornerStyleContinuous }, func() any{ return ShadowCard }, func() any{ return props.Padding }, func() any{ return props.Width() }, func() any{ return toneColor(props.Tone()) }, func() any{ return props.Title() }, func() any{ return props.Children })
}
