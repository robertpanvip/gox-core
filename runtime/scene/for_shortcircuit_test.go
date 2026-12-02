package gxscene_test

import (
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 验证 Resolve 短路路径的语义契约：
//   - 无变化时复用 lastRoot，且不重新计算 key（零分配的关键）；
//   - 纯重排、增删必须打破短路，落到完整 diff。

// 高编号 key（>127，无法用小整数缓存）：无变化 Resolve 不应再调用 key 函数。
func TestForShortCircuitSkipsKeyRecompute(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = testUser{id: i + 1000, name: "n"}
	}
	keyCalls := 0
	f := gxscene.NewForSignal(
		func() []any { return items },
		func(v any) any { keyCalls++; return v.(testUser).id },
		func(get func() any) *gxscene.Instance {
			return gxscene.Render(itemTpl(), func() any { return get().(testUser).name })
		},
	)
	r1 := f.Resolve()
	callsAfterFirst := keyCalls
	for i := 0; i < 10; i++ {
		r := f.Resolve()
		if r != r1 {
			t.Fatalf("无变化 Resolve 应复用 lastRoot（第 %d 次）", i)
		}
	}
	if keyCalls != callsAfterFirst {
		t.Fatalf("无变化 Resolve 不应重算 key: first=%d now=%d", callsAfterFirst, keyCalls)
	}
}

// value 完全相同但 key 不同：重排必须被检出，不能因 value 相等而命中短路。
func TestForShortCircuitReorderSameValue(t *testing.T) {
	// id 是 key，name 全是 "same"；entry.value 存整个 testUser（含 id），
	// 因此重排时逐项 value 比对会失败，落到完整 diff。
	users := signal.New([]testUser{{1, "same"}, {2, "same"}, {3, "same"}})
	f := gxscene.NewFor(
		func() []any {
			out := []any{}
			for _, u := range users() {
				out = append(out, u)
			}
			return out
		},
		func(v any) any { return v.(testUser).id },
		func(v any) *gxscene.Instance {
			return gxscene.Render(itemTpl(), func() any { return v.(testUser).name })
		},
	)
	view := gxscene.Render(forTpl(), func() any { return f })
	view.BindReactive(signal.Effect)

	// 重排为 3,1,2；虽然 name 全相同，但 id 顺序变了，必须重排。
	users([]testUser{{3, "same"}, {1, "same"}, {2, "same"}})
	// 三项文本都一样，无法从文本判断顺序——用列表项包装节点的 ID 顺序验证身份重排。
	// 树层级：#root → ul → #frag(列表容器) → 三个 #frag(列表项包装)。
	itemsFrag := func() *gxscene.Node {
		root := view.Root()
		if root == nil || len(root.Children) == 0 || len(root.Children[0].Children) == 0 {
			t.Fatal("应有 #root → ul → #frag 层级")
		}
		return root.Children[0].Children[0]
	}
	frag := itemsFrag()
	if len(frag.Children) != 3 {
		t.Fatalf("应有 3 项, got %d", len(frag.Children))
	}
	// 记录重排后各包装节点的 ID，再改回原顺序，验证 ID 按 key 复用而非按位置。
	idsAfter := []string{
		frag.Children[0].ID.String(),
		frag.Children[1].ID.String(),
		frag.Children[2].ID.String(),
	}
	users([]testUser{{1, "same"}, {2, "same"}, {3, "same"}})
	frag = itemsFrag()
	if frag.Children[0].ID.String() != idsAfter[1] ||
		frag.Children[1].ID.String() != idsAfter[2] ||
		frag.Children[2].ID.String() != idsAfter[0] {
		t.Fatalf("重回应按 key 复用节点 ID, idsAfter=%v, now=%s,%s,%s",
			idsAfter, frag.Children[0].ID.String(), frag.Children[1].ID.String(), frag.Children[2].ID.String())
	}
}

// 重复 key 唯一化：短路与完整 diff 必须对 dupKey 判定一致，无变化时复用。
func TestForShortCircuitDuplicateKey(t *testing.T) {
	items := []any{
		testUser{id: 7, name: "a"},
		testUser{id: 7, name: "b"},
		testUser{id: 9, name: "c"},
	}
	f := gxscene.NewForSignal(
		func() []any { return items },
		func(v any) any { return v.(testUser).id },
		func(get func() any) *gxscene.Instance {
			return gxscene.Render(itemTpl(), func() any { return get().(testUser).name })
		},
	)
	r1 := f.Resolve()
	if r1 == nil {
		t.Fatal("首次 Resolve 应返回根")
	}
	if f.Len() != 3 {
		t.Fatalf("重复 key 唯一化后应有 3 项, got %d", f.Len())
	}
	for i := 0; i < 5; i++ {
		if f.Resolve() != r1 {
			t.Fatalf("重复 key 列表无变化时第 %d 次应复用 lastRoot", i)
		}
	}
}
