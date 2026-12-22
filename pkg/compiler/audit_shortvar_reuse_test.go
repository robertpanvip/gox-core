package compiler

import (
	"testing"
)

// 第三轮复核 #1：同一作用域的短变量声明应【复用】已有同名 Binding，而非新建。
// Go 规则：本层 Names 已有同名变量时复用其 Binding（不改语义身份）；本层不存在时
// 才创建新 Binding（即使外层存在同名变量，也应遮蔽外层）。
//
// 当前实现 collectShortVarDecl 无条件 insertShadow，覆盖了 collectDecl 中本已正确
// 的 scope.insert（本层复用）语义，导致同一作用域内重复短声明产生两个不同 Binding。

func TestAudit_ShortVarSameScopeReusesBinding(t *testing.T) {
	src := "package p\nfunc test() {\n\tx := 1\n\tx := 2\n\tprintln(x)\n}\n"
	root := Parse(src)
	r := Resolve(root)
	xs := collectNamedIdents(root, "x") // 声明1、声明2（复用）、引用
	decls, refs := splitDeclAndRef(r, xs)
	if len(decls) != 2 || len(refs) != 1 {
		t.Fatalf("x 应有 2 个声明名叶与 1 个引用叶，实际 decls=%d refs=%d", len(decls), len(refs))
	}
	if decls[0].Bind == nil || decls[1].Bind == nil {
		t.Fatal("声明名叶应有 Bind")
	}
	if decls[0].Bind != decls[1].Bind {
		t.Errorf("同作用域短声明 x 应复用首次 Binding，实际为两个不同 Binding（%p vs %p）",
			decls[0].Bind, decls[1].Bind)
	}
	if refs[0].Bind != decls[0].Bind {
		t.Errorf("引用 x 应绑定首次声明的 Binding，实际 %p 期望 %p", refs[0].Bind, decls[0].Bind)
	}
	// 复用不改变变量种类（仍为普通变量，非 sig）。
	if decls[0].Bind.IsSig() {
		t.Error("局部短声明不应为 sig")
	}
}

func TestAudit_ShortVarMultiLHSReusesBinding(t *testing.T) {
	// 用户报告的确切形态：x, y := 2, 3 中的 x 是复用，y 是新变量。
	// 当前 parser 把 x 保留为表达式位、y := 2 建成 NAssign；无论哪种结构，
	// 两个 x 的 Binding 身份必须一致，且 y 有独立 Binding。
	src := "package p\nfunc test() {\n\tx := 1\n\tx, y := 2, 3\n\tprintln(x, y)\n}\n"
	root := Parse(src)
	r := Resolve(root)
	xs := collectNamedIdents(root, "x")
	if len(xs) != 3 {
		t.Fatalf("x 应出现 3 次，实际 %d", len(xs))
	}
	for i := 1; i < len(xs); i++ {
		if xs[i].Bind != xs[0].Bind {
			t.Errorf("第 %d 个 x 应复用首次 Binding（%p），实际 %p", i, xs[0].Bind, xs[i].Bind)
		}
	}
	ys := collectNamedIdents(root, "y")
	ydecls, yrefs := splitDeclAndRef(r, ys)
	if len(ydecls) != 1 || len(yrefs) != 1 {
		t.Fatalf("y 应有 1 个声明名叶与 1 个引用叶，实际 decls=%d refs=%d", len(ydecls), len(yrefs))
	}
	if ydecls[0].Bind == nil || ydecls[0].Bind == xs[0].Bind {
		t.Errorf("y 应有独立 Binding，实际 %v", ydecls[0].Bind)
	}
	if yrefs[0].Bind != ydecls[0].Bind {
		t.Errorf("引用 y 应绑定其声明，实际 %p 期望 %p", yrefs[0].Bind, ydecls[0].Bind)
	}
}

func TestAudit_ShortVarInnerBlockShadowsOuterBinding(t *testing.T) {
	// 内层块不存在同名变量，应创建新 Binding 遮蔽外层（外层 Binding 身份仍独立）。
	src := "package p\nfunc test() {\n\tx := 1\n\t{\n\t\tx := 2\n\t\tprintln(x)\n\t}\n\tprintln(x)\n}\n"
	root := Parse(src)
	r := Resolve(root)
	xs := collectNamedIdents(root, "x")
	decls, refs := splitDeclAndRef(r, xs)
	if len(decls) != 2 || len(refs) != 2 {
		t.Fatalf("x 应有 2 个声明名叶与 2 个引用叶，实际 decls=%d refs=%d", len(decls), len(refs))
	}
	if decls[0].Bind == decls[1].Bind {
		t.Error("嵌套块的短声明应创建新 Binding 遮蔽外层，不应复用")
	}
	if refs[0].Bind != decls[1].Bind || refs[1].Bind != decls[0].Bind {
		t.Errorf("内层引用应绑定内层声明、外层引用应绑定外层声明，实际 refs=%p,%p decls=%p,%p",
			refs[0].Bind, refs[1].Bind, decls[0].Bind, decls[1].Bind)
	}
}

func TestAudit_ShortVarReusePreservesOuterSigShadow(t *testing.T) {
	// 外层 sig 被局部短声明遮蔽；同作用域再复用时不得重新变回 sig。
	src := "package p\nsig x = 1\nfunc test() {\n\tx := 10\n\tx := x + 1\n\tprintln(x)\n}\n"
	root := Parse(src)
	r := Resolve(root)
	xs := collectNamedIdents(root, "x")
	var localDecls, localRefs []*Node
	for _, n := range xs {
		if n.Bind == nil || n.Bind.Scope == r.File {
			continue
		}
		if r.IsDeclName(n) {
			localDecls = append(localDecls, n)
		} else {
			localRefs = append(localRefs, n)
		}
	}
	if len(localDecls) != 2 || len(localRefs) != 2 {
		t.Fatalf("局部 x 应有 2 个声明名叶与 2 个引用叶，实际 decls=%d refs=%d", len(localDecls), len(localRefs))
	}
	if localDecls[0].Bind != localDecls[1].Bind {
		t.Error("同作用域复用 x 应共享 Binding")
	}
	if localDecls[0].Bind.IsSig() {
		t.Error("局部短声明遮蔽 sig 后不得变回 sig")
	}
	for _, ref := range localRefs {
		if ref.Bind != localDecls[0].Bind {
			t.Errorf("局部 x 引用应绑定局部声明，实际 %p 期望 %p", ref.Bind, localDecls[0].Bind)
		}
	}
}
