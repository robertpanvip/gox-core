// astanalysis_contract_test.go —— 阶段 B 对拍：AST 语义层 vs 旧 token 语义层。
//
// 用阶段 0 冻结的契约快照逻辑（snapshotOf），对同一批源码分别序列化
// syntax.AnalyzeSemantics（旧）与 NewAstAnalysis（新）的对外查询语义。
//
// 断言分三档（人工核对过全部差异，均为合理差异）：
//  1. 核心消费面（FUNCGX/NAMED/GUARD/ELSE/DIAG）：逐字严格相等。这些是 check 层
//     真正依赖的语义，任何偏差都是回归。
//  2. 函数签名（FUNC/FUNCTOK）：归一化旧实现的 `params=[package]` bug 后相等
//     （旧 token 层把 `package main` 误当 main 的参数，AST 版正确给出空参）。
//  3. 类型/符号（SYM/TYPE/TYPEGX）：AST 推断只会更强——要求旧版的每个语义项在新版
//     中存在（超集），且共有名字若旧版已给出具体类型则必须一致；旧版 unknown 的
//     项允许新版精化为具体类型（如 x:unknown → x:int）。
package frontast

import (
	"sort"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// 编译期断言：新旧两个实现都满足中立 Analyzer 接口。
var _ syntaxapi.Analyzer = (*AstAnalysis)(nil)
var _ syntaxapi.Analyzer = (*syntax.Analysis)(nil)

func TestAstAnalysisParity(t *testing.T) {
	for _, c := range analysisContractCases {
		t.Run(c.name, func(t *testing.T) {
			old := parseSnap(snapshotOf(syntax.AnalyzeSemantics(c.src), c.src))
			newS := parseSnap(snapshotOf(NewAstAnalysis(c.src), c.src))

			// 1) 核心消费面严格相等。
			for _, tag := range []string{"FUNCGX", "NAMED", "GUARD", "ELSE", "DIAG"} {
				assertSetEq(t, tag, old[tag], newS[tag])
			}

			// 2) 函数签名：归一化 package bug 后相等。
			assertSetEq(t, "FUNC/FUNCTOK(both)",
				union(normalizeFunc(old["FUNC"]), normalizeFunc(old["FUNCTOK"])),
				union(normalizeFunc(newS["FUNC"]), normalizeFunc(newS["FUNCTOK"])))

			// 3) 类型/符号：AST 推断为超集且精化一致。
			assertSymbolsEnhanced(t, "SYM", old["SYM"], newS["SYM"])
			assertTypeEnhanced(t, "TYPE", old["TYPE"], newS["TYPE"])
			assertTypeEnhanced(t, "TYPEGX", old["TYPEGX"], newS["TYPEGX"])
		})
	}
}

// parseSnap 把快照文本按 tag 分组为集合。
func parseSnap(s string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, line := range strings.Split(s, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) != 2 {
			continue
		}
		if out[parts[0]] == nil {
			out[parts[0]] = map[string]bool{}
		}
		out[parts[0]][parts[1]] = true
	}
	return out
}

func union(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func normalizeFunc(s map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range s {
		out[strings.ReplaceAll(k, "params=[package]", "params=[]")] = true
	}
	return out
}

func assertSetEq(t *testing.T, label string, want, got map[string]bool) {
	t.Helper()
	if len(want) != len(got) {
		t.Errorf("%s 数量不等: old=%d new=%d\n  only-old=%v\n  only-new=%v",
			label, len(want), len(got), setDiff(want, got), setDiff(got, want))
		return
	}
	for k := range want {
		if !got[k] {
			t.Errorf("%s 不等: only-old=%v only-new=%v", label, setDiff(want, got), setDiff(got, want))
			return
		}
	}
}

func setDiff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// assertSymbolsEnhanced：旧版的每个名字在新版存在；共有名字若旧版类型非
// unknown 则必须一致（精化只允许 unknown → 具体）。
func assertSymbolsEnhanced(t *testing.T, label string, old, newS map[string]bool) {
	t.Helper()
	oldByName := map[string]string{}
	for s := range old {
		parts := strings.SplitN(s, "|", 2)
		if len(parts) == 2 {
			oldByName[parts[0]] = parts[1]
		}
	}
	newByName := map[string]string{}
	for s := range newS {
		parts := strings.SplitN(s, "|", 2)
		if len(parts) == 2 {
			newByName[parts[0]] = parts[1]
		}
	}
	for name, ot := range oldByName {
		nt, ok := newByName[name]
		if !ok {
			t.Errorf("%s 缺失名字 %s (old type=%s)", label, name, ot)
			continue
		}
		if ot != "unknown" && nt != ot {
			t.Errorf("%s 类型回退: %s old=%s new=%s", label, name, ot, nt)
		}
	}
}

// assertTypeEnhanced：旧版的每条类型语义在新版必须存在（AST 只增强不减弱）。
func assertTypeEnhanced(t *testing.T, label string, old, newS map[string]bool) {
	t.Helper()
	for k := range old {
		if !newS[k] {
			t.Errorf("%s 语义缺失: old=%q (new=%v)", label, k, sortedKeys(newS))
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
