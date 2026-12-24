// Icon 是 GX 通用组件层的矢量图标组件。
//
// 与 Img/Canvas 同构：只产出一个后端无关的 scene 场景树节点（kind="canvas"），
// 矢量路径编码进 Props["canvas-ops"]，由两后端已有的矢量 path 绘制（零后端改动）。
// SVG 解析全部在 host 层（runtime/icon）完成，全程矢量、放大不失真、零位图。
//
//   - name:    内置图标名（如 "house"/"search"/"heart"，支持别名 "home"/"user"）
//   - src:     外部 SVG（原始 SVG 文本 / data:image/svg+xml / .svg 文件路径 / http URL）
//              name 优先；两者都无则报错降级为空图标
//   - size:    显示尺寸 px（默认 20），viewBox 内容等比缩放居中
//   - color:   图标颜色（CSS 色）；缺省用 tone 对应的苹果系统色
//   - tone:    语义色名（primary/blue/red/... 默认 primary）
//   - stroke-width: 描边宽度（默认 1.8，随 size 缩放）
package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	"strconv"

	"github.com/robertpanvip/gox-core/runtime/canvas"
	gxicon "github.com/robertpanvip/gox-core/runtime/icon"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// IconProps 是 Icon 与 iconSet 全部具名图标共用的静态 props 契约。
// size / stroke-width 允许数字或字符串（历史调用两种形态并存），故用 any 普通字段。
 type IconProps struct {
	  Name Signal.Signal[string]  
	  Src Signal.Signal[string]  
	 Size any
	  Color Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	 StrokeWidth any
}

// IconOptions 是图标尺寸/颜色/描边的解析结果，供通用组件与具名组件共用。
 type IconOptions struct {
	 Size float64
	 Color string
	 StrokeW float64
	 HasSVG bool
	 SVG string
}

// parseIconProps 统一从 props 解析 size/color/tone/stroke-width。
func parseIconProps(props IconProps) IconOptions {
	o := IconOptions{Size: 20, StrokeW: 1.8}
	if v := gxicon.NumString(props.Size); v != "" {
		if f, err := strconv.ParseFloat(v, 32); err == nil && f > 0 {
			o.Size = f
		}
	}
	o.Color = props.Color()
	if o.Color == "" {
		tone := props.Tone()
		// tone="original"：不注入覆盖色，保留 SVG 自带的品牌色 + 白色符号
		// （彩色文件类型图标专用；普通单色图标仍走语义色解析）。
		if tone != "original" {
			if tone == "" {
				tone = "primary"
			}
			o.Color = semanticToneColor(tone)
			if o.Color == "" {
				o.Color = appleToneColor(tone)
			}
		}
	}
	if v := gxicon.NumString(props.StrokeWidth); v != "" {
		if f, err := strconv.ParseFloat(v, 32); err == nil && f > 0 {
			o.StrokeW = f
		}
	}
	return o
}

// iconSVGNode 把已解析的 SVG + 选项编码成 kind="canvas" 矢量节点。
// name/src 都为空时降级为空白画布（不崩溃）。
func iconSVGNode(name, src string, o IconOptions) *scene.Instance {
	var ops []canvas.Op
	if name != "" || src != "" {
		parsed, err := gxicon.IconOps(name, src, gxicon.ParseOptions{
			Size:        float32(o.Size),
			Color:       o.Color,
			StrokeWidth: float32(o.StrokeW),
		})
		if err == nil {
			ops = parsed
		}
	}
	nodeOps := []scene.Op{
		el("canvas"),
		attr("width", strconv.FormatFloat(o.Size, 'f', -1, 64)),
		attr("height", strconv.FormatFloat(o.Size, 'f', -1, 64)),
		attr(canvas.PropKey, canvas.Encode(ops)),
		closeEl(),
	}
	return scene.Render(scene.Template{Ops: nodeOps, N: 0})
}

// Icon 通用矢量图标组件：按 name（内置名/别名）或 src（外部 SVG）解析。
//
//	<widgets.Icon name="house" size={24} tone="primary"/>
//	<widgets.Icon src="<svg ...>" size={20} color="#fff"/>
//
// 想用强类型具名组件（如 <IconHouse/>）见 iconSet.gx。
 func Icon(props IconProps) *scene.Instance {
	return iconSVGNode(props.Name(), props.Src(), parseIconProps(props))
}

// iconFromSVG 供 iconSet.gx 的具名组件调用：固定 SVG + 调用方 props。
func iconFromSVG(svg string, props IconProps) *scene.Instance {
	return iconSVGNode("", svg, parseIconProps(props))
}

// iconNode 是「组件内嵌图标」的统一入口：按内置图标名/别名构造一个 canvas 子树
// 实例，供其它预制组件经 opComp 插槽挂进场景树。
//
//	name  内置图标名（如 "search" / "chevron-down" / "check"，支持别名）
//	size  显示尺寸 px（≤0 时用 16，组件内联图标默认比独立图标小一档）
//	tone  语义色名；为空则用 muted（内嵌图标多为次要信息，默认中性色）
//
// name 为空时返回 nil，插槽会渲染成空子树——这样组件可以按需省略图标。
// 颜色在构建期经 appleToneColor 解析为当前主题色，主题切换时组件整体重建即更新。
// semanticToneColor 把语义令牌名解析成当前主题色；非语义名返回空串。
// 必须走 Theme* 全局（随主题切换更新），不能用静态色表——否则暗色主题里
// "onaccent" 这类令牌会掉进 toneColor 的 ThemeAccent 兜底，在强调色背景上
// 画出一模一样的蓝色（选中行图标隐形就是这个坑）。
func semanticToneColor(tone string) string {
	switch tone {
	case "muted":
		return ThemeMuted
	case "text":
		return ThemeText
	case "faint":
		return ThemeFaint
	case "onaccent":
		return ThemeOnAccent
	case "panel":
		return ThemePanel
	}
	return ""
}

func iconNode(name string, size float64, tone string) *scene.Instance {
	if name == "" {
		return nil
	}
	if size <= 0 {
		size = 16
	}
	if tone == "" {
		tone = "muted"
	}
	// 语义令牌名先解析成当前主题色，再交给 SVG 解析器（后者只认颜色字面量
	// 或语义 tone；这里显式传色，保证浅色主题下图标也是浅色适配）。
	color := semanticToneColor(tone)
	if color != "" {
		return Icon(IconProps{Name:Signal.New(name),Size:size,Color:Signal.New(color),Src:Signal.New(""),Tone:Signal.New(""),})
	}
	return Icon(IconProps{Name:Signal.New(name),Size:size,Tone:Signal.New(tone),Src:Signal.New(""),Color:Signal.New(""),})
}
