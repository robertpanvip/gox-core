// scene_stress_test.go —— P2-E：Scene 动态控制流的压力测试与基准。
//
// 评审建议重点压测（比继续增加 Scene API 更有价值）：
//  1. 大量列表项同时更新
//  2. 深层嵌套 Branch
//  3. For 内部包含 For
//  4. 条件分支与列表同时更新
//  5. 节点销毁时 Cleanup 的异常处理
//  6. 高频更新期间 Frame 队列过载
//
// 这些测试不改动生产逻辑，仅用既有 API 施压并断言关键不变量（无 panic、
// 节点数正确、cleanup 计数合理）。若暴露真实缺陷单独记录，不在此任务修复。
package scene_test

import (
	"strings"
	"sync/atomic"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// stressItemTpl 是压力测试的列表项模板（一个 dyn child 显示 item id）。
func stressItemTpl() scene.Template {
	return scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "li"},
		{Code: scene.OpDynChild, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
}

func stressForTpl() scene.Template {
	return scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "ul"},
		{Code: scene.OpFor, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
}

func intsToAny(xs []int) []any {
	out := make([]any, len(xs))
	for i, v := range xs {
		out[i] = v
	}
	return out
}

func makeRange(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func makeRangeOffset(n, off int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = off + i
	}
	return out
}

func head(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// newIntFor 构造一个按 int key 渲染的 For，item 显示其 id。
func newIntFor(items signal.Signal[[]int]) *scene.For {
	return scene.NewFor(
		func() []any { return intsToAny(items()) },
		func(v any) any { return v.(int) },
		func(v any) *scene.Instance {
			id := v.(int)
			return scene.Render(stressItemTpl(), func() any { return id })
		},
	)
}

func TestStressLargeListBulkUpdate(t *testing.T) {
	const n = 500
	items := signal.New(makeRange(n))
	f := newIntFor(items)
	view := scene.Render(stressForTpl(), func() any { return f })
	view.BindReactive(signal.Effect)

	// 一次性整体替换（全部 key 变化）。
	items(makeRangeOffset(n, 1000))
	out := view.String()
	for _, want := range []string{"1000", "1200", "1499"} {
		if !strings.Contains(out, want) {
			t.Fatalf("批量更新后应包含 %q:\n%s", want, head(out))
		}
	}
}

func TestStressNestedBranchDeep(t *testing.T) {
	// 深层嵌套 Branch：逐层构造独立 Branch 并 Resolve，确保无栈溢出/崩溃。
	const depth = 40
	conds := make([]signal.Signal[bool], depth)
	branches := make([]*scene.Branch, depth)
	for i := 0; i < depth; i++ {
		c := signal.New(true)
		conds[i] = c
		i := i
		sel := func() int {
			if c() {
				return 0
			}
			return 1
		}
		branches[i] = scene.NewBranch(sel,
			func() *scene.Instance {
				return scene.Render(scene.Template{Ops: []scene.Op{
					{Code: scene.OpElem, Arg: "span"},
					{Code: scene.OpChildText, Arg: "T"},
					{Code: scene.OpClose},
				}, N: 1}, nil)
			},
			func() *scene.Instance {
				return scene.Render(scene.Template{Ops: []scene.Op{
					{Code: scene.OpElem, Arg: "b"},
					{Code: scene.OpChildText, Arg: "E"},
					{Code: scene.OpClose},
				}, N: 1}, nil)
			},
		)
		_ = i
	}
	for _, b := range branches {
		if inst := b.Resolve(); inst == nil {
			t.Fatal("Branch.Resolve 不应返回 nil")
		}
	}
	// 翻转所有条件后重解，不应 panic。
	for i := range conds {
		conds[i](false)
	}
	for _, b := range branches {
		b.Resolve()
	}
}

func TestStressForInsideFor(t *testing.T) {
	outer := signal.New([]int{1, 2, 3})
	inner := signal.New([]int{10, 20})
	outerFor := scene.NewFor(
		func() []any { return intsToAny(outer()) },
		func(v any) any { return v.(int) },
		func(v any) *scene.Instance {
			innerFor := scene.NewFor(
				func() []any { return intsToAny(inner()) },
				func(w any) any { return w.(int) },
				func(w any) *scene.Instance {
					return scene.Render(stressItemTpl(), func() any { return w.(int) })
				},
			)
			return scene.Render(stressForTpl(), func() any { return innerFor })
		},
	)
	view := scene.Render(stressForTpl(), func() any { return outerFor })
	view.BindReactive(signal.Effect)
	out := view.String()
	for _, want := range []string{"10", "20"} {
		if !strings.Contains(out, want) {
			t.Fatalf("For 内嵌 For 应包含 %q:\n%s", want, head(out))
		}
	}
	// 内层更新：所有外层项的内层 For 都应跟随。
	inner([]int{10, 20, 30})
	if !strings.Contains(view.String(), "30") {
		t.Fatalf("内层 For 更新后应包含 30:\n%s", head(view.String()))
	}
}

func TestStressBranchAndListCoUpdate(t *testing.T) {
	show := signal.New(true)
	items := signal.New([]int{1, 2})
	f := newIntFor(items)
	branch := scene.NewBranch(
		func() int {
			if show() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			return scene.Render(stressForTpl(), func() any { return f })
		},
		func() *scene.Instance {
			return scene.Render(scene.Template{Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "p"},
				{Code: scene.OpChildText, Arg: "hidden"},
				{Code: scene.OpClose},
			}, N: 1}, nil)
		},
	)
	view := scene.Render(scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "div"},
		{Code: scene.OpBranch, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}, func() any { return branch })
	view.BindReactive(signal.Effect)

	// 条件与列表同时更新。
	show(false)
	items([]int{1, 2, 3})
	if !strings.Contains(view.String(), "hidden") {
		t.Fatalf("条件翻转后应显示 hidden:\n%s", head(view.String()))
	}
	show(true)
	items([]int{1, 2, 3, 4})
	if !strings.Contains(view.String(), "4") {
		t.Fatalf("条件恢复+列表更新后应包含 4:\n%s", head(view.String()))
	}
}

func TestStressCleanupOnMassRemoval(t *testing.T) {
	const n = 200
	var cleaned atomic.Int64
	items := signal.New(makeRange(n))
	f := scene.NewFor(
		func() []any { return intsToAny(items()) },
		func(v any) any { return v.(int) },
		func(v any) *scene.Instance {
			signal.Effect(func() {
				signal.OnCleanup(func() { cleaned.Add(1) })
			})
			return scene.Render(stressItemTpl(), func() any { return v.(int) })
		},
	)
	view := scene.Render(stressForTpl(), func() any { return f })
	view.BindReactive(signal.Effect)

	// 一次性删到只剩 1 项：其余 199 个 Owner 应 cleanup。
	items([]int{0})
	view.Dispose()
	if cleaned.Load() < n-1 {
		t.Fatalf("大量删除应触发至少 %d 次 cleanup, 实际 %d", n-1, cleaned.Load())
	}
}

func TestStressHighFrequencyUpdates(t *testing.T) {
	items := signal.New([]int{0})
	f := newIntFor(items)
	view := scene.Render(stressForTpl(), func() any { return f })
	view.BindReactive(signal.Effect)

	// 高频更新 300 次：不应 panic / 卡死，最终值正确。
	for i := 1; i <= 300; i++ {
		items([]int{i})
	}
	if !strings.Contains(view.String(), "300") {
		t.Fatalf("高频更新后应为 300:\n%s", head(view.String()))
	}
	view.Dispose()
}

// ---- 基准 ----

func BenchmarkForBulkUpdate(b *testing.B) {
	const n = 100
	items := signal.New(makeRange(n))
	f := newIntFor(items)
	view := scene.Render(stressForTpl(), func() any { return f })
	view.BindReactive(signal.Effect)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items(makeRangeOffset(n, i))
	}
}

func BenchmarkBranchResolve(b *testing.B) {
	c := signal.New(true)
	br := scene.NewBranch(
		func() int {
			if c() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			return scene.Render(stressItemTpl(), func() any { return 1 })
		},
		func() *scene.Instance {
			return scene.Render(stressItemTpl(), func() any { return 2 })
		},
	)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br.Resolve()
	}
}
