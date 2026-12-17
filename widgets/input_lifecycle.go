package widgets

import app "github.com/robertpanvip/gox-core/runtime/app"

// 注册 App 关闭 hook：App 销毁是"所有 Input 永久移除"的唯一确定时点——
// 此刻响应式树已拆、不可能再有组件重建。借此给清理 API 一个端到端真实调用方，
// 让长期运行的注册表在应用退出时可整体回收（组件级重建仍走显式 Dispose/CAS）。
func init() {
	app.RegisterCloseHook(DisposeAllInputStates)
}

// input_lifecycle.go — InputState 注册表的生命周期清理入口。
//
// 背景（审计 P1）：inputStates 注册表只增不减，长期运行的动态界面（增删表单项、
// 开关对话框）会持续泄漏；gx-input-id 被复用时，新组件还会继承旧组件的光标/选区。
//
// 为什么不自动绑定到 scene.Instance.Dispose / signal.OnCleanup：
//   - 实例化设计刻意让同一 gx-input-id 跨"组件重建"保留同一个 state 指针；
//     响应式重建与部分组件切换会 Dispose 旧实例，若自动删 state 会破坏"切回恢复"。
//   - signal.OnCleanup 的挂载层级（Owner 级 / observer 级）随注册时机变化，observer
//     级会在 effect 每次重跑时误触发清理。
//   因此清理时机必须由调用方显式决定（它才知道输入框是"永久移除"还是"临时重建"）。
//
// 三个入口：
//   - DisposeInputState(id)：无条件注销并清焦点，适合明确知道该 id 永久消失的场景。
//   - RetireInputStateIf(id, expected)：CAS 注销，仅当注册表里的指针仍是 expected 时才删，
//     适合持有旧 state 引用的调用方安全清理（避免误删后来复用同 id 的新 state）。
//   - DisposeAllInputStates()：清空整张注册表并清焦点，用于 App 销毁这一确定的
//     "所有输入框永久移除"时点——清理 API 的端到端真实调用方。

// DisposeInputState 注销 id 对应的 InputState，并在它是当前焦点时清空焦点。
// 下次同 id 的 Input 挂载会得到一份全新初始状态，不继承旧光标/选区/组字。
//
// 调用时机：输入框被永久移除（动态表单删项、关闭对话框、页面切换）。
// 不要在普通响应式重建时调用——那会丢掉刻意的跨重建保留语义。
 func DisposeInputState(id string) {
	inputStatesMu.Lock()
	delete(inputStates, id)
	inputStatesMu.Unlock()
	if focusToken() == id {
		// 清焦点：避免焦点指向已注销的实例（focusToken 是 signal，触发相关 getter 重算）。
		focusToken("")
	}
}

// RetireInputStateIf CAS 注销：仅当注册表中 id 仍映射到 expected 指针时删除并返回 true；
// 若已被替换（id 复用，注册表指向新实例）或不存在，返回 false，绝不误删新状态。
//
// 典型用法：持有某次挂载返回的 state 引用，在该挂载真正卸载时
// RetireInputStateIf(id, myState) —— 若 id 已被新实例接管，则不动它。
//
// 焦点清理（审计问题 B）：CAS 成功意味着删掉的正是 expected，此刻注册表已无该 id；
// 若焦点仍指向它必须清空，否则 focusedState() 会用同一 id 走 stateForID 惰性重建一个
// "已注销"的实例。CAS 失败路径（id 不存在或已被新实例接管）直接 return false，绝不
// 碰焦点——这正是"不误伤同 id 新实例焦点"的保证。
 func RetireInputStateIf(id string, expected *InputState) bool {
	inputStatesMu.Lock()
	cur, ok := inputStates[id]
	if !ok || cur != expected {
		inputStatesMu.Unlock()
		return false
	}
	delete(inputStates, id)
	inputStatesMu.Unlock()
	// 清焦点：focusToken 是 signal，写空串触发订阅了焦点态的 getter 重算。
	if focusToken() == id {
		focusToken("")
	}
	return true
}

// DisposeAllInputStates 清空整个注册表并清焦点，供 App/窗口销毁这类
// "所有 Input 永久移除"的确定时点显式调用（清理 API 的端到端真实调用方）。
//
// 它解决"注册表只增不减"的长期泄漏：动态增删输入框在运行期可各自 DisposeInputState，
// 而应用关闭时统一回收剩余项——此时不再有任何组件需要跨重建保留，整体释放安全。
// 与组件级重建语义无关：普通响应式重建绝不调用它。
 func DisposeAllInputStates() {
	inputStatesMu.Lock()
	for id := range inputStates {
		delete(inputStates, id)
	}
	inputStatesMu.Unlock()
	focusToken("")
}
