package compiler

import "testing"

// TestCompositeLitInElseBlock 回归：else 块内的具名复合字面量 `return &T{...}`
// 此前因 noNamedComposite 标志在 then-body 结束后保持 true、进入 else body 时
// 未恢复，导致 &T{ 被拆成孤立的 &T 与 {..} 块，类型名丢失并生成非法 Go
// （如 cmd/go/internal/modload/query.go 的 `else { return &PackageNotInModuleError{...} }`）。
func TestCompositeLitInElseBlock(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "if-else-return-complit",
			src: `package p
type E1 struct{ X int }
type E2 struct{ Y int }
func f(flag bool) (pkgMods []int, modOnly *int, err error) {
	if flag {
		return nil, nil, &E1{X: 1}
	} else {
		return nil, nil, &E2{Y: 2}
	}
}
`,
		},
		{
			name: "else-with-assignment-complit",
			src: `package p
type T struct{ V int }
func f(flag bool) {
	var x *T
	if flag {
		x = nil
	} else {
		x = &T{V: 3}
	}
	_ = x
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("Print(Parse(src)) != src:\ngot  %q\nwant %q", got, tc.src)
			}
			// else 块内必须存在完整的 NCompositeLit（带类型名标识符孩子）。
			complitOK := false
			walk(root, func(n *Node) bool {
				if n.Kind == NCompositeLit {
					for _, c := range n.Children {
						if c.Kind == NIdent && (c.Name == "E2" || c.Name == "T") {
							complitOK = true
						}
					}
				}
				return true
			})
			if !complitOK {
				t.Fatal("else 块内未找到带类型名的 NCompositeLit")
			}
			res := GenerateGoResult(root)
			if err := res.Validate(); err != nil {
				t.Fatalf("生成 Go 非法: %v\n生成源码:\n%s", err, res.GoSource)
			}
		})
	}
}
