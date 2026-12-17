// App 关闭回调（包级全局状态回收）。
//
// 背景（审计 P2 / InputState 生命周期）：某些预制控件的状态放在包级注册表里
// （如 widgets 的 gx-input-id → *InputState），无法绑定到单个 scene 实例的生命周期
// ——组件重建会 Dispose 旧实例，若据此删状态会破坏"切回恢复"。因此这类全局状态的
// 清理只能在一个确定的"全部永久移除"时点进行：App 销毁。
//
// app 包不 import widgets（widgets 已反向依赖 app，会成环）。用依赖倒置：本包暴露
// 通用关闭 hook，widgets 在自己的 init 中注册清理函数。App.Close 在响应式树销毁
// 之后触发所有 hook——此刻不可能再发生组件重建，是回收全局状态的唯一安全时点。
package app

import "sync"

var (
	closeHookMu sync.RWMutex
	closeHooks  []func()
)

// RegisterCloseHook 注册一个在任意 App 销毁时执行的全局清理回调。
//
// 回调在 App.Close 的响应式树销毁之后执行（不可能再有组件重建），每个回调独立做
// panic 隔离，一个失败不影响其它回调与窗口关闭。清理类回调应天然幂等：重复注册
// 同一函数会执行多次，多 App 并存时关闭任一 App 都会触发全部回调。
func RegisterCloseHook(fn func()) {
	if fn == nil {
		return
	}
	closeHookMu.Lock()
	closeHooks = append(closeHooks, fn)
	closeHookMu.Unlock()
}

// runCloseHooks 在闭包副本上执行所有已注册回调，返回捕获到的 panic 列表，
// 交给 App.Close 的销毁期异常隔离统一上报。复制切片是为了不在持锁期调用回调
// （回调可能再次 RegisterCloseHook，持锁调用会死锁）。
func runCloseHooks() (caught []any) {
	closeHookMu.RLock()
	var fns []func()
	fns = append(fns, closeHooks...)
	closeHookMu.RUnlock()
	for _, fn := range fns {
		caught = append(caught, runFuncSafely(fn)...)
	}
	return caught
}
