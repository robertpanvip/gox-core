package frontast

import (
	"strings"
	"testing"
)

// TestEmitterDestructureParity 对拍 compiler（token 级忽略空白）：解构降级产物一致。
func TestEmitterDestructureParity(t *testing.T) {
	cases := []string{
		"package p\ntype P struct{ pub Name string; pub Age int }\nfunc f(p P){ { Name, Age } := p; _, _ = Name, Age }\n",
		"package p\ntype P struct{ pub Name string; pub Age int }\nfunc f(p P){ var { Name, Age } = p; _, _ = Name, Age }\n",
		"package p\ntype P struct{ pub Name string }\nfunc f(p P){ { Name } := p; _ = Name }\n",
		"package p\ntype P struct{ pub Name string }\nfunc f(){ { Name } := getP(); _ = Name }\n",
		"package p\ntype P struct{ pub Name string; pub Age int }\nfunc f(){ { Name, Age } := getP(); _, _ = Name, Age }\n",
		"package p\ntype P struct{ pub Name string; pub Age int; pub X bool }\nfunc f(p P){ var { Name, Age, X } = p; _, _, _ = Name, Age, X }\n",
		"package p\ntype P struct{ pub Name string }\nfunc f(){ { Name } := get().P(); _ = Name }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterDestructureFragments 验证关键改写片段：每行一个字段赋值、复杂右值存临时。
func TestEmitterDestructureFragments(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{
			"package p\ntype P struct{ pub Name string; pub Age int }\nfunc f(p P){ { Name, Age } := p; _, _ = Name, Age }\n",
			[]string{"Name := p.Name", "Age := p.Age"},
		},
		{
			"package p\ntype P struct{ pub Name string; pub Age int }\nfunc f(p P){ var { Name, Age } = p; _, _ = Name, Age }\n",
			[]string{"var Name = p.Name", "var Age = p.Age"},
		},
		{
			"package p\ntype P struct{ pub Name string }\nfunc f(){ { Name } := getP(); _ = Name }\n",
			[]string{":= getP()", "Name := __gx_ds_"},
		},
	}
	for _, tc := range cases {
		got := GenerateGoFromTree(Parse(tc.src))
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("缺少片段 %q\n src=%q\n got=%q", w, tc.src, got)
			}
		}
	}
}

// TestEmitterDestructureReadOnly 验证解构降级不改树（含修改分号边界后）。
func TestEmitterDestructureReadOnly(t *testing.T) {
	for _, src := range []string{
		"package p\ntype P struct{ pub Name string; pub Age int }\nfunc f(p P){ { Name, Age } := p; _, _ = Name, Age }\n",
		"package p\ntype P struct{ pub Name string }\nfunc f(){ { Name } := getP(); _ = Name }\n",
	} {
		root := Parse(src)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != src {
			t.Errorf("树被改动: src=%q print=%q", src, got)
		}
	}
}

// TestDestructureStmtBoundary 验证解构节点在分号处结束、不吞后续语句（parser 边界修复）。
func TestDestructureStmtBoundary(t *testing.T) {
	src := "package p\ntype P struct{ pub Name string }\nfunc f(p P){ { Name } := p; _ = Name }\n"
	root := Parse(src)
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind == NDestructure {
			found = true
			flat := nodeFlatText(n)
			if strings.Contains(flat, "_ = Name") {
				t.Errorf("解构节点吞了后续语句: %q", flat)
			}
			if strings.TrimSpace(flat) != "{ Name } := p" {
				t.Errorf("解构节点文本异常: %q", flat)
			}
		}
		return true
	})
	if !found {
		t.Error("未建立 NDestructure 节点")
	}
}
