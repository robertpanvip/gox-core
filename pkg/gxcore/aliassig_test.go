package gxcore

import (
	"strings"
	"testing"
)

// aliassig_test.go —— implements 签名的别名展开/类型等价守门（docs/24 §10.22）。
// type A = B 是纯别名，签名里的 A 与 B 应视为同一类型；别名链与复合类型内
// 的别名同样要展开。

func implNames(w *Workspace, uri string, src string, line int, anchor string) map[string]bool {
	ln := strings.Split(src, "\n")[line]
	impls := w.Implementations(uri, line, strings.Index(ln, anchor))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	return names
}

// type Alias = int：接口 work(int)，实现 work(Alias) 应匹配。
const aliasSigSrc = "package foo\n\npub type Worker interface {\n    pub work(x int) bool\n}\n\npub type Alias = int\npub type Impl int\npub func (i Impl) work(x Alias) bool { return true }\n"

func TestImplementationsSignatureAlias(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///alias_sig.gx", Src: aliasSigSrc}})
	names := implNames(w, "file:///alias_sig.gx", aliasSigSrc, 2, "Worker")
	if !names["Impl"] {
		t.Fatalf("别名 work(Alias= int) 应匹配接口 work(int)，得到 %v", names)
	}
}

// 别名链 type A = B; type B = int：work(A) 应等价于 work(int)。
const aliasChainSigSrc = "package foo\n\npub type Worker interface {\n    pub work(x int) bool\n}\n\npub type B = int\npub type A = B\npub type Impl int\npub func (i Impl) work(x A) bool { return true }\n"

func TestImplementationsSignatureAliasChain(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///alias_chain.gx", Src: aliasChainSigSrc}})
	names := implNames(w, "file:///alias_chain.gx", aliasChainSigSrc, 2, "Worker")
	if !names["Impl"] {
		t.Fatalf("别名链 work(A->B->int) 应匹配 work(int)，得到 %v", names)
	}
}

// 复合类型内的别名：map[string]Alias / chan Alias / *Alias。
const aliasCompositeSrc = "package foo\n\npub type Alias = int\n\npub type MWorker interface {\n    pub work(m map[string]Alias)\n}\npub type MImpl int\npub func (m MImpl) work(v map[string]int) {}\n\npub type CWorker interface {\n    pub work(c chan Alias)\n}\npub type CImpl int\npub func (c CImpl) work(v chan int) {}\n\npub type PWorker interface {\n    pub work(p *Alias)\n}\npub type PImpl int\npub func (p PImpl) work(v *int) {}\n"

func TestImplementationsSignatureAliasInComposite(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///alias_comp.gx", Src: aliasCompositeSrc}})
	cases := []struct {
		line     int
		anchor   string
		wantImpl string
	}{
		{4, "MWorker", "MImpl"},
		{10, "CWorker", "CImpl"},
		{16, "PWorker", "PImpl"},
	}
	for _, c := range cases {
		names := implNames(w, "file:///alias_comp.gx", aliasCompositeSrc, c.line, c.anchor)
		if !names[c.wantImpl] {
			t.Errorf("复合类型别名 %s 应匹配 %s，得到 %v", c.anchor, c.wantImpl, names)
		}
	}
}

// 别名环 type A = B; type B = A 不应死循环（展开到访问集合命中即停）。
const aliasCycleSrc = "package foo\n\npub type A = B\npub type B = A\n\npub type IWorker interface {\n    pub work(x A)\n}\npub type IImpl int\npub func (i IImpl) work(x B) bool { return true }\n"

func TestImplementationsSignatureAliasCycle(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///alias_cycle.gx", Src: aliasCycleSrc}})
	// 只验证不 panic / 不死循环；结果无论是否匹配均可接受。
	_ = implNames(w, "file:///alias_cycle.gx", aliasCycleSrc, 5, "IWorker")
}

// 跨包别名：接口 work(f.Alias)（f.Alias = int 在 lib 包），实现 work(int) 应匹配。
const crossAliasLib = "package lib\n\npub type Alias = int\npub type Real int\n"
const crossAliasApp = "package app\n\nimport f \"mod.com/lib\"\n\npub type Worker interface {\n    pub work(x f.Alias) bool\n}\npub type Impl int\npub func (i Impl) work(x int) bool { return true }\npub type Wrong int\npub func (w Wrong) work(x f.Real) bool { return true }\n"

func TestImplementationsSignatureCrossPackageAlias(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ca_lib.gx", Src: crossAliasLib},
		{URI: "file:///ca_app.gx", Src: crossAliasApp},
	})
	names := implNames(w, "file:///ca_app.gx", crossAliasApp, 4, "Worker")
	if !names["Impl"] {
		t.Fatalf("跨包别名 f.Alias(=int) 应匹配 work(int)，得到 %v", names)
	}
	if names["Wrong"] {
		t.Fatalf("f.Real 非别名，不应等价 int，得到 %v", names)
	}
}
