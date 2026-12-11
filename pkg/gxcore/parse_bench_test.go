package gxcore

import (
	"fmt"
	"strings"
	"testing"
)

func benchSrc(funcs int) string {
	var b strings.Builder
	b.WriteString("package demo\n\n")
	for i := 0; i < funcs; i++ {
		fmt.Fprintf(&b, "pub func Handler%d(a int, b string) int {\n  x := add(a, 1)\n  y := fmt.Sprintf(\"%%d\", x)\n  return x\n}\n\n", i)
	}
	return b.String()
}

func BenchmarkParse(b *testing.B) {
	for _, n := range []int{20, 100, 300} {
		src := benchSrc(n)
		b.Run(fmt.Sprintf("funcs=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				Parse(src)
			}
		})
	}
}
