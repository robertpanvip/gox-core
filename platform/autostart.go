package platform

// Autostart 是开机自启动契约。
// Identifier 建议使用反向域名（com.example.myapp）；Arguments 为启动附加参数。
type AutostartOptions struct {
	Identifier string
	Arguments  []string
}

// Autostart 是登录时自启动的注册 / 查询契约。
type AutostartAPI interface {
	Enable(opts AutostartOptions) error
	Disable() error
	IsEnabled() (bool, error)
}

type noopAutostart struct{}

func (noopAutostart) Enable(AutostartOptions) error { return ErrUnsupported }
func (noopAutostart) Disable() error                { return ErrUnsupported }
func (noopAutostart) IsEnabled() (bool, error)      { return false, ErrUnsupported }

type AutostartManager struct{ manager }

func (m *AutostartManager) impl() AutostartAPI {
	v, _ := m.get().(AutostartAPI)
	return v
}

func (m *AutostartManager) Set(a AutostartAPI) {
	if a == nil {
		m.set("autostart", noopAutostart{})
		return
	}
	m.set("autostart", a)
}

func (m *AutostartManager) Enable(o AutostartOptions) error { return m.impl().Enable(o) }
func (m *AutostartManager) Disable() error                  { return m.impl().Disable() }
func (m *AutostartManager) IsEnabled() (bool, error)        { return m.impl().IsEnabled() }

// Autostart 是自启动管理者的全局入口。
var Autostart = &AutostartManager{manager{name: "autostart", impl: noopAutostart{}}}
