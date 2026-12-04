package platform

// WindowState 是持久化的一窗状态。
type WindowState struct {
	Bounds     Rect
	Maximized  bool
	Fullscreen bool
}

// State 是窗口状态持久化契约（后端自选存储位置，通常为用户配置目录）。
type StateAPI interface {
	Save(key string, state WindowState) error
	Load(key string) (WindowState, error)
	// Remove 删除指定 key 的状态。
	Remove(key string) error
}

type noopState struct{}

func (noopState) Save(string, WindowState) error   { return ErrUnsupported }
func (noopState) Load(string) (WindowState, error) { return WindowState{}, ErrUnsupported }
func (noopState) Remove(string) error              { return ErrUnsupported }

type StateManager struct{ manager }

func (m *StateManager) impl() StateAPI {
	v, _ := m.get().(StateAPI)
	return v
}

func (m *StateManager) Set(s StateAPI) {
	if s == nil {
		m.set("state", noopState{})
		return
	}
	m.set("state", s)
}

func (m *StateManager) Save(k string, s WindowState) error { return m.impl().Save(k, s) }
func (m *StateManager) Load(k string) (WindowState, error) { return m.impl().Load(k) }
func (m *StateManager) Remove(k string) error              { return m.impl().Remove(k) }

// State 是窗口状态持久化管理者的全局入口。
var State = &StateManager{manager{name: "state", impl: noopState{}}}
