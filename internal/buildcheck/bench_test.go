package buildcheck

import (
	"context"
	"fmt"
	"testing"
)

// BenchmarkCheckWarm 测热缓存下单次 deep check 的耗时。
// 走 Check 完整入口（含内容哈希 miss 模拟编辑），当前应命中
// 进程内快路径（~ms 级）；若回归到 go build 子进程会变成 ~270ms。
func BenchmarkCheckWarm(b *testing.B) {
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	src := "package main\n\nimport (\n\t\"fmt\"\n\t\"strconv\"\n\t\"strings\"\n)\n\nfunc main() {\n\ts := strings.ToUpper(\"hello\")\n\tn, _ := strconv.Atoi(\"42\")\n\tfmt.Println(s, n)\n}\n"
	if _, err := c.Check(context.Background(), src); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// 每轮微改内容模拟一次真实编辑（绕过内容缓存）
		mutated := fmt.Sprintf("%s\nvar _ = %d\n", src, i)
		if _, err := c.Check(context.Background(), mutated); err != nil {
			b.Fatal(err)
		}
	}
}
