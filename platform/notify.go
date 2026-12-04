package platform

// Notification 是一条系统通知。IconPath 可为空（用应用默认图标）。
type Notification struct {
	Title    string
	Body     string
	IconPath string
	// Sound 为 false 时静默（若后端支持）。
	Sound bool
}

// Notify 是系统通知能力契约。
type NotifyAPI interface {
	Send(Notification) error
}

type noopNotify struct{}

func (noopNotify) Send(Notification) error { return ErrUnsupported }

type NotifyManager struct{ manager }

func (m *NotifyManager) impl() NotifyAPI {
	v, _ := m.get().(NotifyAPI)
	return v
}

func (m *NotifyManager) Set(n NotifyAPI) {
	if n == nil {
		m.set("notify", noopNotify{})
		return
	}
	m.set("notify", n)
}

func (m *NotifyManager) Send(n Notification) error { return m.impl().Send(n) }

// Notify 是系统通知管理者的全局入口。
var Notify = &NotifyManager{manager{name: "notify", impl: noopNotify{}}}
