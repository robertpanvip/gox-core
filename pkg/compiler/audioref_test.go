package compiler

import (
	"strings"
	"testing"
)

// TestAudioRefLowercaseRestored 验证 GX 侧小写书写的 getAudio/play/pause/seek/
// volume/currentTime 等命令式调用，经 transformExternal 全部还原为首字母大写的
// Go 方法。与 video/download 的还原机制同构，编译器无需特殊处理。
func TestAudioRefLowercaseRestored(t *testing.T) {
	res, err := Compile(`audioref_lower.gx`, `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"

func onMount(el *scene.Element) {
	a := el.getAudio()
	a.play()
	a.pause()
	a.stop()
	a.seek(12.5)
	a.setLoop(true)
	a.setMuted(true)
	a.setVolume(0.8)
	a.setPlaybackRate(2.0)
	t := a.currentTime()
	d := a.duration()
	p := a.paused()
	e := a.ended()
	v := a.volume()
	m := a.muted()
	l := a.loop()
	r := a.playbackRate()
	st := a.state()
	_ = t
	_ = d
	_ = p
	_ = e
	_ = v
	_ = m
	_ = l
	_ = r
	_ = st
}

func view() any {
	return <audio ref={onMount} src="song.mp3" />
}
`)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	goSrc := res.GoSource
	for _, want := range []string{
		"el.GetAudio()",
		"a.Play()", "a.Pause()", "a.Stop()", "a.Seek(",
		"a.SetLoop(", "a.SetMuted(", "a.SetVolume(", "a.SetPlaybackRate(",
		"a.CurrentTime()", "a.Duration()", "a.Paused()", "a.Ended()",
		"a.Volume()", "a.Muted()", "a.Loop()", "a.PlaybackRate()", "a.State()",
	} {
		if !strings.Contains(goSrc, want) {
			t.Errorf("产物缺少 %q\n--- go source ---\n%s", want, goSrc)
		}
	}
	if !strings.Contains(goSrc, `"audio"`) {
		t.Errorf("产物应含 audio 节点 Kind\n--- go source ---\n%s", goSrc)
	}
}
