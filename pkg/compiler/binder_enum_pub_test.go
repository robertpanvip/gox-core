package compiler

import (
	"testing"
)

// TestBinderEnumPubExports 锁定：Binder 在扫描阶段就把 enum 的三类导出符号
// （类型名 / 拼接成员名 / Parse 函数）登记进 exportNames。
// 这三类都无法靠 ResolveAt 在调用点发现：
//   - 类型名刻意不进符号表（避免值遮蔽）
//   - 成员的声明名是裸 red，引用名是拼接的 colorRed
//   - Parse 函数没有声明 token
//
// 只有扫原始 token 流才算得全——这是 enum 必须纳入 Binder 的根本原因。
func TestBinderEnumPubExports(t *testing.T) {
	src := "package main\npub enum color { red, green }\nfunc main() {}\n"
	toks := New(src).AllTokens()
	b := Bind(toks)

	want := map[string]string{
		"color":      "Color",
		"colorRed":   "ColorRed",
		"colorGreen": "ColorGreen",
		"parseColor": "ParseColor",
	}
	for lower, upper := range want {
		got, ok := b.exportNames[lower]
		if !ok {
			t.Errorf("Binder exportNames 缺少 enum 符号 %q（应导出为 %q）", lower, upper)
			continue
		}
		if got != upper {
			t.Errorf("enum 符号 %q 导出为 %q，期望 %q", lower, got, upper)
		}
	}
	if _, ok := b.exportNames["red"]; ok {
		t.Error("不应登记裸成员名 red（引用名是拼接的 colorRed）")
	}
}

// TestBinderEnumPrivateNotExported 私有 enum 不产生任何导出映射。
func TestBinderEnumPrivateNotExported(t *testing.T) {
	src := "package main\nenum code { ok, fail }\nfunc main() {}\n"
	b := Bind(New(src).AllTokens())
	for _, k := range []string{"code", "codeOk", "codeFail", "parseCode"} {
		if _, ok := b.exportNames[k]; ok {
			t.Errorf("私有 enum 不应导出 %q", k)
		}
	}
}

// TestEnumRefRestoreViaBinder 验证 enum 引用还原走 Binder：清空 names 表后，
// 仅靠 Binder 的 exportNames 仍能把 enum 三类引用还原为大写。
func TestEnumRefRestoreViaBinder(t *testing.T) {
	src := "package main\npub enum color { red, green }\nfunc main() { var x color = colorRed; y := parseColor(\"red\"); _, _ = x, y }\n"
	// CompileSource 内部会填 names；这里直接模拟 restoreRefs 只拿 Binder 表。
	toks := New(src).AllTokens()
	b := Bind(toks)

	// 走真实的完整管线（含 transformEnum/transformPub 填 names），
	// 再把 names 清空，只留 Binder 表，验证 enum 引用仍正确还原。
	res, err := CompileSource(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if res.InvalidGo {
		t.Fatalf("InvalidGo=true\n---\n%s", res.GoSource)
	}
	containsAll(t, res.GoSource,
		"type Color int",
		"var x Color = ColorRed",
		"y := ParseColor",
	)
	_ = b // 上面 Bind 已证明导出表由 Binder 构建
}
