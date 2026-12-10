package lsp

// symbolmap_parity_test.go —— 跨文件复用整改阶段 0：行为对齐基线。
//
// 桌面 internal/lsp 与 WASM pkg/goxlsp 各有一份 BuildSymbolMap。在抽取共享扫描层
// 之前，先用本测试锁定"同一份 GX 源码两端符号序列必须逐字段一致"。
// 阶段 0 期望 RED（暴露已存在的分叉），修齐 WASM 端后 GREEN；阶段 1 抽取
// internal/gxsymbol 后本测试继续作为零行为变化的安全网。

import (
	"fmt"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/goxlsp"
)

// symSnapshot 是两端 Symbol 的协议无关投影，便于逐字段比较。
type symSnapshot struct {
	Name, Detail, Doc, EnumType string
	Kind, Line, Col             int
}

func desktopSymbols(src string) []symSnapshot {
	m := BuildSymbolMap(src)
	out := make([]symSnapshot, 0, len(m.Symbols))
	for _, s := range m.Symbols {
		out = append(out, symSnapshot{s.Name, s.Detail, s.Doc, s.EnumType, s.Kind, s.Line, s.Col})
	}
	return out
}

func wasmSymbols(src string) []symSnapshot {
	m := goxlsp.BuildSymbolMap(src)
	out := make([]symSnapshot, 0, len(m.Symbols))
	for _, s := range m.Symbols {
		out = append(out, symSnapshot{s.Name, s.Detail, s.Doc, s.EnumType, s.Kind, s.Line, s.Col})
	}
	return out
}

// parityCases 覆盖已知的分叉点 + 通用符号：
//   - let 声明：桌面支持，WASM 缺失；
//   - 未闭合 `[]` 字面量推断：桌面返回 ""，WASM 返回 "[]"；
//   - enum 成员里的 Go 关键字：桌面过滤，WASM 保留；
//   - 多行 enum / func / type / sig / var / := 通用规则两端应一致。
var parityCases = []struct {
	name string
	src  string
}{
	{"基础符号", "package main\npub func Foo() {}\npub type Bar int\npub var Baz = 1\n"},
	{"let 声明", "package main\nsig count = 0\nlet doubled = count * 2\n"},
	{"未闭合切片字面量", "package main\nsig xs = []\n"},
	{"多行 enum", "package main\npub enum Color int {\n  red\n  green\n  blue\n}\n"},
	{"enum 关键字成员", "package main\npub enum Flag string {\n  type\n  func\n  normal\n}\n"},
	{"sig 与局部推导", "package main\nsig flag = true\nsig name = \"hi\"\nfunc f() { x := 42 }\n"},
}

func TestSymbolMapDesktopWasmParity(t *testing.T) {
	for _, c := range parityCases {
		d := desktopSymbols(c.src)
		w := wasmSymbols(c.src)
		if len(d) != len(w) {
			t.Errorf("[%s] 符号数量不一致：desktop=%d wasm=%d\ndesktop=%v\nwasm=%v",
				c.name, len(d), len(w), d, w)
			continue
		}
		for i := range d {
			if d[i] != w[i] {
				t.Errorf("[%s] 第 %d 个符号不一致：\n  desktop=%s\n  wasm   =%s",
					c.name, i, fmt.Sprintf("%+v", d[i]), fmt.Sprintf("%+v", w[i]))
			}
		}
	}
}
