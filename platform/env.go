package platform

// EnvInfo 是系统 / 应用环境信息。
type EnvInfo struct {
	OS          string // "windows" / "darwin" / "linux"
	Arch        string // "amd64" / "arm64" ...
	OSVersion   string
	AppVersion  string
	Language    string // BCP-47，如 "zh-CN"
	DarkMode    bool
	ScreenCount int
}

// Env 是环境信息查询契约。
type EnvAPI interface {
	Info() EnvInfo
	IsDarkMode() bool
}

type noopEnv struct{}

func (noopEnv) Info() EnvInfo    { return EnvInfo{} }
func (noopEnv) IsDarkMode() bool { return false }

type EnvManager struct{ manager }

func (m *EnvManager) impl() EnvAPI {
	v, _ := m.get().(EnvAPI)
	return v
}

func (m *EnvManager) Set(e EnvAPI) {
	if e == nil {
		m.set("env", noopEnv{})
		return
	}
	m.set("env", e)
}

func (m *EnvManager) Info() EnvInfo    { return m.impl().Info() }
func (m *EnvManager) IsDarkMode() bool { return m.impl().IsDarkMode() }

// Env 是环境信息管理者的全局入口。
var Env = &EnvManager{manager{name: "env", impl: noopEnv{}}}
