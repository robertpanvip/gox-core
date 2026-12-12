package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：collections 按需 []T → list.List[T] 与 compiler.Compile 一致。
// 已知边界：多 import 注入空白（compiler 统一注入无空行，frontast 分次注入）。
var collectionsParityCases = []struct {
	name string
	src  string
}{
	{"no-chain", "package main\n\nfunc f(xs []int) { _ = xs }\n"},
	{"chain-len", "package main\n\nfunc f() { xs := []int{1,2,3}; n := xs.len(); _ = n }\n"},
	{"param-len", "package main\n\nfunc f(xs []int) { n := xs.len(); _ = n }\n"},
	{"includes", "package main\n\nfunc f() { xs := []int{1,2,3}; b := xs.includes(1); _ = b }\n"},
	{"join", "package main\n\nfunc f() { xs := []string{\"a\"}; s := xs.join(\"-\"); _ = s }\n"},
	{"two-recv", "package main\n\nfunc f() { a := []int{1}; b := []int{2}; _ = a.len() + b.len() }\n"},
	{"chain-expr", "package main\n\nfunc f() { n := []int{1,2}.len(); _ = n }\n"},
	{"map", "package main\n\nfunc f() { xs := []int{1,2,3}; ys := xs.map(func(x int) int { return x+1 }); _ = ys }\n"},
	{"filter", "package main\n\nfunc f() { xs := []int{1,2,3}; ys := xs.filter(func(x int) bool { return x>1 }); _ = ys }\n"},
	{"foreach", "package main\n\nfunc f() { xs := []int{1,2}; xs.forEach(func(x int) { println(x) }) }\n"},
	{"nested-type", "package main\n\nfunc f() { xs := [][]int{{1},{2}}; n := xs.len(); _ = n }\n"},
	{"coll-pub", "package main\n\npub func F() { xs := []int{1}; n := xs.len(); _ = n }\n"},
	{"no-collections", "package main\n// gx:nocollections\n\nfunc f() { xs := []int{1}; n := xs.len(); _ = n }\n"},
}

func TestCollectionsRoundTrip(t *testing.T) {
	for _, c := range collectionsParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestCollectionsLowerParity(t *testing.T) {
	for _, c := range collectionsParityCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}

func TestCollectionsPromotes(t *testing.T) {
	src := "package main\n\nfunc f() { xs := []int{1,2,3}; n := xs.len(); _ = n }\n"
	out := Print(Lower(Parse(src)))
	for _, want := range []string{"import \"github.com/robertpanvip/gox-core/runtime/list\"", "list.List[int]{1,2,3}", "xs.Len()"} {
		if !strings.Contains(out, want) {
			t.Errorf("期望含 %q，实际: %q", want, out)
		}
	}
	// 无链式调用时不提升。
	src2 := "package main\n\nfunc f(xs []int) { _ = xs }\n"
	out2 := Print(Lower(Parse(src2)))
	if strings.Contains(out2, "list.List") || strings.Contains(out2, "runtime/list") {
		t.Errorf("无链式调用不应提升: %q", out2)
	}
}
