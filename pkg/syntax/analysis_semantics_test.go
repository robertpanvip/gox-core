package syntax

import (
	"testing"
)

// TestAnalyzeSemanticsParity 验证精简语义入口 AnalyzeSemantics 与完整管线
// CompileWithProjectContracts 在语义查询能力（Symbols/TypeAt/FuncSig）上等价。
//
// 这是「生产已切到 frontast.AstAnalysis，syntax 语义层仅作语法测试/对拍基准保留」这一重构的正确性基石：
// 语义字段只在 Analyze + 返回类型推断中写入，后续 desugar/emit 不改语义。
func TestAnalyzeSemanticsParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"simple-vars", "package main\nfunc main() {\n  x := 1\n  s := \"hi\"\n  _ = x\n  _ = s\n}\n"},
		{"union-narrow", "package main\ntype A struct{ X int }\ntype B struct{ Y int }\ntype U = A | B\nfunc f(v U) int {\n  if a, ok := v.(A); ok {\n    return a.X\n  }\n  return 0\n}\n"},
		{"func-sig", "package main\nfunc add(a int, b int) int { return a + b }\nfunc main() {\n  _ = add(1, 2)\n}\n"},
		{"sig-var", "package main\nfunc main() {\n  sig count = 0\n  _ = count\n}\n"},
		{"default-param", "package main\nfunc greet(name string = \"x\") string { return name }\nfunc main() { _ = greet() }\n"},
		{"sig-field-default", "package main\ntype Props struct{ sig count int = 0 }\nfunc main() {\n  p := Props{count: 1}\n  _ = p.count\n}\n"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			full, err := CompileWithProjectContracts(c.name+".gx", c.src, DefaultModule, nil, nil)
			if err != nil {
				t.Fatalf("完整管线失败: %v", err)
			}
			fa := full.Analysis

			// 精简入口内部按同一 token 序列构建；这里重建 token 流用于逐下标对比。
			la := AnalyzeSemantics(c.src)
			toks := New(c.src).AllTokens()
			collectAndStripFieldDefaults(toks)
			sd := collectSignalFieldDecls(toks)
			buildSignalFieldTable(toks, sd)
			toks = downgradeSignalFields(toks, sd)
			b := Bind(toks)
			toks, _ = stripDefaults(toks)
			st := collectSignalTypes(toks)
			toks = transformSignals(toks, b)
			transformFuncReturnInfer(toks, la, b, st)

			// 1) 符号表全集
			fs, ls := fa.Symbols(), la.Symbols()
			if len(fs) != len(ls) {
				t.Fatalf("Symbols 数量不一致: full=%d light=%d", len(fs), len(ls))
			}
			for i := range fs {
				if fs[i].Name != ls[i].Name || fs[i].Type.String() != ls[i].Type.String() {
					t.Errorf("Symbols[%d]: full=(%s,%s) light=(%s,%s)", i,
						fs[i].Name, fs[i].Type.String(), ls[i].Name, ls[i].Type.String())
				}
			}

			// 2) 标识符类型逐点对比
			for i, tk := range toks {
				if tk.Kind != Ident || tk.Text == "" {
					continue
				}
				ft := fa.TypeAt(tk.Text, i)
				lt := la.TypeAt(tk.Text, i)
				if ft.String() != lt.String() {
					t.Errorf("TypeAt(%s@%d): full=%q light=%q", tk.Text, i, ft.String(), lt.String())
				}
			}

			// 3) 函数签名存在性
			for _, sym := range fs {
				_, fok := fa.FuncSig(sym.Name)
				_, lok := la.FuncSig(sym.Name)
				if fok != lok {
					t.Errorf("FuncSig(%s) 存在性: full=%v light=%v", sym.Name, fok, lok)
				}
			}
		})
	}
}

// TestAnalyzeSemanticsSelfDiagnostics 验证精简入口自带语义诊断
// （返回类型推断失败 / 递归推断失败），这些不需要 AST 侧重复实现。
func TestAnalyzeSemanticsSelfDiagnostics(t *testing.T) {
	cases := []struct{ src, want string }{
		{"package main\nfunc f() {\n  if true { return 1 } else { return \"x\" }\n}\nfunc main(){ _ = f }\n", "infer-return-mismatch"},
		{"package main\nfunc f() { return f() }\nfunc main(){ _ = f }\n", "infer-recursive"},
	}
	for _, c := range cases {
		an := AnalyzeSemantics(c.src)
		found := false
		for _, d := range an.Diagnostics() {
			if d.Code == c.want {
				found = true
			}
		}
		if !found {
			t.Errorf("精简入口应自带诊断 %s，got=%v", c.want, an.Diagnostics())
		}
	}
}
