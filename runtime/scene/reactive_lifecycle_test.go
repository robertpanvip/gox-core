// reactive_lifecycle_test.go —— P2-A 回归：ReactiveAdapter 生命周期与语义一致性。
//
// 评审 P2-A：旧实现有两个问题：
//  1. SetReactiveAdapter 宣称「运行中替换亦安全」，但 atomic.Pointer 只保证内存
//     安全，不保证语义安全——已有 Owner 来自 A、替换后 Effect/Signal 来自 B、
//     Context 恢复走默认 signal，三者混用。
//  2. 自定义 Adapter 缺 CurrentOwner/RunWithOwner 时静默回退到 signal 默认实现，
//     导致「Owner 来自自定义、Context 恢复走 signal 全局」的跨适配器混用。
//
// 整改：适配器定位为进程级初始化配置——Reactive() 首次使用后 SetReactiveAdapter
// panic（fail-fast）；可选原语缺省改为一致的无操作（nil owner / 直接执行 f），
// 绝不回退到 signal 实现。测试隔离走 SetReactiveAdapterForTest。
package scene_test

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

func TestReactiveAdapterInitOnly(t *testing.T) {
	// 恢复干净默认状态（清掉可能由其它测试置位的 in-use 标志）。
	defer scene.SetReactiveAdapterForTest(scene.DefaultReactiveAdapter)

	def := scene.DefaultReactiveAdapter
	custom := scene.ReactiveAdapter{
		Effect:    def.Effect,
		Root:      def.Root,
		NewSignal: def.NewSignal,
	}

	// 初始化期替换：允许。
	old := scene.SetReactiveAdapter(custom)
	if old.Effect == nil {
		t.Fatal("初始化期替换应成功返回旧适配器")
	}
	scene.SetReactiveAdapterForTest(old) // 复位到默认，保持 in-use 未置位

	// 首次 Reactive() 读取即锁定。
	_ = scene.Reactive()

	// 运行期替换：panic（fail-fast）。
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("Reactive() 使用后 SetReactiveAdapter 应 panic 拒绝替换")
			}
		}()
		scene.SetReactiveAdapter(custom)
	}()
}

func TestReactiveAdapterOptionalPrimitivesNoSignalFallback(t *testing.T) {
	defer scene.SetReactiveAdapterForTest(scene.DefaultReactiveAdapter)

	def := scene.DefaultReactiveAdapter
	// 自定义适配器刻意不提供 CurrentOwner / RunWithOwner。
	custom := scene.ReactiveAdapter{
		Effect:    def.Effect,
		Root:      def.Root,
		NewSignal: def.NewSignal,
	}
	old := scene.SetReactiveAdapterForTest(custom)
	defer scene.SetReactiveAdapterForTest(old)

	a := scene.Reactive()
	// 缺省 CurrentOwner 必须是无操作（返回 nil），不得回退到 signal.GetOwner()。
	if owner := a.CurrentOwner(); owner != nil {
		t.Fatalf("自定义适配器缺 CurrentOwner 时应返回 nil（不混用 signal 全局 owner），得到 %v", owner)
	}
	// 缺省 RunWithOwner 必须直接执行 f（Context 不继承，但不 panic）。
	ran := false
	a.RunWithOwner(nil, func() { ran = true })
	if !ran {
		t.Fatal("缺省 RunWithOwner 应直接执行 f")
	}
}
