package compiler

import "testing"

// TestCrossThreadSigWriteProtectedLambda 验证 AST 第三轮后的诊断正确性：
// lambda body 纳入 Children 后，diagnose 必须显式排除响应式包装调用
// （Signal.safe/batch、app.dispatch）内的 sig 写，同时仍报告真正的裸写。
func TestCrossThreadSigWriteProtectedLambda(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int // signal-cross-thread 诊断条数
	}{
		{
			name: "safe-inside-go-is-protected",
			src:  "package main\nsig count = 0\nfunc f(){ go func(){ Signal.safe(() => { count = 1 }) }() }\n",
			want: 0,
		},
		{
			name: "dispatch-inside-go-is-protected",
			src:  "package main\nsig count = 0\nfunc f(){ go func(){ app.dispatch(() => { count = 2 }) }() }\n",
			want: 0,
		},
		{
			name: "batch-inside-go-is-protected",
			src:  "package main\nsig count = 0\nfunc f(){ go func(){ Signal.batch(() => { count = count + 1 }) }() }\n",
			want: 0,
		},
		{
			name: "raw-write-inside-go-is-reported",
			src:  "package main\nsig count = 0\nfunc f(){ go func(){ count = 1 }() }\n",
			want: 1,
		},
		{
			name: "mixed-protected-and-raw",
			src:  "package main\nsig count = 0\nfunc f(){ go func(){ Signal.safe(() => { count = 1 }); count = 2 }() }\n",
			want: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Compile("t.gx", c.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			got := 0
			for _, d := range res.Analysis.Diagnostics() {
				if d.Code == "signal-cross-thread" {
					got++
				}
			}
			if got != c.want {
				t.Fatalf("signal-cross-thread 条数: got %d want %d\n诊断=%v", got, c.want, res.Analysis.Diagnostics())
			}
		})
	}
}
