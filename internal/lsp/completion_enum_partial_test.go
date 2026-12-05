package lsp

import "testing"

// TestTypedCompletionEnumPartial：enum 半截引用 + 文件里另一处悬空点号行
// （用户在别处敲了 `x := color.` 又跳走）必须仍能出类型感知候选。
// 回归背景：单行插占位符只修光标行，其它行的悬空点号让整文件语法非法。
func TestTypedCompletionEnumPartial(t *testing.T) {
	gx := "package main\n\nimport \"fmt\"\n\npub enum color { red, green, blue }\n\nfunc main() {\n    c := color.red\n    x := color.\n    y := color.re\n    fmt.Println(c, x, y)\n}\n"
	var s Server
	items, ok := s.typedCompletion(gx, 9, 17)
	if !ok {
		t.Fatalf("半截 enum 引用补全应命中类型感知路径")
	}
	labels := map[string]bool{}
	for _, it := range items {
		labels[it.Label] = true
	}
	for _, want := range []string{"red", "green", "blue"} {
		if !labels[want] {
			t.Fatalf("补全应含 GX 成员拼写 %s, got %v", want, labels)
		}
	}
	if labels["ColorRed"] {
		t.Fatalf("补全不应露出 Go 常量名 ColorRed（用户会敲出 color.ColorRed 编译不过）")
	}
	items2, ok2 := s.typedCompletion(gx, 8, 15)
	if !ok2 || len(items2) == 0 {
		t.Fatalf("无前缀 color. 补全应命中类型感知路径")
	}
}
