package platform

// Clipboard 是系统剪贴板能力契约。
// 文本为必选，图片（PNG 字节）与 HTML 为第一梯队增强项；
// 不支持的格式由后端返回 ErrUnsupported，调用方应容错。
type ClipboardAPI interface {
	Text() (string, error)
	SetText(text string) error
	// Image 返回 PNG 编码字节；失败返回 ErrUnsupported。
	Image() ([]byte, error)
	SetImage(png []byte) error
	// HTML 返回富文本与对应的纯文本回退。
	HTML() (html, plain string, err error)
	SetHTML(html, plain string) error
	Clear() error
}

type noopClipboard struct{}

func (noopClipboard) Text() (string, error)         { return "", ErrUnsupported }
func (noopClipboard) SetText(string) error          { return ErrUnsupported }
func (noopClipboard) Image() ([]byte, error)        { return nil, ErrUnsupported }
func (noopClipboard) SetImage([]byte) error         { return ErrUnsupported }
func (noopClipboard) HTML() (string, string, error) { return "", "", ErrUnsupported }
func (noopClipboard) SetHTML(string, string) error  { return ErrUnsupported }
func (noopClipboard) Clear() error                  { return ErrUnsupported }

// ClipboardManager 暴露 platform.Clipboard.* 形式的管理者。
type ClipboardManager struct {
	manager
}

func (m *ClipboardManager) impl() ClipboardAPI {
	v, _ := m.get().(ClipboardAPI)
	return v
}

// Set 注册实现；传 nil 复位为 noop。
func (m *ClipboardManager) Set(c ClipboardAPI) {
	if c == nil {
		m.set("clipboard", noopClipboard{})
		return
	}
	m.set("clipboard", c)
}

func (m *ClipboardManager) Text() (string, error)         { return m.impl().Text() }
func (m *ClipboardManager) SetText(t string) error        { return m.impl().SetText(t) }
func (m *ClipboardManager) Image() ([]byte, error)        { return m.impl().Image() }
func (m *ClipboardManager) SetImage(p []byte) error       { return m.impl().SetImage(p) }
func (m *ClipboardManager) HTML() (string, string, error) { return m.impl().HTML() }
func (m *ClipboardManager) SetHTML(h, p string) error     { return m.impl().SetHTML(h, p) }
func (m *ClipboardManager) Clear() error                  { return m.impl().Clear() }

// Clipboard 是剪贴板管理者的全局入口。
var Clipboard = &ClipboardManager{manager{name: "clipboard", impl: noopClipboard{}}}
