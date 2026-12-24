package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 本文件用同步 effect 接线（signal.Effect 异步，写后不保证当场刷新）。
var _ = syncEffect

func fieldControl() *scene.Instance {
	return Input(InputProps{Value: signal.New(""), Id: signal.New(""), Placeholder: signal.New(""), Width: signal.New("200"), Tone: signal.New(""), Icon: signal.New("")})
}

func TestFormStructure(t *testing.T) {
	form := Form(FormProps{Title:Signal.New("登录"),OnSubmit:BindSubmit(func() {}),Children:func() any { return nil },Width:Signal.New(""),Gap:Signal.New(""),SubmitLabel:Signal.New(""),})
	root := form.Root()
	node := findByGxRole(root, "form")
	if node == nil {
		t.Fatal("缺少 gx-role=form 容器")
	}
	if findByGxRole(root, "form-title") == nil {
		t.Error("缺少表单标题")
	}
	btn := findByGxRole(root, "form-submit")
	if btn == nil || btn.Handler("onClick") == nil {
		t.Error("缺少带 onClick 的提交按钮")
	} else {
		// 提交按钮内文字必须水平垂直居中（与标准 widgets.Button 一致）。
		// 缺这些属性时按钮整体虽居中，但"提交"文字会贴按钮左侧。
		for k, want := range map[string]string{
			"flex-direction": "row", "align-items": "center", "justify-content": "center",
		} {
			if got, _ := btn.Props[k].(string); got != want {
				t.Errorf("提交按钮 %s = %q，期望 %q（文字居中回归）", k, got, want)
			}
		}
	}
}

func TestFormNoSubmitButtonWithoutHandler(t *testing.T) {
	form := Form(FormProps{Children:func() any { return nil },Title:Signal.New(""),Width:Signal.New(""),Gap:Signal.New(""),SubmitLabel:Signal.New(""),})
	if findByGxRole(form.Root(), "form-submit") != nil {
		t.Error("未传 onSubmit 时不应渲染提交按钮")
	}
}

func TestFormErrorsSummary(t *testing.T) {
	errs := signal.New(map[string]string{"email": "格式错误", "name": "必填"})
	form := Form(FormProps{Errors:func() any { return errs() },Children:func() any { return nil },Title:Signal.New(""),Width:Signal.New(""),Gap:Signal.New(""),SubmitLabel:Signal.New(""),})
	form.BindReactive(signal.Effect)
	root := form.Root()
	sum := findByGxRole(root, "form-errors")
	if sum == nil {
		t.Fatal("错误摘要未渲染")
	}
	text := scene.TextBackend{}.Paint(root)
	if !containsStr(text, "email") || !containsStr(text, "格式错误") {
		t.Errorf("摘要应含字段错误: %q", text)
	}
	// 错误清空 → 同步 effect 驱动摘要文本变空
	errs(map[string]string{})
	got := scene.TextBackend{}.Paint(form.Root())
	if containsStr(got, "格式错误") {
		t.Errorf("错误清空后不应仍有错误文本: %q", got)
	}
}

func TestFormItem(t *testing.T) {
	err := signal.New("邮箱必填")
	item := FormItem(FormItemProps{Label:Signal.New("邮箱"),Name:Signal.New("email"),Required:true,Hint:Signal.New("我们不会公开"),Error:func() any { return err() },Children:func() any { return fieldControl() },Width:Signal.New(""),})
	item.BindReactive(signal.Effect)
	root := item.Root()
	if findByGxRole(root, "form-item") == nil {
		t.Fatal("缺少 form-item")
	}
	if findByGxRole(root, "form-label") == nil {
		t.Error("缺少 label")
	}
	if findByGxRole(root, "form-hint") == nil {
		t.Error("缺少 hint")
	}
	if findByGxRole(root, "form-field-error") == nil {
		t.Error("应显示字段错误")
	}
	if findKind(root, "input") == nil {
		t.Error("控件子树未挂载")
	}
	text := scene.TextBackend{}.Paint(root)
	if !containsStr(text, "*") {
		t.Error("required 应显示必填星号")
	}
	// 错误清空
	err("")
	got2 := scene.TextBackend{}.Paint(item.Root())
	if containsStr(got2, "邮箱必填") {
		t.Errorf("错误清空后不应仍有错误文本: %q", got2)
	}
}

func TestBindSubmit(t *testing.T) {
	called := false
	h := BindSubmit(func() { called = true })
	h(scene.EventContext{})
	if !called {
		t.Error("BindSubmit 回调未触发")
	}
}
