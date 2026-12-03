package scene_test

import (
	"fmt"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 架构评审第三阶段：For 大列表专项基准。评审第四节特别点名 []any 擦除的装箱
// 成本与多规模 Resolve，以及单项修改 / 头部插入 / 大规模重排的更新耗时。
// 与 for_bench_test.go 的 100/10000 固定规模互补，这里覆盖 1000/10000/100000
// 三档，全部 b.ReportAllocs() 记录 ns/op、B/op、allocs/op。

var benchScales = []int{1000, 10000, 100000}

// newScaleFor 用 NewFor（值快照模式）构造一棵列表，返回 f 与可替换的 each 源。
// each 闭包读可变变量 cur，便于基准内模拟增删/重排后再次 Resolve。
func newScaleFor(n int, cur *[]any) *scene.For {
	*cur = benchItems(n)
	return scene.NewForSignal(
		func() []any { return *cur },
		benchForKey,
		benchRender,
	)
}

// BenchmarkForResolveScale 稳态无变化 Resolve：列表内容逐次完全相同，命中
// 短路复用 lastRoot。评审关注「列表不变时的稳态分配」——理想接近零分配。
func BenchmarkForResolveScale(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			var cur []any
			f := newScaleFor(n, &cur)
			f.Resolve() // 预热，建立 order/entries
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.Resolve()
			}
		})
	}
}

// BenchmarkForSingleItemUpdate 单项值变化（key 不变）：同 key 元素数据变化时不
// 销毁列表项、不重建组件，而是更新 item signal 让叶子插槽单独刷新。这里用
// NewForSignal + 外部 signal 驱动 each 重新求值，测同 key 值更新的 Resolve 成本。
func BenchmarkForSingleItemUpdate(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			itemsSig := signal.New(benchItems(n))
			f := scene.NewForSignal(
				func() []any { return itemsSig() },
				benchForKey,
				func(item func() any) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return item().(benchUser).name })
				},
			)
			f.Resolve() // 预热
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// 拷贝切片并只改第 0 项的 name，key（id）保持不变 → 走 item signal 更新。
				next := append([]any(nil), itemsSig()...)
				u := next[0].(benchUser)
				u.name = fmt.Sprintf("u%d", i)
				next[0] = u
				itemsSig(next)
				f.Resolve()
			}
		})
	}
}

// BenchmarkForPrependHead 头部插入：每次 Resolve 前在列表头插入一个新元素，
// 测最大规模的结构位移（其余项身份须保持稳定、ID 不变）。
func BenchmarkForPrependHead(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			var cur []any
			f := newScaleFor(n, &cur)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				fresh := make([]any, 0, len(cur)+1)
				fresh = append(fresh, benchUser{id: -i - 1, name: "head"})
				fresh = append(fresh, cur...)
				cur = fresh
				f.Resolve()
			}
		})
	}
}

// BenchmarkForReshuffle 大规模重排：每轮把整个列表逆序（key 全变位置），
// 测 Keyed Diff 在最坏位移下的成本。
func BenchmarkForReshuffle(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			base := benchItems(n)
			var cur []any
			f := newScaleFor(n, &cur)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				next := make([]any, len(base))
				for j := range base {
					next[j] = base[len(base)-1-j]
				}
				cur = next
				f.Resolve()
			}
		})
	}
}

// BenchmarkForBoxingAlloc 量化 []T→[]any 擦除的装箱与复制成本：ForGetterOfSignal
// 每次读把 []benchUser 转成 []any。与 BenchmarkForResolveScale（直接 []any）
// 对比，可分离出「值类型装箱 + 切片复制」的额外分配。
func BenchmarkForBoxingAlloc(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			src := make([]benchUser, n)
			for i := range src {
				src[i] = benchUser{id: i, name: fmt.Sprintf("u%d", i)}
			}
			getter := scene.ForGetterOfSignal(
				func() []benchUser { return src },
				func(u benchUser) any { return u.id },
				func(get func() benchUser) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return get().name })
				},
			)
			f := getter().(*scene.For)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.Resolve()
			}
		})
	}
}

// ============ 净成本基准（架构评审性能复核） ============
//
// 上面三项基准把「构造变化后的列表」计入了计时：10 万项时 append 整切片拷贝、
// fmt.Sprintf 造字符串的成本远大于 For 实现本身，导致 ForSingleItemUpdate /
// ForPrependHead 的 B/op 虚高（文档已诚实标注）。这里用 StopTimer/StartTimer
// 把构造移出计时，只测 Resolve 的净成本，便于与 ForResolveScale / ForReshuffle
// 对比，也作为泛型快路径改造前后的可比基线。

// BenchmarkForSingleItemUpdateNet 净成本：构造阶段停在计时外，只计 f.Resolve。
func BenchmarkForSingleItemUpdateNet(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			itemsSig := signal.New(benchItems(n))
			f := scene.NewForSignal(
				func() []any { return itemsSig() },
				benchForKey,
				func(item func() any) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return item().(benchUser).name })
				},
			)
			f.Resolve() // 预热
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				next := append([]any(nil), itemsSig()...)
				u := next[0].(benchUser)
				u.name = fmt.Sprintf("u%d", i)
				next[0] = u
				itemsSig(next)
				b.StartTimer()
				f.Resolve()
			}
		})
	}
}

// BenchmarkForPrependHeadNet 净成本：头插构造停在计时外。
func BenchmarkForPrependHeadNet(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			var cur []any
			f := newScaleFor(n, &cur)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				fresh := make([]any, 0, len(cur)+1)
				fresh = append(fresh, benchUser{id: -i - 1, name: "head"})
				fresh = append(fresh, cur...)
				cur = fresh
				b.StartTimer()
				f.Resolve()
			}
		})
	}
}

// BenchmarkForReshuffleNet 净成本：逆序构造停在计时外。
func BenchmarkForReshuffleNet(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			base := benchItems(n)
			var cur []any
			f := newScaleFor(n, &cur)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				next := make([]any, len(base))
				for j := range base {
					next[j] = base[len(base)-1-j]
				}
				cur = next
				b.StartTimer()
				f.Resolve()
			}
		})
	}
}

// ============ 泛型快路径（零装箱）对比基准 ============
//
// 与上面同名 Net 基准一一对应，只把 ForGetterOfSignal（T→any 擦除）换成
// ForGetterOfSignalTyped（保留 []T 与具体 K）。用于实测消除装箱后的净收益。

func benchTypedItems(n int) []benchUser {
	out := make([]benchUser, n)
	for i := range out {
		out[i] = benchUser{id: i, name: fmt.Sprintf("u%d", i)}
	}
	return out
}

// BenchmarkForBoxingAllocTyped 稳态 Resolve：与 BenchmarkForBoxingAlloc 同输入，
// 验证泛型快路径把 24B/元素 + 1 alloc/元素 的装箱降为零。
func BenchmarkForBoxingAllocTyped(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			src := benchTypedItems(n)
			getter := scene.ForGetterOfSignalTyped(
				func() []benchUser { return src },
				func(u benchUser) int { return u.id },
				func(get func() benchUser) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return get().name })
				},
			)
			f := getter().(*scene.For)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.Resolve()
			}
		})
	}
}

// BenchmarkForSingleItemUpdateTypedNet 单项更新净成本（泛型快路径）。
func BenchmarkForSingleItemUpdateTypedNet(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			itemsSig := signal.New(benchTypedItems(n))
			getter := scene.ForGetterOfSignalTyped(
				func() []benchUser { return itemsSig() },
				func(u benchUser) int { return u.id },
				func(item func() benchUser) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return item().name })
				},
			)
			f := getter().(*scene.For)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				next := append([]benchUser(nil), itemsSig()...)
				u := next[0]
				u.name = fmt.Sprintf("u%d", i)
				next[0] = u
				itemsSig(next)
				b.StartTimer()
				f.Resolve()
			}
		})
	}
}

// BenchmarkForPrependHeadTypedNet 头插净成本（泛型快路径）。
func BenchmarkForPrependHeadTypedNet(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			base := benchTypedItems(n)
			cur := base
			getter := scene.ForGetterOfSignalTyped(
				func() []benchUser { return cur },
				func(u benchUser) int { return u.id },
				func(item func() benchUser) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return item().name })
				},
			)
			f := getter().(*scene.For)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				fresh := make([]benchUser, 0, len(cur)+1)
				fresh = append(fresh, benchUser{id: -i - 1, name: "head"})
				fresh = append(fresh, cur...)
				cur = fresh
				b.StartTimer()
				f.Resolve()
			}
		})
	}
}

// BenchmarkForReshuffleTypedNet 逆序重排净成本（泛型快路径）。
func BenchmarkForReshuffleTypedNet(b *testing.B) {
	for _, n := range benchScales {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			base := benchTypedItems(n)
			cur := base
			getter := scene.ForGetterOfSignalTyped(
				func() []benchUser { return cur },
				func(u benchUser) int { return u.id },
				func(item func() benchUser) *scene.Instance {
					return scene.Render(itemTpl(), func() any { return item().name })
				},
			)
			f := getter().(*scene.For)
			f.Resolve()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				next := make([]benchUser, len(base))
				for j := range base {
					next[j] = base[len(base)-1-j]
				}
				cur = next
				b.StartTimer()
				f.Resolve()
			}
		})
	}
}
