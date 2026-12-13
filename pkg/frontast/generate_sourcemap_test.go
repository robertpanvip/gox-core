package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestGenerateIdentityFullCorpus 验证只读旁路生成在所有已实现语法上恒等：
// Generate(Parse(src), 空plan) == src，且与 Print(Parse(src)) 一致。
func TestGenerateIdentityFullCorpus(t *testing.T) {
	srcs := []string{
		"package p\nimport \"fmt\"\n",
		"package p\nvar a int = 1\nsig n = 0\nlet e = 3\n",
		"package p\nfunc F(a int, b string) int { return 1 }\n",
		"package p\ntype T struct { pub A int; b string }\ntype I interface { Foo(x int) string }\n",
		"package p\nenum Color int { Red; Green = 2 }\n",
		"package p\nfunc f(){ if x > 1 { a() } else if x == 1 { b() } else { c() } }\n",
		"package p\nfunc f(){ for i:=0;i<3;i++ { g() }; for k,v := range xs { use(k,v) } }\n",
		"package p\nfunc f(a int|string) { if v is int { use(v) }; x := g()? }\n",
		"package p\nfunc f(){ g := (x) => x + 1; s := `hi ${name}` }\n",
		"package p\nfunc f(){ {a,b} := obj; a[0] = 1; c := T{X:1} }\n",
		"package p\nfunc View() any { return <div class=\"x\">hi {name}</div> }\n",
	}
	for i, src := range srcs {
		root := Parse(src)
		got := GenerateIdentity(root)
		if got != src {
			t.Errorf("case %d: GenerateIdentity != src\n got: %q\nwant: %q", i, got, src)
		}
		if p := Print(root); p != src {
			t.Errorf("case %d: Print != src\n got: %q\nwant: %q", i, p, src)
		}
		// Print 与旁路生成在空 plan 下必须一致（同一棵只读树两种消费者）。
		if p := Print(root); p != got {
			t.Errorf("case %d: Print != GenerateIdentity", i)
		}
	}
}

// TestGenerateWithMapRoundTrip 验证 sourcemap：恒等生成时每段输出都能定位回源码，
// 且 SourceToOutput / OutputToSource 互逆到叶粒度。
func TestGenerateWithMapRoundTrip(t *testing.T) {
	src := "package p\nfunc f(a int) int { return a + 1 }\n"
	root := Parse(src)
	res := GenerateWithMap(root, nil)
	if res.Text != src {
		t.Fatalf("text mismatch: %q", res.Text)
	}
	if len(res.Spans) == 0 {
		t.Fatal("no sourcemap spans")
	}
	// 覆盖完整性：所有 span 的 [OutStart,OutEnd) 首尾相接、覆盖整个输出。
	cur := 0
	for i, sp := range res.Spans {
		if sp.OutStart != cur {
			t.Fatalf("span %d gap/overlap: start=%d cur=%d", i, sp.OutStart, cur)
		}
		cur = sp.OutEnd
		if sp.Generated {
			t.Errorf("span %d unexpectedly generated in identity build", i)
		}
		if sp.SrcStart.Line <= 0 {
			t.Errorf("span %d invalid source pos", i)
		}
	}
	if cur != len(res.Text) {
		t.Fatalf("spans cover %d bytes, text is %d", cur, len(res.Text))
	}

	// 双向映射：取源码里 "return" 的位置，应映射到输出中 "return" 出现处。
	srcOff := strings.Index(src, "return")
	outOff, ok := res.SourceToOutput(srcOff)
	if !ok {
		t.Fatal("SourceToOutput failed for 'return'")
	}
	if !strings.HasPrefix(res.Text[outOff:], "return") {
		t.Errorf("SourceToOutput landed at %q, want 'return'", res.Text[outOff:min(outOff+6, len(res.Text))])
	}
	pos, ok := res.OutputToSource(outOff)
	if !ok || pos.Offset != srcOff {
		t.Errorf("OutputToSource roundtrip: got pos %+v ok=%v want offset %d", pos, ok, srcOff)
	}
}

// TestGeneratePlanReplaceMap 验证带 plan 的旁路改写 + sourcemap 回指：
// 用一个 replace 把标识符 a 改成 z，替换片段应标记 Generated=true，
// 但仍映射回原叶的源码位置（这正是「生成树映射回源码」的关键）。
func TestGeneratePlanReplaceMap(t *testing.T) {
	src := "package p\nfunc f(a int) int { return a }\n"
	root := Parse(src)
	var target *Node
	walk(root, func(n *Node) bool {
		// 取最后一个 a（return 表达式里的），而非参数声明里的第一个。
		if n.Kind == NIdent && n.Name == "a" {
			target = n
		}
		return true
	})
	if target == nil {
		t.Fatal("no ident a found")
	}
	plan := NewGenPlan()
	plan.Replace(target, "z")
	res := Generate(root, plan)
	if strings.Contains(res, "func f(") == false || strings.Contains(res, "return z") == false {
		t.Fatalf("unexpected generated text: %q", res)
	}
	// 替换不应改动输入树：Parse 原文仍可无损打印。
	if Print(root) != src {
		t.Fatal("input tree was mutated by Generate")
	}
	withMap := GenerateWithMap(root, plan)
	found := false
	for _, sp := range withMap.Spans {
		if sp.Generated && sp.Origin == target {
			found = true
			if withMap.Text[sp.OutStart:sp.OutEnd] != "z" {
				t.Errorf("generated span text = %q want z", withMap.Text[sp.OutStart:sp.OutEnd])
			}
			if sp.SrcStart.Offset != target.Tok.Pos.Offset {
				t.Errorf("generated span does not map back to origin offset")
			}
		}
	}
	if !found {
		t.Fatal("replaced span missing from sourcemap")
	}
}

// TestGeneratePlanDropInsert 验证 drop/insert 组合：pub 私有化场景的旁路复刻。
func TestGeneratePlanDropInsert(t *testing.T) {
	src := "package p\npub func Foo() {}\n"
	root := Parse(src)
	plan := NewGenPlan()
	walk(root, func(n *Node) bool {
		if n.Kind == NKeyword && n.Text() == "pub" {
			plan.Drop(n)
		}
		if n.Kind == NIdent && n.Name == "Foo" {
			plan.Replace(n, "p_Foo")
		}
		return true
	})
	got := Generate(root, plan)
	if strings.Contains(got, "pub") {
		t.Errorf("pub not dropped: %q", got)
	}
	if !strings.Contains(got, "p_Foo") {
		t.Errorf("Foo not renamed: %q", got)
	}
	if Print(root) != src {
		t.Fatal("input tree mutated")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = syntaxapi.NoPos // 保持 import 被使用（Pos 类型在源码里通过返回类型引用）
