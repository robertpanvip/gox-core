package signal

import (
	"testing"
)

// 评审 P2-#11：已销毁的 Owner 不应仍能创建并运行 Effect/Computed。
// 当前 attachToOwner 在栈顶 Owner 已 disposed 时仍设 n.owner=o 但不登记到
// o.comps —— Effect 立即运行、登记订阅，却永远不会被销毁（无主计算/订阅泄漏）。
// 期望语义对齐 SolidJS：在已销毁 Owner 下创建的计算应立即作废，不运行、不订阅。

func TestAudit_DisposedOwnerEffectNoOrphan(t *testing.T) {
	o := CreateRoot(func(*Owner) {})
	o.Dispose()

	src := New(0)
	runs := 0
	EffectWithOwner(o, func() { _ = src(); runs++ })

	// 已销毁 owner 下 effect 不应运行（首次执行也被跳过）
	if runs != 0 {
		t.Fatalf("已销毁 Owner 下 Effect 不应运行，runs=%d", runs)
	}
	// 也不应登记订阅（signal 变化不得触发它）
	src(1)
	if runs != 0 {
		t.Fatalf("已销毁 Owner 下 Effect 不应有订阅泄漏，runs=%d", runs)
	}
}

// 经 RunWithOwner 显式进入已销毁 owner 时，同样不得产生无主计算。
func TestAudit_RunWithOwnerDisposedNoOrphan(t *testing.T) {
	o := CreateRoot(func(*Owner) {})
	o.Dispose()

	src := New(0)
	effectRuns, computedRuns := 0, 0
	RunWithOwner(o, func() {
		Effect(func() { _ = src(); effectRuns++ })
		c := Computed(func() int { computedRuns++; return src() })
		_ = c() // 读取触发惰性计算：已作废的 computed 不应执行 body
	})

	if effectRuns != 0 {
		t.Fatalf("已销毁 owner 下 Effect 不应运行，effectRuns=%d", effectRuns)
	}
	if computedRuns != 0 {
		t.Fatalf("已销毁 owner 下 Computed 不应执行 body，computedRuns=%d", computedRuns)
	}
	src(2)
	if effectRuns != 0 {
		t.Fatalf("已销毁 owner 下不应有订阅泄漏，effectRuns=%d", effectRuns)
	}
}

// 守护：活跃 owner 下 Effect/Computed 必须照常运行，避免修复过度。
func TestAudit_ActiveOwnerEffectStillRuns(t *testing.T) {
	o := CreateRoot(func(*Owner) {})
	defer o.Dispose()

	src := New(0)
	runs := 0
	EffectWithOwner(o, func() { _ = src(); runs++ })
	if runs != 1 {
		t.Fatalf("活跃 Owner 下 Effect 应运行一次，runs=%d", runs)
	}
	src(1)
	if runs != 2 {
		t.Fatalf("活跃 Owner 下 Effect 应随 signal 重跑，runs=%d", runs)
	}
}
