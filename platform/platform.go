// Package platform 是 GX 的桌面/平台能力统一入口。
//
// 设计动机：历史上剪贴板在 rustbackend.ClipboardGet、文件对话框在
// widgets.FileDialog、窗口控制在 rustbackend.Window.Close——命名各异、
// 后端覆盖不齐、能力探测靠类型断言。本包把所有「非场景树能表达」的
// OS 原生能力收敛到一组管理者（Manager），业务只需 import 本包：
//
//	platform.Clipboard.SetText("hello")
//	platform.Dialog.OpenFile(platform.OpenOptions{Title: "打开"})
//	platform.Notify.Send(platform.Notification{Title: "完成", Body: "..."})
//
// 分层（与 widgets.FileDialog / app.Window 的 Contract + Adapter 范式一致）：
//
//	契约层（本包，零平台依赖、零 cgo）：接口 + 管理者 + noop 安全降级
//	原生层（各后端装配层）：实现接口并注册，如 platform.Clipboard.Set(impl)
//
// 未注册时所有管理者走 noop：返回 ErrUnsupported 或零值，绝不 panic。
// 这样 headless / 测试 / Web / 移动端无需任何改动即可编译运行。
package platform

import (
	"errors"
	"sync"
)

// ErrUnsupported 表示当前后端 / 运行环境不支持该能力。
// noop 实现的统一返回值，业务可用 errors.Is(err, ErrUnsupported) 判断。
var ErrUnsupported = errors.New("platform: 当前后端不支持该能力")

// Point 是逻辑坐标点（与场景树坐标系一致，单位：逻辑像素）。
type Point struct{ X, Y float64 }

// Size 是逻辑尺寸。
type Size struct{ Width, Height float64 }

// Rect 是逻辑矩形。
type Rect struct{ X, Y, Width, Height float64 }

// MenuItem 是应用菜单 / 托盘菜单 / 右键菜单的共同项结构。
// Separator 为 true 时忽略其它字段，仅渲染一条分隔线。
type MenuItem struct {
	ID          string
	Label       string
	Accelerator string // 如 "Ctrl+N"、"Cmd+Q"
	Checked     bool
	Disabled    bool
	Separator   bool
	Children    []MenuItem
	OnClick     func()
}

// manager 是每个能力域的通用管理者：持有当前实现，读写加锁。
// 对外暴露具体类型（如 *ClipboardManager）以获得静态类型的方法集。
type manager struct {
	mu   sync.RWMutex
	name string
	impl any
}

func (m *manager) get() any {
	m.mu.RLock()
	v := m.impl
	m.mu.RUnlock()
	return v
}

func (m *manager) set(name string, impl any) {
	m.mu.Lock()
	m.impl = impl
	m.name = name
	m.mu.Unlock()
}
