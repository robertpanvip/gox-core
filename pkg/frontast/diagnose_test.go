package frontast

import (
	"strings"
	"testing"
)

// TestDiagnoseUnimportedComp 验证未声明/未导入组件报 jsx-comp-undeclared，
// 本文件声明、import、原生元素、内置 For 均不误报。单文件保守口径。
func TestDiagnoseUnimportedComp(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantLen int
		wantMsg string // 非空时断言诊断消息含此串
	}{
		{
			name:    "bare-button-unimported",
			src:     "package main\nfunc main() { _ = <Button>x</Button> }\n",
			wantLen: 1,
			wantMsg: "<Button> 未声明也未导入",
		},
		{
			name:    "declared-in-file",
			src:     "package main\nfunc Button() int { return 1 }\nfunc main() { _ = <Button>x</Button> }\n",
			wantLen: 0,
		},
		{
			name:    "declared-type-in-file",
			src:     "package main\ntype Button struct{}\nfunc main() { _ = <Button>x</Button> }\n",
			wantLen: 0,
		},
		{
			name:    "has-import-conservative",
			src:     "package main\nimport \"fmt\"\nfunc main() { _ = <Button>x</Button>; _ = fmt.Sprint }\n",
			wantLen: 0,
		},
		{
			name:    "dotted-with-import-alias",
			src:     "package main\nimport \"ui\"\nfunc main() { _ = <ui.Button>x</ui.Button> }\n",
			wantLen: 0,
		},
		{
			name:    "native-elems-no-diag",
			src:     "package main\nfunc main() { _ = <div><span>x</span></div> }\n",
			wantLen: 0,
		},
		{
			name:    "builtin-for-no-diag",
			src:     "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul> }\n",
			wantLen: 0,
		},
		{
			name:    "nested-comp-unimported",
			src:     "package main\nfunc main() { _ = <div><Card title=\"x\"/></div> }\n",
			wantLen: 1,
			wantMsg: "<Card> 未声明也未导入",
		},
		{
			name:    "two-distinct-comps",
			src:     "package main\nfunc main() { _ = <div><A/><B/></div> }\n",
			wantLen: 2,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := Diagnose(Parse(c.src))
			if len(diags) != c.wantLen {
				t.Fatalf("诊断数=%d want=%d；got=%+v", len(diags), c.wantLen, diags)
			}
			if c.wantMsg != "" && !strings.Contains(diags[0].Message, c.wantMsg) {
				t.Errorf("诊断消息=%q want 含 %q", diags[0].Message, c.wantMsg)
			}
		})
	}
}

// TestDiagnoseReadOnly 确认诊断不改树：Print(Parse(src)) 恒等，产物不受影响。
func TestDiagnoseReadOnly(t *testing.T) {
	src := "package main\nfunc main() { _ = <Button>x</Button> }\n"
	root := Parse(src)
	before := Print(root)
	_ = Diagnose(root)
	if got := Print(root); got != before {
		t.Errorf("Diagnose 污染了树：\n got=%q\nwant=%q", got, before)
	}
	if got := Print(Parse(src)); got != src {
		t.Errorf("round-trip 有损：\n got=%q\nwant=%q", got, src)
	}
	// 诊断不影响生成产物：组件已被降级为 scene.Props 调用，且不含原始 JSX 文本。
	gen := GenerateGoFromTree(root)
	if strings.Contains(gen, "<Button>") {
		t.Errorf("生成产物不应残留原始 JSX，got=%q", gen)
	}
	if !strings.Contains(gen, "scene.Props") {
		t.Errorf("组件应降级为 scene.Props 调用，got=%q", gen)
	}
}

// TestDiagnosePos 确认诊断带有效坐标（行号 > 0）。
func TestDiagnosePos(t *testing.T) {
	src := "package main\nfunc main() {\n  _ = <Button>x</Button>\n}\n"
	diags := Diagnose(Parse(src))
	if len(diags) != 1 {
		t.Fatalf("期望 1 条诊断，got=%d", len(diags))
	}
	if diags[0].Pos.Line <= 0 {
		t.Errorf("诊断坐标无效：%+v", diags[0].Pos)
	}
	if diags[0].Code != "jsx-comp-undeclared" {
		t.Errorf("诊断码=%q want jsx-comp-undeclared", diags[0].Code)
	}
}
