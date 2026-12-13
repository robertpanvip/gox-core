// analysis_contract_test.go —— Analysis 对外查询契约的行为快照（阶段 0：契约冻结）。
//
// 目的：syntax.Analysis 即将从「token transform 管线」重写为「AST 驱动」。
// 为保证重写前后行为等价，本文件先把 Analysis 全部 13 个导出查询方法在
// 一组代表性 GX 源码上的返回值序列化成稳定快照（golden），作为对拍基准。
//
// 快照只记录对外可观察的「语义值集合」（去重后排序），不记录产生它们的 token
// 坐标 multiplicity——后者是内部实现细节，重写后布局可能改变。类型用
// Type.String()；诊断用 Code@line:col:Message；坐标类查询记录「哪个语义值可被
// 命中」。重写完成后人工核对 golden 差异；正常运行时只读比对，契约漂移即 fail。
package frontast

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

const analysisGoldenFile = "testdata/analysis_contract.golden"

// analysisContractCases 覆盖 Analysis 全部对外查询语义：
//   - 基础符号 / 类型推断
//   - 联合类型 + is 守卫收窄（GuardAt / ElseShadowAt / TypeAtGx / TypeAtShadowed）
//   - 函数签名索引（FuncSig / FuncSigAtGx / FuncSigAtTok，含方法接收者）
//   - 命名类型别名（NamedType，含联合别名展开与 p_/大小写回退）
//   - 诊断（infer-return-mismatch / union-member 等语义诊断）
var analysisContractCases = []struct {
	name string
	src  string
}{
	{"simple-vars", "package main\nfunc main() {\n  x := 1\n  s := \"hi\"\n  _ = x\n  _ = s\n}\n"},
	{"union-is-guard", "package main\ntype A struct{ X int }\ntype B struct{ Y int }\ntype U = A | B\nfunc f(v U) int {\n  if (v is A) { return v.X } else { return 0 }\n}\n"},
	{"union-else-shadow", "package main\ntype U = int | string\nfunc f(v U) int {\n  if (v is int) { return v } else { return 0 }\n}\n"},
	{"func-sig", "package main\nfunc add(a int, b int) int { return a + b }\nfunc greet(name string) string { return name }\nfunc main() { _ = add(1, 2); _ = greet(\"x\") }\n"},
	{"method-sig", "package main\ntype T struct{ n int }\nfunc (t T) Get() int { return t.n }\nfunc main() { var t T; _ = t.Get() }\n"},
	{"named-union", "package main\ntype MyU = int | string\nfunc f(v MyU) int { return 0 }\nfunc main(){ _ = f }\n"},
	{"infer-mismatch", "package main\nfunc f() {\n  if true { return 1 } else { return \"x\" }\n}\nfunc main(){ _ = f }\n"},
	{"sig-var", "package main\nfunc main() {\n  sig count = 0\n  _ = count\n}\n"},
}

// noiseNames 是 lexer/语义收集产生的非语义噪声，不纳入契约快照。
var noiseNames = map[string]bool{"package": true, "": true, "_": true}

func TestAnalysisContractSnapshot(t *testing.T) {
	var b strings.Builder
	for _, c := range analysisContractCases {
		b.WriteString(fmt.Sprintf("===== CASE %s =====\n", c.name))
		b.WriteString(snapshotAnalysis(c.src))
	}
	got := b.String()

	if os.Getenv("GOX_UPDATE_ANALYSIS_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(analysisGoldenFile, []byte(got), 0644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		t.Logf("golden 已更新: %s (%d 字节)", analysisGoldenFile, len(got))
		return
	}

	want, err := os.ReadFile(analysisGoldenFile)
	if err != nil {
		t.Fatalf("读取 golden 失败（用 GOX_UPDATE_ANALYSIS_GOLDEN=1 生成）: %v", err)
	}
	if got != string(want) {
		t.Errorf("Analysis 契约漂移！got != golden。\n--- got ---\n%s\n--- golden ---\n%s", got, string(want))
	}
}

// snapshotAnalysis 把 src 经 AnalyzeSemantics 产出的 Analysis 的全部对外查询
// 语义序列化为稳定文本。只依赖导出 API + syntax.New lexer，因此重写内部实现后
// 仍能用同一段测试代码重建快照。
func snapshotAnalysis(src string) string {
	return snapshotOf(syntax.AnalyzeSemantics(src), src)
}

// snapshotOf 把任意 Analyzer 实现的对外查询语义序列化为稳定文本。阶段 B 用它
// 对拍旧 token 语义层（syntax.Analysis）与新 AST 语义层（AstAnalysis）。
func snapshotOf(a syntaxapi.Analyzer, src string) string {
	toks := syntaxapi.New(src).AllTokens()

	var b strings.Builder

	// 1) Diagnostics：按 String() 排序（Code@pos 稳定）。
	diags := a.Diagnostics()
	ds := make([]string, 0, len(diags))
	for _, d := range diags {
		ds = append(ds, d.String())
	}
	sort.Strings(ds)
	for _, s := range ds {
		b.WriteString("DIAG " + s + "\n")
	}

	// 2) Symbols：Name|Type 去重排序，过滤噪声。
	syms := a.Symbols()
	ss := set()
	for _, s := range syms {
		if noiseNames[s.Name] {
			continue
		}
		ss.add(s.Name + "|" + s.Type.String())
	}
	writeSet(&b, "SYM", ss)

	// 3) TypeAt / TypeAtShadowed：lexer Ident 位置驱动，记录
	//    name => (type, shadowed) 的语义集合（去重，不含坐标 multiplicity）。
	ts := set()
	for i, tk := range toks {
		if tk.Kind != syntaxapi.Ident || noiseNames[tk.Text] {
			continue
		}
		t := a.TypeAt(tk.Text, i)
		sh := a.TypeAtShadowed(tk.Text, i)
		if t.String() == "unknown" && sh.String() == "unknown" {
			continue
		}
		ts.add(fmt.Sprintf("%s => type=%s shadowed=%s", tk.Text, t.String(), sh.String()))
	}
	writeSet(&b, "TYPE", ts)

	// 4) TypeAtGx：GX 坐标查询命中语义 => 记录 name => type 集合。
	tg := set()
	for _, tk := range toks {
		if tk.Kind != syntaxapi.Ident || noiseNames[tk.Text] {
			continue
		}
		if t, ok := a.TypeAtGx(tk.Text, tk.Pos.Line, tk.Pos.Col); ok {
			tg.add(fmt.Sprintf("%s => %s", tk.Text, t.String()))
		}
	}
	writeSet(&b, "TYPEGX", tg)

	// 5) FuncSig：候选名（符号 + lexer 标识符）按名查，收集签名集合。
	candidates := set()
	for _, s := range syms {
		if !noiseNames[s.Name] {
			candidates.add(s.Name)
		}
	}
	for _, tk := range toks {
		if tk.Kind == syntaxapi.Ident && !noiseNames[tk.Text] {
			candidates.add(tk.Text)
		}
	}
	sigs := set()
	for name := range candidates {
		if sig, ok := a.FuncSig(name); ok {
			sigs.add(fmt.Sprintf("%s params=[%s] results=[%s]", sig.Name, typesText(sig.Params), typesText(sig.Results)))
		}
	}
	writeSet(&b, "FUNC", sigs)

	// 6) FuncSigAtTok：全 token 下标查询，记录可命中的签名集合（去重）。
	ft := set()
	for i := range toks {
		if sig, ok := a.FuncSigAtTok(i); ok {
			ft.add(fmt.Sprintf("%s params=[%s] results=[%s]", sig.Name, typesText(sig.Params), typesText(sig.Results)))
		}
	}
	writeSet(&b, "FUNCTOK", ft)

	// 7) FuncSigAtGx：GX 坐标查询，记录可命中的签名集合（去重）。
	fg := set()
	for _, tk := range toks {
		if tk.Kind != syntaxapi.Ident || noiseNames[tk.Text] {
			continue
		}
		if sig, ok := a.FuncSigAtGx(tk.Pos.Line, tk.Pos.Col); ok {
			fg.add(fmt.Sprintf("%s results=[%s]", sig.Name, typesText(sig.Results)))
		}
	}
	writeSet(&b, "FUNCGX", fg)

	// 8) NamedType：候选名 + 大小写/p_ 回退分支查询，记录别名 => 展开类型。
	nt := set()
	for name := range candidates {
		if t, ok := a.NamedType(name); ok {
			nt.add(fmt.Sprintf("%s => %s", name, t.String()))
		}
	}
	for _, name := range []string{"MyU", "p_MyU", "myU", "U", "p_U", "u"} {
		if t, ok := a.NamedType(name); ok {
			nt.add(fmt.Sprintf("%s => %s", name, t.String()))
		}
	}
	writeSet(&b, "NAMED", nt)

	// 9) GuardAt：每个 Pos 查守卫，记录语义集合（recv/target/标志位）。
	g := set()
	for _, tk := range toks {
		if guard, ok := a.GuardAt(tk.Pos); ok {
			g.add(fmt.Sprintf("recv=%s target=%s neg=%v thenUse=%v condUse=%v",
				guard.Recv, guard.Target.String(), guard.Negated, guard.ThenUsesRecv, guard.CondUsesRecv))
		}
	}
	writeSet(&b, "GUARD", g)

	// 10) ElseShadowAt：每个 Pos 查 else shadow，记录语义集合。
	e := set()
	for _, tk := range toks {
		if es, ok := a.ElseShadowAt(tk.Pos); ok {
			e.add(fmt.Sprintf("recv=%s narrow=%s", es.Recv, es.Narrow.String()))
		}
	}
	writeSet(&b, "ELSE", e)

	return b.String()
}

// --- 小型有序集合，保证快照确定性 ---
type strSet map[string]bool

func set() strSet             { return strSet{} }
func (s strSet) add(v string) { s[v] = true }
func (s strSet) sorted() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
func writeSet(b *strings.Builder, tag string, s strSet) {
	for _, v := range s.sorted() {
		b.WriteString(tag + " " + v + "\n")
	}
}

func typesText(ts []syntaxapi.Type) string {
	parts := make([]string, 0, len(ts))
	for _, t := range ts {
		parts = append(parts, t.String())
	}
	return strings.Join(parts, ",")
}
