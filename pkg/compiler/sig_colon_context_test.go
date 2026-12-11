package compiler

import (
	"strings"
	"testing"
)

// TestSigColonContextReadWrite 守护「标识符后跟冒号」时 sig 裸读/裸写的透明性。
//
// 背景：复合字段键 `{name: ...}` 的键位置标识符不补 ()（它解析到 sig 绑定时
// 也必须排除，否则生成 `name(): ...` 非法代码）。但同样后跟冒号的还有三种
// 表达式读取，必须补 () 才能让 sig 像普通变量一样被读写：
//   - map 字面量键：map[int]int{n: 2} → n()
//   - switch case 值：case n: → case n():
//   - slice 区间下界：s[a:b] → s[a():b()]
//
// 这三处曾漏补，生成代码把 Signal[T] 当 T 用（编译失败），而用户又不能手写
// n()（checkNoExplicitSigCall 拦截）——彻底卡死。本测试确保编译器补全。
func TestSigColonContextReadWrite(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string // 生成代码必须包含
		not  []string // 生成代码必须不含
	}{
		{
			name: "map字面量键补读",
			src:  "package main\nsig n = 1\nfunc f() { m := map[int]int{n: 2}; _ = m }\n",
			want: []string{"map[int]int{n(): 2}"},
			not:  []string{"map[int]int{n:"},
		},
		{
			name: "case值补读",
			src:  "package main\nsig n = 1\nfunc f() { switch 1 { case n: println(1) } }\n",
			want: []string{"case n():"},
			not:  []string{"case n:"},
		},
		{
			name: "slice区间两端补读",
			src:  "package main\nsig a = 1\nsig b = 2\nfunc f() { s := []int{1,2,3}; _ = s[a:b] }\n",
			want: []string{"s[a():b()]"},
		},
		{
			name: "sig字段链作map下标补读",
			src:  "package main\ntype S struct { sig v int }\nfunc f(s S, m map[int]int) { _ = m[s.v] }\n",
			want: []string{"m[s.v()]"},
		},
		{
			name: "对象字面量字段键不误补",
			src:  "package main\nsig v = 1\nfunc f() any { return {v: 2} }\n",
			want: []string{"{v: 2}"},
			not:  []string{"{v():"},
		},
		{
			name: "struct字面量字段键与sig同名不误补",
			src:  "package main\ntype P struct { x int }\nsig x = 9\nfunc f() P { return P{x: 1} }\n",
			want: []string{"p_P{x: 1}"},
			not:  []string{"p_P{x():"},
		},
		{
			name: "struct字面量键与值都是sig同名",
			src:  "package main\ntype P struct { x int }\nsig x = 9\nfunc f() P { return P{x: x} }\n",
			want: []string{"p_P{x: x()}"},
		},
		{
			name: "结构体sig字段初始化不误补键",
			src:  "package main\ntype P struct { sig x int }\nsig x = 9\nfunc f() P { return P{x: 1} }\n",
			want: []string{"p_P{x: Signal.New(1)}"},
			not:  []string{"p_P{x():"},
		},
		// 以下为「普通函数」里的 sig 读写守护：这些场景本已正确，纳入测试防止回归。
		{
			name: "普通函数实参裸读",
			src:  "package main\nimport \"fmt\"\nsig n = 1\nfunc f() { fmt.Println(n) }\n",
			want: []string{"fmt.Println(n())"},
		},
		{
			name: "普通函数返回值裸读",
			src:  "package main\nsig n = 1\nfunc f() int { return n }\n",
			want: []string{"return n()"},
		},
		{
			name: "struct普通字段初始化用sig变量",
			src:  "package main\ntype P struct { x int }\nsig n = 1\nfunc f() P { return P{x: n} }\n",
			want: []string{"p_P{x: n()}"},
		},
		{
			name: "sig字段普通函数读写",
			src:  "package main\ntype S struct { sig x int }\nfunc show(v int) {}\nfunc f(s S) { show(s.x); s.x = 5 }\n",
			want: []string{"show(s.x())", "s.x( 5 )"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Compile(tc.name+".gx", tc.src)
			if err != nil {
				t.Fatalf("编译失败: %v", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(res.GoSource, w) {
					t.Errorf("生成代码应含 %q，实际:\n%s", w, res.GoSource)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(res.GoSource, n) {
					t.Errorf("生成代码不应含 %q，实际:\n%s", n, res.GoSource)
				}
			}
		})
	}
}
