package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

func newTimeInput() *scene.Instance {
	return Input(InputProps{Value: signal.New(""), Id: signal.New(""), Placeholder: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New("")})
}

func TestTimePickerStructure(t *testing.T) {
	tp := TimePicker(TimePickerProps{Value:func() any { return "09:30" },Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	root := tp.Root()
	if findByGxRole(root, "timepicker") == nil {
		t.Fatal("缺少 timepicker 容器")
	}
	segs := findAllByRole(root, "time-segment")
	if len(segs) != 2 {
		t.Fatalf("默认应有时/分 2 段, got %d", len(segs))
	}
	text := scene.TextBackend{}.Paint(root)
	if !containsStr(text, "09") || !containsStr(text, "30") {
		t.Errorf("应显示 09:30: %q", text)
	}
}

func TestTimePickerWithSeconds(t *testing.T) {
	tp := TimePicker(TimePickerProps{Value:func() any { return "09:30:15" },WithSeconds:true,Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	segs := findAllByRole(tp.Root(), "time-segment")
	if len(segs) != 3 {
		t.Fatalf("with-seconds 应有 3 段, got %d", len(segs))
	}
	gotSec := scene.TextBackend{}.Paint(tp.Root())
	if !containsStr(gotSec, "15") {
		t.Errorf("应显示秒 15: %q", gotSec)
	}
}

func TestTimePicker12Hour(t *testing.T) {
	tp := TimePicker(TimePickerProps{Value:func() any { return "13:05" },Hour12:true,Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	got12 := scene.TextBackend{}.Paint(tp.Root())
	if !containsStr(got12, "01") {
		t.Errorf("13 点在 12 小时制应显示 01: %q", got12)
	}
}

func TestTimePickerSelect(t *testing.T) {
	val := signal.New("09:30")
	var picked string
	tp := TimePicker(TimePickerProps{Value:func() any { return val() },OnChange:BindValue(func(s string) { picked = s; val(s) }),Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	tp.BindReactive(signal.Effect)
	root := tp.Root()

	// 点小时段 → 打开菜单
	segs := findAllByRole(root, "time-segment")
	if len(segs) == 0 {
		t.Fatal("无时段触发器")
	}
	hourSeg := segs[0]
	hourSeg.Dispatch("onClick", scene.EventContext{})
	tp.BindReactive(signal.Effect)
	root = tp.Root()

	// 菜单浮层用标准 popover 角色（脱流 + 锚点定位），不再用旧的 timepicker-menu。
	menu := findByGxRole(root, "popover")
	if menu == nil {
		t.Fatal("点时段后应弹出选项菜单（gx-role=popover）")
	}
	// 找到值为 "14" 的选项并点击
	options := findAllByRole(menu, "time-option")
	var target *scene.Node
	for _, o := range options {
		if containsStr(scene.TextBackend{}.Paint(o), "14") {
			target = o
			break
		}
	}
	if target == nil {
		t.Fatal("小时菜单应有 14 选项")
	}
	target.Dispatch("onClick", scene.EventContext{})
	if picked != "14:30" {
		t.Errorf("选小时后回传 = %q, want 14:30", picked)
	}
}

// TestTimePickerMenuOverlayProtocol 锁定时间菜单走标准浮层协议：
// gx-role=popover（脱流）+ gx-anchor 指向段的 gx-anchor-id，避免展开时推动布局。
func TestTimePickerMenuOverlayProtocol(t *testing.T) {
	tp := TimePicker(TimePickerProps{Value:func() any { return "09:30" },OnChange:BindValue(func(string) {}),Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	tp.BindReactive(signal.Effect)
	root := tp.Root()

	// 每个段触发器都应带唯一 gx-anchor-id。
	segs := findAllByRole(root, "time-segment")
	if len(segs) == 0 {
		t.Fatal("无时段触发器")
	}
	ids := map[string]bool{}
	for _, s := range segs {
		id, _ := s.Props["gx-anchor-id"].(string)
		if id == "" {
			t.Fatalf("段触发器缺少 gx-anchor-id: props=%v", s.Props)
		}
		if ids[id] {
			t.Fatalf("gx-anchor-id 不唯一: %q", id)
		}
		ids[id] = true
	}

	// 点小时段 → 菜单以 popover 角色出现，且 gx-anchor 指向某个段 anchor id。
	segs[0].Dispatch("onClick", scene.EventContext{})
	tp.BindReactive(signal.Effect)
	root = tp.Root()
	menu := findByGxRole(root, "popover")
	if menu == nil {
		t.Fatal("菜单应使用 gx-role=popover（脱流浮层）")
	}
	anchor, _ := menu.Props["gx-anchor"].(string)
	if anchor == "" {
		t.Fatal("菜单缺少 gx-anchor，无法锚定到段触发器")
	}
	if !ids[anchor] {
		t.Fatalf("菜单 gx-anchor=%q 未指向任何段 gx-anchor-id", anchor)
	}
	if place, _ := menu.Props["gx-placement"].(string); place == "" {
		t.Error("菜单缺少 gx-placement 定位")
	}
}

func TestSegmentValues(t *testing.T) {
	if got := segmentValues(segHour, false); len(got) != 24 || got[0] != 0 || got[23] != 23 {
		t.Errorf("24 小时段 = %v", got)
	}
	if got := segmentValues(segHour, true); len(got) != 12 || got[0] != 1 || got[11] != 12 {
		t.Errorf("12 小时段 = %v", got)
	}
	if got := segmentValues(segMinute, false); len(got) != 60 {
		t.Errorf("分钟段应有 60 个值, got %d", len(got))
	}
}

// TestTimePickerOutsideClickClosesMenu 回归：TimePicker 的段菜单弹出后，
// 必须挂一层带 onClick 的全屏 scrim，点击外部（scrim）应关闭菜单。
// 旧实现菜单用 gx-role=popover 但无 scrim，点外部不关——与 Select/Popover
// 的「点外部关闭」契约不一致，用户反馈「下拉框弹出后点其他地方没消失」。
func TestTimePickerOutsideClickClosesMenu(t *testing.T) {
	val := signal.New("09:30")
	tp := TimePicker(TimePickerProps{Value:func() any { return val() },OnChange:BindValue(func(string) {}),Width:Signal.New(""),Tone:Signal.New(""),Placeholder:Signal.New(""),})
	tp.BindReactive(signal.Effect)
	root := tp.Root()

	segs := findAllByRole(root, "time-segment")
	if len(segs) == 0 {
		t.Fatal("无时段触发器")
	}
	// 点小时段 → 弹出菜单
	segs[0].Dispatch("onClick", scene.EventContext{})
	tp.BindReactive(signal.Effect)
	root = tp.Root()

	if findByGxRole(root, "popover") == nil {
		t.Fatal("点时段后应弹出菜单浮层")
	}
	scrim := findByGxRole(root, "scrim")
	if scrim == nil {
		t.Fatal("菜单打开时必须有全屏 scrim 遮罩（承接点外部关闭）")
	}
	if scrim.Handler("onClick") == nil {
		t.Fatal("scrim 必须绑定 onClick 以关闭菜单")
	}

	// 点 scrim（外部）→ 菜单关闭
	scrim.Dispatch("onClick", scene.EventContext{})
	tp.BindReactive(signal.Effect)
	root = tp.Root()
	if findByGxRole(root, "popover") != nil {
		t.Error("点击 scrim 后菜单应关闭")
	}
	if findByGxRole(root, "scrim") != nil {
		t.Error("菜单关闭后 scrim 应卸载")
	}
}
