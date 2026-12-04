package scene

import (
	"reflect"
	"strings"
	"sync"
	"testing"
)

// BUG-3 回归：事件 handler 签名写错时不再静默失效。
// dispatchLocal 对常见签名用反射兜底调用，并对不支持的签名按类型去重告警。

// newNodeWithHandler 构造一个带 onKeyDown handler 的单节点树。
func newNodeWithHandler(handler any) *Node {
	inst := Render(Template{Ops: []Op{
		{Code: OpElem, Arg: "button"},
		{Code: OpEvent, Key: "onKeyDown", Slot: 0},
		{Code: OpClose},
	}, N: 1}, func() any { return handler })
	return inst.Root().Children[0]
}

// captureWarn 临时替换全局告警函数，返回告警文本集合。测试内不并行，避免数据竞争。
func captureWarn(t *testing.T) *[]string {
	t.Helper()
	old := handlerWarn
	var mu sync.Mutex
	out := &[]string{}
	handlerWarn = func(msg string) {
		mu.Lock()
		*out = append(*out, msg)
		mu.Unlock()
	}
	t.Cleanup(func() { handlerWarn = old; handlerWarned = sync.Map{} })
	return out
}

func TestDispatchFallbackSyntheticEventValue(t *testing.T) {
	got := ""
	btn := newNodeWithHandler(func(ev SyntheticEvent) { got = ev.Key })

	// Dispatch 本地派发不自动补 Synthetic——反射兜底应自己补，并把 Key 传进去。
	ctx := EventContext{Raw: "native-key"}
	if !btn.Dispatch("onKeyDown", ctx) {
		t.Fatal("func(SyntheticEvent) 应被反射兜底认出并调用")
	}
	// 用带 Synthetic 的上下文再派发一次，验证字段能传进 handler。
	se := NewSyntheticEvent("onKeyDown", btn, nil)
	se.Key = "ArrowDown"
	if !btn.Dispatch("onKeyDown", EventContext{Synthetic: se}) {
		t.Fatal("第二次派发也应成功")
	}
	if got != "ArrowDown" {
		t.Fatalf("SyntheticEvent.Key 未传入 handler, got %q", got)
	}
}

func TestDispatchFallbackSyntheticEventPointer(t *testing.T) {
	got := ""
	btn := newNodeWithHandler(func(ev *SyntheticEvent) { got = ev.Key })

	se := NewSyntheticEvent("onKeyDown", btn, nil)
	se.Key = "Space"
	if !btn.Dispatch("onKeyDown", EventContext{Synthetic: se}) {
		t.Fatal("func(*SyntheticEvent) 应被反射兜底认出并调用")
	}
	if got != "Space" {
		t.Fatalf("指针签名未收到 Key, got %q", got)
	}
}

func TestDispatchFallbackBadSignatureWarnsOnce(t *testing.T) {
	warns := captureWarn(t)
	btn := newNodeWithHandler(func(n int) { _ = n })

	if btn.Dispatch("onKeyDown", EventContext{}) {
		t.Fatal("不支持的签名应返回 false，不应误报成功")
	}
	if btn.Dispatch("onKeyDown", EventContext{}) {
		t.Fatal("第二次派发同样应返回 false")
	}
	if len(*warns) != 1 {
		t.Fatalf("同一签名应只告警一次, got %d: %v", len(*warns), *warns)
	}
	if !strings.Contains((*warns)[0], "onKeyDown") || !strings.Contains((*warns)[0], "func(int)") {
		t.Fatalf("告警应含事件名与错误签名, got %q", (*warns)[0])
	}
}

func TestDispatchFallbackDoesNotWarnForValidSignatures(t *testing.T) {
	warns := captureWarn(t)
	btn := newNodeWithHandler(func() {})
	btn.Dispatch("onKeyDown", EventContext{})

	btn2 := newNodeWithHandler(func(ctx EventContext) { _ = ctx })
	btn2.Dispatch("onKeyDown", EventContext{})

	btn3 := newNodeWithHandler(Handler(func(ctx EventContext) { _ = ctx }))
	btn3.Dispatch("onKeyDown", EventContext{})

	if len(*warns) != 0 {
		t.Fatalf("合法签名不应告警, got %v", *warns)
	}
}

func TestDispatchFallbackNotAFunction(t *testing.T) {
	warns := captureWarn(t)
	btn := newNodeWithHandler("not-a-function")
	if btn.Dispatch("onKeyDown", EventContext{}) {
		t.Fatal("非函数不应被当作 handler 调用")
	}
	if len(*warns) != 0 {
		t.Fatalf("非函数值不应触发签名告警, got %v", *warns)
	}
}

// 确认反射兜底没有破坏现有两条快路径的类型判定（供回归阅读）。
func TestDispatchFastPathTypes(t *testing.T) {
	if reflect.TypeOf(Handler(func(EventContext) {})).String() != "func(scene.EventContext)" {
		t.Fatal("Handler 应为 func(EventContext) 类型别名")
	}
}
