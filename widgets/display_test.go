package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
)

func TestTextAndHeading(t *testing.T) {
	txt := scene.TextBackend{}.Paint(Text(TextProps{
		Value: Signal.New("hello"), Tone: Signal.New("success"), Size: Signal.New("16"),
		Weight: Signal.New("normal"), Align: Signal.New(""),
	}).Root())
	if !containsStr(txt, "hello") {
		t.Errorf("Text 应渲染文本: %q", txt)
	}
	h := scene.TextBackend{}.Paint(Heading(HeadingProps{
		Value: Signal.New("标题"), Level: Signal.New(1), Tone: Signal.New(""),
	}).Root())
	if !containsStr(h, "标题") {
		t.Errorf("Heading 应渲染标题: %q", h)
	}
	// level=1 字号 26
	if got := findAttrDeep(Heading(HeadingProps{Value: Signal.New("X"), Level: Signal.New(1), Tone: Signal.New("")}).Root(), "font-size"); got != "26" {
		t.Errorf("h1 字号 = %v, want 26", got)
	}
}

func TestAvatar(t *testing.T) {
	a := Avatar(AvatarProps{Name:Signal.New("Alice"),Tone:Signal.New("purple"),Text:Signal.New(""),Size:Signal.New(float64(40)),})
	node := findByRole(a.Root(), "avatar")
	if node == nil {
		t.Fatal("未生成 avatar 节点")
	}
	if got := node.Props["bg"]; got != tones["purple"] {
		t.Errorf("头像底色 = %v, want %v", got, tones["purple"])
	}
	txt := scene.TextBackend{}.Paint(a.Root())
	if !containsStr(txt, "A") {
		t.Errorf("头像应显示首字母 A: %q", txt)
	}
}

func TestStat(t *testing.T) {
	inst := Stat(StatProps{
		Label: Signal.New("访问量"), Value: Signal.New("12,345"), Delta: Signal.New("+8%"),
		Tone: Signal.New("green"), Width: Signal.New(""),
	})
	txt := scene.TextBackend{}.Paint(inst.Root())
	for _, s := range []string{"访问量", "12,345", "+8%"} {
		if !containsStr(txt, s) {
			t.Errorf("Stat 应包含 %q: %q", s, txt)
		}
	}
	if findByRole(inst.Root(), "stat") == nil {
		t.Error("缺少 stat 角色节点")
	}
}

func TestStatNoDelta(t *testing.T) {
	inst := Stat(StatProps{
		Label: Signal.New("L"), Value: Signal.New("V"), Delta: Signal.New(""),
		Tone: Signal.New(""), Width: Signal.New(""),
	})
	// 无 delta 时 N=2，不应报错且文本完整。
	txt := scene.TextBackend{}.Paint(inst.Root())
	if !containsStr(txt, "L") || !containsStr(txt, "V") {
		t.Errorf("无 delta 的 Stat 文本 = %q", txt)
	}
}

func TestTag(t *testing.T) {
	tag := Tag(TagProps{
		Label: Signal.New("已发布"), Tone: Signal.New("green"), Outline: Signal.New(true),
	})
	n := findByRole(tag.Root(), "tag")
	if n == nil {
		t.Fatal("未生成 tag 节点")
	}
	if got := n.Props["color"]; got != tones["green"] {
		t.Errorf("描边 Tag 文字色 = %v, want %v", got, tones["green"])
	}
}

func TestAlert(t *testing.T) {
	inst := Alert(AlertProps{
		Title: Signal.New("注意"), Message: Signal.New("这是一条警告"),
		Tone: Signal.New("orange"), Width: Signal.New(""),
	})
	txt := scene.TextBackend{}.Paint(inst.Root())
	if !containsStr(txt, "注意") || !containsStr(txt, "这是一条警告") {
		t.Errorf("Alert 文本 = %q", txt)
	}
	if findByRole(inst.Root(), "alert") == nil {
		t.Error("缺少 alert 角色节点")
	}
}

func TestEmptyStateAndSkeleton(t *testing.T) {
	e := EmptyState(EmptyStateProps{
		Icon: Signal.New(""), Title: Signal.New("暂无数据"),
		Description: Signal.New("稍后再来"), Width: Signal.New(""),
	})
	if findByRole(e.Root(), "empty") == nil {
		t.Error("缺少 empty 角色节点")
	}
	s := Skeleton(SkeletonProps{Tone: Signal.New(""), Width: Signal.New("120"), Height: Signal.New("20"), Radius: Signal.New(RadiusXSmall)})
	n := findByRole(s.Root(), "skeleton")
	if n == nil {
		t.Fatal("未生成 skeleton 节点")
	}
	if n.Props["width"] != "120" || n.Props["height"] != "20" {
		t.Errorf("skeleton 尺寸错误: %+v", n.Props)
	}
}

func TestSpinner(t *testing.T) {
	if findByRole(Spinner(SpinnerProps{Tone:Signal.New("info"),Size:Signal.New(float64(24)),}).Root(), "spinner") == nil {
		t.Error("缺少 spinner 角色节点")
	}
}

// findAttrDeep 深度优先查找第一个指定属性。
func findAttrDeep(n *scene.Node, key string) string {
	if n == nil {
		return ""
	}
	if v, ok := n.Props[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	for _, c := range n.Children {
		if got := findAttrDeep(c, key); got != "" {
			return got
		}
	}
	return ""
}
