package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestDiagnoseTreeIssues 验证建树期就地捕获的 7 个 JSX 结构诊断码与 compiler
// 对齐（只断言码，不比对消息文本——AST 层用简短描述）。同时断言合法形态零误报。
func TestDiagnoseTreeIssues(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string // 期望的诊断码集合（顺序无关）
	}{
		{"attr-unknown-colon", "package p\nfunc F() any { return <div bind:value={1}/> }\n", []string{"attr-unknown"}},
		{"attr-unknown-event", "package p\nfunc F() any { return <div onClik={()=>{}}/> }\n", []string{"attr-unknown"}},
		{"attr-unsupported-class", "package p\nfunc F() any { return <div class={{a:1}}/> }\n", []string{"attr-unsupported"}},
		{"attr-unsupported-dollar", "package p\nfunc F() any { return <div title=\"a ${n}\"/> }\n", []string{"attr-unsupported"}},
		{"event-handler-signature", "package p\nfunc F() any { return <div onClick={(ev scene.SyntheticEvent)=>{}}/> }\n", []string{"event-handler-signature"}},
		{"jsx-control-statement", "package p\nfunc F() any { return <div>for x in y {}</div> }\n", []string{"jsx-control-statement"}},
		{"jsx-block-comment", "package p\nfunc F() any { return <div>{/* hi */}</div> }\n", []string{"jsx-block-comment"}},
		{"jsx-multi-root", "package p\nfunc F() any { return <div/><span/> }\n", []string{"jsx-multi-root"}},
		{"jsx-return-if", "package p\nfunc F() any { return if true {<a/>} else {<b/>} }\n", []string{"jsx-return-if"}},
		// 合法形态零误报。
		{"valid-style-event", "package p\nfunc F() any { return <div style={{fontSize:12}} onClick={()=>{}}/> }\n", nil},
		{"valid-single-root", "package p\nfunc F() any { return <div/> }\n", nil},
		{"valid-custom-event", "package p\nfunc F() any { return <div onFoo={()=>{}}/> }\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// compiler 权威诊断码集合。
			cr, err := compiler.Compile("in.gx", tc.src)
			if err != nil {
				t.Fatalf("compiler: %v", err)
			}
			wantSet := map[string]bool{}
			for _, d := range cr.Analysis.Diagnostics() {
				wantSet[d.Code] = true
			}
			// frontast 建树期诊断码集合。
			gotSet := map[string]bool{}
			for _, d := range Diagnose(Parse(tc.src)) {
				gotSet[d.Code] = true
			}
			if len(wantSet) != len(gotSet) {
				t.Fatalf("diag codes mismatch: compiler=%v frontast=%v", keysOf(wantSet), keysOf(gotSet))
			}
			for code := range wantSet {
				if !gotSet[code] {
					t.Errorf("missing code %q (compiler=%v frontast=%v)", code, keysOf(wantSet), keysOf(gotSet))
				}
			}
			for _, code := range tc.want {
				if !gotSet[code] {
					t.Errorf("expected code %q not reported", code)
				}
			}
		})
	}
}

func keysOf(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestDiagnoseTreeReadOnly 验证建树期旁挂诊断不改树、Print 恒等。
func TestDiagnoseTreeReadOnly(t *testing.T) {
	for _, src := range []string{
		"package p\nfunc F() any { return <div bind:value={1}>for x in y {}</div> }\n",
		"package p\nfunc F() any { return <div/><span/> }\n",
		"package p\nfunc F() any { return <div onClick={(e scene.SyntheticEvent)=>{}}/> }\n",
	} {
		root := Parse(src)
		before := Print(root)
		_ = Diagnose(root)
		if got := Print(root); got != before {
			t.Fatalf("Diagnose mutated tree: before=%q after=%q", before, got)
		}
		if before != src {
			t.Fatalf("Print(Parse(src)) != src:\n got %q\nwant %q", before, src)
		}
	}
}

// TestDiagnoseTreeViaFrontend 验证建树期诊断透过可插拔前端钩子抵达生产路径：
// 切换后 res.Analysis.Diagnostics() 能读到这些码（CLI/LSP 的真实消费口）。
func TestDiagnoseTreeViaFrontend(t *testing.T) {
	src := "package p\nfunc F() any { return <div bind:value={1}>for x in y {}</div> }\n"
	want := []string{"attr-unknown", "jsx-control-statement"}
	InstallAsCompilerFrontend()
	defer compiler.SetFrontend(nil)
	res, err := compiler.Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, d := range res.Analysis.Diagnostics() {
		got[d.Code] = true
	}
	for _, code := range want {
		if !got[code] {
			t.Errorf("code %q not reachable via frontend switch (got %v)", code, keysOf(got))
		}
	}
}
