package probe

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

func TestBuildScene(t *testing.T) {
	s := SceneNode{Kind: "div", Name: "root", Children: []SceneNode{
		{Kind: "text", Text: "Hello"},
		{Kind: "span", Props: map[string]string{"color": "#f00", "flex": "1"}},
	}}
	n := BuildScene(s)
	if n.Kind != "div" || n.Props["gx-name"] != "root" {
		t.Fatalf("root = %+v props=%v", n, n.Props)
	}
	if len(n.Children) != 2 || n.Children[0].Text != "Hello" {
		t.Fatalf("children = %+v", n.Children)
	}
	if n.Children[1].Props["color"] != "#f00" {
		t.Fatalf("span props = %v", n.Children[1].Props)
	}
}

func TestBuildTreeAndAssert(t *testing.T) {
	root := BuildScene(SceneNode{Kind: "div", Name: "card", Props: map[string]string{"width": "180", "bg": "#f43f5e"}, Children: []SceneNode{
		{Kind: "text", Text: "Buy now"},
	}})
	// 分配稳定 ID（模拟 host）
	var id gxscene.NodeID = 1; assignIDs(root, &id)
	boxOf := func(id gxscene.NodeID) (Rect, Rect, bool, bool) {
		return Rect{X: 40, Y: 51, W: 180, H: 90}, Rect{}, false, true
	}
	tree := BuildTree(root, boxOf, 0)
	snap := &Snapshot{Backend: "test", Tree: tree}

	tests := []struct {
		a    Assertion
		want bool
	}{
		{Assertion{Kind: "text", Text: "Buy now"}, true},
		{Assertion{Kind: "text", Text: "Missing"}, false},
		{Assertion{Kind: "exists", Node: "card"}, true},
		{Assertion{Kind: "exists", Node: "nope"}, false},
		{Assertion{Kind: "attrs", Node: "card", Attr: "bg", Value: "#f43f5e"}, true},
		{Assertion{Kind: "attrs", Node: "card", Attr: "bg", Value: "#00ff00"}, false},
		{Assertion{Kind: "node", Node: "card"}, true},
	}
	x, y, w, h := 40.0, 51.0, 180.0, 90.0
	tests = append(tests,
		struct {
			a    Assertion
			want bool
		}{Assertion{Kind: "rect", Node: "card", X: &x, Y: &y, W: &w, H: &h, Tol: 1}, true},
	)
	for i, tt := range tests {
		got := AssertOne(snap, tt.a)
		if got.OK != tt.want {
			t.Errorf("case %d %+v: OK=%v want=%v detail=%s", i, tt.a, got.OK, tt.want, got.Detail)
		}
	}
}

func TestFindNodesPrecedence(t *testing.T) {
	root := BuildScene(SceneNode{Kind: "div", Children: []SceneNode{
		{Kind: "div", Name: "target", Text: "hello"},
		{Kind: "target"},
	}})
	var id gxscene.NodeID = 1; assignIDs(root, &id)
	tree := BuildTree(root, nil, 0)
	// name 精确匹配优先
	got := FindNodes(tree, "target")
	if len(got) == 0 || got[0].Name != "target" {
		t.Fatalf("FindNodes = %+v", got)
	}
}

func TestDiffPixels(t *testing.T) {
	dir := t.TempDir()
	wa, ga := filepath.Join(dir, "want.png"), filepath.Join(dir, "got.png")
	writePNG(t, wa, 4, 4, color.RGBA{255, 0, 0, 255})
	writePNG(t, ga, 4, 4, color.RGBA{255, 0, 0, 255})
	d := DiffPixels(wa, ga, 0, 10)
	if !d.Equal || d.Mismatch != 0 {
		t.Fatalf("identical images diff = %+v", d)
	}
	// 改一个像素
	writePNG(t, ga, 4, 4, color.RGBA{0, 0, 255, 255})
	d = DiffPixels(wa, ga, 0, 10)
	if d.Equal || d.Mismatch == 0 {
		t.Fatalf("different images diff = %+v", d)
	}
	if d.Total != 16 || d.Mismatch > 16 {
		t.Fatalf("diff stats = %+v", d)
	}
}

func TestDiffTree(t *testing.T) {
	root := BuildScene(SceneNode{Kind: "div", Name: "card", Children: []SceneNode{{Kind: "text", Text: "Hi"}}})
	var id gxscene.NodeID = 1; assignIDs(root, &id)
	boxOf := func(gxscene.NodeID) (Rect, Rect, bool, bool) { return Rect{W: 100, H: 50}, Rect{}, false, true }
	a := &Snapshot{Tree: BuildTree(root, boxOf, 0)}
	b := &Snapshot{Tree: BuildTree(root, boxOf, 0)}
	if d := DiffTree(a, b, 1); !d.Equal {
		t.Fatalf("identical tree diff = %+v", d)
	}
	// 改文本
	root2 := BuildScene(SceneNode{Kind: "div", Name: "card", Children: []SceneNode{{Kind: "text", Text: "Bye"}}})
	var id2 gxscene.NodeID = 1; assignIDs(root2, &id2)
	b2 := &Snapshot{Tree: BuildTree(root2, boxOf, 0)}
	if d := DiffTree(a, b2, 1); d.Equal || d.Mismatch == 0 {
		t.Fatalf("changed tree diff = %+v", d)
	}
}

func TestTextAtPositionalAssertion(t *testing.T) {
	// 两个不同区域的文本节点（模拟 REQUESTS=42 与 THROUGHPUT=84）。
	root := BuildScene(SceneNode{Kind: "div", Children: []SceneNode{
		{Kind: "text", Text: "42"},
		{Kind: "text", Text: "84"},
	}})
	var id gxscene.NodeID = 1
	assignIDs(root, &id)
	// BuildScene 给节点分配高位 ID，故按文本匹配分配 box（不依赖具体 ID 值）。
	boxByText := map[string]Rect{
		"42": {X: 44, Y: 148, W: 164, H: 45},
		"84": {X: 254, Y: 148, W: 164, H: 45},
	}
	idToBox := make(map[gxscene.NodeID]Rect)
	var collect func(*gxscene.Node)
	collect = func(n *gxscene.Node) {
		if b, ok := boxByText[n.Text]; ok {
			idToBox[n.ID] = b
		}
		for _, c := range n.Children {
			collect(c)
		}
	}
	collect(root)
	boxOf := func(nid gxscene.NodeID) (Rect, Rect, bool, bool) {
		if b, ok := idToBox[nid]; ok {
			return b, Rect{}, false, true
		}
		return Rect{}, Rect{}, false, false
	}
	snap := &Snapshot{Tree: BuildTree(root, boxOf, 0)}
	// 左侧坐标命中 42，右侧命中 84。
	if got, ok := TextAt(snap.Tree, 100, 160); !ok || got != "42" {
		t.Fatalf("左侧文本 = %q ok=%v want 42", got, ok)
	}
	if got, ok := TextAt(snap.Tree, 300, 160); !ok || got != "84" {
		t.Fatalf("右侧文本 = %q ok=%v want 84", got, ok)
	}
	if !AssertTextAt(snap, 100, 160, "42").OK {
		t.Fatal("位置断言 42 应通过")
	}
	if AssertTextAt(snap, 100, 160, "84").OK {
		t.Fatal("位置断言错值应失败")
	}
	// 空白区域断言无文本。
	if !AssertTextAt(snap, 600, 600, "").OK {
		t.Fatal("空白区域应断言无文本")
	}
}

func TestPropAt(t *testing.T) {
	root := BuildScene(SceneNode{Kind: "div", Children: []SceneNode{
		{Kind: "span", Name: "a", Props: map[string]string{"color": "#fff"}},
		{Kind: "span", Name: "b", Props: map[string]string{"color": "#000"}},
	}})
	idToBox := make(map[gxscene.NodeID]Rect)
	var collect func(*gxscene.Node)
	collect = func(n *gxscene.Node) {
		if n.Props != nil {
			switch n.Props["gx-name"] {
			case "a":
				idToBox[n.ID] = Rect{X: 0, Y: 0, W: 50, H: 20}
			case "b":
				idToBox[n.ID] = Rect{X: 100, Y: 0, W: 50, H: 20}
			}
		}
		for _, c := range n.Children {
			collect(c)
		}
	}
	collect(root)
	boxOf := func(nid gxscene.NodeID) (Rect, Rect, bool, bool) {
		if b, ok := idToBox[nid]; ok {
			return b, Rect{}, false, true
		}
		return Rect{}, Rect{}, false, false
	}
	snap := &Snapshot{Tree: BuildTree(root, boxOf, 0)}
	if c, ok := PropAt(snap.Tree, 10, 10, "color"); !ok || c != "#fff" {
		t.Fatalf("a 处 color = %q ok=%v want #fff", c, ok)
	}
	if c, ok := PropAt(snap.Tree, 110, 10, "color"); !ok || c != "#000" {
		t.Fatalf("b 处 color = %q ok=%v want #000", c, ok)
	}
	if _, ok := PropAt(snap.Tree, 110, 10, "bg"); ok {
		t.Fatal("不存在的属性应返回 ok=false")
	}
}

func TestDiffTreeByOrder(t *testing.T) {
	// 无 gx-name 的真实 app 形态：节点 ID 每次不同，只能按顺序对齐。
	mk := func(texts ...string) *Snapshot {
		children := make([]SceneNode, 0, len(texts))
		for _, s := range texts {
			children = append(children, SceneNode{Kind: "text", Text: s})
		}
		root := BuildScene(SceneNode{Kind: "div", Children: children})
		var id gxscene.NodeID = 1
		assignIDs(root, &id)
		boxOf := func(gxscene.NodeID) (Rect, Rect, bool, bool) { return Rect{W: 100, H: 50}, Rect{}, false, true }
		return &Snapshot{Tree: BuildTree(root, boxOf, 0)}
	}
	a := mk("File", "Edit", "View")
	b := mk("File", "Edit", "View")
	if d := DiffTreeByOrder(a, b, 1); !d.Equal {
		t.Fatalf("相同结构应按顺序一致: %+v", d)
	}
	// 不同 ID（模拟全局递增分配）不应影响顺序对齐。
	for _, n := range FlattenTree(b.Tree) {
		n.ID = n.ID + "x"
	}
	if d := DiffTreeByOrder(a, b, 1); !d.Equal {
		t.Fatalf("ID 变化不应影响顺序对齐: %+v", d)
	}
	// 文本变化应被抓出。
	c := mk("File", "EDIT", "View")
	if d := DiffTreeByOrder(a, c, 1); d.Equal || d.Mismatch == 0 {
		t.Fatalf("文本变化应被抓出: %+v", d)
	}
	// 节点数变化应被抓出。
	d4 := mk("File", "Edit")
	if d := DiffTreeByOrder(a, d4, 1); d.Equal || d.Error == "" {
		t.Fatalf("节点数变化应被抓出: %+v", d)
	}
	// 不稳定属性可按键忽略：构造一个只在 gx-anchor-id 上不同的树。
	var id3 gxscene.NodeID = 1
	root3 := BuildScene(SceneNode{Kind: "div", Children: []SceneNode{{Kind: "text", Text: "File"}, {Kind: "text", Text: "Edit"}, {Kind: "text", Text: "View"}}})
	assignIDs(root3, &id3)
	root3.Children[0].Props = map[string]any{"gx-anchor-id": "popover-5"}
	snap3 := &Snapshot{Tree: BuildTree(root3, nil, 0)}
	root4 := BuildScene(SceneNode{Kind: "div", Children: []SceneNode{{Kind: "text", Text: "File"}, {Kind: "text", Text: "Edit"}, {Kind: "text", Text: "View"}}})
	var id4 gxscene.NodeID = 1
	assignIDs(root4, &id4)
	root4.Children[0].Props = map[string]any{"gx-anchor-id": "popover-9"}
	snap4 := &Snapshot{Tree: BuildTree(root4, nil, 0)}
	if d := DiffTreeByOrder(snap3, snap4, 1); d.Equal {
		t.Fatal("gx-anchor-id 差异应默认被比较")
	}
	if d := DiffTreeByOrder(snap3, snap4, 1, "gx-anchor-id"); !d.Equal {
		t.Fatalf("忽略 gx-anchor-id 后应一致: %+v", d)
	}
}

func TestSha256File(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	os.WriteFile(p, []byte("hello"), 0644)
	h1, err := Sha256File(p)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := Sha256File(p)
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("sha256 = %q %q", h1, h2)
	}
}

func assignIDs(n *gxscene.Node, next *gxscene.NodeID) {
	if n.ID == 0 {
		n.ID = gxscene.NodeID(*next)
		*next++
	}
	for _, c := range n.Children {
		assignIDs(c, next)
	}
}

func writePNG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
