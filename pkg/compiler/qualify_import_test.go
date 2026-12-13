// qualify_import_test.go —— P0-B 回归护栏：跨包同名组件契约互不串扰。
package compiler

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// snapshotWithComp 构造一个最小依赖包契约：一个组件 + 一个 props struct。
func snapshotWithComp(comp, propsType, field, fieldType string) *syntaxapi.ContractSnapshot {
	return &syntaxapi.ContractSnapshot{
		Comps:     map[string]string{comp: propsType},
		Structs:   map[string]*syntaxapi.ContractStruct{propsType: {Name: propsType, Fields: map[string]string{field: fieldType}, Order: []string{field}}},
		SigFields: map[string]map[string]string{},
		AllFields: map[string]map[string]string{propsType: {field: fieldType}},
		Defaults:  map[string]map[string]syntaxapi.ContractFieldDefault{},
	}
}

// TestQualifyImportedSnapshotQualifiedKeys key 必须是完整组件身份 alias.组件名，
// value/struct/字段表同步限定。
func TestQualifyImportedSnapshotQualifiedKeys(t *testing.T) {
	q := QualifyImportedSnapshot(snapshotWithComp("Card", "CardProps", "title", "string"), "widgets")
	if q == nil {
		t.Fatal("nil snapshot")
	}
	props, ok := q.Comps["widgets.Card"]
	if !ok {
		t.Fatalf("Comps key must be qualified identity %q, got keys: %v", "widgets.Card", compsKeysOf(q.Comps))
	}
	if props != "widgets.CardProps" {
		t.Fatalf("props type = %q, want widgets.CardProps", props)
	}
	if st := q.Structs["widgets.CardProps"]; st == nil || st.Fields["Title"] != "string" {
		t.Fatalf("struct not qualified/upperFirst: %+v", q.Structs)
	}
}

// compsKeysOf 收集 Comps 的 key 列表（测试诊断用）。
func compsKeysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// sameCardSrc 两个依赖包导出同名 Card，props 字段不同。
func sameCardSrc() string {
	return `package main

import (
	widgetsA "example.com/a/widgets"
	widgetsB "example.com/b/widgets"
)

func main() {
	<widgetsA.card title="A"/>
	<widgetsB.card name="B"/>
}
`
}

// mergedSameNameContracts 构造两个包的同名 Card 契约并按序合并。
func mergedSameNameContracts() *syntaxapi.ContractSnapshot {
	a := QualifyImportedSnapshot(snapshotWithComp("Card", "ACardProps", "title", "string"), "widgetsA")
	b := QualifyImportedSnapshot(snapshotWithComp("Card", "BCardProps", "name", "string"), "widgetsB")
	dst := &syntaxapi.ContractSnapshot{
		Comps:     map[string]string{},
		Structs:   map[string]*syntaxapi.ContractStruct{},
		SigFields: map[string]map[string]string{},
		AllFields: map[string]map[string]string{},
		Defaults:  map[string]map[string]syntaxapi.ContractFieldDefault{},
	}
	mergeSnapshotsForTest(dst, a)
	mergeSnapshotsForTest(dst, b)
	return dst
}

// TestSameNamedCrossPackageCompsIsolated 两个包同名 Card 各自命中对应 props 类型。
func TestSameNamedCrossPackageCompsIsolated(t *testing.T) {
	res, err := CompileWithProjectContracts("app.gx", sameCardSrc(), "example.com/app",
		map[string]syntaxapi.ImportInfo{
			"widgetsA": {Pkg: "widgetsA", Path: "example.com/a/widgets", Origin: syntaxapi.ImportGX},
			"widgetsB": {Pkg: "widgetsB", Path: "example.com/b/widgets", Origin: syntaxapi.ImportGX},
		}, mergedSameNameContracts())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if res.InvalidGo {
		t.Fatalf("generated invalid Go:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, "widgetsA.Card(widgetsA.ACardProps{") {
		t.Errorf("widgetsA.card did not hit ACardProps:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, "widgetsB.Card(widgetsB.BCardProps{") {
		t.Errorf("widgetsB.card did not hit BCardProps:\n%s", res.GoSource)
	}
}

// TestMergeContractSnapshotsOrderIndependent 交换合并顺序结果一致。
func TestMergeContractSnapshotsOrderIndependent(t *testing.T) {
	build := func(reverse bool) map[string]string {
		a := QualifyImportedSnapshot(snapshotWithComp("Card", "ACardProps", "title", "string"), "widgetsA")
		b := QualifyImportedSnapshot(snapshotWithComp("Card", "BCardProps", "name", "string"), "widgetsB")
		dst := &syntaxapi.ContractSnapshot{
			Comps:     map[string]string{},
			Structs:   map[string]*syntaxapi.ContractStruct{},
			SigFields: map[string]map[string]string{},
			AllFields: map[string]map[string]string{},
			Defaults:  map[string]map[string]syntaxapi.ContractFieldDefault{},
		}
		first, second := a, b
		if reverse {
			first, second = b, a
		}
		mergeSnapshotsForTest(dst, first)
		mergeSnapshotsForTest(dst, second)
		return dst.Comps
	}
	ab, ba := build(false), build(true)
	if len(ab["widgetsA.Card"]) == 0 || len(ba["widgetsA.Card"]) == 0 {
		t.Fatalf("qualified comp lost on merge: ab=%v ba=%v", ab, ba)
	}
	if ab["widgetsA.Card"] != ba["widgetsA.Card"] || ab["widgetsB.Card"] != ba["widgetsB.Card"] {
		t.Fatalf("merge order changed result: ab=%v ba=%v", ab, ba)
	}
	if ab["widgetsA.Card"] != "widgetsA.ACardProps" || ab["widgetsB.Card"] != "widgetsB.BCardProps" {
		t.Fatalf("wrong props mapping: %v", ab)
	}
}

// TestLocalCompShortNameContract 单包/本地组件仍按短名命中（回归不破坏）。
func TestLocalCompShortNameContract(t *testing.T) {
	src := `package main

type LocalProps struct {
	title string
}

func Card(p LocalProps) {
	<div>{p.title}</div>
}

func main() {
	<Card title="local"/>
}
`
	res, err := Compile("app.gx", src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if res.InvalidGo {
		t.Fatalf("invalid Go:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, "Card(p_LocalProps{") {
		t.Errorf("local comp did not hit short-name contract:\n%s", res.GoSource)
	}
}

// TestDefaultImportAliasQualification 默认 import（无别名，末段包名）同样正确限定。
func TestDefaultImportAliasQualification(t *testing.T) {
	q := QualifyImportedSnapshot(snapshotWithComp("Card", "CardProps", "title", "string"), "widgets")
	// alias 由调用方给出（默认 import 的 alias 即路径末段 widgets），键必须带该前缀。
	if _, ok := q.Comps["widgets.Card"]; !ok {
		t.Fatalf("default-alias qualification missing: %v", compsKeysOf(q.Comps))
	}
}

// mergeSnapshotsForTest 与 cmd/gox 的 mergeContractSnapshots 同语义：src 并入 dst（已有项优先）。
func mergeSnapshotsForTest(dst, src *syntaxapi.ContractSnapshot) {
	if src == nil {
		return
	}
	for k, v := range src.Comps {
		if _, ok := dst.Comps[k]; !ok {
			dst.Comps[k] = v
		}
	}
	for k, v := range src.Structs {
		if _, ok := dst.Structs[k]; !ok {
			dst.Structs[k] = v
		}
	}
	for k, v := range src.SigFields {
		if _, ok := dst.SigFields[k]; !ok {
			dst.SigFields[k] = v
		}
	}
	for k, v := range src.AllFields {
		if _, ok := dst.AllFields[k]; !ok {
			dst.AllFields[k] = v
		}
	}
	for k, v := range src.Defaults {
		if _, ok := dst.Defaults[k]; !ok {
			dst.Defaults[k] = v
		}
	}
}
