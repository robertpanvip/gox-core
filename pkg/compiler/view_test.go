package compiler

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// 阶段0 invariant：视图字段必须是指向宿主 Children 的指针别名，
// 即视图里每个 *Node 都真实出现在宿主节点的子树里（From/To 落在宿主区间内），
// 且视图不改动 Children（投影幂等：annotate 两次后树结构不变、视图等价）。

func viewSampleSources() []string {
	return []string{
		"package main\n",
		"package main\n\nimport \"fmt\"\n",
		"package main\nvar x int = 1\n",
		"package main\nsig count = 0\nfunc inc() { count++ }\n",
		"package main\nfunc greet(name string = \"world\", times int = 2) string {\n\treturn name\n}\nfunc main() { println(greet()) }\n",
		"package main\ntype P struct { sig name string; age int }\nfunc main() { p := P{name: \"x\"}; println(p.name) }\n",
		"package main\ntype Box[T any] struct { value T }\nfunc unwrap[T any](b Box[T]) T { return b.value }\n",
		"package main\nfunc apply(f func(int) int, v int) int { return f(v) }\nfunc main() { println(apply(x => x * 2, 5)) }\n",
		"package main\nfunc main() {\n\tsig n = 0\n\t_ = Signal.Computed(() => n)\n}\n",
		"package main\nvar a, b int = 1, 2\n",
	}
}

// inSubtree 判断 target 是否为 host 子树中的节点（指针身份）。
func inSubtree(host, target *Node) bool {
	if target == nil {
		return true // 缺省视图字段允许 nil
	}
	found := false
	walk(host, func(n *Node) bool {
		if n == target {
			found = true
			return false
		}
		return true
	})
	return found
}

func viewNodes(v any) []*Node {
	var out []*Node
	switch x := v.(type) {
	case *FuncView:
		out = append(out, x.Name, x.Recv, x.TypeParams, x.Params, x.Results, x.Body)
	case *VarView:
		out = append(out, x.Names...)
		out = append(out, x.Type)
		out = append(out, x.Values...)
	case *FieldView:
		out = append(out, x.Name, x.Type)
	case *TypeView:
		out = append(out, x.Name, x.TypeParams, x.Underlying)
		out = append(out, x.Fields...)
		out = append(out, x.Methods...)
	case *LambdaView:
		out = append(out, x.Body, x.Block)
	case *CallView:
		out = append(out, x.Callee, x.Paren)
		out = append(out, x.Args...)
	case *BinaryView:
		out = append(out, x.Left, x.Op, x.Right)
	case *AssignView:
		out = append(out, x.Op)
		out = append(out, x.LHS...)
		out = append(out, x.RHS...)
	case *SelectorView:
		out = append(out, x.Base, x.Field)
	}
	return out
}

func TestViewAliasesInSubtree(t *testing.T) {
	for _, src := range viewSampleSources() {
		root := Parse(src)
		walk(root, func(n *Node) bool {
			if n.View == nil {
				return true
			}
			for _, target := range viewNodes(n.View) {
				if !inSubtree(n, target) {
					t.Errorf("view of %s points outside its subtree (host From=%d To=%d)", n.Kind, n.From, n.To)
				}
			}
			return true
		})
	}
}

func TestAnnotateIdempotent(t *testing.T) {
	for _, src := range viewSampleSources() {
		root := Parse(src)
		text1 := Print(root)
		annotate(root) // 再投影一次
		text2 := Print(root)
		if text1 != text2 || text1 != src {
			t.Errorf("annotate changed tree: src=%q text1=%q text2=%q", src, text1, text2)
		}
	}
}

// 阶段1：位置透出。叶节点 Start/End 等于 Tok.Pos；内部节点 Start 是首个非 trivia 叶。
func TestNodeStartEnd(t *testing.T) {
	src := "package main\nfunc greet() string { return \"hi\" }\n"
	root := Parse(src)
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 {
			s, e := n.Start(), n.End()
			if s != n.Tok.Pos || e != n.Tok.Pos {
				t.Errorf("leaf %s Start/End != Tok.Pos", n.Kind)
			}
		} else {
			s, e := n.Start(), n.End()
			if s.Line < 1 || e.Line < 1 || s.Offset > e.Offset {
				t.Errorf("internal %s bad range Start=%+v End=%+v", n.Kind, s, e)
			}
		}
		return true
	})
	// 函数名叶 greet 应在第 2 行。
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == "greet" {
			if n.Start().Line != 2 {
				t.Errorf("greet line = %d, want 2", n.Start().Line)
			}
		}
		return true
	})
}

// FileView.Source 保存原始源码，Source() 可经任意节点取到。
func TestNodeSource(t *testing.T) {
	src := "package main\nfunc main() {}\n"
	root := Parse(src)
	walk(root, func(n *Node) bool {
		if got := n.Source(); got != src {
			t.Errorf("Source() from %s = %q, want original", n.Kind, got)
		}
		return false // 只查根足够
	})
}

// TypeText 从类型节点取规范化文本（无 trivia）。
func TestTypeText(t *testing.T) {
	root := Parse("package main\nvar x []int = nil\n")
	var found string
	walk(root, func(n *Node) bool {
		if n.Kind == NSliceType {
			found = TypeText(n)
			return false
		}
		return true
	})
	if found != "[]int" {
		t.Errorf("TypeText(slice) = %q, want []int", found)
	}
	_ = syntaxapi.NoPos // 保持 compiler 依赖显式，便于后续 Pos 断言扩展
}

// 旁路生成地基：恒等原型 GenerateIdentity(Parse(src)) == src，
// 且 Generate 全过程不修改输入树（AST 只读铁律）。
func TestGenerateIdentityReadOnly(t *testing.T) {
	for _, src := range viewSampleSources() {
		root := Parse(src)
		before := Print(root)
		got := GenerateIdentity(root)
		after := Print(root)
		if got != src {
			t.Errorf("GenerateIdentity = %q, want %q", got, src)
		}
		if after != before {
			t.Errorf("Generate mutated the AST: before=%q after=%q", before, after)
		}
	}
}

// GenPlan 的 replace/drop/insert 在不碰树的前提下改变输出。
func TestGenPlanTransform(t *testing.T) {
	root := Parse("package main\nvar x int = 1\n")
	var decl *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NVar {
			decl = n
			return false
		}
		return true
	})
	plan := NewGenPlan()
	plan.Drop(decl)
	got := Generate(root, plan)
	if strings.Contains(got, "var x") {
		t.Errorf("Drop did not take effect: %q", got)
	}
	if Print(root) != "package main\nvar x int = 1\n" {
		t.Errorf("Generate mutated AST: %q", Print(root))
	}
}

func TestFuncViewParams(t *testing.T) {
	root := Parse("package main\nfunc greet(name string = \"world\", times int = 1) string { return name }\n")
	var fv *FuncView
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc && n.Name == "greet" {
			fv = n.View.(*FuncView)
			return false
		}
		return true
	})
	if len(fv.ParamsList) != 2 {
		t.Fatalf("ParamsList len=%d want 2: %+v", len(fv.ParamsList), fv.ParamsList)
	}
	if fv.ParamsList[0].Name.Name != "name" || TypeText(fv.ParamsList[0].Type) != "string" {
		t.Errorf("param0 = %+v", fv.ParamsList[0])
	}
	if fv.ParamsList[0].Default == nil || fv.ParamsList[0].Default.Text() != `"world"` {
		t.Errorf("param0 default = %v", fv.ParamsList[0].Default)
	}
	if fv.ParamsList[1].Name.Name != "times" || TypeText(fv.ParamsList[1].Type) != "int" {
		t.Errorf("param1 = %+v", fv.ParamsList[1])
	}
}

func TestFuncViewTypeParams(t *testing.T) {
	root := Parse("package main\nfunc apply[T any, U comparable](x T) {}\n")
	var fv *FuncView
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc && n.Name == "apply" {
			fv = n.View.(*FuncView)
			return false
		}
		return true
	})
	if len(fv.TypeParamsList) != 2 {
		t.Fatalf("TypeParamsList len=%d want 2", len(fv.TypeParamsList))
	}
	if fv.TypeParamsList[0].Name.Name != "T" || fv.TypeParamsList[0].Constraint.Name != "any" {
		t.Errorf("typeparam0 = %+v", fv.TypeParamsList[0])
	}
	if fv.TypeParamsList[1].Name.Name != "U" || fv.TypeParamsList[1].Constraint.Name != "comparable" {
		t.Errorf("typeparam1 = %+v", fv.TypeParamsList[1])
	}
}

// 真实旁路生成示例：只读树 → 生成全新规范化签名文本 → 树不变。
func TestGenerateFuncSignatureReadOnly(t *testing.T) {
	src := "package main\nfunc apply[T any](x T, n int) int { return 0 }\n"
	root := Parse(src)
	before := Print(root)
	var got string
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc && n.Name == "apply" {
			got = GenerateFuncSignature(n)
			return false
		}
		return true
	})
	want := "func apply[T any](x T, n int) int"
	if got != want {
		t.Errorf("GenerateFuncSignature = %q, want %q", got, want)
	}
	if Print(root) != before || before != src {
		t.Errorf("generate mutated AST: %q", Print(root))
	}
}
