// Package showcase 是 Apple macOS 风格组件库的可视化场景树，桌面（Skia）与
// Web（wasm/DOM）两端共享同一棵树——保证「1:1 对照」不需要维护两份组件排布。
//
// 本包只依赖 scene / signal / widgets，不依赖任何后端绘制代码（skia/web），
// 因此可被任意后端 import；Apple 主题 token、预制 SVG 图标、明暗双主题全部
// 由 widgets 提供，两端呈现同一套 HIG 设计。
package showcase

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"strconv"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
	widgets "github.com/robertpanvip/gox-core/widgets"
)

// DefaultWidth / DefaultHeight 是桌面 showcase 的逻辑点尺寸（Apple pt 体系）。
const (
	DefaultWidth  = 900
	DefaultHeight = 4400
)

func toAny(kids ...*scene.Instance) []any {
	out := make([]any, len(kids))
	for i, k := range kids {
		out[i] = k
	}
	return out
}

func col(w, gap string, kids ...*scene.Instance) *scene.Instance {
	a := toAny(kids...)
	return widgets.Col(widgets.FlexProps{Width:Signal.New(w),Gap:Signal.New(gap),Children:func() any { return a },Align:Signal.New(""),Justify:Signal.New(""),})
}

func row(gap string, kids ...*scene.Instance) *scene.Instance {
	a := toAny(kids...)
	return widgets.Row(widgets.FlexProps{Gap:Signal.New(gap),Children:func() any { return a },Align:Signal.New(""),Justify:Signal.New(""),Width:Signal.New(""),})
}

// group 是一个"设置分组"卡片：标题 + 内容，模拟 macOS Settings 的分组卡片。
func group(title string, w string, kids ...*scene.Instance) *scene.Instance {
	a := toAny(kids...)
	return widgets.Col(widgets.FlexProps{Width:Signal.New(w),Gap:Signal.New("12"),Padding:"20",Bg:widgets.UseToken("panel")(),BorderRadius:widgets.UseToken("radius-panel")(),Border:widgets.UseToken("hairline")(),BorderWidth:"1",BoxShadow:widgets.UseToken("shadow-card")(),Children:func() any { return a },Align:Signal.New(""),Justify:Signal.New(""),})
}

func label(s string, size string, tone string) *scene.Instance {
	return widgets.Text(widgets.TextProps{
		Value: signal.New(s), Size: signal.New(size), Tone: signal.New(tone),
		Weight: signal.New("normal"), Align: signal.New(""),
	})
}

func sectionTitle(s string) *scene.Instance {
	return sectionTitleIcon(s, "")
}

// sectionTitleIcon 分区标题：可选前置矢量图标，复用预制图标系统。
func sectionTitleIcon(s, iconName string) *scene.Instance {
	txt := widgets.Text(widgets.TextProps{
		Value: signal.New(s), Size: signal.New(widgets.UseToken("font-headline")()),
		Weight: signal.New("bold"), Tone: signal.New("text"), Align: signal.New(""),
	})
	if iconName == "" {
		return txt
	}
	return widgets.Row(widgets.FlexProps{Gap:Signal.New("8"),Align:Signal.New("center"),Children:func() any {
		return toAny(
			widgets.Icon(widgets.IconProps{Name:Signal.New(iconName),Size:17,Tone:Signal.New("primary"),Src:Signal.New(""),Color:Signal.New(""),}),
			txt,
		)
	},Justify:Signal.New(""),Width:Signal.New(""),})
}

func noop() scene.Handler { return scene.Handler(func(scene.EventContext) {}) }

// iconGallery 展示预制矢量图标系统：一批具名图标按网格排布，验证 SVG 在
// host 层解析为 canvas 矢量指令、跨后端一致。
func iconGallery(w string) *scene.Instance {
	names := []string{
		"house", "search", "bell", "gear", "mail", "lock", "calendar", "clock",
		"folder", "doc", "heart", "star", "chart", "cart", "cloud", "sun",
		"play", "camera", "location", "tag", "flag", "bookmark", "wifi", "bolt",
	}
	const perRow = 8
	rows := make([]*scene.Instance, 0, 3)
	for start := 0; start < len(names); start += perRow {
		end := start + perRow
		if end > len(names) {
			end = len(names)
		}
		cells := make([]*scene.Instance, 0, perRow)
		for _, n := range names[start:end] {
			cells = append(cells, widgets.Col(widgets.FlexProps{Width:Signal.New("80"),Gap:Signal.New("4"),Align:Signal.New("center"),Children:func() any {
					return toAny(
						widgets.Icon(widgets.IconProps{Name:Signal.New(n),Size:22,Tone:Signal.New("primary"),Src:Signal.New(""),Color:Signal.New(""),}),
						widgets.Text(widgets.TextProps{
							Value: signal.New(n), Size: signal.New(widgets.UseToken("font-footnote")()),
							Tone: signal.New("muted"), Weight: signal.New("normal"), Align: signal.New(""),
						}),
					)
				},Justify:Signal.New(""),}))
		}
		rows = append(rows, widgets.Row(widgets.FlexProps{Gap:Signal.New("10"),Children:func() any { return toAny(cells...) },Align:Signal.New(""),Justify:Signal.New(""),Width:Signal.New(""),}))
	}
	return group("图标系统 Icon Set", w,
		sectionTitleIcon("预制矢量图标 · SVG → canvas", "star"),
		widgets.Col(widgets.FlexProps{Gap:Signal.New("14"),Children:func() any { return toAny(rows...) },Align:Signal.New(""),Justify:Signal.New(""),Width:Signal.New(""),}),
	)
}

// themeMixDemo 演示 ThemeProvider 子树主题：左右两块各自锁定浅色/深色，
// 不随全局 SetTheme 变化（子树隔离 + 就近覆盖）。面板/文字/阴影令牌走
// UseToken，在 Provider 上下文内取值；Button 内部配色目前仍走旧全局 tone
// 别名（SetTheme 同步），是「静态常量兼容别名逐步迁移」的活例子。
func themeMixDemo(w string) *scene.Instance {
	panel := func(t widgets.Theme, name string) *scene.Instance {
		return widgets.ThemeProvider(widgets.ThemeProviderProps{
			Value: t,
			Children: func() any {
				accent := widgets.UseToken("accent")()
				panelBg := widgets.UseToken("panel")()
				return widgets.Col(widgets.FlexProps{Width:Signal.New(w),Gap:Signal.New("10"),Padding:"18",Bg:panelBg,Border:widgets.UseToken("hairline")(),BorderWidth:"1",BorderRadius:widgets.UseToken("radius-panel")(),BoxShadow:widgets.UseToken("shadow-card")(),Children:func() any {
						return toAny(
							label(name, widgets.UseToken("font-headline")(), "text"),
							label("accent "+accent+" · panel "+panelBg, widgets.UseToken("font-callout")(), "muted"),
							widgets.Button(widgets.ButtonProps{Label: signal.New("子按钮"), Variant: signal.New("primary"), Width: signal.New(""), Height: signal.New(""), Icon: signal.New(""), OnClick: noop()}),
						)
					},Align:Signal.New(""),Justify:Signal.New(""),})
			},
		})
	}
	return row("16", panel(widgets.LightTheme, "浅色面板 · 子树锁定"), panel(widgets.DarkTheme, "深色面板 · 子树锁定"))
}

func str(n int) string { return strconv.Itoa(n) }

// Build 构造整棵 showcase 场景树。W/H 为逻辑点尺寸；Web 端可用 DefaultWidth
// 并让容器自然滚动（height 仅作为外层盒高）。
func Build(W, H int) *scene.Instance {
	text := signal.New("你好，Gox")
	agree := signal.New(true)
	notify := signal.New(true)
	radio := signal.New("b")
	seg := signal.New("day")
	tab := signal.New("overview")
	volume := signal.New(60.0)
	sel := signal.New("")

	btnRow := row("12",
		widgets.Button(widgets.ButtonProps{Label: signal.New("主操作"), Variant: signal.New("primary"), Icon: signal.New("plus"), Width: signal.New(""), Height: signal.New(""), OnClick: noop()}),
		widgets.Button(widgets.ButtonProps{Label: signal.New("次要"), Variant: signal.New("secondary"), Icon: signal.New("download"), Width: signal.New(""), Height: signal.New(""), OnClick: noop()}),
		widgets.Button(widgets.ButtonProps{Label: signal.New("危险"), Variant: signal.New("danger"), Icon: signal.New("trash"), Width: signal.New(""), Height: signal.New(""), OnClick: noop()}),
	)

	inputField := widgets.Input(widgets.InputProps{
		Value: text, Placeholder: signal.New("搜索…"), Width: signal.New("360"),
		Icon: signal.New("search"), Id: signal.New(""), Tone: signal.New("primary"),
		OnInput: widgets.BindInput(func(s string) { text(s) }),
	})

	checks := col(str(W-48-40), "12",
		widgets.Checkbox(widgets.CheckboxProps{Checked:Signal.Computed(func() bool { return agree() }),Label:Signal.New("我已阅读并同意条款"),OnChange:widgets.BindBool(func(v bool) { agree(v) }),Tone:Signal.New(""),}),
		widgets.Checkbox(widgets.CheckboxProps{Checked:Signal.New(false),Label:Signal.New("未选中的复选框"),OnChange:widgets.BindBool(func(bool) {}),Tone:Signal.New(""),}),
		widgets.Switch(widgets.SwitchProps{Checked:Signal.Computed(func() bool { return notify() }),Label:Signal.New("开启消息通知"),OnChange:widgets.BindBool(func(v bool) { notify(v) }),Tone:Signal.New(""),}),
	)

	radioGrp := widgets.RadioGroup(widgets.RadioGroupProps{Value:Signal.Computed(func() string { return radio() }),Options:[]widgets.Option{
			{Label: "标准版", Value: "a"}, {Label: "专业版", Value: "b"},
			{Label: "企业版（暂不可用）", Value: "c", Disabled: true},
		},OnChange:widgets.BindValue(func(v string) { radio(v) }),Direction:Signal.New(""),Tone:Signal.New(""),Gap:Signal.New(""),})

	segmented := widgets.Segmented(widgets.SegmentedProps{Value:Signal.Computed(func() string { return seg() }),Segments:[]widgets.Option{
			{Label: "日", Value: "day"}, {Label: "周", Value: "week"}, {Label: "月", Value: "month"},
		},OnChange:widgets.BindValue(func(v string) { seg(v) }),Tone:Signal.New(""),Width:Signal.New(""),})

	slider := widgets.Slider(widgets.SliderProps{Value:Signal.Computed(func() float64 { return volume() }),Min:0.0,Max:100.0,Step:5.0,Width:"320",Label:Signal.New("音量"),OnChange:widgets.BindNumber(func(v float64) { volume(v) }),Tone:Signal.New(""),})

	selectBox := widgets.Select(widgets.SelectProps{Value:Signal.Computed(func() string { return sel() }),Options:[]string{"苹果 Apple", "香蕉 Banana", "橙子 Orange"},Placeholder:Signal.New("选择一种水果"),Width:Signal.New("220"),State:widgets.NewPopoverState(false),OnChange:widgets.BindValue(func(v string) { sel(v) }),MenuWidth:Signal.New(""),Tone:Signal.New(""),Placement:Signal.New(""),Disabled:Signal.New(false),})

	progress := widgets.Progress(widgets.ProgressProps{
		Value: signal.Computed(func() int { return int(volume()) }), Label: signal.New("加载进度"),
		Width: signal.New("300"), Tone: signal.New("primary"),
	})

	tabs := widgets.Tabs(widgets.TabsProps{Value:Signal.Computed(func() string { return tab() }),Tabs:[]widgets.Option{{Label: "概览", Value: "overview"}, {Label: "明细", Value: "detail"}},OnChange:widgets.BindValue(func(v string) { tab(v) }),Panels:[]func() any{
			func() any { return label("这里是概览内容", widgets.UseToken("font-body")(), "muted") },
			func() any { return label("这里是明细内容", widgets.UseToken("font-body")(), "muted") },
		},Tone:Signal.New(""),Width:Signal.New(""),TabWidth:Signal.New(""),})

	alert := widgets.Alert(widgets.AlertProps{
		Title: signal.New("系统提示"),
		Message: signal.New("组件库已就绪，点击左侧控件体验交互。"),
		Tone: signal.New("info"), Width: signal.New("360"),
	})

	statRow := row("12",
		widgets.Stat(widgets.StatProps{Label: signal.New("今日访问"), Value: signal.New("12,345"), Delta: signal.New("+8.2%"), Tone: signal.New("green"), Width: signal.New("170")}),
		widgets.Stat(widgets.StatProps{Label: signal.New("转化率"), Value: signal.New("3.6%"), Delta: signal.New("-0.4%"), Tone: signal.New("orange"), Width: signal.New("170")}),
	)

	tagRow := row("8",
		widgets.Tag(widgets.TagProps{Label: signal.New("已发布"), Tone: signal.New("green"), Outline: signal.New(false)}),
		widgets.Tag(widgets.TagProps{Label: signal.New("草稿"), Tone: signal.New("orange"), Outline: signal.New(true)}),
		widgets.Badge(widgets.BadgeProps{Label: signal.New("12 条"), Tone: signal.New("purple"), Dot: signal.New(true)}),
	)

	avatarRow := row("8",
		widgets.Avatar(widgets.AvatarProps{Name:Signal.New("Alice"),Tone:Signal.New("purple"),Size:Signal.New(float64(36)),Text:Signal.New(""),}),
		widgets.Avatar(widgets.AvatarProps{Name:Signal.New("Bob"),Tone:Signal.New("info"),Size:Signal.New(float64(36)),Text:Signal.New(""),}),
		widgets.Avatar(widgets.AvatarProps{Name:Signal.New("陈"),Tone:Signal.New("green"),Size:Signal.New(float64(36)),Text:Signal.New(""),}),
	)

	card := widgets.Card(widgets.CardProps{
		Title: signal.New("项目概览"), Width: signal.New(str(W - 88)), Padding: "16",
		Children: label("卡片内容 · 当前主题面板", widgets.UseToken("font-body")(), "text"),
	})

	table := widgets.Table(widgets.TableProps{Columns:[]widgets.TableColumn{
			{Key: "name", Title: "名称", Width: "220", Sortable: true},
			{Key: "status", Title: "状态", Width: "140"},
			{Key: "owner", Title: "负责人", Width: "140"},
		},Rows:func() any {
			return []any{
				[]any{"组件库主题重塑", "进行中", "陈"},
				[]any{"深色控件精修", "已完成", "林"},
				[]any{"浮层样式回归", "待处理", "王"},
			}
		},RowHeight:"32",ViewportHeight:"120",Width:Signal.New(str(W - 88)),})

	formInput := widgets.Input(widgets.InputProps{
		Value: text, Placeholder: signal.New("项目名称"), Width: signal.New(str(W - 120)),
		Id: signal.New(""), Tone: signal.New("primary"), Icon: signal.New(""),
	})
	form := widgets.Form(widgets.FormProps{Title:Signal.New("新建项目"),Width:Signal.New(str(W - 88)),Children:func() any {
			return col(str(W-120), "12",
				widgets.FormItem(widgets.FormItemProps{Label:Signal.New("名称"),Name:Signal.New("name"),Required:true,Children:func() any { return formInput },Hint:Signal.New(""),Width:Signal.New(""),}),
				widgets.FormItem(widgets.FormItemProps{Label:Signal.New("说明"),Name:Signal.New("desc"),Hint:Signal.New("简短描述便于团队识别"),Children:func() any { return label("表单控件占位", widgets.UseToken("font-body")(), "muted") },Width:Signal.New(""),}),
			)
		},OnSubmit:widgets.BindSubmit(func() {}),Gap:Signal.New(""),SubmitLabel:Signal.New(""),})

	emptyState := widgets.EmptyState(widgets.EmptyStateProps{
		Icon: signal.New("folder"), Title: signal.New("暂无内容"),
		Description: signal.New("空状态也遵循当前主题的层级与留白"),
		Width: signal.New(str(W - 88)),
	})
	skeletonRow := row("16",
		widgets.Skeleton(widgets.SkeletonProps{Tone: signal.New(""), Width: signal.New("180"), Height: signal.New("14"), Radius: signal.New(widgets.RadiusXSmall)}),
		widgets.Skeleton(widgets.SkeletonProps{Tone: signal.New(""), Width: signal.New("120"), Height: signal.New("14"), Radius: signal.New(widgets.RadiusXSmall)}),
		widgets.Skeleton(widgets.SkeletonProps{Tone: signal.New(""), Width: signal.New("80"), Height: signal.New("28"), Radius: signal.New(widgets.UseToken("radius-control")())}),
	)
	spinnerRow := row("20",
		label("加载中", widgets.UseToken("font-body")(), "muted"),
		widgets.Spinner(widgets.SpinnerProps{Size:Signal.New(float64(18)),Tone:Signal.New(""),}),
	)

	timePick := widgets.TimePicker(widgets.TimePickerProps{Value:func() any { return "09:30" },OnChange:widgets.BindValue(func(string) {}),Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})

	tooltipState := widgets.NewPopoverState(true)
	tooltip := widgets.Tooltip(widgets.TooltipProps{State:tooltipState,Placement:Signal.New("top"),Trigger:func() any { return widgets.Button(widgets.ButtonProps{Label: signal.New("悬停我"), Variant: signal.New("secondary"), Width: signal.New(""), Height: signal.New(""), Icon: signal.New("")}) },Content:func() any { return label("轻量的 macOS 提示气泡", widgets.UseToken("font-callout")(), "text") },Open:Signal.New(false),Offset:Signal.New(""),Width:Signal.New(""),})

	return widgets.Col(widgets.FlexProps{Width:Signal.New(str(W)),Height:H,Padding:"24",Gap:Signal.New("20"),Bg:widgets.UseToken("groupedBg")(),Children:func() any {
			return toAny(
				col(str(W), "4",
					widgets.Heading(widgets.HeadingProps{Value: signal.New("组件库 · Apple macOS"), Level: signal.New(1), Tone: signal.New("")}),
					label("预制控件 · 明暗双主题 · HIG 对齐", widgets.UseToken("font-body")(), "muted"),
				),
				group(str(W-48), str(W-48), sectionTitleIcon("按钮 Buttons", "cursor"), btnRow),
				group(str(W-48), str(W-48), sectionTitleIcon("输入框 Text Field", "text-field"), inputField),
				group(str(W-48), str(W-48), sectionTitleIcon("复选框 / 开关 Checkbox / Switch", "toggle"), checks),
				group(str(W-48), str(W-48), sectionTitleIcon("单选 Radio", "radio"), radioGrp),
				group(str(W-48), str(W-48), sectionTitleIcon("分段 / 标签 Segmented / Tabs", "tab"), segmented, tabs),
				group(str(W-48), str(W-48), sectionTitleIcon("滑块 / 进度 Slider / Progress", "slider"), slider, progress),
				group(str(W-48), str(W-48), sectionTitleIcon("下拉 Select", "select"), selectBox),
				group(str(W-48), str(W-48), sectionTitleIcon("统计 / 标签 / 头像", "chart"), statRow, tagRow, avatarRow),
				group(str(W-48), str(W-48), sectionTitleIcon("提示 Alert", "info"), alert),
				group(str(W-48), str(W-48), sectionTitleIcon("卡片 Card", "card"), card),
				group(str(W-48), str(W-48), sectionTitleIcon("表格 Table", "grid"), table),
				group(str(W-48), str(W-48), sectionTitleIcon("表单 Form", "doc"), form),
				group(str(W-48), str(W-48), sectionTitleIcon("空状态 EmptyState", "doc"), emptyState),
				group(str(W-48), str(W-48), sectionTitleIcon("骨架屏 / 加载 Skeleton / Spinner", "reload"), skeletonRow, spinnerRow),
				group(str(W-48), str(W-48), sectionTitleIcon("时间 / 浮层提示", "clock"), timePick, tooltip),
				group(str(W-48), str(W-48), sectionTitleIcon("子树主题 ThemeProvider · 明暗并置", "sun"), themeMixDemo(str((W-48-40-16)/2))),
				iconGallery(str(W-48)),
			)
		},Align:Signal.New(""),Justify:Signal.New(""),})
}
