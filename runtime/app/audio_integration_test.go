package app

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxaudio "github.com/robertpanvip/gox-core/runtime/audio"
)

// audioStaterWindow 包装 HeadlessWindow，实现 AudioStater 提供固定状态。
type audioStaterWindow struct {
	*HeadlessWindow
	state scene.AudioState
}

func (w *audioStaterWindow) AudioState(id scene.NodeID) (scene.AudioState, bool) {
	if id == scene.NoNode {
		return scene.AudioState{}, false
	}
	return w.state, true
}

func audioTemplateForApp(src string, onRef func(*scene.Element)) *scene.Instance {
	return scene.Render(scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: gxaudio.Kind},
		{Code: scene.OpAttr, Key: gxaudio.PropSrc, Arg: src},
		{Code: scene.OpRef, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}, func() any { return onRef })
}

// TestAppAudioStaterInjection 验证 App 从 win 的 AudioStater 能力注入到 scene，
// ref el.getAudio().currentTime()/duration()/... 读到后端实时值。
func TestAppAudioStaterInjection(t *testing.T) {
	want := scene.AudioState{
		CurrentTime: 12.5, Duration: 60, Volume: 0.7,
		PlaybackRate: 1.5, Paused: false, Muted: true, Loop: true,
	}
	win := &audioStaterWindow{
		HeadlessWindow: &HeadlessWindow{},
		state:          want,
	}
	a, err := OpenWith(WindowConfig{Title: "audio"}, win)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	var gotEl *scene.Element
	inst := audioTemplateForApp("song.mp3", func(el *scene.Element) { gotEl = el })
	if err := a.Render(func() any { return inst }); err != nil {
		t.Fatal(err)
	}
	if gotEl == nil {
		t.Fatal("ref 未捕获 Element")
	}
	d := gotEl.GetAudio()
	if d == nil {
		t.Fatal("GetAudio 应返回句柄")
	}
	if got := d.State(); got != want {
		t.Fatalf("ref 应读到后端注入的实时状态: got %+v want %+v", got, want)
	}
	if d.CurrentTime() != 12.5 || d.Duration() != 60 || d.Volume() != 0.7 || !d.Loop() || !d.Muted() {
		t.Fatalf("读方法不一致: %+v", d.State())
	}
}
