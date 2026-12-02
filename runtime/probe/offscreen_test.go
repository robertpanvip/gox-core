package probe

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRenderModeValidation(t *testing.T) {
	for _, m := range []RenderMode{RenderModeCPURaster, RenderModeGPUOffscreen, RenderModeNativeWindow, RenderModeDOMMirror} {
		if !ValidRenderMode(m) {
			t.Errorf("模式 %q 应合法", m)
		}
	}
	if ValidRenderMode("bogus") {
		t.Error("未知模式应非法")
	}
	if RenderModeCPURaster == RenderModeGPUOffscreen {
		t.Error("CPU 与 GPU 模式必须不同")
	}
	if RenderModeDOMMirror == RenderModeCPURaster || RenderModeDOMMirror == RenderModeGPUOffscreen {
		t.Error("DOM 镜像模式必须与光栅/GPU 模式不同（Web 不冒充像素后端）")
	}
}

func TestOffscreenConfigNormalize(t *testing.T) {
	c := OffscreenConfig{}.Normalize()
	if c.Width != 800 || c.Height != 600 {
		t.Fatalf("默认视口错误: %+v", c)
	}
	if c.Mode != RenderModeCPURaster {
		t.Fatalf("默认模式应为 CPU: %q", c.Mode)
	}
	if c.Determinism.DPR != 1 {
		t.Fatalf("默认 DPR 应为 1: %v", c.Determinism.DPR)
	}
}

func TestDeterminismFixedClock(t *testing.T) {
	d := DeterminismConfig{}
	if !d.FixedClock().IsZero() {
		t.Error("未设置固定时钟时应返回零值")
	}
	want := time.Unix(1700000000, 123456789)
	d2 := DeterminismConfig{FixedClockUnixNano: want.UnixNano()}
	got := d2.FixedClock()
	if !got.Equal(want) {
		t.Fatalf("固定时钟还原错误: got=%v want=%v", got, want)
	}
}

func TestAppRegistry(t *testing.T) {
	b := &AppBlueprint{Name: "demo-app", Title: "Demo", Kind: "gx", Width: 800, Height: 600,
		Build: func() any { return nil }}
	if err := RegisterApp(b); err != nil {
		t.Fatal(err)
	}
	got, ok := LookupApp("demo-app")
	if !ok || got.Title != "Demo" {
		t.Fatalf("查注册表失败: %+v ok=%v", got, ok)
	}
	// Apps 返回副本，改动不影响注册表
	list := Apps()
	found := false
	for _, x := range list {
		if x.Name == "demo-app" {
			found = true
			x.Title = "MUTATED"
		}
	}
	if !found {
		t.Fatal("Apps 未列出 demo-app")
	}
	again, _ := LookupApp("demo-app")
	if again.Title != "Demo" {
		t.Fatalf("Apps 副本被修改污染了注册表: %q", again.Title)
	}
	// 空名拒绝
	if err := RegisterApp(&AppBlueprint{}); err == nil {
		t.Error("空名应拒绝")
	}
}

func TestAppBlueprintUnsupportedJSON(t *testing.T) {
	b := &AppBlueprint{Name: "gox-term", Kind: "tui",
		UnsupportedReason: "bubbletea 终端 TUI，不产生场景树，无 GX 绘制链路可复用"}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Build 函数字段应被 json 忽略: %v", err)
	}
	var back AppBlueprint
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.UnsupportedReason == "" || back.Kind != "tui" {
		t.Fatalf("JSON 往返丢失字段: %s", raw)
	}
}

func TestSnapshotTraceJSON(t *testing.T) {
	s := Snapshot{
		Backend: "skia", Mode: RenderModeCPURaster,
		Trace: &RenderTrace{Backend: "skia", Mode: RenderModeCPURaster, Frames: []FrameTrace{
			{Index: 0, OpCount: 3, HitCount: 2, Ops: []DrawOpTrace{{Kind: "rect", X: 0, Y: 0, W: 100, H: 50, Color: "#fff"}}},
		}},
		Resources: &ResourceStats{FramesDrawn: 1, FontsCached: 4},
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Snapshot
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Trace == nil || len(back.Trace.Frames) != 1 || back.Resources.FontsCached != 4 {
		t.Fatalf("Trace/Resources JSON 往返错误: %s", raw)
	}
}

func TestCapabilitiesOffscreenFields(t *testing.T) {
	c := Capabilities{
		Backend: "skia", Headless: true, Offscreen: true, AppLoading: true, Readback: true,
		RenderModes: []RenderMode{RenderModeCPURaster},
		Unsupported: []string{"gpu-offscreen: 此后端未接入"},
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back Capabilities
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !back.Headless || !back.Offscreen || !back.AppLoading || len(back.RenderModes) != 1 {
		t.Fatalf("能力字段 JSON 往返错误: %s", raw)
	}
}
