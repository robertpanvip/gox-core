package scene_test

import (
	"fmt"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 架构评审第三阶段：Branch 切换、多层组件嵌套、Frame 增量提交基准。
// 全部 b.ReportAllocs()，记录 ns/op、B/op、allocs/op。

// BenchmarkBranchSwitch 条件分支切换：selector 在两个分支间来回切换，每次切换
// 销毁旧 Owner 子树并重建新子树。测分支切换的重建成本与分配。
func BenchmarkBranchSwitch(b *testing.B) {
	text := signal.New("A")
	sel := 0
	br := scene.NewBranch(
		func() int { return sel },
		func() *scene.Instance {
			return scene.Render(spanTpl(), func() any { return text() })
		},
		func() *scene.Instance {
			return scene.Render(spanTpl(), func() any { return "B" })
		},
	)
	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sel = i % 2
		br.Resolve()
	}
}

// nestedCompTpl 构造 <div><Comp/></div>（一个稳定组件插槽）。
func nestedCompTpl() scene.Template {
	return scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "div"},
		{Code: scene.OpComp, Arg: "C", Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
}

// BenchmarkNestedComponentUpdate 多层组件嵌套下的叶子更新：构造 depth 层组件，
// 底层叶子读一个 signal。signal 写入后经插槽级 effect 精确命中叶子，不重建中间
// 组件。测「深度」对更新传播成本的影响（评审要求的多层组件嵌套基准）。
func BenchmarkNestedComponentUpdate(b *testing.B) {
	for _, depth := range []int{1, 5, 20} {
		b.Run(fmt.Sprintf("depth=%d", depth), func(b *testing.B) {
			text := signal.New("x")
			var build func(d int) *scene.Instance
			build = func(d int) *scene.Instance {
				if d == 0 {
					return scene.Render(spanTpl(), func() any { return text() })
				}
				return scene.Render(nestedCompTpl(), func() any { return build(d - 1) })
			}
			view := build(depth)
			view.BindReactive(signal.Effect)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				text(fmt.Sprintf("v%d", i))
			}
		})
	}
}

// BenchmarkFrameIncrementalCommit 模拟 Frame 增量提交全链路：一棵含 N 个叶子的
// 实例树，EnableChanges 后每次更新一个叶子并 TakeChanges 取走增量补丁。
// 测「signal 写入 → effect 更新 → 变更记录 → 取走」的端到端成本（评审要求的
// Frame 增量提交基准；增量后端每帧一次 TakeChanges）。
func BenchmarkFrameIncrementalCommit(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			vals := make([]signal.Signal[string], n)
			ops := make([]scene.Op, 0, n+2)
			ops = append(ops, scene.Op{Code: scene.OpElem, Arg: "div"})
			getters := make([]func() any, n)
			for i := range vals {
				vals[i] = signal.New("x")
				ops = append(ops, scene.Op{Code: scene.OpDynChild, Slot: i})
				v := vals[i]
				getters[i] = func() any { return v() }
			}
			ops = append(ops, scene.Op{Code: scene.OpClose})
			inst := scene.Render(scene.Template{Ops: ops, N: n}, getters...)
			inst.EnableChanges()
			inst.BindReactive(signal.Effect)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// 一轮写入全部 n 个叶子（模拟一帧内多个插槽同时变化），
				// 再一次性 TakeChanges 取走增量补丁——这才是 Frame 批量提交成本。
				for j := range vals {
					vals[j](fmt.Sprintf("v%d_%d", i, j))
				}
				_ = inst.TakeChanges()
			}
		})
	}
}
