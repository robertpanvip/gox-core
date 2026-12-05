package scene

import (
	"strings"
	"testing"

	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
)

func downloaderTemplate(src string) Template {
	return Template{Ops: []Op{
		{Code: OpElem, Arg: gxdownload.Kind},
		{Code: OpAttr, Key: gxdownload.PropSrc, Arg: src},
		{Code: OpClose},
	}}
}

func downloaderNode(root *Node) *Node {
	if root == nil {
		return nil
	}
	if strings.EqualFold(root.Kind, gxdownload.Kind) {
		return root
	}
	for _, c := range root.Children {
		if n := downloaderNode(c); n != nil {
			return n
		}
	}
	return nil
}

func TestGetDownloadHandle(t *testing.T) {
	inst := Render(downloaderTemplate("https://x/a.zip"))
	dn := downloaderNode(inst.Root())
	if dn == nil {
		t.Fatal("未找到 downloader 节点")
	}
	el := newElement(dn.ID, inst.changes, dn, inst)
	d1 := el.GetDownload()
	if d1 == nil {
		t.Fatal("downloader 节点应返回句柄")
	}
	if d1 != el.GetDownload() {
		t.Fatal("同一节点多次 GetDownload 应返回同一缓存句柄")
	}

	// 非 downloader 节点返回 nil。
	inst2 := Render(Template{Ops: []Op{{Code: OpElem, Arg: "div"}, {Code: OpClose}}})
	el2 := newElement(inst2.Root().ID, inst2.changes, inst2.Root(), inst2)
	if el2.GetDownload() != nil {
		t.Fatal("非 downloader 节点应返回 nil")
	}
}

func TestDownloadHandleControlFallback(t *testing.T) {
	inst := Render(downloaderTemplate("https://x/a.zip"))
	dn := downloaderNode(inst.Root())
	el := newElement(dn.ID, inst.changes, dn, inst)
	d := el.GetDownload()

	// 无后端能力：控制降级写 Props 意图，不崩溃。
	if d.Start() {
		t.Fatal("无后端时 Start 应返回 false")
	}
	if got := dn.Props[gxdownload.PropAction]; got != gxdownload.ActionStart {
		t.Fatalf("应写降级意图 start, got %v", got)
	}
	d.Pause()
	if got := dn.Props[gxdownload.PropAction]; got != gxdownload.ActionPause {
		t.Fatalf("应写 pause, got %v", got)
	}
	d.Cancel()
	if got := dn.Props[gxdownload.PropAction]; got != gxdownload.ActionCancel {
		t.Fatalf("应写 cancel, got %v", got)
	}
}

func TestDownloadHandleStateFallback(t *testing.T) {
	inst := Render(downloaderTemplate("https://x/a.zip"))
	dn := downloaderNode(inst.Root())
	el := newElement(dn.ID, inst.changes, dn, inst)
	d := el.GetDownload()

	// 无后端：零值降级。
	st := d.State()
	if st.State != gxdownload.StateIdle || st.Loaded != 0 || st.Total != 0 {
		t.Fatalf("降级状态应为 idle/零值: %+v", st)
	}
	// Props 里有 state 时还原意图。
	if dn.Props == nil {
		dn.Props = map[string]any{}
	}
	dn.Props[gxdownload.PropState] = gxdownload.StatePaused
	if got := d.State().State; got != gxdownload.StatePaused {
		t.Fatalf("应从 Props 还原 paused, got %s", got)
	}
}

func TestDownloadHandleStateCap(t *testing.T) {
	inst := Render(downloaderTemplate("https://x/a.zip"))
	dn := downloaderNode(inst.Root())
	want := DownloadState{
		State: gxdownload.StateRunning, Loaded: 512, Total: 1024,
		Speed: 2048, Percent: 50, Threads: 8,
	}
	inst.SetDownloadStateCap(
		func(id NodeID) (DownloadState, bool) {
			if id == dn.ID {
				return want, true
			}
			return DownloadState{}, false
		},
		func(id NodeID, action string) bool { return id == dn.ID && action == gxdownload.ActionStart },
	)
	el := newElement(dn.ID, inst.changes, dn, inst)
	d := el.GetDownload()
	if got := d.State(); got != want {
		t.Fatalf("能力注入后 State=%+v, want %+v", got, want)
	}
	if d.Loaded() != 512 || d.Total() != 1024 || d.Percent() != 50 || d.Speed() != 2048 {
		t.Fatalf("读方法不一致: loaded=%d total=%d pct=%v speed=%v",
			d.Loaded(), d.Total(), d.Percent(), d.Speed())
	}
	if !d.Start() {
		t.Fatal("后端接受 Start 应返回 true")
	}
	if d.Pause() {
		t.Fatal("后端拒绝 pause 应返回 false")
	}
	if !d.IsRunning() {
		t.Fatal("IsRunning 应 true")
	}
}
