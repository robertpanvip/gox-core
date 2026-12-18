package scene_test

import (
	"strings"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 构造一个带条件分支插槽的模板：<div>{branch}</div>
func branchTpl() scene.Template {
	return scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "div"},
		{Code: scene.OpBranch, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
}

// 构造一个叶子文本模板：<span>{text}</span>
func spanTpl() scene.Template {
	return scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "span"},
		{Code: scene.OpDynChild, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
}

func TestBranchRendersThenBranch(t *testing.T) {
	visible := signal.New(true)
	count := signal.New(10)

	// selector 读 visible；两个分支各建一个 span 子树，读 count。
	br := scene.NewBranch(
		func() int {
			if visible() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			return scene.Render(spanTpl(), func() any { return count() })
		},
		func() *scene.Instance {
			return scene.Render(spanTpl(), func() any { return "Hidden" })
		},
	)

	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)

	out := view.String()
	if !strings.Contains(out, "10") || strings.Contains(out, "Hidden") {
		t.Fatalf("初始应渲染 then 分支(10):\n%s", out)
	}
}

func TestBranchSelectorDependencySwitchesBranches(t *testing.T) {
	visible := signal.New(true)
	count := signal.New(10)

	thenBuilds, elseBuilds := 0, 0
	br := scene.NewBranch(
		func() int {
			if visible() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			thenBuilds++
			return scene.Render(spanTpl(), func() any { return count() })
		},
		func() *scene.Instance {
			elseBuilds++
			return scene.Render(spanTpl(), func() any { return "Hidden" })
		},
	)

	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)

	if !strings.Contains(view.String(), "10") {
		t.Fatalf("初始应渲染 then:\n%s", view.String())
	}

	// 写 visible：selector 依赖应触发分支切换到 else。
	visible(false)
	out := view.String()
	if !strings.Contains(out, "Hidden") || strings.Contains(out, "10") {
		t.Fatalf("visible=false 应切到 else 分支:\n%s", out)
	}
	if elseBuilds != 1 {
		t.Fatalf("else 分支应构建一次, got %d", elseBuilds)
	}

	visible(true)
	if !strings.Contains(view.String(), "10") {
		t.Fatalf("visible=true 应切回 then:\n%s", view.String())
	}
	if thenBuilds != 2 {
		t.Fatalf("then 分支应累计构建两次, got %d", thenBuilds)
	}
}

func TestBranchInnerSignalDoesNotSwitchBranch(t *testing.T) {
	visible := signal.New(true)
	count := signal.New(10)
	thenBuilds := 0

	br := scene.NewBranch(
		func() int {
			if visible() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			thenBuilds++
			return scene.Render(spanTpl(), func() any { return count() })
		},
		func() *scene.Instance {
			return scene.Render(spanTpl(), func() any { return "Hidden" })
		},
	)

	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)

	// 分支内部 signal 变化：只更新叶子文本，不重建分支、不重跑 selector。
	count(20)
	if !strings.Contains(view.String(), "20") {
		t.Fatalf("分支内 signal 应更新叶子:\n%s", view.String())
	}
	if thenBuilds != 1 {
		t.Fatalf("分支内变化不应重建分支, thenBuilds=%d", thenBuilds)
	}
}

func TestBranchDisposeCleansUpInnerEffects(t *testing.T) {
	visible := signal.New(true)
	count := signal.New(10)
	cleaned := 0

	br := scene.NewBranch(
		func() int {
			if visible() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			// 分支内建一个 count 的 effect，注册 cleanup。
			signal.Effect(func() {
				_ = count()
				signal.OnCleanup(func() { cleaned++ })
			})
			return scene.Render(spanTpl(), func() any { return count() })
		},
		func() *scene.Instance {
			return scene.Render(spanTpl(), func() any { return "Hidden" })
		},
	)

	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)

	if cleaned != 0 {
		t.Fatalf("初始不应有 cleanup, got %d", cleaned)
	}

	// 切到 else：旧分支 Owner 应被销毁，其中的 effect cleanup 执行。
	// 注意 count 也会让该 effect 重跑；这里只断言切分支后至少清理过。
	visible(false)
	if cleaned < 1 {
		t.Fatalf("切分支应清理旧分支 effect 的 cleanup, got %d", cleaned)
	}

	// 再写 count：旧分支的 effect 已销毁，不应再因 count 变化而 cleanup 增加。
	before := cleaned
	count(30)
	if cleaned > before {
		t.Fatalf("已销毁分支的 effect 不应再响应 count 变化: %d -> %d", before, cleaned)
	}
}

func TestBranchDisposeViaInstance(t *testing.T) {
	count := signal.New(1)
	cleaned := 0

	br := scene.NewBranch(
		func() int { return 0 },
		func() *scene.Instance {
			signal.Effect(func() {
				_ = count()
				signal.OnCleanup(func() { cleaned++ })
			})
			return scene.Render(spanTpl(), func() any { return count() })
		},
	)
	view := scene.Render(branchTpl(), func() any { return br })

	view.Dispose()
	if cleaned < 1 {
		t.Fatalf("Instance.Dispose 应级联销毁分支 effect, cleaned=%d", cleaned)
	}
	before := cleaned
	count(2)
	if cleaned > before {
		t.Fatalf("Dispose 后 effect 不应再响应: %d -> %d", before, cleaned)
	}
}

// 阶段4 压力测试：条件分支反复切换，验证旧分支 Effect/Cleanup 严格清理。
func TestBranchStressNoLeak(t *testing.T) {
	visible := signal.New(true)
	cleaned := 0
	built := 0
	br := scene.NewBranch(
		func() int {
			if visible() {
				return 0
			}
			return 1
		},
		func() *scene.Instance {
			built++
			signal.Effect(func() { signal.OnCleanup(func() { cleaned++ }) })
			return scene.Render(spanTpl(), func() any { return "then" })
		},
		func() *scene.Instance {
			signal.Effect(func() { signal.OnCleanup(func() { cleaned++ }) })
			return scene.Render(spanTpl(), func() any { return "else" })
		},
	)
	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)

	const rounds = 200
	for i := 0; i < rounds; i++ {
		visible(i%2 == 0)
	}
	// 每轮切换销毁上一分支的 effect（含其 cleanup）。built = 首次 + 进入 then 的次数。
	// 只断言：cleanup 次数与 build 次数同量级且无爆发式泄漏（< 2*rounds）。
	if cleaned > 2*rounds {
		t.Fatalf("疑似 Effect 泄漏: built=%d cleaned=%d rounds=%d", built, cleaned, rounds)
	}
	// 最终 Dispose 应清理当前分支的 effect。
	before := cleaned
	view.Dispose()
	if cleaned <= before {
		t.Fatalf("Dispose 应再清理当前分支 effect: before=%d after=%d", before, cleaned)
	}
}

// TestBranchFragmentNodeType 回归：条件分支 builder（jsxCondBranchScene）用
// OpElem Arg="#frag" 承载分支子树根。compile 必须把它标成 NodeFragment（透明节点），
// 而不能当普通 NodeDiv——否则后端序列化为 Div、不摊平，分支内的
// position:absolute 子节点会相对这个 #frag div 定位而跑偏（真实现象：Kanban
// 拖拽浮动预览被排到 flex 流末尾、落到屏幕外，条件渲染预览"不显示"）。
func TestBranchFragmentNodeType(t *testing.T) {
	br := scene.NewBranch(
		func() int { return 0 }, // 首帧即命中分支
		func() *scene.Instance {
			return scene.Render(scene.Template{Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "#frag"}, // 条件分支子树根
				{Code: scene.OpElem, Arg: "div"},
				{Code: scene.OpAttr, Arg: "absolute", Key: "position"},
				{Code: scene.OpClose},
				{Code: scene.OpClose},
			}})
		},
	)
	view := scene.Render(branchTpl(), func() any { return br })
	view.BindReactive(signal.Effect)

	found := false
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if n.Kind == "#frag" {
			found = true
			if n.Type != scene.NodeFragment {
				t.Errorf("Kind=#frag 节点 Type 应为 NodeFragment，实际 %v——后端会当 Div 不摊平，分支内 absolute 定位跑偏", n.Type)
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(view.Root())
	if !found {
		t.Fatal("场景树里应有 #frag 节点（条件分支子树根）")
	}
}
