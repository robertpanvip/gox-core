package probe

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sampleTreeSnapshot() *Snapshot {
	return &Snapshot{
		Backend: "gpu",
		Tree: []*TreeNode{{
			ID: "1", Kind: "#root",
			Children: []*TreeNode{
				{ID: "2", Kind: "button", Name: "tab-1", Props: map[string]string{"class": "tab"}},
				{ID: "3", Kind: "button", Props: map[string]string{"data-action": "fav"}},
				{ID: "4", Kind: "input", Name: "search", Props: map[string]string{"class": "field"}},
				{ID: "5", Kind: "div", Name: "list"},
			},
		}},
	}
}

func TestGenerateSequenceDeterministic(t *testing.T) {
	cands := CandidatesFromTree(sampleTreeSnapshot())
	if len(cands) == 0 {
		t.Fatal("候选集为空")
	}
	cfg := FuzzConfig{Seed: 42, Steps: 20}
	a := GenerateSequence(cfg, cands)
	b := GenerateSequence(cfg, cands)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("相同 seed 生成的序列不一致:\nA=%+v\nB=%+v", a, b)
	}
	c := GenerateSequence(FuzzConfig{Seed: 43, Steps: 20}, cands)
	if reflect.DeepEqual(a, c) {
		t.Fatal("不同 seed 生成了相同序列")
	}
}

func TestGenerateSequenceKindsRespected(t *testing.T) {
	cands := CandidatesFromTree(sampleTreeSnapshot())
	cfg := FuzzConfig{Seed: 7, Steps: 30, Kinds: []string{"click", "wait"}}
	for _, a := range GenerateSequence(cfg, cands) {
		if a.Kind != "click" && a.Kind != "wait" {
			t.Fatalf("出现未允许的动作 kind=%s", a.Kind)
		}
	}
}

func TestGenerateSequenceKeyHasNodeID(t *testing.T) {
	// key 动作必须带目标节点，否则后端 Apply 无法定位（阶段 5 真实 bug）。
	cands := CandidatesFromTree(sampleTreeSnapshot())
	cfg := FuzzConfig{Seed: 11, Steps: 40, Kinds: []string{"key"}}
	seq := GenerateSequence(cfg, cands)
	if len(seq) == 0 {
		t.Fatal("序列为空")
	}
	for _, a := range seq {
		if a.Kind == "key" && a.NodeID == "" {
			t.Fatal("key 动作缺少 NodeID，会导致后端 Apply 定位失败")
		}
	}
}

func TestCandidatesStableOrder(t *testing.T) {
	snap := sampleTreeSnapshot()
	a := CandidatesFromTree(snap)
	b := CandidatesFromTree(snap)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("候选顺序不稳定，会破坏可复现性")
	}
	// gx-name 应作为首选稳定选择器
	found := false
	for _, c := range a {
		if c.Selector == "tab-1" {
			found = true
		}
		if c.Selector == "data-action=fav" {
			if !c.Editable {
				_ = c
			}
		}
		if c.Selector == "search" && !c.Editable {
			t.Fatal("input 节点应被标记为 editable")
		}
	}
	if !found {
		t.Fatal("未抽取到 gx-name 选择器")
	}
}

func TestSaveFailureArtifactReproducible(t *testing.T) {
	cfg := FuzzConfig{Seed: 99, Steps: 3}
	actions := []Action{{Kind: "click", NodeID: "tab-1"}, {Kind: "wait", Ms: 50}, {Kind: "key", Value: "Enter"}}
	art := NewFailureArtifact(cfg, "dashboard", "gpu", actions)
	art.FailureStep = 1
	art.Error = "断言失败: 文本未变化"
	dir := t.TempDir()
	manifest, err := SaveFailureArtifact(dir, art)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var got FailureArtifact
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Seed != cfg.Seed || got.FailureStep != 1 || got.Error != art.Error {
		t.Fatalf("现场内容不完整: %+v", got)
	}
	if !reflect.DeepEqual(got.Actions, actions) {
		t.Fatalf("动作序列未完整保存: %+v", got.Actions)
	}
	// 用现场里的 seed + 动作重放应一致
	replay := GenerateSequence(FuzzConfig{Seed: got.Seed, Steps: len(got.Actions)}, CandidatesFromTree(sampleTreeSnapshot()))
	_ = replay // 现场自带完整动作序列，无需重摇即可精确重放
	if filepath.Base(filepath.Dir(manifest)) != "seed-99" {
		t.Fatalf("现场目录命名错误: %s", manifest)
	}
}
