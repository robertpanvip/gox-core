package platform

// Shell 是用系统默认程序打开 URL / 文件 / 目录的能力契约。
type ShellAPI interface {
	OpenURL(url string) error
	OpenFile(path string) error
	OpenFolder(path string) error
}

type noopShell struct{}

func (noopShell) OpenURL(string) error    { return ErrUnsupported }
func (noopShell) OpenFile(string) error   { return ErrUnsupported }
func (noopShell) OpenFolder(string) error { return ErrUnsupported }

type ShellManager struct{ manager }

func (m *ShellManager) impl() ShellAPI {
	v, _ := m.get().(ShellAPI)
	return v
}

func (m *ShellManager) Set(s ShellAPI) {
	if s == nil {
		m.set("shell", noopShell{})
		return
	}
	m.set("shell", s)
}

func (m *ShellManager) OpenURL(u string) error    { return m.impl().OpenURL(u) }
func (m *ShellManager) OpenFile(p string) error   { return m.impl().OpenFile(p) }
func (m *ShellManager) OpenFolder(p string) error { return m.impl().OpenFolder(p) }

// Shell 是系统外壳管理者的全局入口。
var Shell = &ShellManager{manager{name: "shell", impl: noopShell{}}}
