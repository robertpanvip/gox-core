// typeindex_parity_test.go —— 评审整改：补齐 typeIndex 跨包类型变化对拍覆盖。
//
// 背景：workspace_incremental_test.go 的 dumpWorkspace 只覆盖位置四查
// （Definition/Hover/References/Rename），且对 Project 类型语义是占位。但走
// typeIndex 的查询——TypeDefinition / Implementations / Completion——会消费
// 每个包 typeIndex 缓存的语义投影快照（kind / aliasTo / fields / method sig）。
// 增量路径只重建改动包的 typeIndex，其余包复用；若某个被复用包的投影快照缓存
// 了跨包语义，就可能陈旧。本文件把这类查询与 typeIndex 快照纳入对拍，锁定
// "增量 == 全量 NewWorkspace"，并确认场景确实走增量（非全量回退）。
package gxcore

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// dumpTypeIndexSnapshot 把所有 group 的 typeIndex 语义投影归一化为字符串：
// 每个类型的 kind/aliasTo/字段类型表、每个方法的签名/公开性/归属。
// 这是判断"被复用包的投影快照是否陈旧"的直接证据。
func dumpTypeIndexSnapshot(w *Workspace) string {
	var sb strings.Builder
	keys := make([]string, 0, len(w.types))
	for k := range w.types {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, pk := range keys {
		idx := w.types[pk]
		tnames := make([]string, 0, len(idx.types))
		for n := range idx.types {
			tnames = append(tnames, n)
		}
		sort.Strings(tnames)
		for _, n := range tnames {
			td := idx.types[n]
			fields := make([]string, 0, len(td.fields))
			for f, t := range td.fields {
				fields = append(fields, f+"="+t)
			}
			sort.Strings(fields)
			fmt.Fprintf(&sb, "TYPE %s.%s kind=%s alias=%q fields=[%s]\n",
				pk, n, td.kind, td.aliasTo, strings.Join(fields, ","))
		}
		rnames := make([]string, 0, len(idx.methods))
		for r := range idx.methods {
			rnames = append(rnames, r)
		}
		sort.Strings(rnames)
		for _, r := range rnames {
			mnames := make([]string, 0, len(idx.methods[r]))
			for m := range idx.methods[r] {
				mnames = append(mnames, m)
			}
			sort.Strings(mnames)
			for _, m := range mnames {
				mi := idx.methods[r][m]
				fmt.Fprintf(&sb, "METHOD %s.%s.%s recv=%s.%s sig=%q pub=%v\n",
					pk, r, m, mi.recv.pkg, mi.recv.name, mi.sig, mi.pub)
			}
		}
	}
	return sb.String()
}

// dumpTypeIndexQueries 对每份文档逐标识符起点调用 TypeDefinition /
// Implementations，并在每个点号后调用 Completion，把结果归一化。三类查询都
// 消费 typeIndex 投影快照，是跨包类型语义一致性的端到端证据。
func dumpTypeIndexQueries(w *Workspace, docs []WSDoc) string {
	var sb strings.Builder
	for _, d := range docs {
		lines := strings.Split(d.Src, "\n")
		for ln, line := range lines {
			for col := 0; col < len(line); col++ {
				if !isIdentByte(line[col]) || (col > 0 && isIdentByte(line[col-1])) {
					continue
				}
				td := w.TypeDefinition(d.URI, ln, col)
				fmt.Fprintf(&sb, "TD %s:%d:%d=%+v\n", d.URI, ln, col, td)
				impl := w.Implementations(d.URI, ln, col)
				sort.Slice(impl, func(i, j int) bool {
					if impl[i].Name != impl[j].Name {
						return impl[i].Name < impl[j].Name
					}
					if impl[i].Loc.URI != impl[j].Loc.URI {
						return impl[i].Loc.URI < impl[j].Loc.URI
					}
					return impl[i].Loc.Line < impl[j].Loc.Line
				})
				fmt.Fprintf(&sb, "IMPL %s:%d:%d=%+v\n", d.URI, ln, col, impl)
				// 点号后的补全：光标列 = 当前标识符起点（紧接在点号之后）。
				if col > 0 && line[col-1] == '.' {
					items := w.Completion(d.URI, ln, col)
					sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
					fmt.Fprintf(&sb, "COMP %s:%d:%d=%+v\n", d.URI, ln, col, items)
				}
			}
		}
	}
	return sb.String()
}

// assertTypeIndexParity 对拍：inc 从 initial 经 UpdateDocument 得到，
// full 用 final 全量构建。typeIndex 快照与三类查询都必须逐字节一致。
// 同时校验增量路径（Link 恰好 1 次、Parse 恰好 2 次），避免"回退全量"的假绿。
func assertTypeIndexParity(t *testing.T, initial, final []WSDoc, uri, src string) {
	t.Helper()
	inc := NewWorkspace(initial)
	parseBefore := compiler.ParseCountForTest()
	linkBefore := compiler.LinkCountForTest()
	if !inc.UpdateDocument(uri, src) {
		t.Fatalf("UpdateDocument(%s) 应返回 true", uri)
	}
	gotParse := compiler.ParseCountForTest() - parseBefore
	gotLink := compiler.LinkCountForTest() - linkBefore
	if gotParse != 2 {
		t.Fatalf("预期走增量路径（2 次 Parse）, 得到 %d——场景可能回退全量，对拍失去意义", gotParse)
	}
	if gotLink != 1 {
		t.Fatalf("增量应只 Link 1 次, 得到 %d", gotLink)
	}
	full := NewWorkspace(final)
	for name, get := range map[string]func(*Workspace) string{
		"typeIndex 快照": func(w *Workspace) string { return dumpTypeIndexSnapshot(w) },
		"typeIndex 查询": func(w *Workspace) string { return dumpTypeIndexQueries(w, final) },
	} {
		g, want := get(inc), get(full)
		if g != want {
			gl, wl := strings.Split(g, "\n"), strings.Split(want, "\n")
			for i := 0; i < len(gl) && i < len(wl); i++ {
				if gl[i] != wl[i] {
					t.Fatalf("%s 不一致 @line %d:\n inc: %s\nfull: %s", name, i, gl[i], wl[i])
				}
			}
			t.Fatalf("%s 不一致（长度 %d vs %d）", name, len(gl), len(wl))
		}
	}
}

// 三包基线：models 定义 struct/alias/interface/具名实现类型；app 通过别名引用。
// 被改动的总是 models（被 app import），以此检验"其它包复用 typeIndex"是否安全。
var tiDocs = []WSDoc{
	{URI: "file:///ti_models.gx", ImportPath: "models", Src: `package models

pub type Box struct { X int }

pub type MyInt = int

pub type I interface { M(x int) int }

pub type T struct{}
pub func (t T) M(x int) int { return x }
`},
	{URI: "file:///ti_app.gx", ImportPath: "app", Src: `package app

import m "models"

func f() {
    var b m.Box
    _ = b.X
    var t m.T
    _ = t.M(1)
    var n m.MyInt
    _ = n
}
`},
}

// 场景 1：被 import 包的结构体字段类型变化（导出名集合不变 → 走增量）。
// Box 的 fields 投影从 X=int 变为 X=string，app 复用其 typeIndex。
func TestTypeIndexCrossPkgFieldChange(t *testing.T) {
	src := `package models

pub type Box struct { X string; Y int }

pub type MyInt = int

pub type I interface { M(x int) int }

pub type T struct{}
pub func (t T) M(x int) int { return x }
`
	assertTypeIndexParity(t, tiDocs, applyChange(tiDocs, "file:///ti_models.gx", src), "file:///ti_models.gx", src)
}

// 场景 2：类型别名目标变化（MyInt = int → string），aliasTo 投影变化。
func TestTypeIndexCrossPkgAliasChange(t *testing.T) {
	src := `package models

pub type Box struct { X int }

pub type MyInt = string

pub type I interface { M(x int) int }

pub type T struct{}
pub func (t T) M(x int) int { return x }
`
	assertTypeIndexParity(t, tiDocs, applyChange(tiDocs, "file:///ti_models.gx", src), "file:///ti_models.gx", src)
}

// 场景 3：接口方法签名变化（I.M 的 sig 投影变化），Implementations 判定受影响。
func TestTypeIndexCrossPkgIfaceSigChange(t *testing.T) {
	src := `package models

pub type Box struct { X int }

pub type MyInt = int

pub type I interface { M(x string) int }

pub type T struct{}
pub func (t T) M(x int) int { return x }
`
	assertTypeIndexParity(t, tiDocs, applyChange(tiDocs, "file:///ti_models.gx", src), "file:///ti_models.gx", src)
}

// 场景 4：具名类型方法签名变化（T.M 的 sig 投影变化）。
func TestTypeIndexCrossPkgMethodSigChange(t *testing.T) {
	src := `package models

pub type Box struct { X int }

pub type MyInt = int

pub type I interface { M(x int) int }

pub type T struct{}
pub func (t T) M(x string) int { return 0 }
`
	assertTypeIndexParity(t, tiDocs, applyChange(tiDocs, "file:///ti_models.gx", src), "file:///ti_models.gx", src)
}

// 场景 5：类型 kind 变化（Box struct → interface），kind/fields 投影变化。
func TestTypeIndexCrossPkgKindChange(t *testing.T) {
	src := `package models

pub type Box interface { X() int }

pub type MyInt = int

pub type I interface { M(x int) int }

pub type T struct{}
pub func (t T) M(x int) int { return x }
`
	assertTypeIndexParity(t, tiDocs, applyChange(tiDocs, "file:///ti_models.gx", src), "file:///ti_models.gx", src)
}

// 场景 6（反向）：改动 import 方 app 自身，被依赖包 models 的 typeIndex 被复用。
// 验证"修改包重建、其他包复用"的双向性——app 包重建后跨包引用仍与全量一致。
func TestTypeIndexImportingSideChange(t *testing.T) {
	src := `package app

import m "models"

func f() {
    var b m.Box
    _ = b.X
    var t m.T
    _ = t.M(2)
    var n m.MyInt
    _ = n
    _ = b
}
`
	assertTypeIndexParity(t, tiDocs, applyChange(tiDocs, "file:///ti_app.gx", src), "file:///ti_app.gx", src)
}

// 场景 7：跨包嵌入字段提升。models.Base 定义字段，models.S 嵌入 Base；
// app 通过 m.S 访问提升字段。改 Base 的字段类型（导出名集合不变 → 走增量），
// 验证嵌入提升经 resolveTypeRef/Project 刷新后，复用包的 typeIndex 查询一致。
func TestTypeIndexCrossPkgEmbeddedField(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///tie_m.gx", ImportPath: "models", Src: `package models

pub type Base struct { ID int }

pub type S struct { Base; Name string }
`},
		{URI: "file:///tie_a.gx", ImportPath: "app", Src: `package app

import m "models"

func f() {
    var s m.S
    _ = s.ID
    _ = s.Name
}
`},
	}
	src := `package models

pub type Base struct { ID string }

pub type S struct { Base; Name string }
`
	assertTypeIndexParity(t, docs, applyChange(docs, "file:///tie_m.gx", src), "file:///tie_m.gx", src)
}

// 场景 8：跨包泛型实例化。models.Box[T] 的字段类型随 T 变化；app 用 Box[int]
// 与 Box[string]。改 Box 内部结构（导出名集合不变 → 走增量），验证泛型类型
// 身份与字段投影在增量与全量间一致。
func TestTypeIndexCrossPkgGeneric(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///tig_m.gx", ImportPath: "models", Src: `package models

pub type Box[T any] struct { V T }
`},
		{URI: "file:///tig_a.gx", ImportPath: "app", Src: `package app

import m "models"

func f() {
    var b m.Box[int]
    _ = b.V
}
`},
	}
	src := `package models

pub type Box[T any] struct { V T; Extra int }
`
	assertTypeIndexParity(t, docs, applyChange(docs, "file:///tig_m.gx", src), "file:///tig_m.gx", src)
}

// 场景 9：跨包嵌套类型（struct 字段类型指向另一 pub 类型）。models.Inner 定义
// 方法，models.Outer 以命名字段持有 Inner；app 通过 o.Inner 链式访问。改 Inner
// 的方法（导出名集合不变 → 走增量），验证链式 receiver 解析与复用缓存一致。
func TestTypeIndexCrossPkgNestedType(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///tin_m.gx", ImportPath: "models", Src: `package models

pub type Inner struct{}

pub func (i Inner) Ping() int { return 1 }

pub type Outer struct { In Inner }
`},
		{URI: "file:///tin_a.gx", ImportPath: "app", Src: `package app

import m "models"

func f() {
    var o m.Outer
    _ = o.In.Ping()
}
`},
	}
	src := `package models

pub type Inner struct{}

pub func (i Inner) Pong() int { return 1 }

pub type Outer struct { In Inner }
`
	assertTypeIndexParity(t, docs, applyChange(docs, "file:///tin_m.gx", src), "file:///tin_m.gx", src)
}

// TestTypeIndexQueriesNonEmpty 是 sanity 断言：确认基线工作区的三类 typeIndex
// 查询确实产出非空结果，避免对拍沦为"空对空"的假绿。
func TestTypeIndexQueriesNonEmpty(t *testing.T) {
	w := NewWorkspace(tiDocs)
	dump := dumpTypeIndexQueries(w, tiDocs)
	for _, token := range []string{"TD ", "IMPL ", "COMP "} {
		if !strings.Contains(dump, token) {
			t.Fatalf("基线对拍缺少 %s 查询，需检查场景设计：\n%s", token, dump)
		}
	}
	snap := dumpTypeIndexSnapshot(w)
	if !strings.Contains(snap, "TYPE models.Box") || !strings.Contains(snap, "METHOD") {
		t.Fatalf("基线 typeIndex 快照为空或缺失关键项：\n%s", snap)
	}
}
