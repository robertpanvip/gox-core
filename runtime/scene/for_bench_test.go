package gxscene_test

import (
	"fmt"
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// For 列表性能基准：聚焦 Resolve 热路径的分配与 diff 成本。
// 用 -benchmem 观察 allocs/op；优化目标是「无变化 Resolve」接近零分配，
// 以及泛型工厂消除 []T→[]any 全量复制。

func benchItems(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = benchUser{id: i, name: fmt.Sprintf("u%d", i)}
	}
	return out
}

type benchUser struct {
	id   int
	name string
}

func benchForKey(v any) any { return v.(benchUser).id }

func benchRender(get func() any) *gxscene.Instance {
	return gxscene.Render(itemTpl(), func() any {
		u := get().(benchUser)
		return u.name
	})
}

// 无变化 Resolve：列表内容与上次完全相同，命中短路应复用 lastRoot。
// 这是「别的 signal 触发 each 重算但列表没变」的常见场景。
func BenchmarkForResolveUnchanged(b *testing.B) {
	for _, n := range []int{100, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			items := benchItems(n)
			f := gxscene.NewForSignal(
				func() []any { return items },
				benchForKey,
				benchRender,
			)
			f.Resolve() // 预热，建立 lastRoot / order / entries
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.Resolve()
			}
		})
	}
}

// 尾部追加：每次 Resolve 前给列表追加一个元素，验证增量成本。
func BenchmarkForResolveAppendTail(b *testing.B) {
	const base = 1000
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		items := benchItems(base + 1)
		f := gxscene.NewForSignal(
			func() []any { return items },
			benchForKey,
			benchRender,
		)
		f.Resolve()
	}
}

// 泛型工厂的 []T→[]any 复制成本：同内容反复 Resolve，对比
// BenchmarkForResolveUnchanged（直接 []any）可量化擦除复制的额外分配。
func BenchmarkForGetterOfSignalUnchanged(b *testing.B) {
	for _, n := range []int{100, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			src := make([]benchUser, n)
			for i := range src {
				src[i] = benchUser{id: i, name: fmt.Sprintf("u%d", i)}
			}
			getter := gxscene.ForGetterOfSignal(
				func() []benchUser { return src },
				func(u benchUser) any { return u.id },
				func(get func() benchUser) *gxscene.Instance {
					return gxscene.Render(itemTpl(), func() any { return get().name })
				},
			)
			f := getter().(*gxscene.For)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.Resolve()
			}
		})
	}
}
