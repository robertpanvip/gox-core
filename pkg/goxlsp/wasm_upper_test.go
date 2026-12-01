package goxlsp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/internal/typecheck/embedstd"
)

// 复现 playground wasm 上层列坐标错配：
// 编辑器（widgets/editor.go PrefixWidth/PickColumn）一律用 rune 列，
// 而 goxlsp 全链路用 UTF-8 字节列（见 HoverAt 注释）。
// 同一行里中文字符串出现在 ASCII 标识符之前时，两种列号会分离：
// 上层把 rune 列直接透传给 lsp*，就会 hover/definition/completion 落空。
func TestUpperLayerRuneVsByteColumn(t *testing.T) {
	src := "package main\n\nfunc greet() {}\n\nfunc f() {\n\tprintln(\"中\", greet())\n}\n"
	s := New()
	s.SetSource(src)
	lines := strings.Split(src, "\n")
	const ln = 5
	line := lines[ln] // \tprintln("中", greet())

	// "中" 在 rune 列 10 / 字节列 10-12，导致 greet 的 rune 列 14 对应字节列 16。
	// 光标落在 greet 的 'g' 之后：rune 列 15，字节列 17。
	t.Logf("line=%q runeLen=%d byteLen=%d", line, len([]rune(line)), len(line))

	// goxlsp 契约：字节列命中。
	if h := s.HoverAt(ln, 17); h == nil {
		t.Fatal("字节列 17 应命中 greet（goxlsp 契约）")
	} else {
		t.Logf("byte col 17 hit: %s", h.Contents.Value)
	}

	// 上层若误传 rune 列 15，则错位落空——这就是 wasm 上层缺换算的证据。
	if h := s.HoverAt(ln, 15); h != nil {
		t.Logf("rune col 15 也命中（意外）: %s", h.Contents.Value)
	} else {
		t.Log("rune col 15 落空 —— bug 复现：上层必须做 rune→字节列换算")
	}

	// 定义跳转同样验证：字节列命中、rune 列落空。
	runeDef := s.DefinitionAt(ln, 15)
	byteDef := s.DefinitionAt(ln, 17)
	if byteDef == nil {
		t.Fatal("字节列 17 应能定义跳转")
	}
	if runeDef != nil {
		t.Logf("rune col 15 定义也命中（意外）: %+v", runeDef)
	} else {
		t.Log("rune col 15 定义落空 —— 同上")
	}
}

// 门面层（wasm 实际调用路径）必须自动完成 rune→字节列换算：
// 传入编辑器口径的 rune 列 15，应命中 greet，就像底层传字节列 17 一样。
func TestFacadeRuneColumn(t *testing.T) {
	src := "package main\n\nfunc greet() {}\n\nfunc f() {\n\tprintln(\"中\", greet())\n}\n"
	s := New()
	s.SetSource(src)
	const ln = 5

	// HoverJSON / DefinitionJSON 接受 rune 列。
	hover := s.HoverJSON(ln, 15)
	if !strings.Contains(hover, "greet") {
		t.Errorf("HoverJSON(rune col 15) 应命中 greet, got %s", hover)
	}
	def := s.DefinitionJSON(ln, 15)
	if !strings.Contains(def, "\"local\"") {
		t.Errorf("DefinitionJSON(rune col 15) 应命中 local, got %s", def)
	}

	// 诊断输出 Range.Character 必须是 rune 列：把 greet 改成类型错误，
	// 让诊断落在中文之后，检查列号不因 UTF-8 多字节而偏移。
	bad := "package main\n\nfunc f() {\n\tprintln(\"中文测试\", undefinedName)\n}\n"
	s.SetSource(bad)
	var diags []Diagnostic
	if err := json.Unmarshal([]byte(s.DiagnosticsJSON()), &diags); err != nil {
		t.Fatal(err)
	}
	_ = diags // 诊断来自类型层，未生成 embed 数据时为空；此处只验证门面不 panic。
}

// 输入侧：中文之后的点号补全（typedCompletion 经 sourcemap 换算）须在 rune 列命中。
func TestFacadeTypedCompletionRuneColumn(t *testing.T) {
	if embedstd.Lookup() == nil {
		t.Skip("embedstd 未生成，类型层缺席")
	}
	// 点号行含中文前缀；b. 的 '.' 在 rune 列由 Array 逻辑推算≈9，字节列更大。
	src := "package main\n\nimport \"strings\"\n\nfunc f() {\n\tprintln(\"中文测试\")\n\tb := strings.NewReplacer(); b.\n\t_ = b\n}\n"
	s := New()
	s.SetSource(src)
	lines := strings.Split(src, "\n")
	dotLine := lines[6] // \tb := strings.NewReplacer(); b.
	// rune 列：'.' 是最后一个字符，光标在其后 = runeLen(dotLine)
	col := len([]rune(dotLine))
	list := s.CompleteJSON(6, col)
	if !strings.Contains(list, "Replace") {
		t.Errorf("中文行点号补全应含 Replace, got %s", list)
	}
}

// 输出侧：类型诊断的 Range.Character 由 sourcemap 以字节列回投，门面须换回 rune 列。
// 类型错误出现在中文之后时，列号不能被 UTF-8 多字节夸大。
func TestFacadeDiagnosticsRuneColumn(t *testing.T) {
	if embedstd.Lookup() == nil {
		t.Skip("embedstd 未生成，类型层缺席")
	}
	// 类型错误（41+nil）与中文在同一行。rune 列：4 在列 17；字节列：4 在列 26。
	// 门面必须回投 rune 列 17，否则编辑器光标会落到中文字符串中间。
	src := "package main\n\nfunc f() {\n\tprintln(\"中文测试\", 41+nil)\n}\n"
	s := New()
	s.SetSource(src)
	var diags []Diagnostic
	if err := json.Unmarshal([]byte(s.DiagnosticsJSON()), &diags); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range diags {
		if d.Code == nil || *d.Code != "type" || d.Range.Start.Line != 3 {
			continue
		}
		found = true
		if d.Range.Start.Character != 17 {
			t.Errorf("诊断列应为 rune 列 17（字节列 26），got %d", d.Range.Start.Character)
		}
	}
	if !found {
		t.Error("未找到 line=3 的 type 诊断")
	}
}

// 输出侧：符号表文档符号的 Range 用字节列记录，门面须换回 rune 列。
// "var 值 = 1" 里 '值' 之前有中文注释时，符号列不能被字节偏移夸大。
func TestFacadeDocumentSymbolsRuneColumn(t *testing.T) {
	src := "package main\n\n// 中文注释\nvar greeting = 1\n"
	s := New()
	s.SetSource(src)
	var syms []DocumentSymbol
	if err := json.Unmarshal([]byte(s.DocumentSymbolsJSON()), &syms); err != nil {
		t.Fatal(err)
	}
	for _, sym := range syms {
		if sym.Name == "greeting" {
			// rune 列：var 后一个空格，greeting 起点 = 4
			if sym.Range.Start.Character != 4 {
				t.Errorf("greeting rune 列应为 4, got %d", sym.Range.Start.Character)
			}
			return
		}
	}
	t.Error("未找到 greeting 符号")
}
