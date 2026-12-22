package compiler

import (
	"sort"
	"strings"
	"testing"
)

// 本文件复现第二轮复核残留问题 #1：局部 const / type 的声明可见性。
// Go 词法作用域里，局部 const/type 与局部 var 一样，从【声明结束处】才生效，
// 而不是从整个函数块开始生效。声明前引用应绑定到外层同名符号。

// collectNamedIdents 按源码位置返回所有名为 name 的 NIdent 叶。
func collectNamedIdents(root *Node, name string) []*Node {
	var out []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == name {
			out = append(out, n)
		}
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}

// splitDeclAndRef 把同名标识符拆成声明名叶与引用叶（各按位置排序）。
func splitDeclAndRef(r *Resolver, ns []*Node) (decls, refs []*Node) {
	for _, n := range ns {
		if r.IsDeclName(n) {
			decls = append(decls, n)
		} else {
			refs = append(refs, n)
		}
	}
	return decls, refs
}

func TestAudit_LocalConstDeclFrom(t *testing.T) {
	src := "package p\nconst value = 100\nfunc test() {\n\tprintln(value)\n\tconst value = 200\n\tprintln(value)\n}\n"
	root := Parse(src)
	r := Resolve(root)
	decls, refs := splitDeclAndRef(r, collectNamedIdents(root, "value"))
	if len(decls) != 2 || len(refs) != 2 {
		t.Fatalf("期望 2 个声明 + 2 个引用，实际 decls=%d refs=%d", len(decls), len(refs))
	}
	if decls[0].Bind == nil || decls[1].Bind == nil {
		t.Fatalf("声明名叶未绑定")
	}
	pkgBind, localBind := decls[0].Bind, decls[1].Bind
	if pkgBind.Scope != r.File {
		t.Fatalf("首个 decl 应为包级声明")
	}
	if localBind.Scope == r.File {
		t.Fatalf("第二个 decl 应为局部声明")
	}
	if refs[0].Bind != pkgBind {
		t.Errorf("局部 const 声明前的引用应绑定包级 value，实际绑定 %s (scope=%p, declFrom=%d)",
			refs[0].Bind.Kind, refs[0].Bind.Scope, refs[0].Bind.DeclFrom)
	}
	if refs[1].Bind != localBind {
		t.Errorf("局部 const 声明后的引用应绑定局部 value，实际绑定 %s (scope=%p, declFrom=%d)",
			refs[1].Bind.Kind, refs[1].Bind.Scope, refs[1].Bind.DeclFrom)
	}
}

func TestAudit_LocalTypeDeclFrom(t *testing.T) {
	src := "package p\ntype T int\nfunc test() {\n\tvar x T\n\ttype T string\n\tvar y T\n\t_, _ = x, y\n}\n"
	root := Parse(src)
	r := Resolve(root)
	decls, refs := splitDeclAndRef(r, collectNamedIdents(root, "T"))
	if len(decls) != 2 || len(refs) != 2 {
		t.Fatalf("期望 2 个类型声明 + 2 个类型引用，实际 decls=%d refs=%d", len(decls), len(refs))
	}
	pkgBind, localBind := decls[0].Bind, decls[1].Bind
	if pkgBind == nil || localBind == nil || pkgBind.Scope != r.File || localBind.Scope == r.File {
		t.Fatalf("声明绑定异常: pkg=%v local=%v", pkgBind, localBind)
	}
	if refs[0].Bind != pkgBind {
		t.Errorf("局部 type 声明前的引用应绑定包级 T，实际绑定 scope=%p declFrom=%d",
			refs[0].Bind.Scope, refs[0].Bind.DeclFrom)
	}
	if refs[1].Bind != localBind {
		t.Errorf("局部 type 声明后的引用应绑定局部 T，实际绑定 scope=%p declFrom=%d",
			refs[1].Bind.Scope, refs[1].Bind.DeclFrom)
	}
}

// 组合场景：包级 sig 与局部 const 同名。声明前引用应读包级 sig（补 ()），
// 声明后引用读局部 const（不补 ()）。生成产物应恰好 1 次 value()。
func TestAudit_LocalConstShadowsOuterSig(t *testing.T) {
	src := "package p\nsig value = 100\nfunc test() {\n\tprintln(value)\n\tconst value = 200\n\tprintln(value)\n}\n"
	got := GenerateGoFromTree(Parse(src))
	if n := strings.Count(got, "value()"); n != 1 {
		t.Errorf("局部 const 声明前引用应读外层 sig：期望 1 次 value()，实际 %d 次\n%s", n, got)
	}
}
