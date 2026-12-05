package compiler

import (
	"strings"
	"testing"
)

// TestDownloadRefLowercaseRestored 验证 GX 侧小写书写的 getDownload/start/pause/
// resume/cancel/state/loaded 等命令式调用，经 transformExternal 全部还原为
// 首字母大写的 Go 方法。与 canvas/video 的还原机制同构，编译器无需特殊处理。
func TestDownloadRefLowercaseRestored(t *testing.T) {
	res, err := Compile(`downloadref_lower.gx`, `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"

func onMount(el *scene.Element) {
	d := el.getDownload()
	d.start()
	d.pause()
	d.resume()
	d.cancel()
	s := d.state()
	l := d.loaded()
	tl := d.total()
	p := d.percent()
	sp := d.speed()
	done := d.isDone()
	run := d.isRunning()
	_ = s
	_ = l
	_ = tl
	_ = p
	_ = sp
	_ = done
	_ = run
}

func view() any {
	return <downloader ref={onMount} src="https://x/a.zip" threads={8} />
}
`)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	goSrc := res.GoSource
	for _, want := range []string{
		"el.GetDownload()",
		"d.Start()", "d.Pause()", "d.Resume()", "d.Cancel()",
		"d.State()", "d.Loaded()", "d.Total()", "d.Percent()", "d.Speed()",
		"d.IsDone()", "d.IsRunning()",
	} {
		if !strings.Contains(goSrc, want) {
			t.Errorf("产物缺少 %q\n--- go source ---\n%s", want, goSrc)
		}
	}
	if !strings.Contains(goSrc, `"downloader"`) {
		t.Errorf("产物应含 downloader 节点 Kind\n--- go source ---\n%s", goSrc)
	}
}
