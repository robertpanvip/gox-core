package scene_test

import (
	"strings"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 泛型快路径（ForGetterOfSignalTyped）与旧 ForGetterOfSignal 的语义必须逐条一致。
// 这里复用 for_test.go / forsignal_test.go 的 testUser、itemTpl、forTpl、collectTreeIDs。

// TestForTypedValueUpdateNoRebuild 同 key 值变化只写 item signal：刷值、不重建、
// 不发 ReplaceChildren、ID 全稳定——与旧信号化模式 TestForSignalKeyedValueUpdateNoRebuild 对齐。
func TestForTypedValueUpdateNoRebuild(t *testing.T) {
	items := signal.New([]testUser{{1, "Tom"}, {2, "Jack"}})
	getter := scene.ForGetterOfSignalTyped(
		func() []testUser { return items() },
		func(u testUser) int { return u.id },
		func(item func() testUser) *scene.Instance {
			return scene.Render(itemTpl(), func() any { return item().name })
		},
	)
	f := getter().(*scene.For)
	view := scene.Render(forTpl(), func() any { return f })
	view.BindReactive(signal.Effect)

	before := collectTreeIDs(view.Root())
	view.EnableChanges()
	view.TakeChanges()

	items([]testUser{{1, "Thomas"}, {2, "Jack"}})
	if out := view.String(); !strings.Contains(out, "Thomas") || strings.Contains(out, "\"Tom\"") {
		t.Fatalf("应刷新为 Thomas:\n%s", out)
	}

	changes := view.TakeChanges()
	hasSetText := false
	for _, c := range changes {
		if c.Kind == scene.ChangeReplaceChildren {
			t.Fatalf("typed 同 key 值更新不应发 ReplaceChildren: %v", changes)
		}
		if c.Kind == scene.ChangeSetText {
			hasSetText = true
		}
	}
	if !hasSetText {
		t.Fatalf("typed 同 key 值更新应发 SetText: %v", changes)
	}

	after := collectTreeIDs(view.Root())
	for id := range before {
		if !after[id] {
			t.Fatalf("ID %q 消失：typed item signal 更新不应换 ID", id)
		}
	}
}

// TestForTypedAddRemoveReorder 增删/重排走 keyed 机制：重排复用节点（ID 全在），
// 删除销毁 Owner 触发 cleanup，与旧 TestForSignalAddRemoveReorder 对齐。
func TestForTypedAddRemoveReorder(t *testing.T) {
	users := signal.New([]testUser{{1, "Tom"}, {2, "Jack"}, {3, "Ann"}})
	cleaned := map[int]int{}
	getter := scene.ForGetterOfSignalTyped(
		func() []testUser { return users() },
		func(u testUser) int { return u.id },
		func(item func() testUser) *scene.Instance {
			signal.Effect(func() {
				id := item().id
				signal.OnCleanup(func() { cleaned[id]++ })
			})
			return scene.Render(itemTpl(), func() any { return item().name })
		},
	)
	f := getter().(*scene.For)
	view := scene.Render(forTpl(), func() any { return f })
	view.BindReactive(signal.Effect)

	before := collectTreeIDs(view.Root())
	if len(before) == 0 {
		t.Fatal("建树后应有节点")
	}

	// 逆序重排：所有项仍在，身份保持。
	users([]testUser{{3, "Ann"}, {2, "Jack"}, {1, "Tom"}})
	if out := view.String(); !strings.Contains(out, "Ann") || !strings.Contains(out, "Tom") {
		t.Fatalf("重排后内容应齐全:\n%s", out)
	}
	afterReorder := collectTreeIDs(view.Root())
	for id := range before {
		if !afterReorder[id] {
			t.Fatalf("重排后 ID %q 消失：应复用节点", id)
		}
	}

	// 删除 id=2：其 Owner 应被销毁，cleanup 至少触发一次。
	users([]testUser{{3, "Ann"}, {1, "Tom"}})
	if cleaned[2] == 0 {
		t.Fatalf("删除 id=2 应触发其 Owner cleanup, cleaned=%v", cleaned)
	}
	if out := view.String(); strings.Contains(out, "Jack") {
		t.Fatalf("删除后不应还有 Jack:\n%s", out)
	}
}

// TestForTypedDuplicateKey 重复业务 key 经 typedKey.seq 唯一化，不塌缩成一项，
// 且 OnDuplicateKey 只报一次——与旧 for_key_diag_test.go 对齐。
func TestForTypedDuplicateKey(t *testing.T) {
	old := scene.OnDuplicateKey
	var reported []any
	scene.OnDuplicateKey = func(k any) { reported = append(reported, k) }
	defer func() { scene.OnDuplicateKey = old }()

	getter := scene.ForGetterOfSignalTyped(
		func() []int { return []int{7, 7, 8} },
		func(v int) int { return v },
		func(item func() int) *scene.Instance {
			return scene.Render(itemTpl(), func() any { return item() })
		},
	)
	f := getter().(*scene.For)
	inst := f.Resolve()
	if inst == nil {
		t.Fatal("Resolve 不应返回 nil")
	}
	if f.Len() != 3 {
		t.Fatalf("重复 key 唯一化后应有 3 项, got %d", f.Len())
	}
	if len(reported) != 1 || reported[0] != 7 {
		t.Fatalf("OnDuplicateKey 应只报一次 key=7, got %v", reported)
	}
	if out := inst.String(); !strings.Contains(out, "7") || !strings.Contains(out, "8") {
		t.Fatalf("三项都应渲染:\n%s", out)
	}
}

// TestForTypedDisposeAndLen Dispose 幂等且清空 entries；Dispose 后 Resolve 返回 nil。
func TestForTypedDisposeAndLen(t *testing.T) {
	items := signal.New([]testUser{{1, "Tom"}, {2, "Jack"}})
	getter := scene.ForGetterOfSignalTyped(
		func() []testUser { return items() },
		func(u testUser) int { return u.id },
		func(item func() testUser) *scene.Instance {
			return scene.Render(itemTpl(), func() any { return item().name })
		},
	)
	f := getter().(*scene.For)
	f.Resolve()
	if f.Len() != 2 {
		t.Fatalf("Resolve 后 Len 应为 2, got %d", f.Len())
	}
	f.Dispose()
	if f.Len() != 0 {
		t.Fatalf("Dispose 后 Len 应为 0, got %d", f.Len())
	}
	if inst := f.Resolve(); inst != nil {
		t.Fatalf("Dispose 后 Resolve 应返回 nil, got %v", inst)
	}
	f.Dispose() // 幂等
}
