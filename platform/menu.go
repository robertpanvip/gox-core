package platform

// Menu 是原生应用菜单 / 右键菜单契约。
type MenuAPI interface {
	// SetApplicationMenu 设置应用菜单栏（macOS 顶部 / Windows 窗口菜单栏）。
	SetApplicationMenu(items []MenuItem) error
	// ShowContextMenu 在指定逻辑坐标弹出右键菜单。
	ShowContextMenu(items []MenuItem, at Point) error
	// HideContextMenu 关闭当前右键菜单（若有）。
	HideContextMenu() error
}

type noopMenu struct{}

func (noopMenu) SetApplicationMenu([]MenuItem) error     { return ErrUnsupported }
func (noopMenu) ShowContextMenu([]MenuItem, Point) error { return ErrUnsupported }
func (noopMenu) HideContextMenu() error                  { return ErrUnsupported }

type MenuManager struct{ manager }

func (m *MenuManager) impl() MenuAPI {
	v, _ := m.get().(MenuAPI)
	return v
}

func (m *MenuManager) Set(menu MenuAPI) {
	if menu == nil {
		m.set("menu", noopMenu{})
		return
	}
	m.set("menu", menu)
}

func (m *MenuManager) SetApplicationMenu(i []MenuItem) error { return m.impl().SetApplicationMenu(i) }
func (m *MenuManager) ShowContextMenu(i []MenuItem, at Point) error {
	return m.impl().ShowContextMenu(i, at)
}
func (m *MenuManager) HideContextMenu() error { return m.impl().HideContextMenu() }

// Menu 是原生菜单管理者的全局入口。
var Menu = &MenuManager{manager{name: "menu", impl: noopMenu{}}}
