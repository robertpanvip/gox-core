package compiler

import (
	"testing"
)

// TestForRangeSemantics 验证 for-range 的三件事（评审 P1）：
//  1. Range 短声明变量（key/value）正确登记 Bind，类型推断为容器元素类型；
//  2. 外层同名 sig 被 range 短声明遮蔽——body 内引用 Bind.IsSig()==false；
//  3. 消费方从结构化 ForInit 读取（ForInit 非空且含结构子树），而非散叶扫描。
func TestForRangeSemantics(t *testing.T) {
	src := "package p\nsig i = 99\ntype Row struct{ v int }\nfunc f(rs []Row){ for i, r := range rs { _ = i; _ = r.v } }\n"
	root := Parse(src)

	// 1) ForHeader 为 range，ForInit 非空。
	var fh *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NForHeader {
			fh = n
			return false
		}
		return true
	})
	if fh == nil {
		t.Fatal("未找到 NForHeader")
	}
	if !fh.IsRange {
		t.Fatal("for-range 未被标记为 IsRange")
	}
	if fh.ForInit == nil {
		t.Fatal("range 的 ForInit 为空——消费方无从读取")
	}

	// 2) 收集所有名为 i / r 的标识符叶的绑定状态。
	type bindInfo struct {
		isSig bool
		typ   string
	}
	var is []bindInfo
	var rs []bindInfo
	walk(root, func(n *Node) bool {
		if n.Kind != NIdent || n.Bind == nil {
			return true
		}
		info := bindInfo{typ: n.Bind.Type.Name}
		if n.Bind.IsSig() {
			info.isSig = true
		}
		switch n.Name {
		case "i":
			is = append(is, info)
		case "r":
			rs = append(rs, info)
		}
		return true
	})
	// 外层 sig i（声明处）应为 sig；range 短声明 i 与 body 引用 i 应被遮蔽。
	if len(is) < 3 {
		t.Fatalf("名为 i 的标识符不足 3 个（外层 sig + range 声明 + body 引用），got %d", len(is))
	}
	if !is[0].isSig {
		t.Errorf("外层 sig i 声明未被识别为 sig")
	}
	for k := 1; k < len(is); k++ {
		if is[k].isSig {
			t.Errorf("range 遮蔽后第 %d 个 i 仍是 sig（应被短声明遮蔽）", k)
		}
	}

	// 3) range value 变量 r 类型推断为 Row（声明处 + body 引用）。
	if len(rs) < 2 {
		t.Fatalf("名为 r 的标识符不足 2 个，got %d", len(rs))
	}
	for k, info := range rs {
		if info.typ != "Row" {
			t.Errorf("第 %d 个 r 类型=%q, want Row", k, info.typ)
		}
	}
}

// TestForRangeCompositeLitConsumption 验证 range 复合字面量容器在结构化后
// 仍能正确推断元素类型（[]int{...} → value=int），且与 P1-1 的 { 边界修复叠加。
func TestForRangeCompositeLitConsumption(t *testing.T) {
	src := "package p\nfunc f(){ for _, v := range []int{1, 2, 3} { _ = v } }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 损坏：\ngot  %q\nwant %q", got, src)
	}
	var vTypes []string
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == "v" && n.Bind != nil {
			vTypes = append(vTypes, n.Bind.Type.Name)
		}
		return true
	})
	if len(vTypes) == 0 {
		t.Fatal("未找到 range value 变量 v")
	}
	for k, ty := range vTypes {
		if ty != "int" {
			t.Errorf("第 %d 个 v 类型=%q, want int", k, ty)
		}
	}
}
