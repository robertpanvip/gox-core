package scene

import (
	"strings"
	"testing"

	gxaudio "github.com/robertpanvip/gox-core/runtime/audio"
)

func audioTemplate(src string) Template {
	return Template{Ops: []Op{
		{Code: OpElem, Arg: gxaudio.Kind},
		{Code: OpAttr, Key: gxaudio.PropSrc, Arg: src},
		{Code: OpAttr, Key: gxaudio.PropAutoplay, Arg: "true"},
		{Code: OpClose},
	}}
}

func audioNode(root *Node) *Node {
	if root == nil {
		return nil
	}
	if strings.EqualFold(root.Kind, gxaudio.Kind) {
		return root
	}
	for _, c := range root.Children {
		if n := audioNode(c); n != nil {
			return n
		}
	}
	return nil
}

func TestGetAudioHandle(t *testing.T) {
	inst := Render(audioTemplate("x.mp3"))
	an := audioNode(inst.Root())
	if an == nil {
		t.Fatal("未找到 audio 节点")
	}
	el := newElement(an.ID, inst.changes, an, inst)
	a1 := el.GetAudio()
	if a1 == nil {
		t.Fatal("audio 节点应返回句柄")
	}
	if a1 != el.GetAudio() {
		t.Fatal("同一节点多次 GetAudio 应返回同一缓存句柄")
	}
	inst2 := Render(Template{Ops: []Op{{Code: OpElem, Arg: "div"}, {Code: OpClose}}})
	el2 := newElement(inst2.Root().ID, inst2.changes, inst2.Root(), inst2)
	if el2.GetAudio() != nil {
		t.Fatal("非 audio 节点应返回 nil")
	}
}

func TestAudioHandleWriteProps(t *testing.T) {
	inst := Render(audioTemplate("x.mp3"))
	an := audioNode(inst.Root())
	el := newElement(an.ID, inst.changes, an, inst)
	a := el.GetAudio()

	a.Play()
	if got := an.Props[gxaudio.PropPlaying]; got != "true" {
		t.Fatalf("Play 应写 playing=true, got %v", got)
	}
	a.Pause()
	if got := an.Props[gxaudio.PropPlaying]; got != "false" {
		t.Fatalf("Pause 应写 playing=false, got %v", got)
	}
	a.Seek(12.5)
	if got := an.Props[gxaudio.PropSeekTo]; got != "12.5" {
		t.Fatalf("Seek 应写 seek-to=12.5, got %v", got)
	}
	a.SetVolume(0.8)
	if got := an.Props[gxaudio.PropVolume]; got != "0.8" {
		t.Fatalf("SetVolume 应写 volume=0.8, got %v", got)
	}
	a.SetLoop(true)
	if got := an.Props[gxaudio.PropLoop]; got != "true" {
		t.Fatalf("SetLoop 应写 loop=true, got %v", got)
	}
	a.SetMuted(true)
	if got := an.Props[gxaudio.PropMuted]; got != "true" {
		t.Fatalf("SetMuted 应写 muted=true, got %v", got)
	}
	a.SetPlaybackRate(2)
	if got := an.Props[gxaudio.PropRate]; got != "2" {
		t.Fatalf("SetPlaybackRate 应写 rate=2, got %v", got)
	}
	// Stop 递增 playback-id 并 seek 0。
	a.Stop()
	if got := an.Props[gxaudio.PropSeekTo]; got != "0" {
		t.Fatalf("Stop 应 seek-to=0, got %v", got)
	}
}

func TestAudioHandleStateFallback(t *testing.T) {
	inst := Render(audioTemplate("x.mp3"))
	an := audioNode(inst.Root())
	el := newElement(an.ID, inst.changes, an, inst)
	a := el.GetAudio()

	st := a.State()
	// 降级初始：模板 autoplay=true → Paused=false，实时值为零。
	if st.Paused || st.Duration != 0 || st.CurrentTime != 0 {
		t.Fatalf("降级初始应 playing/零值, got %+v", st)
	}
	// Props 还原意图。
	an.Props[gxaudio.PropPlaying] = "true"
	an.Props[gxaudio.PropVolume] = "0.6"
	an.Props[gxaudio.PropLoop] = "true"
	st = a.State()
	if st.Paused {
		t.Fatal("playing=true 应 Paused=false")
	}
	if st.Volume != 0.6 || !st.Loop {
		t.Fatalf("Props 还原错: %+v", st)
	}
}

func TestAudioHandleStateCap(t *testing.T) {
	inst := Render(audioTemplate("x.mp3"))
	an := audioNode(inst.Root())
	want := AudioState{
		CurrentTime: 5, Duration: 100, Volume: 0.5,
		PlaybackRate: 1.5, Paused: false, Ended: false, Muted: true, Loop: true,
	}
	inst.SetAudioStateCap(func(id NodeID) (AudioState, bool) {
		if id == an.ID {
			return want, true
		}
		return AudioState{}, false
	})
	el := newElement(an.ID, inst.changes, an, inst)
	a := el.GetAudio()
	if got := a.State(); got != want {
		t.Fatalf("能力注入后 State=%+v, want %+v", got, want)
	}
	if a.CurrentTime() != 5 || a.Duration() != 100 || a.Volume() != 0.5 || !a.Loop() || !a.Muted() {
		t.Fatalf("读方法不一致: %+v", a.State())
	}
}
