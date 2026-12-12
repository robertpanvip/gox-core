// emitter_align_test.go —— 第26发：剩余 6 个 examples 差异的机制回归。
//
// 覆盖五类机制（均与 compiler.Compile 逐 token 对拍，忽略空白）：
//  1. computed 变量（let x = Signal.computed(...)）像 sig 一样读补 ()；
//  2. signal 包别名 reconcile（源码已 import → 复用别名、不重复注入）；
//  3. 复合组件调用的命名空间前缀保留（widgets.ThemeProvider）；
//  4. 箭头函数体 JSX 插值的 sig/computed 读补 ()（作用域锚点）；
//  5. 箭头 block body 结构化旁挂子树：嵌套箭头降级、sig 复合赋值、散叶 external；
//  6. 外部包方法实参的裸对象字面量期望类型补全（app.WindowConfig{Title:...}）。
package frontast

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestAlignComputedSigRead computed 派生信号读补 ()（对齐 compiler.collectSignalVars）。
func TestAlignComputedSigRead(t *testing.T) {
	cases := []string{
		"package main\nsig count = 0\nlet doubled = Signal.computed(() => count * 2)\nfunc f(){ _ = doubled }\n",
		"package main\nsig count = 0\nlet doubled = Signal.computed(() => count * 2)\nfunc f(){ _ = <div>{doubled}</div> }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestAlignSignalAlias 源码已 import runtime/signal 时复用别名、不重复注入 import。
func TestAlignSignalAlias(t *testing.T) {
	cases := []string{
		"package main\nimport \"github.com/robertpanvip/gox-core/runtime/signal\"\nsig count = 0\nlet d = Signal.computed(() => count * 2)\n",
		"package main\nsig count = 0\n", // 未 import → 注入 Signal
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestAlignComponentNamespace 组件调用保留命名空间前缀。
func TestAlignComponentNamespace(t *testing.T) {
	src := "package main\nimport \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc f(){ _ = <widgets.ThemeProvider value=\"x\"/> }\n"
	assertGoParity(t, src)
}

// TestAlignBlockLambdaStructured 箭头 block body 结构化：嵌套箭头、sig 复合赋值、
// external 还原全部走既有横切（建树期旁挂子树，不改主树、Print 无损）。
func TestAlignBlockLambdaStructured(t *testing.T) {
	cases := []string{
		"package main\nsig count = 0\nfunc f(){ Signal.safe(() => { count += 1 }) }\n",
		"package main\nimport \"fmt\"\nfunc f(){ Signal.effect(() => { fmt.println(\"x\") }) }\n",
		"package main\nsig n = 0\nfunc f(){ Signal.effect(() => { n += 2; n -= 1 }) }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestAlignObjectLitExpectType 外部包方法实参的裸对象字面量补全为具名类型 + 字段大写。
func TestAlignObjectLitExpectType(t *testing.T) {
	src := "package main\nimport (\n  scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n  app \"github.com/robertpanvip/gox-core/runtime/app\"\n)\nfunc f(){ handle := app.use(app.HeadlessBackend()); handle.render(() => <div/>, {title: \"x\", width: 2, height: 2}) }\n"
	assertGoParity(t, src)
}

// TestAlignAllExamples 15 个 examples 全量 token 对拍（忽略空白），守护整体对齐不回退。
func TestAlignAllExamples(t *testing.T) {
	files, _ := filepath.Glob("../../examples/*.gx")
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no examples found")
	}
	nows := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				continue
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	for _, f := range files {
		srcB, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(srcB)
		var want string
		r, e := compiler.Compile(f, src)
		if e == nil {
			want = r.GoSource
		} else {
			r2, e2 := compiler.CompileScene(f, src)
			if e2 != nil {
				t.Fatalf("%s: compiler error: %v", filepath.Base(f), e2)
			}
			want = r2.GoSource
		}
		got := GenerateGoFromTree(Parse(src))
		if nows(want) != nows(got) {
			t.Errorf("%s not aligned", filepath.Base(f))
		}
	}
}
