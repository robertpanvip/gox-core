package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

// Modal / FilePicker 的"独立新窗口"形态宿主辅助。
//
// 组件本身是纯场景树（type=window 时去掉 scrim/圆角/固定宽、flexGrow 铺满），
// 开 OS 窗口是宿主层能力：这里用 app.Handle.Render 把组件渲染成一扇新窗口，
// 并在确认/取消回调里 CloseWindow 关掉这扇窗口。
//
// 依赖方向：widgets → app（生产代码 app 不依赖 widgets，无循环）。
import (
	"strconv"

	app "github.com/robertpanvip/gox-core/runtime/app"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// FilePickerWindowOptions 是 OpenFilePickerWindow 的可选项。
// Title 为空时用 cfg.Title；cfg 的 Width/Height/Decorated 等直接决定窗口外观。
 type FilePickerWindowOptions struct {
	 Title       string   // 选择器标题（面板顶部；空则 "打开"）
	 OnPick      func([]string)
	 OnCancel    func()
}

// OpenFilePickerWindow 把 AppleFilePicker 作为独立新窗口打开。
//
// 与组件 type=modal（窗口内遮罩）互补：本函数用 handle.Render 把 type=window
// 的 AppleFilePicker 渲染成宿主的一扇新窗口；onPick / onCancel 触发后自动
// CloseWindow 关掉这扇窗口，业务回调仍然先执行。
//
// 典型用法：
//
//	st := widgets.NewAppleFilePickerState(dir, widgets.FileOptions{Multiple: true})
//	a, err := widgets.OpenFilePickerWindow(handle, st, app.WindowConfig{
//	    Title: "打开图片", Width: 900, Height: 620, Resizable: true,
//	    Decorated: app.NoDecorations(),
//	}, widgets.FilePickerWindowOptions{
//	    OnPick: func(paths []string) { /* ... */ },
//	})
//	handle.Run() // 与其它窗口共用唯一主循环
//
// 返回新窗口的 *App，便于调用方持有/诊断；关闭由回调或窗口系统关闭按钮完成。
 func OpenFilePickerWindow(handle *app.Handle, st *AppleFilePickerState, cfg app.WindowConfig, opts FilePickerWindowOptions) (*app.App, error) {
	if handle == nil {
		return nil, errNilHandle
	}
	if st == nil {
		st = NewAppleFilePickerState("", FileOptions{})
	}
	// window 形态是「一扇长得跟 modal 面板一样的窗口」：默认无系统边框 +
	// 透明 framebuffer，让面板圆角/阴影外侧透出桌面；调用方显式设置则尊重。
	if cfg.Decorated == nil {
		cfg.Decorated = app.NoDecorations()
	}
	cfg.Transparent = true
	// window 形态常开，这里仍 Show 一次以兼容任何检查 isOpen 的逻辑。
	st.Show()

	var winApp *app.App
	closeSelf := func() {
		if winApp != nil {
			_ = handle.Host().CloseWindow(winApp)
		}
	}
	title := opts.Title
	if title == "" {
		title = cfg.Title
	}

	// 把窗口高度传给面板：给文件列表一个明确高度约束，overflow=scroll 才能
	// 生效、底部按钮钉在窗口底部（确定性布局：明确高度保证列表滚动边界，
	// 不依赖 flex 求解；GPUI 后端现已支持 flex-grow）。
	height := ""
	if cfg.Height > 0 {
		height = strconv.Itoa(cfg.Height)
	}
	onPick := BindPick(func(paths []string) {
		if opts.OnPick != nil {
			opts.OnPick(paths)
		}
		closeSelf()
	})
	onCancel := scene.Handler(func(scene.EventContext) {
		if opts.OnCancel != nil {
			opts.OnCancel()
		}
		closeSelf()
	})
	build := func() any {
		return AppleFilePicker(AppleFilePickerProps{Type:Signal.New("window"),State:st,Title:Signal.New(title),Height:Signal.New(height),OnPick:onPick,OnCancel:onCancel,Width:Signal.New(""),})
	}
	a, err := handle.Render(build, cfg)
	if err != nil {
		return nil, err
	}
	winApp = a
	return a, nil
}

// OpenModalWindow 把通用 Modal 作为独立新窗口打开（type=window 形态）。
//
// props 可带 state/open/content/actions/title 等 Modal 属性；本函数强制
// type=window，并把 onOpenChange(false) 接到 CloseWindow —— 这样 Modal 内部
// 点关闭按钮 / ESC（经 ModalHandleKey）置 false 时，宿主窗口一并关闭。
 func OpenModalWindow(handle *app.Handle, st *ModalState, cfg app.WindowConfig, props ModalProps) (*app.App, error) {
	if handle == nil {
		return nil, errNilHandle
	}
	// 与 OpenFilePickerWindow 一致：默认无边框 + 透明，让面板圆角外侧透明。
	if cfg.Decorated == nil {
		cfg.Decorated = app.NoDecorations()
	}
	cfg.Transparent = true
	props.Type = "window"
	if st != nil {
		props.State = st
		st.Open()
	}

	var winApp *app.App
	closeSelf := func() {
		if winApp != nil {
			_ = handle.Host().CloseWindow(winApp)
		}
	}
	// 保留调用方 onOpenChange，同时在关闭时关窗。
	prev := props.OnOpenChange
	props.OnOpenChange = func(v bool) {
		if prev != nil {
			prev(v)
		}
		if !v {
			closeSelf()
		}
	}

	build := func() any { return Modal(props) }
	a, err := handle.Render(build, cfg)
	if err != nil {
		return nil, err
	}
	winApp = a
	return a, nil
}

var errNilHandle = &p_WindowError{"widgets: app.Handle 不能为 nil"}

type p_WindowError struct{ msg string }

 func (e *p_WindowError) Error() string { return e.msg }
