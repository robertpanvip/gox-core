package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestLowerUnionParity 对拍：新管线（Parse→Lower→Print）产物必须与现有 compiler.Compile
// 逐字节一致。覆盖 union 的擦除（参数/返回值/var）与函数参数守卫注入（单参/多参/共享类型）。
func TestLowerUnionParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"param",
			"package main\n\nfunc Show(x string|int) {\n    println(x)\n}\n",
		},
		{
			"param2",
			"package main\n\nfunc Show(x string|int, y bool|float64) {\n    println(x)\n}\n",
		},
		{
			"multi",
			"package main\n\nfunc Show(a, b string|int) {\n    println(a)\n}\n",
		},
		{
			"ret",
			"package main\n\nfunc Show() string|int {\n    return 1\n}\n",
		},
		{
			"var",
			"package main\n\nvar x string|int\n",
		},
		{
			"nounion",
			"package main\n\nfunc Show(x int) {\n    println(x)\n}\n",
		},
		{
			// pub + union：pub 消除（留前导空格）、函数名不降级，panic 用原始名 Show。
			"pubunion",
			"package main\n\npub func Show(x string|int) {\n    println(x)\n}\n",
		},
		{
			// sig + union：函数降为 p_Show，但 panic 用原始名 Show；sig 读调用化 n() 生效。
			"sigunion",
			"package main\n\nsig n = 1\n\nfunc Show(x string|int) {\n    println(n)\n}\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			got := Print(Lower(root))
			wantRes, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			if got != wantRes.GoSource {
				t.Errorf("union 对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, wantRes.GoSource)
			}
		})
	}
}
