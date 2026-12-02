package probe

import "testing"

func pairCaps(left, right string, shot, readback bool) (Capabilities, Capabilities) {
	mk := func(name string) Capabilities {
		return Capabilities{
			Backend: name, Tree: true, Layout: true, Screenshot: shot,
			PixelReadback: readback, Readback: readback,
		}
	}
	return mk(left), mk(right)
}

func TestCompareConformance_AllLevels(t *testing.T) {
	cl, cr := pairCaps("gpu", "gpui", false, false)
	left := &Snapshot{Tree: []*TreeNode{{ID: "1", Name: "root", Kind: "div", Rect: &Rect{W: 100, H: 50}}}}
	right := &Snapshot{Tree: []*TreeNode{{ID: "1", Name: "root", Kind: "div", Rect: &Rect{W: 100, H: 50}}}}
	asserts := []Assertion{{Kind: "exists", Node: "root"}}
	rep := CompareConformance("scene", left, right, cl, cr, asserts, ConformanceConfig{})

	byLevel := map[ConformanceLevel]ConformanceLevelResult{}
	for _, l := range rep.Levels {
		byLevel[l.Level] = l
	}
	if got := byLevel[LevelBehavior].Status; got != ConfPASS {
		t.Errorf("L1 behavior = %s want PASS", got)
	}
	if got := byLevel[LevelLayout].Status; got != ConfPASS {
		t.Errorf("L2 layout = %s want PASS (%s)", got, byLevel[LevelLayout].Detail)
	}
	if got := byLevel[LevelVisual].Status; got != ConfUNSUPPORTED {
		t.Errorf("L3 visual = %s want UNSUPPORTED (GPUI 无回读)", got)
	}
	if got := byLevel[LevelPerformance].Status; got != ConfPASS {
		t.Errorf("L4 perf = %s want PASS (统计完成)", got)
	}
	// Unsupported 绝不能被聚合为 PASS。
	if rep.Status != ConfUNSUPPORTED {
		t.Errorf("总体 = %s want UNSUPPORTED（有 L3 不支持）", rep.Status)
	}
	if len(rep.Unsupported) == 0 {
		t.Error("应列出不支持能力清单")
	}
}

func TestCompareConformance_LayoutMismatch(t *testing.T) {
	cl, cr := pairCaps("gpu", "gpui", false, false)
	left := &Snapshot{Tree: []*TreeNode{{ID: "1", Name: "root", Kind: "div", Rect: &Rect{W: 100, H: 50}}}}
	right := &Snapshot{Tree: []*TreeNode{{ID: "1", Name: "root", Kind: "div", Rect: &Rect{W: 140, H: 50}}}}
	rep := CompareConformance("scene", left, right, cl, cr, nil, ConformanceConfig{RectTol: 1})
	found := false
	for _, l := range rep.Levels {
		if l.Level == LevelLayout {
			found = true
			if l.Status != ConfFAIL {
				t.Errorf("L2 layout = %s want FAIL (rect 差 40px)", l.Status)
			}
		}
	}
	if !found {
		t.Error("缺少 L2 结果")
	}
	if rep.Status != ConfFAIL {
		t.Errorf("总体 = %s want FAIL", rep.Status)
	}
}

func TestCompareConformance_VisualSupported(t *testing.T) {
	cl, cr := pairCaps("gpu", "skia", true, true)
	left := &Snapshot{Tree: []*TreeNode{{ID: "1", Name: "root"}}, PNGSha256: "aaa"}
	right := &Snapshot{Tree: []*TreeNode{{ID: "1", Name: "root"}}, PNGSha256: "aaa"}
	rep := CompareConformance("scene", left, right, cl, cr, nil, ConformanceConfig{NoBehavior: true})
	for _, l := range rep.Levels {
		if l.Level == LevelVisual && l.Status != ConfPASS {
			t.Errorf("L3 visual = %s want PASS (两端支持回读且 sha 一致)", l.Status)
		}
		if l.Level == LevelBehavior && l.Status != ConfSKIP {
			t.Errorf("L1 behavior = %s want SKIP (无断言不记 Pass)", l.Status)
		}
	}
}

func TestAggregateStatusNeverPassesUnsupported(t *testing.T) {
	got := AggregateStatus([]ConformanceLevelResult{
		{Level: LevelBehavior, Status: ConfPASS},
		{Level: LevelVisual, Status: ConfUNSUPPORTED},
	})
	if got == ConfPASS {
		t.Error("含 UNSUPPORTED 的总体状态不得为 PASS")
	}
}

func TestCompareConformance_NilSnapshot(t *testing.T) {
	cl, cr := pairCaps("gpu", "gpui", false, false)
	rep := CompareConformance("scene", nil, nil, cl, cr, nil, ConformanceConfig{})
	if rep.Status != ConfFAIL {
		t.Errorf("nil 快照总体 = %s want FAIL", rep.Status)
	}
}

func TestCompareInputPath(t *testing.T) {
	native := Capabilities{Backend: "gpu-native", InputPath: "native-translation"}
	synth := Capabilities{Backend: "gpu", InputPath: "synthetic-tree"}

	// 两端都 native → PASS，可宣称完整链路。
	v := CompareInputPath(native, native)
	if v.Status != ConfPASS || !v.CanClaimFullChain {
		t.Fatalf("两端 native 应 PASS 且可宣称完整链路: %+v", v)
	}

	// 任一端 synthetic → UNSUPPORTED，不得冒充。
	v = CompareInputPath(native, synth)
	if v.Status != ConfUNSUPPORTED || v.CanClaimFullChain {
		t.Fatalf("含 synthetic-tree 不得宣称完整链路: %+v", v)
	}
	v = CompareInputPath(synth, synth)
	if v.Status != ConfUNSUPPORTED || v.CanClaimFullChain {
		t.Fatalf("两端 synthetic 应 UNSUPPORTED: %+v", v)
	}

	// 空声明（后端未声明 InputPath）→ 也不可宣称。
	v = CompareInputPath(Capabilities{Backend: "x"}, Capabilities{Backend: "y"})
	if v.Status != ConfUNSUPPORTED || v.CanClaimFullChain {
		t.Fatalf("未声明 InputPath 不可宣称完整链路: %+v", v)
	}
}
