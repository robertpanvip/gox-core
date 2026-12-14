package compiler

// composite_structure_test.go —— AST 第四轮 4b 的核心目标守护：
// 复合字面量的"值"必须是完整子树（NCall/NBinary/NCompositeLit…），而非散叶；
// 字段名/':'/逗号/花括号/trivia 保持散叶；Parent 链正确、View 已投影、Print 无损。
// 防止"round-trip 无损 ≠ 表达式结构正确"的散叶假绿（与第一轮运算符测试同口径）。
import "testing"

func TestCompositeValueIsStructuredTree(t *testing.T) {
	src := "package p\ntype T struct{ Name string; Age int }\n" +
		"func getName() string { return \"x\" }\nfunc getAge() int { return 1 }\n" +
		"func f(){ _ = T{Name: getName(), Age: getAge()+1} }\n"
	root := Parse(src)

	var lit *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NCompositeLit && n.Children[0].Kind == NIdent && n.Children[0].Name == "T" {
			lit = n
			return false
		}
		return true
	})
	if lit == nil {
		t.Fatal("未找到具名复合字面量 T{...}")
	}

	// 冒号后的值必须是子树（有 Children），字段名本身是散叶。
	type field struct {
		name string
		kind NodeKind
	}
	var got []field
	for i, ch := range lit.Children {
		if ch.Kind == NIdent && i+1 < len(lit.Children) &&
			lit.Children[i+1].Kind == NPunct && lit.Children[i+1].Text() == ":" {
			val := lit.Children[i+2]
			if val.Kind == NTrivia {
				val = lit.Children[i+3] // 跳过 ': ' 之间的空格 trivia
			}
			got = append(got, field{ch.Name, val.Kind})
		}
	}
	want := []field{{"Name", NCall}, {"Age", NBinary}}
	if len(got) != len(want) {
		t.Fatalf("字段数不符：got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("字段 %d 结构不符：got %v want %v", i, got[i], want[i])
		}
	}

	// 断言 Age 的 NBinary 含 NCall 左操作数 + 字面量右操作数（子结构完整）。
	for _, ch := range lit.Children {
		if ch.Kind == NBinary {
			if len(ch.Children) < 3 || ch.Children[0].Kind != NCall {
				t.Errorf("NBinary 子结构不完整：%v", ch.Children)
			}
			if ch.Parent != lit {
				t.Errorf("值子树 Parent 未指向 NCompositeLit")
			}
			if ch.View == nil {
				t.Errorf("值子树未被 annotate 投影 BinaryView")
			}
		}
	}

	if got := Print(root); got != src {
		t.Errorf("结构化后 Print 有损：\n got=%q\nwant=%q", got, src)
	}
}

// TestCompositeLitAllSixEntries 覆盖 6 个入口的值都结构化：只要值位置是标识符调用
// 或二元表达式，就应建成子树（不是散叶 token 流）。
func TestCompositeLitAllSixEntries(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantKind NodeKind
	}{
		{"named", "package p\ntype T struct{ A int }\nfunc g() int {return 1}\nfunc f(){ _ = T{A: g()+1} }\n", NBinary},
		{"slice", "package p\nfunc g() int {return 1}\nfunc f(){ _ = []int{g()+1} }\n", NBinary},
		{"anon-struct", "package p\nfunc g() int {return 1}\nfunc f(){ _ = struct{ A int }{A: g()+1} }\n", NBinary},
		{"map", "package p\nfunc g() int {return 1}\nfunc f(){ _ = map[string]int{\"a\": g()+1} }\n", NBinary},
		{"anon-object", "package p\ntype P struct{ a int }\nfunc g() int {return 1}\nfunc f(p P){}\nfunc h(){ f({a: g()+1}) }\n", NBinary},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			found := false
			walk(root, func(n *Node) bool {
				if n.Kind == tc.wantKind {
					found = true
				}
				return true
			})
			if !found {
				t.Errorf("%s：值未按预期结构化为 %v", tc.name, tc.wantKind)
			}
			if got := Print(root); got != tc.src {
				t.Errorf("%s：Print 有损 got=%q", tc.name, got)
			}
		})
	}
}
