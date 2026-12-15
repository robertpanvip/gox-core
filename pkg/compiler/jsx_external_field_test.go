package compiler

import (
	"strings"
	"testing"
)

// JSX 插值里的 selector 右侧字段若来自外部 Go 包的结构体，必须还原成 Go 导出名。
// 根因回归：emit_jsx.jsxExprText 的 selector 大小写还原旧判据仅认「selector 根是
// import 包名」（pkg.fn），局部变量根（如 e.label）漏转，产出无法编译的 Go：
// sniffer.Entry 字段是 Label，却生成了 e.label。
// 主路径 externalFieldName 的口径是：字段不在本文件 privateFields 且小写开头 → upperFirst。
// 本测试锁定 JSX 路径必须与主路径一致。
func TestJSXExternalStructFieldUpperFirst(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantFrag  string // 转译产物里应出现的导出字段写法
		banFragment string // 转译产物里不应出现的低级字段写法
	}{
		{
			name: "jsx-child-local-struct-field",
			src: `package main
import "sniffer"
func row(e sniffer.Entry) any {
    return <span>{e.label}</span>
}
`,
			wantFrag:    "e . Label",
			banFragment: "e . label",
		},
		{
			name: "jsx-attr-local-struct-field",
			src: `package main
import "sniffer"
func row(e sniffer.Entry) any {
    return <span title={e.label}>x</span>
}
`,
			wantFrag:    "e . Label",
			banFragment: "e . label",
		},
		{
			name: "jsx-own-private-field-stays-lower",
			src: `package main
type Row struct { label string }
func row(r Row) any {
    return <span>{r.label}</span>
}
`,
			wantFrag:    "r . label",
			banFragment: "r . Label",
		},
		{
			name: "jsx-child-import-pkg-field",
			src: `package main
import "fmt"
func f() any {
    return <span>{fmt.sprint(1)}</span>
}
`,
			wantFrag:    "fmt . Sprint",
			banFragment: "fmt . sprint",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			if !strings.Contains(got, c.wantFrag) {
				t.Errorf("转译产物缺少 %q\n--- got ---\n%s", c.wantFrag, got)
			}
			if c.banFragment != "" && strings.Contains(got, c.banFragment) {
				t.Errorf("转译产物仍含未还原的 %q\n--- got ---\n%s", c.banFragment, got)
			}
		})
	}
}
