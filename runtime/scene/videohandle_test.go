package scene

import (
	"strings"
	"testing"

	gxvideo "github.com/robertpanvip/gox-core/runtime/video"
)

// videoTemplate 构造一棵含 video 节点的模板。
func videoTemplate(src string) Template {
	return Template{Ops: []Op{
		{Code: OpElem, Arg: "video"},
		{Code: OpAttr, Key: gxvideo.PropSrc, Arg: src},
		{Code: OpAttr, Key: gxvideo.PropAutoplay, Arg: "true"},
		{Code: OpClose},
	}}
}

func videoNode(root *Node) *Node {
	if root == nil {
		return nil
	}
	if strings.EqualFold(root.Kind, gxvideo.Kind) {
		return root
	}
	for _, c := range root.Children {
		if n := videoNode(c); n != nil {
			return n
		}
	}
	return nil
}

// TestGetVideoHandle 验证 el.getVideo() 只在 video 节点返回句柄，且缓存复用。
func TestGetVideoHandle(t *testing.T) {
	inst := Render(videoTemplate("x.mp4"))
	root := inst.Root()

	vn := videoNode(root)
	if vn == nil {
		t.Fatal("未找到 video 节点")
	}
	el := newElement(vn.ID, inst.changes, vn, inst)
	if el == nil {
		t.Fatal("newElement 失败")
	}
	v1 := el.GetVideo()
	if v1 == nil {
		t.Fatal("video 节点应返回句柄")
	}
	v2 := el.GetVideo()
	if v1 != v2 {
		t.Fatal("同一节点多次 GetVideo 应返回同一缓存句柄")
	}

	// 非 video 节点返回 nil。
	div := &Node{Kind: "div", ID: 99}
	el2 := newElement(div.ID, inst.changes, div, inst)
	if got := el2.GetVideo(); got != nil {
		t.Fatalf("非 video 节点应返回 nil, got %v", got)
	}
	// 已销毁句柄返回 nil。
	el.dead = true
	if got := el.GetVideo(); got != nil {
		t.Fatalf("销毁句柄应返回 nil, got %v", got)
	}
}

// TestVideoHandleWriteProps 验证命令式控制写回 Props + ChangeSetAttr + dirty。
func TestVideoHandleWriteProps(t *testing.T) {
	inst := Render(videoTemplate("x.mp4"))
	dirtyCalls := 0
	inst.changes.setDirtyHook(func() { dirtyCalls++ })

	vn := videoNode(inst.Root())
	el := newElement(vn.ID, inst.changes, vn, inst)
	v := el.GetVideo()

	v.Pause()
	if got, _ := vn.Props[gxvideo.PropPlaying].(string); got != "false" {
		t.Fatalf("Pause 应写 playing=false, got %v", vn.Props[gxvideo.PropPlaying])
	}
	v.Play()
	if got, _ := vn.Props[gxvideo.PropPlaying].(string); got != "true" {
		t.Fatalf("Play 应写 playing=true, got %v", vn.Props[gxvideo.PropPlaying])
	}
	v.Seek(12.5)
	if got, _ := vn.Props[gxvideo.PropSeekTo].(string); got != "12.5" {
		t.Fatalf("Seek 应写 seek-to=12.5, got %v", vn.Props[gxvideo.PropSeekTo])
	}
	v.Seek(-3)
	if got, _ := vn.Props[gxvideo.PropSeekTo].(string); got != "0" {
		t.Fatalf("Seek 负值应钳到 0, got %v", vn.Props[gxvideo.PropSeekTo])
	}
	v.SetMuted(true)
	if got, _ := vn.Props[gxvideo.PropMuted].(string); got != "true" {
		t.Fatalf("SetMuted 应写 muted=true, got %v", vn.Props[gxvideo.PropMuted])
	}
	v.SetLoop(false)
	if got, _ := vn.Props[gxvideo.PropLoop].(string); got != "false" {
		t.Fatalf("SetLoop 应写 loop=false, got %v", vn.Props[gxvideo.PropLoop])
	}
	v.SetPlaybackRate(2)
	if got, _ := vn.Props["playback-rate"].(string); got != "2" {
		t.Fatalf("SetPlaybackRate 应写 playback-rate=2, got %v", vn.Props["playback-rate"])
	}
	v.SetVolume(1.5)
	if got, _ := vn.Props["volume"].(string); got != "1" {
		t.Fatalf("SetVolume 应钳到 1, got %v", vn.Props["volume"])
	}

	// 写操作应逐个请求重绘。
	if dirtyCalls < 8 {
		t.Fatalf("每次写回应请求重绘, dirtyCalls=%d", dirtyCalls)
	}

	// Stop 应递增 playback-id。
	before := vn.Props[gxvideo.PropPlaybackID]
	v.Stop()
	if got, _ := vn.Props[gxvideo.PropPlaybackID].(int); got != 1 || before != nil {
		t.Fatalf("Stop 应把 playback-id 从 %v 递增到 1, got %v", before, vn.Props[gxvideo.PropPlaybackID])
	}
}

// TestVideoHandleStateFallback 验证无后端能力时从 Props 降级还原状态。
func TestVideoHandleStateFallback(t *testing.T) {
	inst := Render(videoTemplate("x.mp4"))
	vn := videoNode(inst.Root())
	el := newElement(vn.ID, inst.changes, vn, inst)
	v := el.GetVideo()

	// 有 playing=false → Paused=true；autoplay=true 仅作为缺省来源。
	v.Pause()
	if !v.Paused() {
		t.Fatal("playing=false 时 Paused 应为 true")
	}
	v.Play()
	if v.Paused() {
		t.Fatal("playing=true 时 Paused 应为 false")
	}
	v.SetMuted(true)
	if !v.Muted() {
		t.Fatal("muted=true 时 Muted 应为 true")
	}
	v.SetLoop(false)
	if v.Loop() {
		t.Fatal("loop=false 时 Loop 应为 false")
	}
	v.SetPlaybackRate(0.5)
	if r := v.PlaybackRate(); r < 0.49 || r > 0.51 {
		t.Fatalf("PlaybackRate 应约 0.5, got %v", r)
	}
	// 实时值降级为零。
	if v.CurrentTime() != 0 || v.Duration() != 0 || v.Ended() {
		t.Fatalf("无后端时实时值应为零: t=%v d=%v ended=%v", v.CurrentTime(), v.Duration(), v.Ended())
	}
}

// TestVideoHandleStateCap 验证注入后端能力后读实时状态。
func TestVideoHandleStateCap(t *testing.T) {
	inst := Render(videoTemplate("x.mp4"))
	vn := videoNode(inst.Root())
	el := newElement(vn.ID, inst.changes, vn, inst)
	v := el.GetVideo()

	want := VideoState{
		CurrentTime: 7.5, Duration: 20, Volume: 0.8, PlaybackRate: 1,
		Paused: false, Ended: false, Muted: true, Loop: true,
	}
	inst.SetVideoStateCap(func(id NodeID) (VideoState, bool) {
		if id == vn.ID {
			return want, true
		}
		return VideoState{}, false
	})

	if got := v.State(); got != want {
		t.Fatalf("State 应返回后端注入值: got %+v want %+v", got, want)
	}
	if v.CurrentTime() != 7.5 || v.Duration() != 20 {
		t.Fatalf("CurrentTime/Duration 应读后端值: %v/%v", v.CurrentTime(), v.Duration())
	}
	// ok=false 时回退 Props。
	inst.SetVideoStateCap(func(NodeID) (VideoState, bool) { return VideoState{}, false })
	if v.Duration() != 0 {
		t.Fatalf("后端放弃时应回退 Props（实时值为 0）, got %v", v.Duration())
	}
}
