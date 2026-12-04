package platform

// Tray 是系统托盘契约。图标为 PNG 字节；菜单项见 MenuItem。
type TrayAPI interface {
	SetIcon(png []byte) error
	SetTitle(title string) error
	SetMenu(items []MenuItem) error
	// OnTrayClick 注册点击托盘图标回调（左键）。
	OnTrayClick(fn func()) error
	Destroy() error
}

type noopTray struct{}

func (noopTray) SetIcon([]byte) error     { return ErrUnsupported }
func (noopTray) SetTitle(string) error    { return ErrUnsupported }
func (noopTray) SetMenu([]MenuItem) error { return ErrUnsupported }
func (noopTray) OnTrayClick(func()) error { return ErrUnsupported }
func (noopTray) Destroy() error           { return ErrUnsupported }

type TrayManager struct{ manager }

func (m *TrayManager) impl() TrayAPI {
	v, _ := m.get().(TrayAPI)
	return v
}

func (m *TrayManager) Set(t TrayAPI) {
	if t == nil {
		m.set("tray", noopTray{})
		return
	}
	m.set("tray", t)
}

func (m *TrayManager) SetIcon(p []byte) error      { return m.impl().SetIcon(p) }
func (m *TrayManager) SetTitle(t string) error     { return m.impl().SetTitle(t) }
func (m *TrayManager) SetMenu(i []MenuItem) error  { return m.impl().SetMenu(i) }
func (m *TrayManager) OnTrayClick(fn func()) error { return m.impl().OnTrayClick(fn) }
func (m *TrayManager) Destroy() error              { return m.impl().Destroy() }

// Tray 是系统托盘管理者的全局入口。
var Tray = &TrayManager{manager{name: "tray", impl: noopTray{}}}
