// frontend_context_test.go —— P0-A 回归护栏：一次编译只解析一次、多消费者共享
// 同一 Resolver、ResolveOf 幂等、共享与旧 API 行为逐字节等价。
package compiler

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// sampleSrcForFE 覆盖 JSX / sig / lambda / 组件契约的典型编译面。
const sampleSrcForFE = `package main

import "fmt"

type CardProps struct {
	sig title string
	n   int
}

func Card(p CardProps) {
	<div class="card">{p.title}</div>
}

sig count = 0

func main() {
	double := (x int) => x * 2
	fmt.Println(double(count))
	<Card title={"n" + string(count)} n={count}/>
}
`

// resetResolveCount 归零计数钩子并返回读取闭包。
func resetResolveCount() func() int {
	before := resolveCountForTest.Load()
	return func() int { return int(resolveCountForTest.Load() - before) }
}

// resetParseCount 归零建树计数钩子并返回读取闭包。
func resetParseCount() func() int {
	before := parseCountForTest.Load()
	return func() int { return int(parseCountForTest.Load() - before) }
}

// TestCompileSingleResolve 断言一次 CompileWithProjectContracts 恰好触发 1 次全量
// Resolve（整改前为 4 次：Parse / Diagnose-in-Analysis / NewEmitCtx / Diags），
// 且恰好 1 次建树（Parse）。
func TestCompileSingleResolve(t *testing.T) {
	snap := ScanPackageContracts(map[string]string{"card.gx": sampleSrcForFE})
	read := resetResolveCount()
	readParse := resetParseCount()
	res, err := CompileWithProjectContracts("a.gx", sampleSrcForFE, syntaxapi.DefaultModule, nil, snap)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if n := read(); n != 1 {
		t.Fatalf("CompileWithProjectContracts triggered %d full Resolves, want 1", n)
	}
	if n := readParse(); n != 1 {
		t.Fatalf("CompileWithProjectContracts triggered %d parses, want 1", n)
	}
	if res.GoSource == "" || strings.TrimSpace(res.GoSource) == "" {
		t.Fatal("empty GoSource")
	}
}

// TestCompileNoContractsSingleResolve 无契约路径同样恰好 1 次。
func TestCompileNoContractsSingleResolve(t *testing.T) {
	read := resetResolveCount()
	if _, err := Compile("a.gx", sampleSrcForFE); err != nil {
		t.Fatalf("compile: %v", err)
	}
	if n := read(); n != 1 {
		t.Fatalf("Compile triggered %d full Resolves, want 1", n)
	}
}

// TestFrontendContextSharedResolver 断言 CtxOf / ResolveOf / EmitCtx / Diagnose
// 消费的是同一个 *Resolver 指针。
func TestFrontendContextSharedResolver(t *testing.T) {
	ctx := ParseContext(sampleSrcForFE)
	if ctx.Root == nil || ctx.Resolver == nil {
		t.Fatal("ParseContext returned nil root/resolver")
	}
	shared := ctx.Resolver

	if got := CtxOf(ctx.Root).Resolver; got != shared {
		t.Error("CtxOf(root) returned a different Resolver")
	}
	// 从深层节点反查。
	var deep *Node
	walk(ctx.Root, func(n *Node) bool {
		if n.Kind == NIdent && deep == nil {
			deep = n
		}
		return true
	})
	if got := CtxOf(deep).Resolver; got != shared {
		t.Error("CtxOf(deep node) returned a different Resolver")
	}
	if got := ResolveOf(deep); got != shared {
		t.Error("ResolveOf returned a different Resolver")
	}
	// Emitter 复用同一实例。
	emit := NewEmitCtx(ctx.Root)
	if emit.resolver != shared {
		t.Error("NewEmitCtx did not reuse the shared Resolver")
	}
	// Diagnose（经 resolverFor）同样复用：间接验证——解析计数不增长。
	read := resetResolveCount()
	_ = Diagnose(ctx.Root)
	if n := read(); n != 0 {
		t.Errorf("Diagnose on parsed tree triggered %d extra Resolves, want 0", n)
	}
}

// TestResolveOfIdempotent 多次调用 ResolveOf 返回同一 Resolver，且树的 Bind 不被改写。
func TestResolveOfIdempotent(t *testing.T) {
	ctx := ParseContext(sampleSrcForFE)
	// 抽样记录引用叶的 Bind 指针。
	var binds []*Binding
	walk(ctx.Root, func(n *Node) bool {
		if n.Kind == NIdent && n.Bind != nil {
			binds = append(binds, n.Bind)
		}
		return true
	})
	r1 := ResolveOf(ctx.Root)
	r2 := ResolveOf(ctx.Root)
	r3 := ResolveOf(ctx.Root)
	if r1 != r2 || r2 != r3 {
		t.Fatal("ResolveOf returned different Resolver instances across calls")
	}
	i := 0
	walk(ctx.Root, func(n *Node) bool {
		if n.Kind == NIdent && n.Bind != nil {
			if n.Bind != binds[i] {
				t.Fatalf("Bind pointer rewritten at ident #%d", i)
			}
			i++
		}
		return true
	})
}

// TestResolveCacheEquivalence 共享缓存与全量重解析行为等价：
// 对同一源码分别经 ParseContext（缓存路径）与手工 resolveTree（全新解析），
// 诊断列表与绑定事实必须一致。
func TestResolveCacheEquivalence(t *testing.T) {
	ctx := ParseContext(sampleSrcForFE)
	freshRoot := parseOnly(sampleSrcForFE)
	fresh := resolveTree(freshRoot) // 不经缓存的对照解析

	dCached := DiagnoseWithContext(ctx)
	dFresh := diagnoseTree(ctx.Root, fresh)
	if len(dCached) != len(dFresh) {
		t.Fatalf("diag count mismatch: cached=%d fresh=%d", len(dCached), len(dFresh))
	}
	for i := range dCached {
		if dCached[i].Code != dFresh[i].Code || dCached[i].Message != dFresh[i].Message {
			t.Errorf("diag[%d] mismatch: %q/%q vs %q/%q",
				i, dCached[i].Code, dCached[i].Message, dFresh[i].Code, dFresh[i].Message)
		}
	}

	// 绑定事实一致：两棵树上同名标识符叶的绑定类型按遍历顺序对位比较。
	collectFacts := func(root *Node) []string {
		var facts []string
		walk(root, func(n *Node) bool {
			if n.Kind == NIdent && n.Name != "" {
				kind := "nil"
				if n.Bind != nil {
					kind = typeKindText(n.Bind.Type)
				}
				facts = append(facts, n.Name+"="+kind)
			}
			return true
		})
		return facts
	}
	fc := collectFacts(ctx.Root)
	ff := collectFacts(freshRoot)
	if len(fc) == 0 {
		t.Fatal("no ident facts collected")
	}
	if len(fc) != len(ff) {
		t.Fatalf("ident fact count mismatch: cached=%d fresh=%d", len(fc), len(ff))
	}
	for i := range fc {
		if fc[i] != ff[i] {
			t.Errorf("bind fact[%d] mismatch: cached=%q fresh=%q", i, fc[i], ff[i])
		}
	}
}

// typeKindText 给出 TypeInfo.Kind 的稳定文本（测试比对用）。
func typeKindText(ti TypeInfo) string {
	if ti.Unknown {
		return "unknown"
	}
	return ti.Kind.String()
}

// TestParseContextRoundTrip ParseContext 产物与 Parse 完全等价：无损打印逐字节一致。
func TestParseContextRoundTrip(t *testing.T) {
	if Print(Parse(sampleSrcForFE)) != sampleSrcForFE {
		t.Fatal("Print(Parse(src)) != src")
	}
	if Print(ParseContext(sampleSrcForFE).Root) != sampleSrcForFE {
		t.Fatal("Print(ParseContext(src).Root) != src")
	}
}
