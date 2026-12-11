package widgets

import "strconv"

// Apple macOS 设计系统（对齐 Apple Human Interface Guidelines）。
//
// 所有取值来自 Apple HIG 的 system colors / typography / layout 规范：
//   - 系统色：Blue #0088FF(亮)/#0091FF(暗) 等 12 色明暗双套（2025-06 更新值）；
//     label / secondaryLabel / tertiaryLabel；systemGroupedBackground 分层。
//   - 排版：macOS 字号阶梯 body=13 / callout=12 / subheadline=11 / headline=13bold /
//     title3=15 / title2=17 / title1=22 / largeTitle=26。
//   - 布局：8pt 间距标度；连续圆角 sm=6/md=10/lg=12/panel=14；控件高 28pt。
//   - 材质：半透明 background + hairline 描边 + 分层阴影（vibrancy 的近似）。
//
// 色值快照：2025-11-19 HIG。Apple 的系统色"可能随版本变动"，本文件用 hex 固化
// 该快照（框架没有系统色 API）；升级时需对照 developer.apple.com/design/human-interface-guidelines/color。
// 每色另附 increased-contrast 变体（*IC），用于高对比主题与小号彩色文字。
//
// 说明：后端没有 backdrop-filter（读回背景像素做模糊），"毛玻璃"用带 alpha 的
// 半透明底色 + 细描边 + 柔和阴影近似。Rust/TinySkia 端若不混合 alpha 会退化为
// 不透明实色。所有常量是纯字符串/数值，host 只透传，两个后端语义一致。

// ---- 系统色：亮色模式（Apple HIG system colors, Light Appearance）----
// 2025-06-09 更新后的当前值；stale 旧值（#007AFF/#FF3B30/#FF9500…）勿再用。
const (
	 LightBlue   = "#0088FF"
	 LightGreen  = "#34C759"
	 LightRed    = "#FF383C"
	 LightOrange = "#FF8D28"
	 LightYellow = "#FFCC00"
	 LightPurple = "#CB30E0"
	 LightPink   = "#FF2D55"
	 LightTeal   = "#00C3D0"
	 LightCyan   = "#00C0E8"
	 LightIndigo = "#6155F5"
	 LightMint   = "#00C8B3"
	 LightGray   = "#8E8E93"
)

// ---- 系统色：暗色模式（Apple HIG system colors, Dark Appearance）----
const (
	 DarkBlue   = "#0091FF"
	 DarkGreen  = "#30D158"
	 DarkRed    = "#FF4245"
	 DarkOrange = "#FF9230"
	 DarkYellow = "#FFD600"
	 DarkPurple = "#DB34F2"
	 DarkPink   = "#FF375F"
	 DarkTeal   = "#00D2E0"
	 DarkCyan   = "#3CD3FE"
	 DarkIndigo = "#6D7CFF"
	 DarkMint   = "#00DAC3"
	 DarkGray   = "#8E8E93"
)

// ---- Increased Contrast 变体（HIG color：每个自定义色需 light/dark/IC 三套）----
// 默认 tint 作小号文字在浅底对比度不足（蓝 3.52:1 < 4.5:1），
// 高对比主题或 ≤17pt 彩色文字应改用 *IC 值（约 4.54–4.59:1）。
const (
	 LightBlueIC   = "#1E6EF4"
	 LightRedIC    = "#E9152D"
	 LightOrangeIC = "#C55300"
	 LightGreenIC  = "#008932"
	 LightYellowIC = "#A16A00"
	 LightPurpleIC = "#B02FC2"
	 LightPinkIC   = "#E7124D"
	 LightTealIC   = "#008198"
	 LightCyanIC   = "#007EAE"
	 LightIndigoIC = "#564ADE"
	 LightMintIC   = "#008575"
	 DarkBlueIC    = "#5CB8FF"
	 DarkRedIC     = "#FF6165"
	 DarkOrangeIC  = "#FFA056"
	 DarkGreenIC   = "#4AD968"
	 DarkYellowIC  = "#FEDF43"
	 DarkPurpleIC  = "#EA8DFF"
	 DarkPinkIC    = "#FF8AC4"
	 DarkTealIC    = "#3BDDEC"
	 DarkCyanIC    = "#6DD9FF"
	 DarkIndigoIC  = "#A7AAFF"
	 DarkMintIC    = "#54DFCB"
)

// ---- 背景分层（macOS grouped / window / control backgrounds）----
// 亮：window=#fff, grouped=#f2f2f7, elevated=#fff；
// 暗：window=#1e1e1e(窗口内容区), grouped=#000(分组底), elevated=#2c2c2e(卡片)。
const (
	 AppleWindowBg   = "#1e1e1e" // window / content background
	 AppleGroupedBg  = "#000000" // grouped background（更深的分组底）
	 AppleElevated   = "#2c2c2e" // secondarySystemBackground / 卡片
	 AppleFill       = "#3a3a3c" // tertiarySystemBackground / 控件填充
	 AppleFill2      = "#48484a" // 更亮填充（systemGray3 暗 / hover）
	 AppleSeparator  = "#38383a" // opaque separator / 常规描边
	 AppleSeparator2 = "#545458" // separator（更亮的描边）
	 AppleLabel      = "#f5f5f7" // label（主文字）
	 AppleLabel2     = "#a1a1a6" // secondaryLabel
	 AppleLabel3     = "#6e6e73" // tertiaryLabel
	 AppleInputBg    = "#1c1c1e" // 输入框底
)

// ---- 系统强调色（暗色模式，Theme* 兼容值的默认来源）----
const (
	 AppleBlue   = DarkBlue
	 AppleGreen  = DarkGreen
	 AppleRed    = DarkRed
	 AppleOrange = DarkOrange
	 AppleYellow = DarkYellow
	 ApplePurple = DarkPurple
	 ApplePink   = DarkPink
	 AppleTeal   = DarkTeal
	 AppleCyan   = DarkCyan
	 AppleIndigo = DarkIndigo
)

// ---- 半透明材质（#rrggbbaa，alpha 近似 vibrancy）----
const (
	 AppleMaterialThin  = "#2c2c2ecc" // thin：工具栏/浮层（80%）
	 AppleMaterialReg   = "#3a3a3ce6" // regular：卡片/弹窗（90%）
	 AppleMaterialThick = "#1e1e1ef2" // thick：模态面板（95%）
	 AppleScrim         = "#00000099" // 60% 黑遮罩
	 AppleHairline      = "#ffffff14" // 8% 白高光描边（WebStorm 像素评审：面板分隔近不可见）
	 LightHairline      = "#0000000d" // 5% 黑（对齐参照图近乎无界的浅色分隔）
)

// ---- Liquid Glass 受光边缘（HIG materials：浮层玻璃，不是均匀描边）----
// 关键点：glass 只用于功能性浮层（工具栏/导航栏/tab bar/弹出层），绝不用于内容层。
// 受光边缘是「上下亮、两侧近不可见」的 1px rim + 内侧 sheen，均匀白边会读成
// 「磨砂面板」而非 Liquid Glass。内容层若需玻璃观感，用不透明 tinted 面（surface-lit），
// 不加 backdrop-filter——既合规又便宜。以下为 #rrggbbaa 近似，暗色 fill 主要是 backdrop。
const (
	 GlassEdgeTop    = "#ffffff5c" // 上缘亮边（36% 白）
	 GlassEdgeBottom = "#ffffff5c" // 下缘亮边（36% 白，与顶部对称）
	 GlassEdgeSide   = "#ffffff14" // 两侧缘（8% 白，近不可见）
	 GlassSheen      = "#ffffff0a" // 内侧微弱反光（4% 白）
	 GlassDarkLine   = "#0000004d" // 暗色玻璃外侧 hairline（30% 黑）
	 SurfaceLitTint  = "#ffffff14" // 内容层受光面 tint（8% 白，叠在不透明底上）
	 SurfaceLitTintL = "#0000000a" // 浅色主题下的受光面 tint（4% 黑）
)

// ---- 连续圆角标度（Apple HIG radius scale）----
const (
	 RadiusXSmall  = "4"  // 小徽章/勾框
	 RadiusSmall   = "6"  // 控件/按钮/输入框（macOS control）
	 RadiusControl = "6"  // 与 RadiusSmall 同义，保留兼容
	 RadiusCard    = "12" // 卡片
	 RadiusPanel   = "14" // 面板/分组
	 RadiusModal   = "16" // 模态/浮层
	 RadiusPill    = "999"
)

// Concentric inset 标度（嵌套元素到父容器边缘的距离）。配合 ConcentricRadius 使用：
// 内层圆角 = 父圆角 − inset，令内外同心（避免 pinched/flared 角）。
const (
	 ConcentricInsetXS = "2" // 紧凑：紧贴父容器边框（如行内徽章）
	 ConcentricInsetS  = "4" // 标准：控件与父表面间的小间距
	 ConcentricInsetM  = "8" // 宽松：面板内分组/卡片的标准 padding
)

// 预计算的 concentric 派生半径（父圆角 − inset），供组件库嵌套时直接取用。
// 数值由 ConcentricRadius 推导，改动父圆角标度时应同步复核。
const (
	// 模态面板(r16)内、inset 8 的嵌套表面 → 8（如 file picker sidebar 收藏项）
	 RadiusNestedInModalM = "8"
	// 面板(r14)内、inset 4 的嵌套卡片 → 10
	 RadiusNestedInPanelS = "10"
	// 卡片(r12)内、inset 4 的嵌套表面 → 8
	 RadiusNestedInCardS = "8"
)

// CornerStyleContinuous 开启 Apple 连续圆角（squircle）。作为 prop 值传给元素：
//
//	<span corner-style={CornerStyleContinuous} border-radius="12" ...>
//
// 三端后端各自实现：Skia cubic bezier 近似、Rust superellipse SDF(1.38)、
// Web CSS corner-shape: superellipse(1.38)（渐进增强）。缺省为 quarter circle。
 const CornerStyleContinuous = "continuous"

// ---- hairline 描边宽度（Apple HIG）----
// Apple 的 separator / hairline 本质是 0.5pt：@2x Retina 屏恰好落到 1 物理像素，
// 是 macOS 分隔线、卡片与控件描边的标志性细节。三端均按逻辑点解析浮点宽度，
// 因此统一用该 token，避免 1pt 描边比 Apple 原生粗一倍。
 const HairlineWidth = "0.5"

// ---- 控件高度（macOS regular=28pt, small=24, large=32）----
const (
	 ControlHeightSmall  = "24"
	 ControlHeight       = "28"
	 ControlHeightLarge  = "32"
	 RowHeight           = "28" // 表格/列表行高（default）
)

// ---- 字号阶梯（macOS HIG typography scale, pt）----
const (
	 FontLargeTitle  = "26"
	 FontTitle1      = "22"
	 FontTitle2      = "17"
	 FontTitle3      = "15"
	 FontHeadline    = "13" // 字重见 TextStyle.Headline（bold）
	 FontBody        = "13"
	 FontCallout     = "12"
	 FontSubheadline = "11"
	 FontFootnote    = "10"
)

// ---- Apple text style 结构化令牌（size/weight/leading/tracking 四元组）----
// 数值严格对齐 Apple HIG「Text styles: macOS」表（Large 档，144ppi @2x）：
//   - Size/Leading：官方 pt 行高，后端 line-height ≥4 按绝对像素解析，直通。
//   - Weight：官方字重（Headline 是 Bold，其余 Regular；Emphasized 见注释）。
//   - Tracking：官方 SF Pro size-specific tracking（pt），letter-spacing 纯数值
//     即 pt 像素，直通。Apple 建议运行中让系统处理 tracking，本框架无系统字体
//     API，故显式落到令牌；中文等字形可按需要忽略（tracking 主要为拉丁字体标定）。
// 全部字段为字符串，直接作为 scene 属性（font-size/weight/line-height/letter-spacing）
// 使用；既有裸字号常量 FontXxx 保留兼容，二者 Size 一致。
 type TextStyle struct {
	 Size string
	 Weight string
	 Leading string
	 Tracking string
}

var (
	 TextStyleLargeTitle  = TextStyle{FontLargeTitle, "regular", "32", "0.07"}
	 TextStyleTitle1      = TextStyle{FontTitle1, "regular", "26", "-0.26"}
	 TextStyleTitle2      = TextStyle{FontTitle2, "regular", "22", "-0.43"}
	 TextStyleTitle3      = TextStyle{FontTitle3, "regular", "20", "-0.23"}
	 TextStyleHeadline    = TextStyle{FontHeadline, "bold", "16", "-0.08"} // Emphasized: Heavy
	 TextStyleBody        = TextStyle{FontBody, "regular", "16", "-0.08"}  // Emphasized: Semibold
	 TextStyleCallout     = TextStyle{FontCallout, "regular", "15", "0"}    // Emphasized: Semibold
	 TextStyleSubheadline = TextStyle{FontSubheadline, "regular", "14", "0.06"}
	 TextStyleFootnote    = TextStyle{FontFootnote, "regular", "13", "0.06"}
)

// ---- 柔和多层阴影（Apple HIG：低 alpha、大 blur、近零 offset）----
// Apple 阴影是「极低不透明度的多层柔和叠加」，深色背景上需约 2× 才可见。
// 后端用 24 层矩形近似模拟高斯，叠加后中心 alpha ≈ token alpha × 0.71，
// 故 token 取值略高于目标视觉值。三端共用同一套 token + 同一套 24 层算法。
// 用 var 而不是 const：SetTheme 会按明暗主题同步成对应强度（浅色更轻）。
var (
	 ShadowCard  = "0 2px 8px 0 #00000033"
	 ShadowFloat = "0 8px 24px 0 #0000004d"
	 ShadowModal = "0 20px 56px 0 #00000066"
)

// ---- 8pt 间距标度 ----
const (
	 Space1 = "4"
	 Space2 = "8"
	 Space3 = "12"
	 Space4 = "16"
	 Space5 = "20"
	 Space6 = "24"
	 Space8 = "32"
)

// ---- 动效令牌（Apple HIG motion：spring / interruptible / Reduce Motion）----
// Apple 用 spring（duration + bounce）而非固定 cubic-bezier；duration 是感知节奏，
// bounce 0=无过冲，>0 过冲，<0 压平。HIG 没有统一时长——这里给出的是工程近似，
// 供 CSS/Skia/Rust 三端复用同一套字符串令牌；Reduce Motion 下用静态替代（transform=none）。
// 单位：duration 为秒（"0.2"），spring 参数为无量纲字符串，CSS easing 用 cubic-bezier。
const (
	 DurationQuick = "0.15" // 按下/切换/微小状态反馈（尽量短）
	 DurationBase  = "0.3"  // 常规过渡（浮层出现、面板切换）
	 DurationSlow  = "0.5"  // 大范围/页面级转场
	// spring 预设（duration + bounce；bounce=0 平滑无过冲）。
	 SpringSmoothDuration = "0.4"
	 SpringSmoothBounce   = "0"
	 SpringSnappyDuration = "0.3"
	 SpringSnappyBounce   = "0.15"
	 SpringBouncyDuration = "0.5"
	 SpringBouncyBounce   = "0.3"
	// CSS easing 线性近似（供 web 后端；reduce-motion 下替换为 instant）。
	 EaseSpringSmooth = "cubic-bezier(0.2, 0, 0, 1)"
	 EaseSpringSnappy = "cubic-bezier(0.34, 1.2, 0.64, 1)"
	 EaseSpringBouncy = "cubic-bezier(0.34, 1.56, 0.64, 1)"
	 EaseReduceMotion = "instant" // Reduce Motion：无位移/无缩放，用即时切换替代
)

// appleMotionTokens 供 Theme.Motion 使用（key 为 normalize 后的令牌名）。
// 动效不随明暗变化，明暗主题共享这一份 map。
var appleMotionTokens = map[string]string{
	"durationquick": DurationQuick, "durationbase": DurationBase, "durationslow": DurationSlow,
	"springsmoothduration": SpringSmoothDuration, "springsmoothbounce": SpringSmoothBounce,
	"springsnappyduration": SpringSnappyDuration, "springsnappybounce": SpringSnappyBounce,
	"springbouncyduration": SpringBouncyDuration, "springbouncybounce": SpringBouncyBounce,
	"easespringsmooth": EaseSpringSmooth, "easespringsnappy": EaseSpringSnappy,
	"easespringbouncy": EaseSpringBouncy, "easereducemotion": EaseReduceMotion,
}

// appleGlassTokens 供 Theme.Glass 使用（key 为 normalize 后的令牌名）。
// 受光边缘不随明暗变化；surface-lit-tint 由组件按主题明暗选用对应项。
var appleGlassTokens = map[string]string{
	"glassedgetop": GlassEdgeTop, "glassedgebottom": GlassEdgeBottom, "glassedgeside": GlassEdgeSide,
	"glasssheen": GlassSheen, "glassdarkline": GlassDarkLine,
	"surfacelittint": SurfaceLitTint, "surfacelittintl": SurfaceLitTintL,
}

// appleTones 把语义 tone 名映射到暗色系统色。toneColor 会优先查这张表。
// 保留旧名（primary/cyan/...）以兼容现有业务调用。
var appleTones = map[string]string{
	"primary": AppleBlue,
	"blue":    AppleBlue,
	"cyan":    AppleCyan,
	"teal":    AppleTeal,
	"purple":  ApplePurple,
	"orange":  AppleOrange,
	"green":   AppleGreen,
	"yellow":  AppleYellow,
	"pink":    ApplePink,
	"mint":    DarkMint,
	"indigo":  AppleIndigo,
	"danger":  AppleRed,
	"red":     AppleRed,
	"info":    AppleBlue,
}

// ConcentricRadius 按 Apple concentric 规则推导嵌套元素圆角：r_inner = r_outer − inset。
// parent/inset 为十进制像素字符串（如 "16"/"4"）。结果不小于 RadiusXSmall（4），
// 防止 inset 过大时内角变方（pinched corner）。解析失败时原样返回 parent（安全降级）。
// 用途：嵌套在圆角容器内的元素（面板里的按钮、卡片里的图片）按此推导，保持同心曲率。
 func ConcentricRadius(parent, inset string) string {
	p, errP := strconv.Atoi(parent)
	i, errI := strconv.Atoi(inset)
	if errP != nil || errI != nil {
		return parent
	}
	r := p - i
	if r < 4 {
		r = 4
	}
	return strconv.Itoa(r)
}

// appleToneColor 解析 tone：先 Apple 系统色，再旧 tones，缺省主强调色。
func appleToneColor(tone string) string {
	if c, ok := appleTones[tone]; ok {
		return c
	}
	return toneColor(tone)
}
