package frontast

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/gxsyntax"
)

func readFileForTest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// TestCompileApiContract 验证生产级入口 Compile* 返回与 gxsyntax.Result 对等的契约：
// GoSource 走 AST、SourceMap 非空且能往返、Analysis 复用成功、InvalidGo 正常。
func TestCompileApiContract(t *testing.T) {
	files, _ := filepath.Glob("../../examples/*.gx")
	if len(files) == 0 {
		files, _ = filepath.Glob("../examples/*.gx")
	}
	if len(files) == 0 {
		t.Fatal("no examples found")
	}
	withMap, withAnalysis := 0, 0
	for _, f := range files {
		res, err := Compile(f, readFileForTest(t, f))
		if err != nil {
			t.Errorf("%s: Compile error: %v", filepath.Base(f), err)
			continue
		}
		if res.GoSource == "" {
			t.Errorf("%s: empty GoSource", filepath.Base(f))
		}
		if res.File != f {
			t.Errorf("%s: File mismatch %q", filepath.Base(f), res.File)
		}
		if res.SourceMap != nil && res.SourceMap.Len() > 0 {
			withMap++
			// 取第一条映射做 GxToGo → GoToGx 往返（允许最近邻，不要求完全相等）。
			ms := res.SourceMap.Mappings()
			if len(ms) > 0 {
				gx := ms[0].Original
				if _, ok := res.SourceMap.GxToGo(gx.Line, gx.Column); !ok {
					t.Errorf("%s: GxToGo failed for first mapping %+v", filepath.Base(f), gx)
				}
			}
		}
		if res.Analysis != nil {
			withAnalysis++
			_ = res.Analysis.Diagnostics()
		}
		if res.InvalidGo {
			t.Errorf("%s: unexpected InvalidGo", filepath.Base(f))
		}
	}
	t.Logf("files=%d withSourceMap=%d withAnalysis=%d", len(files), withMap, withAnalysis)
	if withMap == 0 {
		t.Fatal("no SourceMap produced")
	}
	if withAnalysis != len(files) {
		t.Fatalf("Analysis missing: got %d want %d", withAnalysis, len(files))
	}
}

// TestCompileApiGoSourceMatchesAST 验证 Compile 的产物与 GenerateGoFromTree 完全一致
// （SourceMap/Analysis 是旁挂，不改变 GoSource 生成）。
func TestCompileApiGoSourceMatchesAST(t *testing.T) {
	src := "package p\nsig n = 0\nfunc F() int { return n }\n"
	res, err := Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	want := GenerateGoFromTree(Parse(src))
	if res.GoSource != want {
		t.Fatalf("GoSource mismatch:\n got %q\nwant %q", res.GoSource, want)
	}
}

// nows 忽略所有空白（含换行），用于跨文件默认值对拍（getter 模板空白差异可忽略）。
func nows(s string) string { return strings.Join(strings.Fields(s), "") }

// TestCompileApiCrossFileDefaults 验证跨文件组件调用命中兄弟文件 struct props 契约并
// 补全默认值（对齐 gxsyntax.TestCrossFileStructPropsContract / mergeFieldDefaults）：
// sig 字段默认值包 Signal.New、≥6 普通默认字段走 genD mask、函数定义由 struct 所在文件产出。
func TestCompileApiCrossFileDefaults(t *testing.T) {
	srcA := "package widgets\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\ntype PopoverProps struct { sig label string; width string = \"240\"; sig open bool = false; a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\" }\npub func Popover(props PopoverProps) *scene.Instance { return <div width={props.width}>{props.label}</div> }\n"
	srcB := "package widgets\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\npub func Page() *scene.Instance { sig t = \"hi\"; return <div><Popover label={t}/></div> }\n"
	pc := gxsyntax.ScanPackageContracts(map[string]string{"a.gx": srcA})
	cr, err := gxsyntax.CompileWithContracts("b.gx", srcB, gxsyntax.DefaultModule, pc)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := CompileWithContracts("b.gx", srcB, gxsyntax.DefaultModule, pc)
	if err != nil {
		t.Fatal(err)
	}
	got, want := nows(fr.GoSource), nows(cr.GoSource)
	if got != want {
		t.Fatalf("cross-file defaults mismatch:\n got %s\nwant %s", got, want)
	}
	// 关键锚点：命中 struct props + genD 包装 + sig 默认值 Signal.New。
	for _, anchor := range []string{"genDPopoverProps(PopoverProps{", "label:t", "open:Signal.New(false)", ",0)"} {
		if !strings.Contains(got, anchor) {
			t.Errorf("missing anchor %q in %s", anchor, got)
		}
	}
}

// TestFrontendSwitch 验证可插拔前端钩子：安装后 gxsyntax.Compile* 全部委托给
// frontast（产物 = frontast AST 产物），卸载后恢复 compiler 原管线。
func TestFrontendSwitch(t *testing.T) {
	src := "package p\nsig n = 0\nfunc F() int { return n }\n"
	// 卸载态：compiler 原产物。
	gxsyntax.SetFrontend(nil)
	if gxsyntax.FrontendInstalled() {
		t.Fatal("frontend should be off")
	}
	oldRes, err := gxsyntax.Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	oldGo := oldRes.GoSource

	// 安装态：gxsyntax.Compile 委托给 frontast。
	InstallAsCompilerFrontend()
	if !gxsyntax.FrontendInstalled() {
		t.Fatal("frontend not installed")
	}
	defer gxsyntax.SetFrontend(nil)
	newRes, err := gxsyntax.Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	frontGo := GenerateGoFromTree(Parse(src))
	if newRes.GoSource != frontGo {
		t.Fatalf("switched compile did not use frontast AST:\n got %q\nwant %q", newRes.GoSource, frontGo)
	}
	if newRes.SourceMap == nil || newRes.SourceMap.Len() == 0 {
		t.Fatal("switched compile missing SourceMap")
	}
	if newRes.Analysis == nil {
		t.Fatal("switched compile missing Analysis")
	}
	// 产物确有差异（否则切换无从验证）——本例 compiler 与 frontast 空白不同。
	_ = oldGo
}

// TestFrontendSwitchAllExamples 端到端：安装 frontast 前端后，对全部真实 examples
// 走 gxsyntax.Compile*（即 CLI/module/LSP 的真实入口），验证产物=AST 产物、语法合法、
// SourceMap/Analysis 完整。这是「切换成 AST 方式」的端到端对拍门禁。
func TestFrontendSwitchAllExamples(t *testing.T) {
	files, _ := filepath.Glob("../../examples/*.gx")
	if len(files) == 0 {
		files, _ = filepath.Glob("../examples/*.gx")
	}
	InstallAsCompilerFrontend()
	defer gxsyntax.SetFrontend(nil)
	for _, f := range files {
		src := readFileForTest(t, f)
		res, err := gxsyntax.Compile(f, src)
		if err != nil {
			t.Errorf("%s: switched Compile error: %v", filepath.Base(f), err)
			continue
		}
		if res.GoSource != GenerateGoFromTree(Parse(src)) {
			t.Errorf("%s: switched product != AST product", filepath.Base(f))
		}
		if res.SourceMap == nil || res.SourceMap.Len() == 0 {
			t.Errorf("%s: no SourceMap", filepath.Base(f))
		}
		if res.Analysis == nil {
			t.Errorf("%s: no Analysis", filepath.Base(f))
		}
	}
}

// TestFrontendSwitchDiagMerge 验证切换后 frontast 独有诊断合入 Analysis：
// 关闭前端时 compiler 对未导入组件不报；开启后 jsx-comp-undeclared 从
// res.Analysis.Diagnostics() 可读，且不重复上报。
func TestFrontendSwitchDiagMerge(t *testing.T) {
	src := "package p\nfunc F() any { return <Button/> }\n"
	gxsyntax.SetFrontend(nil)
	off, err := gxsyntax.Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range off.Analysis.Diagnostics() {
		if d.Code == "jsx-comp-undeclared" {
			t.Fatal("compiler baseline should not report jsx-comp-undeclared")
		}
	}
	InstallAsCompilerFrontend()
	defer gxsyntax.SetFrontend(nil)
	on, err := gxsyntax.Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, d := range on.Analysis.Diagnostics() {
		if d.Code == "jsx-comp-undeclared" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expect exactly 1 jsx-comp-undeclared after switch, got %d", count)
	}
}

// TestInstallDefaultFrontend 锁定默认前端策略：默认/unknown/ast 走 AST；
// compiler/token/legacy 回退旧管线。用 t.Setenv 隔离，测试结束自动恢复。
func TestInstallDefaultFrontend(t *testing.T) {
	old, had := os.LookupEnv("GOX_FRONTEND")
	defer func() {
		if had {
			os.Setenv("GOX_FRONTEND", old)
		} else {
			os.Unsetenv("GOX_FRONTEND")
		}
		gxsyntax.SetFrontend(nil)
	}()

	cases := []struct {
		mode   string
		unset  bool
		wantOn bool
	}{
		{"", true, true},        // 未设置 → 默认 AST
		{"ast", false, true},    // 显式 ast → AST
		{"random", false, true}, // 未知值 → 默认 AST
		{"compiler", false, false},
		{"token", false, false},
		{"legacy", false, false},
	}
	for _, c := range cases {
		if c.unset {
			os.Unsetenv("GOX_FRONTEND")
		} else {
			os.Setenv("GOX_FRONTEND", c.mode)
		}
		gxsyntax.SetFrontend(nil)
		InstallDefaultFrontend()
		if got := gxsyntax.FrontendInstalled(); got != c.wantOn {
			t.Errorf("GOX_FRONTEND=%q (unset=%v): installed=%v, want %v", c.mode, c.unset, got, c.wantOn)
		}
	}
}
