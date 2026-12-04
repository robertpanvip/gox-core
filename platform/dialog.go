package platform

// FileFilter 是文件类型过滤项，如 {Name: "图片", Patterns: []string{"*.png", "*.jpg"}}。
type FileFilter struct {
	Name     string
	Patterns []string
}

// OpenOptions 是打开文件 / 目录对话框的参数。
type OpenOptions struct {
	Title       string
	Multiple    bool
	Directory   bool
	Filters     []FileFilter
	DefaultPath string
}

// SaveOptions 是保存文件对话框的参数。
type SaveOptions struct {
	Title       string
	Filters     []FileFilter
	DefaultPath string
	DefaultName string
}

// MessageLevel 是消息对话框级别。
type MessageLevel int

const (
	MessageInfo MessageLevel = iota
	MessageWarning
	MessageError
	MessageQuestion
)

// MessageOptions 是消息对话框参数。Buttons 为空时由后端按 Level 提供默认按钮。
type MessageOptions struct {
	Title   string
	Message string
	Level   MessageLevel
	Buttons []string
}

// Dialog 是原生对话框能力契约。OpenFile 在调用方 UI 线程同步返回。
type DialogAPI interface {
	OpenFile(OpenOptions) ([]string, error)
	SaveFile(SaveOptions) (string, error)
	// Message 返回被点击按钮在 Buttons 中的索引；取消返回 -1。
	Message(MessageOptions) (int, error)
}

type noopDialog struct{}

func (noopDialog) OpenFile(OpenOptions) ([]string, error) { return nil, ErrUnsupported }
func (noopDialog) SaveFile(SaveOptions) (string, error)   { return "", ErrUnsupported }
func (noopDialog) Message(MessageOptions) (int, error)    { return -1, ErrUnsupported }

type DialogManager struct{ manager }

func (m *DialogManager) impl() DialogAPI {
	v, _ := m.get().(DialogAPI)
	return v
}

func (m *DialogManager) Set(d DialogAPI) {
	if d == nil {
		m.set("dialog", noopDialog{})
		return
	}
	m.set("dialog", d)
}

func (m *DialogManager) OpenFile(o OpenOptions) ([]string, error) { return m.impl().OpenFile(o) }
func (m *DialogManager) SaveFile(o SaveOptions) (string, error)   { return m.impl().SaveFile(o) }
func (m *DialogManager) Message(o MessageOptions) (int, error)    { return m.impl().Message(o) }

// Dialog 是对话框管理者的全局入口。
var Dialog = &DialogManager{manager{name: "dialog", impl: noopDialog{}}}
