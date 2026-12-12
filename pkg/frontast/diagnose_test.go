package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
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

// TestDiagnoseForNotList 验证 <For each> 传非列表类型时报 for-not-list，
// 消息与 compiler 逐字对齐（对齐 compiler.reportForNotList）。三情形：map 字面量
// 变量、string 变量、函数返回 map；两处不误报：普通切片、func() []T 切片 getter。
func TestDiagnoseForNotList(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool   // 是否应报 for-not-list
		coll string // 期望消息里的类型文本
	}{
		{"map字面量变量", `package main
func main() {
	m := map[string]int{}
	_ = <For each={m}>{u => <span>{u}</span>}</For>
}
`, true, "map[string]int"},
		{"string变量", `package main
func main() {
	s := "abc"
	_ = <For each={s}>{u => <span>{u}</span>}</For>
}
`, true, "string"},
		{"函数返回map", `package main
func getM() map[string]int { return nil }
func main() {
	_ = <For each={getM()}>{u => <span>{u}</span>}</For>
}
`, true, "map[string]int"},
		{"普通切片不误报", `package main
func main() {
	xs := []int{1, 2}
	_ = <For each={xs}>{u => <span>{u}</span>}</For>
}
`, false, ""},
		{"切片getter不误报", `package main
func main() {
	rows := func() []int { return nil }
	_ = <For each={rows()}>{u => <span>{u}</span>}</For>
}
`, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := Diagnose(Parse(c.src))
			var got *Diag
			for i := range diags {
				if diags[i].Code == "for-not-list" {
					got = &diags[i]
					break
				}
			}
			if !c.want {
				if got != nil {
					t.Errorf("不应报 for-not-list，got=%q", got.Message)
				}
				return
			}
			if got == nil {
				t.Fatalf("应报 for-not-list，diags=%+v", diags)
			}
			wantMsg := "<For> 需要列表，但 each 的类型 " + c.coll +
				" 不是列表；请先转成切片再用 <For> 渲染"
			if got.Message != wantMsg {
				t.Errorf("消息=%q want=%q", got.Message, wantMsg)
			}
			if got.Pos.Line <= 0 {
				t.Errorf("坐标无效：%+v", got.Pos)
			}
		})
	}
}

// TestDiagnoseForNotListCompilerParity 确认 frontast 的 for-not-list 消息与
// compiler.CompileScene 产出的诊断逐字一致。
func TestDiagnoseForNotListCompilerParity(t *testing.T) {
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func main() {
	s := "abc"
	_ = <For each={s}>{u => <span>{u}</span>}</For>
}
`
	res, err := compiler.CompileScene("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	var cmsg string
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "for-not-list" {
			cmsg = d.Message
		}
	}
	if cmsg == "" {
		t.Fatal("compiler 应产出 for-not-list 诊断")
	}
	var fmsg string
	for _, d := range Diagnose(Parse(src)) {
		if d.Code == "for-not-list" {
			fmsg = d.Message
		}
	}
	if fmsg != cmsg {
		t.Errorf("frontast=%q compiler=%q", fmsg, cmsg)
	}
}
