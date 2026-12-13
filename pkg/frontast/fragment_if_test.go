package frontast

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestFragmentIfDirective 回归：空名 Fragment 直接带 if/else-if/else 指令
// （`< if={cond}>...</>`），作为零 DOM 节点的条件分支载体。
//
// 之前 lexer 不识别 `<` + 空白 的 JSX 起始、parseChildren 不把空名带属性开标签
// 当子元素、emit 又把空名元素吐成 OpElem Arg:""（多一层 DOM），导致 Fragment
// 加 if 无法使用，只能靠 <div> 包裹引入额外节点。修复后：
//   - lexer / compiler.jsx / frontast.jsx_tree 识别并聚合空名 Fragment 的指令属性；
//   - emit 把空名 Fragment 当透明容器（不产 OpElem/OpClose），分支子树直接挂
//     在条件 #frag 下，与原生 JSX 控制块同构。
func TestFragmentIfDirective(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantBranch int // 期望 BranchGetter 分支数（0 表示无条件）
	}{
		{
			name:       "if-else",
			src:        "package p\nfunc f() any { return <div>< if={c}>{a()}</>< else>{b()}</></div> }\n",
			wantBranch: 2,
		},
		{
			name:       "if-elseif-else",
			src:        "package p\nfunc f() any { return <div>< if={c1}>{a()}</>< else-if={c2}>{b()}</>< else>{d()}</></div> }\n",
			wantBranch: 3,
		},
		{
			name:       "if-only",
			src:        "package p\nfunc f() any { return <div>< if={c}>{a()}</></div> }\n",
			wantBranch: 1,
		},
		{
			name:       "nested-fragment",
			src:        "package p\nfunc f() any { return <div>< if={c}><><span>{a()}</span></></>< else>{b()}</></div> }\n",
			wantBranch: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. 与 compiler 产物 token 对拍。
			assertGoParity(t, tc.src)

			// 2. 产物合法 Go。
			got := GenerateGoFromTree(Parse(tc.src))
			if _, err := goparser.ParseFile(token.NewFileSet(), "in.gx", got, goparser.AllErrors); err != nil {
				t.Errorf("产物非合法 Go: %v\n got=%q", err, got)
			}

			// 3. 生成 BranchGetter，且 Fragment 透明（无 OpElem Arg:""）。
			if tc.wantBranch > 0 && !strings.Contains(got, "BranchGetter") {
				t.Errorf("期望生成 BranchGetter，产物=%q", got)
			}
			if strings.Contains(got, `scene.OpElem,Arg:""`) {
				t.Errorf("空名 Fragment 不应产生 OpElem Arg:\"\"（多一层 DOM），产物=%q", got)
			}

			// 4. round-trip 无损。
			root := Parse(tc.src)
			before := Print(root)
			_ = GenerateGoFromTree(root)
			if Print(root) != before {
				t.Errorf("降级污染了树")
			}
			if Print(Parse(tc.src)) != tc.src {
				t.Errorf("round-trip 有损")
			}
		})
	}
}

// TestFragmentIfDoesNotBreakCompare 确认 `<` + 空白 的 JSX 识别不影响比较运算 `a < b`。
func TestFragmentIfDoesNotBreakCompare(t *testing.T) {
	for _, src := range []string{
		"package p\nfunc f() bool { x := 1; return x < 2 }\n",
		"package p\nfunc f(a, b int) bool { return a < b }\n",
	} {
		assertGoParity(t, src)
	}
}
