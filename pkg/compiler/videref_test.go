package compiler

import (
	"strings"
	"testing"
)

// TestVideoRefLowercaseRestored 验证 GX 侧小写书写的 getVideo/play/pause/seek/
// currentTime 等命令式调用，经 transformExternal 全部还原为首字母大写的 Go 方法。
// 与 canvas 的 GetContext 还原机制同构，编译器无需为 video 特殊处理。
func TestVideoRefLowercaseRestored(t *testing.T) {
	res, err := Compile(`videref_lower.gx`, `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"

func onMount(el *scene.Element) {
	v := el.getVideo()
	v.play()
	v.pause()
	v.seek(12.5)
	v.setMuted(true)
	v.setLoop(false)
	v.setPlaybackRate(2.0)
	v.setVolume(0.8)
	t := v.currentTime()
	d := v.duration()
	p := v.paused()
	e := v.ended()
	vol := v.volume()
	m := v.muted()
	lp := v.loop()
	r := v.playbackRate()
	st := v.state()
	v.stop()
	_ = t
	_ = d
	_ = p
	_ = e
	_ = vol
	_ = m
	_ = lp
	_ = r
	_ = st
}

func view() any {
	return <video ref={onMount} src="x.mp4" />
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	for _, want := range []string{
		"el.GetVideo()", "v.Play()", "v.Pause()", "v.Seek(12.5)",
		"v.SetMuted(true)", "v.SetLoop(false)", "v.SetPlaybackRate(2.0)",
		"v.SetVolume(0.8)", "v.CurrentTime()", "v.Duration()",
		"v.Paused()", "v.Ended()", "v.Volume()", "v.Muted()",
		"v.Loop()", "v.PlaybackRate()", "v.State()", "v.Stop()",
		"scene.OpRef",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("产物应包含 %q, got:\n%s", want, out)
		}
	}
	for _, bad := range []string{
		"el.getVideo(", "v.play(", "v.pause(", "v.seek(",
		"v.currentTime(", "v.duration(", "v.setState(",
	} {
		if strings.Contains(out, bad) {
			t.Errorf("小写方法名应被还原，却残留 %q, got:\n%s", bad, out)
		}
	}
}
