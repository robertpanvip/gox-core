package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"os"
	"path/filepath"
	"testing"

	app "github.com/robertpanvip/gox-core/runtime/app"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// ---- Modal type=window 结构测试 ----

func TestModalWindowTypeNoScrimAndFillsWindow(t *testing.T) {
	st := NewModalState(true)
	m := Modal(ModalProps{Type:"window",State:st,Title:Signal.New("独立窗口"),Content:func() any { return modalBody() },Width:Signal.New("480"),Scrim:Signal.New(""),})
	m.BindReactive(syncEffect)
	root := m.Root()

	if findByGxRole(root, "scrim") != nil {
		t.Error("type=window 不应有 scrim 遮罩")
	}
	panel := findByGxRole(root, "modal")
	if panel == nil {
		t.Fatal("应有 gx-role=modal 面板作为窗口内容根")
	}
	if panel.Props["width"] != nil && panel.Props["width"] != "" {
		t.Errorf("window 形态不应有固定宽度, got %v", panel.Props["width"])
	}
	if panel.Props["flex-grow"] != "1" {
		t.Errorf("window 形态面板应 flexGrow 铺满, got %v", panel.Props["flex-grow"])
	}
	// 面板样式必须与 modal 完全一致：同样的圆角/阴影/边框 token。
	if panel.Props["border-radius"] != RadiusModal {
		t.Errorf("window 形态圆角应与 modal 一致, got %v want %v", panel.Props["border-radius"], RadiusModal)
	}
	if panel.Props["box-shadow"] != ShadowModal {
		t.Errorf("window 形态阴影应与 modal 一致, got %v want %v", panel.Props["box-shadow"], ShadowModal)
	}
	if panel.Props["border"] != ThemeHairline {
		t.Errorf("window 形态边框应与 modal 一致, got %v want %v", panel.Props["border"], ThemeHairline)
	}
	if !containsStr(scene.TextBackend{}.Paint(root), "独立窗口") {
		t.Error("窗口形态应保留标题内容")
	}
	// 关闭按钮仍可用。
	if findByGxRole(root, "modal-close") == nil {
		t.Error("window 形态应保留关闭按钮")
	}
}

func TestModalDefaultTypeStillModal(t *testing.T) {
	st := NewModalState(true)
	m := Modal(ModalProps{State:st,Content:func() any { return modalBody() },Width:Signal.New("480"),Title:Signal.New(""),Scrim:Signal.New(""),})
	m.BindReactive(syncEffect)
	root := m.Root()
	if findByGxRole(root, "scrim") == nil {
		t.Error("默认 type=modal 应有 scrim")
	}
	panel := findByGxRole(root, "modal")
	if panel.Props["width"] != "480" {
		t.Errorf("默认 modal 宽 = %v, want 480", panel.Props["width"])
	}
	if panel.Props["border-radius"] != RadiusModal {
		t.Error("默认 modal 应有圆角")
	}
}

// ---- AppleFilePicker type=window 结构测试 ----

func TestFilePickerWindowTypeNoScrimAndFills(t *testing.T) {
	st := NewAppleFilePickerState(t.TempDir(), FileOptions{})
	// window 形态常开：即使未 Show 也应渲染面板。
	fp := bindPicker(st, AppleFilePickerProps{Type:Signal.New("window"),State:st,Title:Signal.New("窗口选择器"),Width:Signal.New(""),Height:Signal.New(""),})
	root := fp.Root()

	if findByGxRole(root, "scrim") != nil {
		t.Error("type=window 不应有 scrim")
	}
	panel := findByGxRole(root, "modal")
	if panel == nil {
		t.Fatal("window 形态应有面板作为内容根")
	}
	// window 形态面板要有明确高度约束（默认 480 或 helper 传入），
	// 或 flexGrow 铺满——二者其一，保证列表 overflow 生效、底部按钮可见。
	height := panel.Props["height"]
	grow := panel.Props["flex-grow"]
	if (height == nil || height == "") && grow != "1" {
		t.Errorf("window 形态面板应有高度或 flexGrow 铺满, height=%v grow=%v", height, grow)
	}
	if panel.Props["border-radius"] != RadiusModal {
		t.Errorf("window 形态圆角应与 modal 一致, got %v want %v", panel.Props["border-radius"], RadiusModal)
	}
	if panel.Props["box-shadow"] != ShadowModal {
		t.Errorf("window 形态阴影应与 modal 一致, got %v", panel.Props["box-shadow"])
	}
	if !containsStr(scene.TextBackend{}.Paint(root), "窗口选择器") {
		t.Error("窗口形态应渲染标题")
	}
}

func TestFilePickerDefaultTypeStillModal(t *testing.T) {
	st := NewAppleFilePickerState(t.TempDir(), FileOptions{})
	// 浮层常驻：未 Show 时 modal 存在但隐藏（opacity=0）
	assertFadeHidden(t, findByGxRole(bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),}).Root(), "modal"), "modal")
	st.Show()
	root := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),}).Root()
	assertFadeVisible(t, findByGxRole(root, "modal"), "modal", "auto")
	if findByGxRole(root, "scrim") == nil {
		t.Error("默认 modal 形态应有 scrim")
	}
}

// ---- 真实开窗/关窗（headless 后端，验证宿主多窗口链路）----

func TestOpenFilePickerWindowRendersAndCloses(t *testing.T) {
	dir := t.TempDir()
	pick := filepath.Join(dir, "a.png")
	os.WriteFile(pick, []byte("x"), 0644)

	handle := app.Use(nil) // 内置 headless
	st := NewAppleFilePickerState(dir, FileOptions{})
	var got []string
	a, err := OpenFilePickerWindow(handle, st, app.WindowConfig{
		Title: "打开", Width: 800, Height: 520,
	}, FilePickerWindowOptions{
		OnPick: func(paths []string) { got = paths },
	})
	if err != nil {
		t.Fatalf("OpenFilePickerWindow: %v", err)
	}
	if a == nil {
		t.Fatal("应返回新窗口 App")
	}
	if len(handle.Host().Windows()) != 1 {
		t.Fatalf("开窗后应有 1 个窗口, got %d", len(handle.Host().Windows()))
	}
	defer handle.Close()

	// 找到 confirm 并点选一行后确认 → 回调拿到路径 + 窗口被关闭。
	root := a.Instance().Root()
	if root == nil {
		t.Fatal("窗口 App 应已渲染场景树")
	}
	// 在 App 的场景树上找 confirm（App.Root 返回 *Node）
	confirm := findByGxRole(root, "fp-confirm")
	if confirm == nil {
		t.Fatal("应有 fp-confirm")
	}
	// 选中目标行
	rows := collectByGxRole(root, "fp-row")
	var target *scene.Node
	for _, r := range rows {
		if containsStr(scene.TextBackend{}.Paint(r), "a.png") {
			target = r
			break
		}
	}
	if target == nil {
		t.Fatal("未找到 a.png 行")
	}
	fireHandler(t, target, "onClick")
	fireHandler(t, confirm, "onClick")

	if len(got) != 1 || got[0] != pick {
		t.Errorf("onPick 回传 = %v, want [%s]", got, pick)
	}
	if len(handle.Host().Windows()) != 0 {
		t.Errorf("确认后应关闭窗口, got %d 个窗口", len(handle.Host().Windows()))
	}
}

func TestOpenFilePickerWindowNilHandle(t *testing.T) {
	if _, err := OpenFilePickerWindow(nil, nil, app.WindowConfig{}, FilePickerWindowOptions{}); err == nil {
		t.Error("nil handle 应返回错误")
	}
}

func TestOpenModalWindowClosesOnOpenChangeFalse(t *testing.T) {
	handle := app.Use(nil)
	st := NewModalState(true)
	a, err := OpenModalWindow(handle, st, app.WindowConfig{Width: 300, Height: 200}, ModalProps{Title:Signal.New("确认"),Content:func() any { return modalBody() },Width:Signal.New(""),Scrim:Signal.New(""),})
	if err != nil {
		t.Fatalf("OpenModalWindow: %v", err)
	}
	defer handle.Close()
	if len(handle.Host().Windows()) != 1 {
		t.Fatalf("开窗后应有 1 个窗口, got %d", len(handle.Host().Windows()))
	}
	// 触发 Modal 关闭按钮 → onOpenChange(false) → 关窗。
	closeBtn := findByGxRole(a.Instance().Root(), "modal-close")
	if closeBtn == nil {
		t.Fatal("应有 modal-close")
	}
	fireHandler(t, closeBtn, "onClick")
	if len(handle.Host().Windows()) != 0 {
		t.Errorf("关闭按钮应关窗, got %d", len(handle.Host().Windows()))
	}
}
