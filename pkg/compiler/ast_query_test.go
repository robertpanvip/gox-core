package compiler

import "testing"

// 声明定位统一工具的边界测试：确保 gxcore 各处薄封装迁移后行为不变。
func TestFindDeclIdent(t *testing.T) {
	src := `package p
pub func Foo(a int) int { return a }
type T struct { Name string }
`
	root := Parse(src)
	fe := ParseContext(src)
	_ = root
	res := fe.Resolver

	// 1) 普通函数声明：绑定声明名叶应指向 "Foo"。
	if fn := res.File.Names["Foo"]; fn != nil {
		leaf := FindDeclIdent(fn, fe.Root)
		if leaf == nil || leaf.Name != "Foo" {
			t.Fatalf("FindDeclIdent(Foo) = %v, want leaf Foo", leaf)
		}
		if off := DeclIdentOffset(fn, fe.Root); off < 0 {
			t.Fatalf("DeclIdentOffset(Foo) = %d, want >= 0", off)
		}
	} else {
		t.Fatal("Foo binding not found")
	}

	// 2) 未找到的 Binding 安全返回 nil / -1。
	if leaf := FindDeclIdent(nil, fe.Root); leaf != nil {
		t.Fatalf("FindDeclIdent(nil) = %v, want nil", leaf)
	}
	if off := DeclIdentOffset(nil, fe.Root); off != -1 {
		t.Fatalf("DeclIdentOffset(nil) = %d, want -1", off)
	}
}

// 标识符定位：覆盖偏移取最短叶，与 Query 二分版同规则。
func TestFindIdentAt(t *testing.T) {
	src := `package p
pub func Foo() { let x = 1 }`
	root := Parse(src)
	// "Foo" 声明名叶的偏移起点。
	var fooOff int = -1
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == "Foo" && fooOff < 0 {
			fooOff = n.Tok.Pos.Offset
			return false
		}
		return true
	})
	if fooOff < 0 {
		t.Fatal("Foo offset not found")
	}
	leaf := FindIdentAt(root, fooOff+1)
	if leaf == nil || leaf.Name != "Foo" {
		t.Fatalf("FindIdentAt(Foo+1) = %v, want Foo", leaf)
	}
	if leaf := FindIdentAt(root, -1); leaf != nil {
		t.Fatalf("FindIdentAt(-1) = %v, want nil", leaf)
	}
}

// 名字锚点：结构化 View 优先。
func TestFindNodeRange(t *testing.T) {
	src := `package p
pub func Foo() {}`
	root := Parse(src)
	var fnNode *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc {
			if v, ok := n.View.(*FuncView); ok && v.Name != nil && v.Name.Name == "Foo" {
				fnNode = n
				return false
			}
		}
		return true
	})
	if fnNode == nil {
		t.Fatal("func Foo node not found")
	}
	start, end, ok := FindNodeRange(fnNode)
	if !ok || end <= start {
		t.Fatalf("FindNodeRange(Foo) = (%d,%d,%v), want ok range", start, end, ok)
	}
}
