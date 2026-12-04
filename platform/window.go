package platform

// WindowCtl 是窗口运行时控制契约（区别于 app.Window 的创建/绘制/关闭生命周期）。
// 作用对象为当前活跃窗口（多窗口场景下由后端决定，通常为最近聚焦窗口）。
type WindowCtlAPI interface {
	SetTitle(title string) error
	SetSize(width, height int) error
	SetPosition(x, y int) error
	GetBounds() (x, y, width, height int, err error)
	Maximize() error
	Minimize() error
	Restore() error
	SetFullscreen(on bool) error
	Center() error
}

type noopWindowCtl struct{}

func (noopWindowCtl) SetTitle(string) error                  { return ErrUnsupported }
func (noopWindowCtl) SetSize(int, int) error                 { return ErrUnsupported }
func (noopWindowCtl) SetPosition(int, int) error             { return ErrUnsupported }
func (noopWindowCtl) GetBounds() (int, int, int, int, error) { return 0, 0, 0, 0, ErrUnsupported }
func (noopWindowCtl) Maximize() error                        { return ErrUnsupported }
func (noopWindowCtl) Minimize() error                        { return ErrUnsupported }
func (noopWindowCtl) Restore() error                         { return ErrUnsupported }
func (noopWindowCtl) SetFullscreen(bool) error               { return ErrUnsupported }
func (noopWindowCtl) Center() error                          { return ErrUnsupported }

type WindowCtlManager struct{ manager }

func (m *WindowCtlManager) impl() WindowCtlAPI {
	v, _ := m.get().(WindowCtlAPI)
	return v
}

func (m *WindowCtlManager) Set(w WindowCtlAPI) {
	if w == nil {
		m.set("window", noopWindowCtl{})
		return
	}
	m.set("window", w)
}

func (m *WindowCtlManager) SetTitle(t string) error                { return m.impl().SetTitle(t) }
func (m *WindowCtlManager) SetSize(w, h int) error                 { return m.impl().SetSize(w, h) }
func (m *WindowCtlManager) SetPosition(x, y int) error             { return m.impl().SetPosition(x, y) }
func (m *WindowCtlManager) GetBounds() (int, int, int, int, error) { return m.impl().GetBounds() }
func (m *WindowCtlManager) Maximize() error                        { return m.impl().Maximize() }
func (m *WindowCtlManager) Minimize() error                        { return m.impl().Minimize() }
func (m *WindowCtlManager) Restore() error                         { return m.impl().Restore() }
func (m *WindowCtlManager) SetFullscreen(on bool) error            { return m.impl().SetFullscreen(on) }
func (m *WindowCtlManager) Center() error                          { return m.impl().Center() }

// WindowCtl 是窗口运行时控制管理者的全局入口。
var WindowCtl = &WindowCtlManager{manager{name: "window", impl: noopWindowCtl{}}}
