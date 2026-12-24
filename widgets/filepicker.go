package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

// FilePicker 是唯一无法用纯场景树表达的组件：打开文件对话框是 OS 原生能力。
// 因此它遵循与 Window 相同的两层模型——
//
//	契约层（此处，两端共用）：FileDialog 接口 + 注册表 + FilePicker 组件。
//	   组件只产出一个触发按钮，onClick 时调用注册的 FileDialog.OpenFile，
//	   把结果经 onPick 回传业务；不碰任何平台 API。
//
//	原生层（各后端/装配层各自实现）：实现 FileDialog 接口并注册。
//	   - Rust 桌面端：rfd / winit 原生对话框（见 backend/rust/go/filedialog.go）。
//	   - Skia / headless：无窗口环境安全降级（见 NoopFileDialog）。
//
// 这样"结构"用 GX 验证、能力由原生各自实现，与 Window/Backend 的
// Contract + Adapter 模型完全一致，核心 widgets 包零平台依赖。
import (
	"sync"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// FileOptions 是文件对话框参数。
 type FileOptions struct {
	 Title string   // 对话框标题
	 Multiple bool     // 是否多选
	 Directory bool     // 选择目录而非文件
	 Filters []string // 扩展名过滤，如 []string{".png", ".jpg"}
	 DefaultPath string   // 初始目录
}

// FileDialog 是原生文件对话框能力契约。各后端/装配层实现它并注册。
// OpenFile 应在调用方 UI 线程上同步返回（原生对话框阻塞语义）。
 type FileDialog interface {
	 OpenFile(opts FileOptions) ([]string, error)
}

var (
	fileDialogMu sync.RWMutex
	fileDialog   FileDialog = p_NoopFileDialog{}
)

// NoopFileDialog 是安全降级：未注册任何实现时返回空选择，不 panic。
// headless / 测试 / 不支持对话框的后端走这里。
type p_NoopFileDialog struct{}

 func (p_NoopFileDialog) OpenFile(FileOptions) ([]string, error) { return nil, nil }

// RegisterFileDialog 注册全局文件对话框实现。传 nil 复位为 noop。
 func RegisterFileDialog(d FileDialog) {
	fileDialogMu.Lock()
	if d == nil {
		fileDialog = p_NoopFileDialog{}
	} else {
		fileDialog = d
	}
	fileDialogMu.Unlock()
}

// OpenFile 调用当前注册的实现（供组件与业务直接使用）。
 func OpenFile(opts FileOptions) ([]string, error) {
	fileDialogMu.RLock()
	d := fileDialog
	fileDialogMu.RUnlock()
	return d.OpenFile(opts)
}

// BindPick 把 func([]string) 包装成 FilePicker 的 onPick Handler。
// 选中路径从 ctx.Synthetic.Data["paths"] 取出（与 BindValue 同机制）。
 func BindPick(fn func([]string)) scene.Handler {
	return scene.Handler(func(ctx scene.EventContext) {
		var paths []string
		if ctx.Synthetic != nil {
			if p, ok := ctx.Synthetic.Data["paths"].([]string); ok {
				paths = p
			}
		}
		fn(paths)
	})
}

// FilePicker 构造一个文件选择按钮。props:
//
//	label     string        按钮文字（默认 "选择文件"）
//	options   FileOptions   对话框参数（静态值或 func() FileOptions）
//	onPick    Handler       选中回传，用 BindPick 包装；Data["paths"]=路径列表
//	onCancel  Handler       取消回传（无选择时触发，可选）
//	width     string        按钮宽度
//	tone      强调色
//	disabled  bool          禁用
//
// 交互：点击 → 调 FileDialog.OpenFile → 有结果 emit paths 给 onPick，否则 onCancel。
// 组件本身无状态；对话框实现由装配层注册。
 type FilePickerProps struct {
	  Label Signal.Signal[string]  
	  Width Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	 Disabled any
	 OnPick scene.Handler
	 OnCancel scene.Handler
	 Options any
}

 func FilePicker(props FilePickerProps) *scene.Instance {
	label := func() string { return props.Label() }
	width := func() string { return props.Width() }
	accent := toneColor(props.Tone())
	disabled := boolFrom(props.Disabled, false)
	onPick := func() scene.Handler { return props.OnPick }
	onCancel := func() scene.Handler { return props.OnCancel }
	optsGet := fileOptionsFrom(props.Options)

	l := label()
	if l == "" {
		l = "选择文件"
	}

	// disabled 在 handler 内即时读取；opacity 用条件属性对齐原 `if disabled()` 快照。
	dimOpacity := func() string {
		if disabled() {
			return "0.5"
		}
		return ""
	}
	onClick := func(ctx scene.EventContext) {
		if disabled() {
			return
		}
		paths, err := OpenFile(optsGet())
		if err != nil || len(paths) == 0 {
			if h := onCancel(); h != nil {
				h(ctx)
			}
			return
		}
		if h := onPick(); h != nil {
			h(withPaths(ctx, paths))
		}
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"button",},scene.Op{Code:scene.OpAttr,Arg:"filepicker",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"secondary",Key:"variant",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"10",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:5,},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:6,},scene.Op{Code:scene.OpOptAttr,Key:"opacity",Slot:7,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:8,},scene.Op{Code:scene.OpDynChild,Slot:9,},scene.Op{Code:scene.OpClose,},},N:10,},func() any{return ThemePanel},func() any{return ThemeBorder},func() any{return HairlineWidth},func() any{return RadiusControl},func() any{return CornerStyleContinuous},func() any{return accent},func() any{return width ( )},func() any{return dimOpacity ( )},func() any{return onClick},func() any{return l})
}

func withPaths(ctx scene.EventContext, paths []string) scene.EventContext {
	if ctx.Synthetic == nil {
		ctx.Synthetic = &scene.SyntheticEvent{Data: map[string]any{}}
	}
	if ctx.Synthetic.Data == nil {
		ctx.Synthetic.Data = map[string]any{}
	}
	ctx.Synthetic.Data["paths"] = paths
	return ctx
}

// fileOptionsGet 读取对话框参数，兼容静态值 / func() FileOptions / func() any。
func fileOptionsFrom(raw any) func() FileOptions {
	if raw == nil {
		return func() FileOptions { return FileOptions{} }
	}
	return func() FileOptions {
		switch v := raw.(type) {
		case FileOptions:
			return v
		case func() FileOptions:
			return v()
		case func() any:
			if o, ok := v().(FileOptions); ok {
				return o
			}
		}
		return FileOptions{}
	}
}
