package app_test

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	appapi "github.com/robertpanvip/gox-core/runtime/app"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 注册表是全局状态：测试用唯一名字避免相互干扰，不清理也不影响其他用例。
func TestBackendRegistryOpenBackend(t *testing.T) {
	const name = "test-registry-headless"
	err := appapi.Register(name, func(cfg appapi.WindowConfig) (appapi.Window, error) {
		return &appapi.HeadlessWindow{Out: os.Stdout}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !appapi.Registered(name) {
		t.Fatalf("%s 应已注册", name)
	}
	found := false
	for _, n := range appapi.Backends() {
		if n == name {
			found = true
		}
	}
	if !found {
		t.Fatalf("Backends() 应包含 %s", name)
	}

	app, err := appapi.OpenBackend(appapi.WindowConfig{Backend: name, Title: "t", Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if app.Window() == nil {
		t.Fatal("OpenBackend 应持有后端实例")
	}
}

func TestBackendRegistryUnknownAndBadFactory(t *testing.T) {
	_, err := appapi.OpenBackend(appapi.WindowConfig{Backend: "definitely-not-registered-xyz"})
	if err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册后端应报错, got=%v", err)
	}
	if err := appapi.Register("", func(appapi.WindowConfig) (appapi.Window, error) { return nil, nil }); err == nil {
		t.Fatal("空名应报错")
	}
	if err := appapi.Register("nil-factory-test", nil); err == nil {
		t.Fatal("nil 工厂应报错")
	}

	// 工厂返回 nil：OpenBackend 应给出清晰错误。
	const nilName = "test-nil-result"
	_ = appapi.Register(nilName, func(appapi.WindowConfig) (appapi.Window, error) { return nil, nil })
	_, err = appapi.OpenBackend(appapi.WindowConfig{Backend: nilName})
	if err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("nil 后端应报错, got=%v", err)
	}

	// 工厂返回 error：应透传。
	const errName = "test-err-result"
	sentinel := errors.New("boom")
	_ = appapi.Register(errName, func(appapi.WindowConfig) (appapi.Window, error) { return nil, sentinel })
	_, err = appapi.OpenBackend(appapi.WindowConfig{Backend: errName})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应透传工厂错误, got=%v", err)
	}
}

func TestBackendRegistryHeadlessDefault(t *testing.T) {
	// headless / 空串都走内置后端，不查注册表。
	for _, name := range []string{"", "headless"} {
		app, err := appapi.OpenBackend(appapi.WindowConfig{Backend: name, Width: 50, Height: 50})
		if err != nil {
			t.Fatalf("backend=%q: %v", name, err)
		}
		if _, ok := app.Window().(*appapi.HeadlessWindow); !ok {
			t.Fatalf("backend=%q 应为 HeadlessWindow", name)
		}
		app.Close()
	}
}

func TestHeadlessBackendUseRender(t *testing.T) {
	// 内置无头后端走统一 Use → Render 入口，输出可按 Writer 捕获。
	var buf bytes.Buffer
	handle := appapi.Use(appapi.WithHeadlessOutput(&buf))
	app, err := handle.Render(func() any {
		return scene.Render(scene.Template{Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "div"},
			{Code: scene.OpChildText, Arg: "hello"},
			{Code: scene.OpClose},
		}})
	}, appapi.WindowConfig{Width: 100, Height: 40})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	defer handle.Close()

	if _, ok := app.Window().(*appapi.HeadlessWindow); !ok {
		t.Fatalf("应为 HeadlessWindow, got %T", app.Window())
	}
	if !strings.Contains(buf.String(), "hello") {
		t.Fatalf("无头后端绘制输出应含 hello, got %q", buf.String())
	}
	if got := appapi.HeadlessBackend().Name(); got != "headless" {
		t.Fatalf("HeadlessBackend.Name() = %q, want headless", got)
	}
}
