package compiler

import (
	"strings"
	"testing"
)

// TestJSArrayMethodMapping 验证每个新增 JS 数组方法都能被编译器：
//  1. 还原为 list.List 上的 Go 方法名（.findIndex → .FindIndex）；
//  2. 触发按需切片提升（[]int → list.List[int]）；
//  3. 生成合法 Go（覆盖双返回值方法与换型回调）。
func TestJSArrayMethodMapping(t *testing.T) {
	cases := []struct {
		name string
		call string // GX 源码里的调用语句
		want string // 编译后应出现的方法名
	}{
		{"forEach", `xs.forEach(func(x int) {})`, `.Each(`},
		{"find", `v, ok := xs.find(func(x int) bool { return x > 0 }); _, _ = v, ok`, `.Find(`},
		{"findLast", `v, ok := xs.findLast(func(x int) bool { return x > 0 }); _, _ = v, ok`, `.FindLast(`},
		{"findIndex", `n := xs.findIndex(func(x int) bool { return x > 0 }); _ = n`, `.FindIndex(`},
		{"findLastIndex", `n := xs.findLastIndex(func(x int) bool { return x > 0 }); _ = n`, `.FindLastIndex(`},
		{"some", `b := xs.some(func(x int) bool { return x > 0 }); _ = b`, `.Some(`},
		{"every", `b := xs.every(func(x int) bool { return x > 0 }); _ = b`, `.Every(`},
		{"includes", `b := xs.includes(1); _ = b`, `.Includes(`},
		{"indexOf", `n := xs.indexOf(1); _ = n`, `.IndexOf(`},
		{"lastIndexOf", `n := xs.lastIndexOf(1); _ = n`, `.LastIndexOf(`},
		{"reduceRight", `r := xs.reduceRight(0, func(a, b int) int { return a - b }); _ = r`, `.ReduceRight(`},
		{"flatMap", `ys := xs.flatMap(func(x int) []int { return []int{x} }); _ = ys`, `.FlatMap(`},
		{"join", `s := xs.join("-"); _ = s`, `.Join(`},
		{"concat", `ys := xs.concat(xs); _ = ys`, `.Concat(`},
		{"slice", `ys := xs.slice(0, 2); _ = ys`, `.Slice(`},
		{"at", `v, ok := xs.at(0); _, _ = v, ok`, `.At(`},
		{"toSorted", `ys := xs.toSorted(func(a, b int) bool { return a < b }); _ = ys`, `.ToSorted(`},
		{"toReversed", `ys := xs.toReversed(); _ = ys`, `.ToReversed(`},
		{"with", `ys := xs.with(0, 9); _ = ys`, `.With(`},
		{"len", `n := xs.len(); _ = n`, `.Len(`},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "package main\n\npub func f() {\n\txs := []int{1, 2, 3}\n\t" + c.call + "\n}\n"
			res, err := CompileSource(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := res.Validate(); err != nil {
				t.Fatalf("生成非法 Go: %v\n---\n%s\n---", err, res.GoSource)
			}
			if !strings.Contains(res.GoSource, c.want) {
				t.Errorf("应含方法名 %q，实际输出:\n%s", c.want, res.GoSource)
			}
			if !strings.Contains(res.GoSource, "list.List[int]") {
				t.Errorf("应触发按需提升为 list.List[int]，实际输出:\n%s", res.GoSource)
			}
			if !strings.Contains(res.GoSource, "runtime/list") {
				t.Errorf("应引入 runtime/list import，实际输出:\n%s", res.GoSource)
			}
		})
	}
}

// TestChainMethodSetSync 守护 upperChainMethodSet 与 chainMethods 的同步关系：
// 防止将来有人把它改回手写硬编码、新增方法时漏登记导致接收者不套 list.Of。
func TestChainMethodSetSync(t *testing.T) {
	seen := map[string]bool{}
	for gx, upper := range chainMethods {
		seen[upper] = true
		if !upperChainMethodSet[upper] {
			t.Errorf("chainMethods[%q]=%q 不在 upperChainMethodSet 中", gx, upper)
		}
	}
	if !upperChainMethodSet["MapFilter"] {
		t.Error("MapFilter（编译器融合产物）应在 upperChainMethodSet 中")
	}
	if len(upperChainMethodSet) != len(seen)+1 {
		t.Errorf("upperChainMethodSet 多出未登记项: got=%v", keysOfChainSet(upperChainMethodSet))
	}
}

func keysOfChainSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestJSMethodNamesInStringsDoNotPromote 确保字符串/注释里的 ".find" / ".some"
// 不会被误判成链式调用而凭空引入 runtime/list 依赖。
func TestJSMethodNamesInStringsDoNotPromote(t *testing.T) {
	src := `package main
func f() {
	s := "xs.find(f) xs.some(f) xs.join()"
	// xs.reduceRight(0, f)
	_ = s
}
`
	res, err := CompileSource(src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.GoSource, "list.List[") || strings.Contains(res.GoSource, "runtime/list") {
		t.Errorf("字符串/注释里的方法名不应触发提升，实际输出:\n%s", res.GoSource)
	}
}
