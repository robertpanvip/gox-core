package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	"github.com/robertpanvip/gox-core/runtime/canvas"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// hasVectorIcon 报告节点子树里是否存在带矢量绘制指令的 canvas 节点。
func hasVectorIcon(n *scene.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind == "canvas" {
		if raw, ok := n.Props[canvas.PropKey].(string); ok && raw != "" && raw != "[]" {
			return true
		}
	}
	for _, c := range n.Children {
		if hasVectorIcon(c) {
			return true
		}
	}
	return false
}

func TestAlertHasSemanticVectorIcon(t *testing.T) {
	for _, tone := range []string{"info", "success", "warning", "danger"} {
		inst := Alert(AlertProps{
			Title: signal.New("提示"), Message: signal.New("正文"), Tone: signal.New(tone), Width: signal.New("300"),
		})
		if !hasVectorIcon(inst.Root()) {
			t.Errorf("tone=%q 的 Alert 应含语义矢量图标", tone)
		}
	}
}

func TestEmptyStateUsesVectorIcon(t *testing.T) {
	// 传内置图标名 → 矢量 canvas；不再依赖 "◻" 之类的字体字符。
	inst := EmptyState(EmptyStateProps{
		Icon: signal.New("folder"), Title: signal.New("空"), Description: signal.New("无内容"), Width: signal.New(""),
	})
	if !hasVectorIcon(inst.Root()) {
		t.Error("EmptyState 应渲染矢量图标，而非文字占位")
	}
	// 不传 icon 时用默认 folder，同样有矢量图标。
	def := EmptyState(EmptyStateProps{Icon: signal.New(""), Title: signal.New("空"), Description: signal.New(""), Width: signal.New("")})
	if !hasVectorIcon(def.Root()) {
		t.Error("EmptyState 默认图标应是矢量")
	}
}

func TestInputOptionalIcon(t *testing.T) {
	// 无图标：不崩溃、无 canvas。
	plainEmptyInput := InputProps{Value: signal.New(""), Id: signal.New(""), Placeholder: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New("")}
	plain := Input(plainEmptyInput)
	if hasVectorIcon(plain.Root()) {
		t.Error("未传 icon 的 Input 不应有图标")
	}
	// 有图标：搜索矢量节点。
	withIconProps := plainEmptyInput
	withIconProps.Icon = signal.New("search")
	withIcon := Input(withIconProps)
	if !hasVectorIcon(withIcon.Root()) {
		t.Error("带 icon 的 Input 应渲染前置矢量图标")
	}
	// 有图标时输入结构仍保留 input 节点。
	if findKind(withIcon.Root(), "input") == nil {
		t.Error("带图标后 Input 结构应保留 input 节点")
	}
}

func TestButtonOptionalIcon(t *testing.T) {
	baseBtn := ButtonProps{Label: signal.New("Go"), Variant: signal.New("primary"), Width: signal.New(""), Height: signal.New(""), Icon: signal.New("")}
	plain := Button(baseBtn)
	if hasVectorIcon(plain.Root()) {
		t.Error("未传 icon 的 Button 不应有图标")
	}
	iconBtn := baseBtn
	iconBtn.Icon = signal.New("plus")
	withIcon := Button(iconBtn)
	if !hasVectorIcon(withIcon.Root()) {
		t.Error("带 icon 的 Button 应渲染矢量图标")
	}
	// -- 危险/次要按钮同样支持图标，不崩溃。
	for _, v := range []string{"secondary", "danger", "ghost"} {
		b := Button(ButtonProps{Label: signal.New("Go"), Variant: signal.New(v), Width: signal.New(""), Height: signal.New(""), Icon: signal.New("trash")})
		if !hasVectorIcon(b.Root()) {
			t.Errorf("variant=%q 的带图标 Button 应渲染矢量图标", v)
		}
	}
}

func TestTableSortUsesVectorChevron(t *testing.T) {
	props, _ := tableFixture() // 首列 Sortable=true
	tbl := Table(props)
	tbl.BindReactive(signal.Effect)
	heads := findAllByRole(tbl.Root(), "table-head-cell")
	if len(heads) == 0 {
		t.Fatal("无表头单元格")
	}
	// 可排序列头应含矢量 chevron 图标，且不再用字符 ⇅ 凑数。
	if !hasVectorIcon(heads[0]) {
		t.Error("可排序列头应含矢量 chevron 图标")
	}
	text := scene.TextBackend{}.Paint(heads[0])
	if containsStr(text, "⇅") {
		t.Errorf("排序标记不应再是字符 ⇅: %q", text)
	}
	// 排序回传仍可用（图标插槽没有顶掉 onClick）。
	if heads[0].Handler("onClick") == nil {
		t.Error("加图标后列头排序点击应仍可用")
	}
}

func TestSpinnerUsesVectorIcon(t *testing.T) {
	// Spinner 用矢量 reload 图标，不再用 ◌ 字符，且子树里没有绘制字符的节点。
	inst := Spinner(SpinnerProps{Size:Signal.New(float64(18)),Tone:Signal.New(""),})
	inst.BindReactive(syncEffect)
	if !hasVectorIcon(inst.Root()) {
		t.Error("Spinner 应渲染矢量环形图标")
	}
	text := scene.TextBackend{}.Paint(inst.Root())
	if containsStr(text, "◌") {
		t.Errorf("Spinner 不应再用 ◌ 字符: %q", text)
	}
}

func TestSkeletonHasVisibleFill(t *testing.T) {
	// 无 tone 时骨架条用专用令牌色（不再是空串导致不可见）。
	inst := Skeleton(SkeletonProps{Tone: signal.New(""), Width: signal.New("180"), Height: signal.New("14"), Radius: signal.New(RadiusXSmall)})
	inst.BindReactive(syncEffect)
	if got := inst.Root().Props["bg"]; got == "" {
		t.Error("Skeleton 默认底色不应为空（否则骨架条不可见）")
	}
	// 明暗两套令牌色都非空且明显可见。
	if LightTheme.Skeleton == "" || DarkTheme.Skeleton == "" {
		t.Error("明暗主题都必须定义 Skeleton 令牌")
	}
}

func TestTimePickerSegmentTextHasThemeColor(t *testing.T) {
	// 时间段数字节点应带 color 属性（深色主题下为浅色文字），避免继承默认暗色。
	inst := TimePicker(TimePickerProps{Value:func() any { return "09:30" },OnChange:BindValue(func(string) {}),Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	inst.BindReactive(syncEffect)
	segs := findAllByRole(inst.Root(), "time-segment")
	if len(segs) == 0 {
		t.Fatal("无时间段节点")
	}
	if got := findAttrDeep(segs[0], "color"); got == "" {
		t.Error("时间段数字应有明确的主题文字色")
	}
}

func TestSelectUsesVectorIcons(t *testing.T) {
	state := NewPopoverState(false)
	opts := []Option{{Label: "A", Value: "a"}, {Label: "B", Value: "b"}}
	// 未选中：至少下拉箭头是矢量。
	inst := Select(SelectProps{Value:Signal.New(""),Options:opts,State:state,Placeholder:Signal.New("选择"),Width:Signal.New(""),MenuWidth:Signal.New(""),Tone:Signal.New(""),Placement:Signal.New(""),Disabled:Signal.New(false),})
	if !hasVectorIcon(inst.Root()) {
		t.Error("Select 触发器的下拉箭头应是矢量图标")
	}
	// 选中态：菜单里出现 check 矢量（展开后扫描整棵树）。
	state.Open()
	sel := Select(SelectProps{Value:Signal.New("a"),Options:opts,State:state,Placeholder:Signal.New(""),Width:Signal.New(""),MenuWidth:Signal.New(""),Tone:Signal.New(""),Placement:Signal.New(""),Disabled:Signal.New(false),})
	if !hasVectorIcon(sel.Root()) {
		t.Error("Select 选中项应含矢量 check 图标")
	}
}
