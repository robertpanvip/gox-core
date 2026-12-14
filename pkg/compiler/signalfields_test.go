package compiler

import (
	"strings"
	"testing"
)

// 字节对拍用例：sig 字段降级为 Signal.Signal[T] 与 compiler.Compile 一致。
// 已知边界：方法 receiver 语法 `func (p *P) Get()` 的解析与私有方法降级、
// sig 字段默认值（field defaults）、多级链 deep write、复合赋值 setter、sigWithType 跨 struct 归属。
var signalFieldsParityCases = []struct {
	name string
	src  string
}{
	{"decl", "package main\ntype P struct { sig count int }\nfunc f(p *P) {}\n"},
	{"read", "package main\ntype P struct { sig count int }\nfunc f(p *P) int { return p.count }\n"},
	{"write", "package main\ntype P struct { sig count int }\nfunc f(p *P) { p.count = 1 }\n"},
	{"read-write", "package main\ntype P struct { sig count int }\nfunc f(p *P) { p.count = p.count + 1 }\n"},
	{"two-fields", "package main\ntype P struct { sig count int; sig name string }\nfunc f(p *P) int { return p.count }\n"},
	{"mixed", "package main\ntype P struct { sig count int; label string }\nfunc f(p *P) int { return p.count }\n"},
	{"string-field", "package main\ntype P struct { sig name string }\nfunc f(p *P) string { return p.name }\n"},
	{"write-string", "package main\ntype P struct { sig name string }\nfunc f(p *P) { p.name = \"x\" }\n"},
	{"two-structs", "package main\ntype A struct { sig x int }\ntype B struct { sig y int }\nfunc f(a *A, b *B) int { return a.x + b.y }\n"},
	{"pub-struct", "package main\npub type P struct { sig count int }\npub func F(p *P) int { return p.count }\n"},
	{"non-sig-field", "package main\ntype P struct { sig count int; label string }\nfunc f(p *P) string { return p.label }\n"},
	{"read-twice", "package main\ntype P struct { sig count int }\nfunc f(p *P) int { return p.count + p.count }\n"},
	{"nested-struct", "package main\ntype Inner struct { sig n int }\ntype Outer struct { inner Inner }\nfunc f(o *Outer) int { return o.inner.n }\n"},
}

func TestSignalFieldsRoundTrip(t *testing.T) {
	for _, c := range signalFieldsParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestSignalFieldsNodeStructure 确认 parser 把 sig 字段建成 NField{IsSig}（字段名正确）。
func TestSignalFieldsNodeStructure(t *testing.T) {
	src := "package main\ntype P struct { sig count int; name string }\n"
	root := Parse(src)
	sigFound, plainFound := false, false
	walk(root, func(n *Node) bool {
		if n.Kind != NField {
			return true
		}
		if n.IsSig && n.Name == "count" {
			sigFound = true
		}
		if !n.IsSig && n.Name == "name" {
			plainFound = true
		}
		return true
	})
	if !sigFound {
		t.Error("未把 sig count 建成 NField{IsSig,Name=count}")
	}
	if !plainFound {
		t.Error("普通字段 name 未正确解析")
	}
}

// sig 复合赋值 / 自增自减对拍：
//
//	count += 2 → count(count() + 2)、count -=/*= → 对应二元运算符、
//	count++ → count(count() + 1)、count-- → count(count() - 1)，
//	sig 字段 c.n += 2 → c.n(c.n() + 2)、c.n++ → c.n(c.n() + 1)。
//
// 对齐 compiler.ExSignalCompound / ExSignalIncDec + rewriteSigFieldRefs。
// 边界：形参遮蔽 sig 名（作用域）、JSX handler 内 += 的 pass 顺序、注释前尾空格字节怪癖。
var signalCompoundCases = []struct {
	name string
	src  string
}{
	{"compound-all-ops", "package main\nsig count = 0\nfunc main() {\n    count = 5\n    count += 2\n    count -= 1\n    count *= 3\n    count++\n    count--\n}\n"},
	// 显式覆盖全部 11 个复合赋值运算符（评审要求：不遗漏 %= &= |= ^= <<= >>= &^=）。
	{"compound-all-11-ops", "package main\nsig a = 0\nsig b = 0\nsig c = 0\nsig d = 0\nsig e = 0\nsig f = 0\nsig g = 0\nsig h = 0\nsig i = 0\nsig j = 0\nsig k = 0\nfunc main() {\n    a += 1\n    b -= 1\n    c *= 2\n    d /= 2\n    e %= 3\n    f &= 3\n    g |= 3\n    h ^= 3\n    i <<= 1\n    j >>= 1\n    k &^= 3\n}\n"},
	{"compound-intervals", "package main\nsig count = 0\nsig total = 0\nfunc main() {\n    count = 5\n    count += 2\n    count++\n    println(count, total)\n}\n"},
	{"compound-roots", "package main\nsig a = 0\nsig b = 0\nfunc main() {\n    a = b\n    b++\n    println(a)\n}\n"},
	{"compound-no-behavior-change", "package main\nsig count = 0\nfunc main() {\n    println(count)\n    count = 5\n    count += 2\n    count++\n}\n"},
	{"compound-and-incdec", "package main\nsig count = 0\nfunc main() {\n    count += 3\n    count++\n    count--\n}\n"},
	{"sigfield-compound-incdec", "package main\ntype Counter struct { sig n int }\nfunc main() { c := Counter{n: 1}; c.n += 2; c.n++ }\n"},
	{"sigfield-compound-rhs-read", "package main\ntype S struct{ sig x int; sig y int }\nfunc main(){ s := S{x:1,y:2}; s.x += s.y; _ = s }"},
}

// TestSignalCompoundParity 消费 signalCompoundCases：sig 复合赋值/自增自减降级
// 的 emitter 产物与 syntax.Compile 逐 token 对拍。此前该用例集定义后从未接线，
// 等于没有对拍守护；这里补上，防止 flatCompoundOps→isFlatCompoundOp 收敛回归。
func TestSignalCompoundParity(t *testing.T) {
	for _, c := range signalCompoundCases {
		t.Run(c.name, func(t *testing.T) { assertGoParity(t, c.src) })
	}
}

// TestSignalCompoundExpandAllOps 对 compound-all-11-ops 用例逐断言每个复合赋值
// 运算符展开为对应的二元运算（x(x() op n)）。assertGoParity 只保证 emitter 与
// Compile 一致（两者共用 emitter，属"两边一起错"盲区），这里用硬编码期望锚点
// 锁定展开语义本身，确保 11 个运算符一个不漏地被正确展开。
func TestSignalCompoundExpandAllOps(t *testing.T) {
	var src string
	for _, c := range signalCompoundCases {
		if c.name == "compound-all-11-ops" {
			src = c.src
			break
		}
	}
	if src == "" {
		t.Fatal("缺少 compound-all-11-ops 用例")
	}
	got := nows(GenerateGoFromTree(Parse(src)))
	wantFrags := []string{
		"a(a()+1)", "b(b()-1)", "c(c()*2)", "d(d()/2)", "e(e()%3)",
		"f(f()&3)", "g(g()|3)", "h(h()^3)", "i(i()<<1)", "j(j()>>1)", "k(k()&^3)",
	}
	for _, frag := range wantFrags {
		if !strings.Contains(got, frag) {
			t.Errorf("复合赋值展开缺失 %q，产物:\n%s", frag, got)
		}
	}
}

// TestFlatCompoundOpDerivedFromAuthority 锁定口径派生关系：isFlatCompoundOp 必须
// 恰为 isWriteOpText 剔除 '='/'++'/'--' 的子集。这样复合赋值运算符清单只有
// isWriteOpText 一个权威来源，杜绝两套口径漂移。
func TestFlatCompoundOpDerivedFromAuthority(t *testing.T) {
	excluded := map[string]bool{"=": true, "++": true, "--": true}
	for _, op := range []string{
		"=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=", "&^=",
		"++", "--", "==", "!=", "<", ">", " := ", "",
	} {
		want := isWriteOpText(op) && !excluded[strings.TrimSpace(op)]
		if got := isFlatCompoundOp(op); got != want {
			t.Errorf("isFlatCompoundOp(%q)=%v, want %v (isWriteOpText=%v)", op, got, want, isWriteOpText(op))
		}
	}
}
