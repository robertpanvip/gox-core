package gxcore

import (
	"strings"
	"testing"
)

// 复杂类型文本缺口复现（docs/24 §10.21）：
//   - resolveTypeRefDepth 对 Box[int] / map[K]V / chan T 系列返回 nil → 成员导航失效
//   - 泛型类型标注 goto-def 落在类型实参 int 而非构造子 Box
//   - methodSignature 对 chan 类型拼接成 chanint 粘连

const ctFooGx = "package foo\n\npub type Thing int\npub type Box[T any] struct { v T }\n\npub func (b Box[T]) Get() {}\n"

// TestComplexTypeResolve 白盒：复杂类型文本应解析到可导航类型键。
func TestComplexTypeResolve(t *testing.T) {
	src := ctFooGx
	w := NewWorkspace([]WSDoc{{URI: "file:///ct_res.gx", Src: src}})
	g := w.groupFor("file:///ct_res.gx")
	cases := []struct {
		in       string
		wantName string
	}{
		{"Box[int]", "Box"},
		{"map[string]Thing", "Thing"},
		{"chan Thing", "Thing"},
		{"<-chan Thing", "Thing"},
		{"chan<- Thing", "Thing"},
		{"[]Box[int]", "Box"},
		{"*Thing", "Thing"},
	}
	for _, c := range cases {
		k := w.resolveTypeRef(g, c.in, 0)
		if k == nil {
			t.Errorf("resolveTypeRef(%q) = nil, want name %q", c.in, c.wantName)
			continue
		}
		if k.name != c.wantName {
			t.Errorf("resolveTypeRef(%q) = %+v, want name %q", c.in, *k, c.wantName)
		}
	}
}

// TestComplexTypeMethodDefinition 泛型实例化变量的方法调用应跨包跳到 Box.Get。
func TestComplexTypeMethodDefinition(t *testing.T) {
	use := "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var b f.Box[int]\n    b.Get()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ct_foo.gx", Src: ctFooGx},
		{URI: "file:///ct_use.gx", Src: use},
	})
	lines := strings.Split(use, "\n")
	def := w.Definition("file:///ct_use.gx", 6, strings.Index(lines[6], "Get"))
	if def == nil || def.Name != "Get" || def.Loc.URI != "file:///ct_foo.gx" {
		t.Fatalf("泛型实例方法定义 = %+v, want ct_foo.gx Get", def)
	}
}

// TestComplexTypeCompletion 泛型实例化变量 b. 应补全 Box 的方法 Get。
func TestComplexTypeCompletion(t *testing.T) {
	use := "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var b f.Box[int]\n    b.\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ct_foo.gx", Src: ctFooGx},
		{URI: "file:///ct_comp.gx", Src: use},
	})
	lines := strings.Split(use, "\n")
	col := strings.Index(lines[6], "b.") + 2
	items := w.Completion("file:///ct_comp.gx", 6, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["Get"] {
		t.Fatalf("泛型实例补全应含 Get，得到 %+v", items)
	}
}

// TestComplexTypeAnnotationGotoDef 泛型类型标注光标在构造子 Box 上应跳到 type Box，
// 而非类型实参 int。
func TestComplexTypeAnnotationGotoDef(t *testing.T) {
	use := "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var b f.Box[int]\n    _ = b\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ct_foo.gx", Src: ctFooGx},
		{URI: "file:///ct_goto.gx", Src: use},
	})
	lines := strings.Split(use, "\n")
	col := strings.Index(lines[5], "Box")
	def := w.Definition("file:///ct_goto.gx", 5, col)
	if def == nil || def.Name != "Box" || def.Loc.URI != "file:///ct_foo.gx" {
		t.Fatalf("泛型构造子 goto-def = %+v, want ct_foo.gx Box", def)
	}
}

// TestComplexTypeSignatureExtraction 签名提取对复杂类型文本应规范化（无粘连）。
func TestComplexTypeSignatureExtraction(t *testing.T) {
	cases := []struct {
		decl string
		name string
		want string
	}{
		{"work(c chan int) chan string", "work", "(chan int)->chan string"},
		{"work(m map[string]int)", "work", "(map[string]int)->"},
		{"work(b Box[int]) *Box[int]", "work", "(Box[int])->*Box[int]"},
		{"work(x chan<- Thing) <-chan Thing", "work", "(chan<- Thing)-><-chan Thing"},
		{"work(x int, m map[K]V) bool", "work", "(int,map[K]V)->bool"},
	}
	for _, c := range cases {
		got := methodSignature(c.decl, 0, len(c.decl), c.name)
		if got != c.want {
			t.Errorf("methodSignature(%q) = %q, want %q", c.decl, got, c.want)
		}
	}
}

// TestComplexTypeAnnotationRefs map[K]V 的 K/V、泛型构造子都建引用节点。
func TestComplexTypeAnnotationRefs(t *testing.T) {
	src := "package app\n\nimport f \"mod.com/foo\"\n\ntype Key int\ntype Val int\n\nfunc run() {\n    var m map[Key]Val\n    _ = m\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///ct_refs.gx", Src: src}})
	lines := strings.Split(src, "\n")
	// line 8: "    var m map[Key]Val"
	for _, name := range []string{"Key", "Val"} {
		col := strings.Index(lines[8], name)
		def := w.Definition("file:///ct_refs.gx", 8, col)
		if def == nil || def.Name != name {
			t.Errorf("类型标注 %s 应可跳转定义，得到 %+v", name, def)
		}
	}
}

// TestComplexTypeGenericCtorRef 泛型构造子 Box 在类型标注上可跳转/references。
func TestComplexTypeGenericCtorRef(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ct_foo2.gx", Src: ctFooGx},
		{URI: "file:///ct_gref.gx", Src: "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var b f.Box[int]\n    _ = b\n}\n"},
	})
	use := "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var b f.Box[int]\n    _ = b\n}\n"
	lines := strings.Split(use, "\n")
	col := strings.Index(lines[5], "Box")
	def := w.Definition("file:///ct_gref.gx", 5, col)
	if def == nil || def.Name != "Box" || def.Loc.URI != "file:///ct_foo2.gx" {
		t.Fatalf("泛型构造子 Box 跳转 = %+v, want ct_foo2.gx Box", def)
	}
}
