package probe

// defect_injection_test.go：验证断言不是「永远通过」——人为注入缺陷，
// 确认文本丢失、节点缺失、布局崩溃三类真实缺陷都会被断言抓住。
// 这是对「测试有效性」本身的测试（meta-test），防止回归套件变成橡皮图章。

import (
	"strings"
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

func defectFixture(t *testing.T) *Snapshot {
	t.Helper()
	root := BuildScene(SceneNode{Kind: "div", Name: "screen", Props: map[string]string{"bg": "#fff"}, Children: []SceneNode{
		{Kind: "text", Text: "File"},
		{Kind: "text", Text: "Edit"},
		{Kind: "text", Text: "View"},
	}})
	var id gxscene.NodeID = 1
	assignIDs(root, &id)
	boxOf := func(gxscene.NodeID) (Rect, Rect, bool, bool) {
		return Rect{X: 10, Y: 20, W: 300, H: 200}, Rect{}, false, true
	}
	return &Snapshot{Tree: BuildTree(root, boxOf, 0)}
}

func TestDefectInjection_TextLossIsCaught(t *testing.T) {
	snap := defectFixture(t)
	// 基线：完整文本应通过。
	ok, _ := AssertAllPass(AssertAll(snap, textAssertions("File", "Edit", "View")))
	if !ok {
		t.Fatal("基线文本断言应通过")
	}
	// 注入缺陷：删除全部文本节点（模拟 GPU 丢字）。
	for _, n := range FlattenTree(snap.Tree) {
		if n.Kind == "text" {
			n.Text = ""
		}
	}
	ok, detail := AssertAllPass(AssertAll(snap, textAssertions("File", "Edit", "View")))
	if ok {
		t.Fatal("文字丢失缺陷未被抓住——文本断言失效！")
	}
	if !strings.Contains(detail, "File") {
		t.Fatalf("失败详情应指出缺失文本: %s", detail)
	}
}

func TestDefectInjection_MissingNodeIsCaught(t *testing.T) {
	snap := defectFixture(t)
	ok, _ := AssertAllPass([]AssertResult{AssertOne(snap, Assertion{Kind: "exists", Node: "screen"})})
	if !ok {
		t.Fatal("基线节点应存在")
	}
	// 注入缺陷：改名屏幕节点。
	for _, n := range FlattenTree(snap.Tree) {
		if n.Name == "screen" {
			n.Name = "gone"
		}
	}
	ok, _ = AssertAllPass([]AssertResult{AssertOne(snap, Assertion{Kind: "exists", Node: "screen"})})
	if ok {
		t.Fatal("节点缺失缺陷未被抓住——exists 断言失效！")
	}
}

func TestDefectInjection_LayoutCollapseIsCaught(t *testing.T) {
	snap := defectFixture(t)
	x, y, w, h := 10.0, 20.0, 300.0, 200.0
	a := Assertion{Kind: "rect", Node: "screen", X: &x, Y: &y, W: &w, H: &h, Tol: 1}
	if !AssertOne(snap, a).OK {
		t.Fatal("基线布局断言应通过")
	}
	// 注入缺陷：布局全塌到 0,0（典型布局崩溃）。
	for _, n := range FlattenTree(snap.Tree) {
		if n.Name == "screen" && n.Rect != nil {
			n.Rect.X, n.Rect.Y, n.Rect.W, n.Rect.H = 0, 0, 0, 0
		}
	}
	if AssertOne(snap, a).OK {
		t.Fatal("布局崩溃缺陷未被抓住——rect 断言失效！")
	}
}

func textAssertions(texts ...string) []Assertion {
	out := make([]Assertion, 0, len(texts))
	for _, s := range texts {
		out = append(out, Assertion{Kind: "text", Text: s})
	}
	return out
}
