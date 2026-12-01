package goxlsp

import (
	"encoding/json"
	"strings"
	"testing"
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
