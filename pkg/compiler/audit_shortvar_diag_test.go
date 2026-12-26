package compiler

import (
	"testing"
)

// 第三轮复核测试质量：Go 中同一作用域再次使用 := 但没有任何新变量时非法
// （no new variables on left side of :=）。编译器诊断通道应给出 no-new-variables。
func TestAudit_ShortVarNoNewVariablesDiagnosed(t *testing.T) {
	illegal := []struct {
		name string
		src  string
	}{
		{"same-scope-repeat", "package p\nfunc test() {\n\tx := 1\n\tx := 2\n\tprintln(x)\n}\n"},
		{"shadow-sig-repeat", "package p\nsig x = 1\nfunc test() {\n\tx := 10\n\tx := x + 1\n\tprintln(x)\n}\n"},
	}
	for _, c := range illegal {
		t.Run(c.name, func(t *testing.T) {
			diags := Diagnose(Parse(c.src))
			found := false
			for _, d := range diags {
				if d.Code == "no-new-variables" {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("非法重复短声明应报 no-new-variables，got=%v", diags)
			}
		})
	}
}

// 合法场景不得误报：至少声明一个新变量、不同块遮蔽、遮蔽外层 sig、普通赋值。
func TestAudit_ShortVarLegalNoFalseDiag(t *testing.T) {
	legal := []struct {
		name string
		src  string
	}{
		{"new-var-in-multi-lhs", "package p\nfunc test() {\n\tx := 1\n\tx, y := 2, 3\n\tprintln(x, y)\n}\n"},
		{"inner-block-shadow", "package p\nfunc test() {\n\tx := 1\n\t{\n\t\tx := 2\n\t\tprintln(x)\n\t}\n\tprintln(x)\n}\n"},
		{"shadow-outer-sig", "package p\nsig x = 1\nfunc test() {\n\tx := 10\n\tprintln(x)\n}\n"},
		{"plain-assign", "package p\nfunc test() {\n\tx := 1\n\tx = 2\n\tprintln(x)\n}\n"},
		// for 头部短声明（init / range）由 collectForInit 登记，遍历下探到
		// ForInit NAssign 子节点时不得再走 collectShortVarDecl 重复判定——
		// 否则 range 循环变量全部「已存在」，整类 for-range 被误报。
		{"for-range-short-decl", "package p\nfunc test(xs []int) {\n\tfor _, v := range xs {\n\t\tprintln(v)\n\t}\n}\n"},
		{"for-range-kv-reassign", "package p\nfunc test(xs []int) {\n\tfor i, v := range xs {\n\t\tv = i + 1\n\t\tprintln(v)\n\t}\n}\n"},
		{"for-range-body-new-var", "package p\nfunc test(xs []int) {\n\tfor _, v := range xs {\n\t\ty := v + 1\n\t\tprintln(y)\n\t}\n}\n"},
		{"for-init-counter", "package p\nfunc test(n int) {\n\tfor i := 0; i < n; i++ {\n\t\tprintln(i)\n\t}\n}\n"},
	}
	for _, c := range legal {
		t.Run(c.name, func(t *testing.T) {
			diags := Diagnose(Parse(c.src))
			for _, d := range diags {
				if d.Code == "no-new-variables" {
					t.Errorf("合法短声明不应报 no-new-variables，got=%v", diags)
				}
			}
		})
	}
}
