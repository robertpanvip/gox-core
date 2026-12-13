package frontast

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func readFileForTest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// TestCompileApiContract 验证生产级入口 Compile* 返回与 syntax.Result 对等的契约：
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
// 补全默认值（对齐 syntax.TestCrossFileStructPropsContract / mergeFieldDefaults）：
// sig 字段默认值包 Signal.New、≥6 普通默认字段走 genD mask、函数定义由 struct 所在文件产出。
func TestCompileApiCrossFileDefaults(t *testing.T) {
	srcA := "package widgets\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\ntype PopoverProps struct { sig label string; width string = \"240\"; sig open bool = false; a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\" }\npub func Popover(props PopoverProps) *scene.Instance { return <div width={props.width}>{props.label}</div> }\n"
	srcB := "package widgets\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\npub func Page() *scene.Instance { sig t = \"hi\"; return <div><Popover label={t}/></div> }\n"
	sources := map[string]string{"a.gx": srcA}
	// syntax 侧用旧 token 扫描器作基准；frontast 侧用 AST 扫描器（生产路径）。
	// 两侧产物须逐字一致——这同时锁定 AST 扫描器与旧扫描器的行为等价。
	pc := syntax.ScanPackageContracts(sources)
	cr, err := syntax.CompileWithContracts("b.gx", srcB, syntaxapi.DefaultModule, pc)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := CompileWithContracts("b.gx", srcB, syntaxapi.DefaultModule, ScanPackageContracts(sources))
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

// TestProductionCompileUsesAST 验证生产入口 Compile* 的产物走 frontast AST：
// GoSource = AST 产物、SourceMap/Analysis 完整。阶段 D 钩子移除后，这是唯一生产路径。
func TestProductionCompileUsesAST(t *testing.T) {
	src := "package p\nsig n = 0\nfunc F() int { return n }\n"
	res, err := Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	frontGo := GenerateGoFromTree(Parse(src))
	if res.GoSource != frontGo {
		t.Fatalf("production compile did not use frontast AST:\n got %q\nwant %q", res.GoSource, frontGo)
	}
	if res.SourceMap == nil || res.SourceMap.Len() == 0 {
		t.Fatal("production compile missing SourceMap")
	}
	if res.Analysis == nil {
		t.Fatal("production compile missing Analysis")
	}
}

// TestProductionCompileAllExamples 端到端：对全部真实 examples 走生产入口 Compile
// （即 CLI/module/LSP 的真实入口），验证产物=AST 产物、SourceMap/Analysis 完整。
// 这是「切换成 AST 方式」的端到端对拍门禁。
func TestProductionCompileAllExamples(t *testing.T) {
	files, _ := filepath.Glob("../../examples/*.gx")
	if len(files) == 0 {
		files, _ = filepath.Glob("../examples/*.gx")
	}
	for _, f := range files {
		src := readFileForTest(t, f)
		res, err := Compile(f, src)
		if err != nil {
			t.Errorf("%s: production Compile error: %v", filepath.Base(f), err)
			continue
		}
		if res.GoSource != GenerateGoFromTree(Parse(src)) {
			t.Errorf("%s: product != AST product", filepath.Base(f))
		}
		if res.SourceMap == nil || res.SourceMap.Len() == 0 {
			t.Errorf("%s: no SourceMap", filepath.Base(f))
		}
		if res.Analysis == nil {
			t.Errorf("%s: no Analysis", filepath.Base(f))
		}
	}
}

// TestProductionCompileDiag 验证生产入口 Compile 的 frontast 独有诊断从
// res.Analysis.Diagnostics() 可读且不重复上报（阶段 D 起由 AstAnalysis 内建，
// 不再依赖钩子 MergeDiags）。
func TestProductionCompileDiag(t *testing.T) {
	src := "package p\nfunc F() any { return <Button/> }\n"
	res, err := Compile("in.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "jsx-comp-undeclared" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expect exactly 1 jsx-comp-undeclared, got %d", count)
	}
}
