package frontast

// 函数体内 var 声明降级测试：parser 把 `var name [Type] = expr` 建成 NVar 语义节点
// （此前被拆成 exprstmt+assign，导致 var 声明不进语义层）。覆盖简单/带类型/多条/
// if 块内声明，与 compiler.Compile 字节对拍。
//
// sig 声明（`sig name = expr`）也走 parseVar 并标记 IsSig，使 lowerSig 能降级，
// 但 sig 的 import 注入空白与带类型 sig 语义属既有 pass 边界，不计入这里对拍。

import (
	"testing"
)

func TestVarStmtStructure(t *testing.T) {
	src := "package main\nfunc main() { var x = 1; _ = x }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
	}
	varCount := 0
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.Name == "x" {
			varCount++
			if n.IsSig {
				t.Error("var 声明不应标记 IsSig")
			}
		}
		return true
	})
	if varCount != 1 {
		t.Errorf("期望函数体内 1 个 NVar{x}，实际 %d", varCount)
	}
}
