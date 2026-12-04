package platform

// Shortcut 是全局快捷键契约。accelerator 格式如 "Ctrl+Shift+N" / "Cmd+Q"。
type ShortcutAPI interface {
	Register(accelerator string, fn func()) error
	Unregister(accelerator string) error
	// Clear 注销全部快捷键（后端关闭时调用）。
	Clear()
}

type noopShortcut struct{}

func (noopShortcut) Register(string, func()) error { return ErrUnsupported }
func (noopShortcut) Unregister(string) error       { return ErrUnsupported }
func (noopShortcut) Clear()                        {}

type ShortcutManager struct{ manager }

func (m *ShortcutManager) impl() ShortcutAPI {
	v, _ := m.get().(ShortcutAPI)
	return v
}

func (m *ShortcutManager) Set(s ShortcutAPI) {
	if s == nil {
		m.set("shortcut", noopShortcut{})
		return
	}
	m.set("shortcut", s)
}

func (m *ShortcutManager) Register(a string, fn func()) error { return m.impl().Register(a, fn) }
func (m *ShortcutManager) Unregister(a string) error          { return m.impl().Unregister(a) }
func (m *ShortcutManager) Clear()                             { m.impl().Clear() }

// Shortcut 是全局快捷键管理者的全局入口。
var Shortcut = &ShortcutManager{manager{name: "shortcut", impl: noopShortcut{}}}
