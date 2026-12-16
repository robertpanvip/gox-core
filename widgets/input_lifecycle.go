package widgets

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
// 两个入口：
//   - DisposeInputState(id)：无条件注销并清焦点，适合明确知道该 id 永久消失的场景。
//   - RetireInputStateIf(id, expected)：CAS 注销，仅当注册表里的指针仍是 expected 时才删，
//     适合持有旧 state 引用的调用方安全清理（避免误删后来复用同 id 的新 state）。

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
 func RetireInputStateIf(id string, expected *InputState) bool {
	inputStatesMu.Lock()
	defer inputStatesMu.Unlock()
	cur, ok := inputStates[id]
	if !ok || cur != expected {
		return false
	}
	delete(inputStates, id)
	return true
}
