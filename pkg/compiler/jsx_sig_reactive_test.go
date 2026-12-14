// jsx_sig_reactive_test.go —— P1-A 回归：JSX sig Props 的响应式三档判定必须
// 依据 AST Binding，而非 Token 文本扫描。
//
// 评审反例：
//   - user.getTitle() 是普通方法调用，不是 sig getter，旧 transparentSigChain
//     仅凭 '.'+'()'+标识符个数就误判成透传 → 普通 string 无法满足 Signal[T] 参数。
//   - user.title + "!" 中 title 是 selector 字段，旧 exprHasSigRead 用
//     LookupFrom(ctxNode, "title") 查词法作用域，字段不在作用域 → 漏判 → 生成
//     Signal.New 而非 Computed，派生值不再随 sig 更新。
//
// 本测试固化正确行为：档1 透传 getter / 档2 Computed / 档3 New 的唯一依据是
// Node.Bind.IsSig()（selector 尾段走 FieldBinding(typeNameOf(base), field)）。
package compiler

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"
)

// sigPropGoSource 编译 fixture 并返回生成代码；失败即 fatal。
func sigPropGoSource(t *testing.T, src string) string {
	t.Helper()
	res, err := Compile("in.gx", src)
	if err != nil {
		t.Fatalf("Compile 失败: %v", err)
	}
	if res.InvalidGo {
		t.Fatalf("生成代码非法:\n%s", res.GoSource)
	}
	// 生成结果必须能被 go/parser 解析（档1 透传的类型正确性闸门）。
	if _, err := goparser.ParseFile(token.NewFileSet(), "gen.go", res.GoSource, 0); err != nil {
		t.Fatalf("生成代码 go/parser 解析失败: %v\n%s", err, res.GoSource)
	}
	return res.GoSource
}

// childCallLine 从生成代码里取出 `p_Child(p_ChildProps{title:...})` 那一行。
func childCallLine(t *testing.T, goSrc string) string {
	t.Helper()
	for _, line := range strings.Split(goSrc, "\n") {
		if strings.Contains(line, "p_Child(p_ChildProps{title:") {
			return line
		}
	}
	t.Fatalf("未找到组件调用生成行:\n%s", goSrc)
	return ""
}

func TestJsxSigPropByAstBinding(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // 期望 title 值的生成子串
	}{
		{
			name: "普通字段调用非sig_不误判透传",
			// 评审问题一：user.getTitle() 是普通方法，不能透传给 sig prop。
			src: `package main
type User struct { title string }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { u := User{}; <Child title={u.title} /> }`,
			want: "Signal.New(u . title)",
		},
		{
			name: "单个sig字段_透传getter",
			src: `package main
type User struct { sig title string }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { u := User{}; <Child title={u.title} /> }`,
			want: "title:u . title,",
		},
		{
			name: "sig字段加普通变量_Computed",
			// 评审问题二：混合表达式必须 Computed。
			src: `package main
type User struct { sig title string }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { u := User{}; suffix := "!"; <Child title={u.title + suffix} /> }`,
			want: "Signal.Computed(func() string {return u . title + suffix})",
		},
		{
			name: "两个sig字段_Computed",
			src: `package main
type User struct { sig first string; sig last string }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { u := User{}; <Child title={u.first + u.last} /> }`,
			want: "Signal.Computed(func() string {return u . first + u . last})",
		},
		{
			name: "普通字段与sig同名_New",
			// 关键：字段名同为 title，但 Ordinary.title 不是 sig → 不能误判。
			src: `package main
type Ordinary struct { title string }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { o := Ordinary{}; suffix := "!"; <Child title={o.title + suffix} /> }`,
			want: "Signal.New(o . title + suffix)",
		},
		{
			name: "嵌套selector的sig字段_Computed",
			src: `package main
type Profile struct { sig title string }
type User struct { profile Profile }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { u := User{}; suffix := "!"; <Child title={u.profile.title + suffix} /> }`,
			want: "Signal.Computed(func() string {return u . profile . title + suffix})",
		},
		{
			name: "裸sig变量_透传getter",
			src: `package main
sig title = ""
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { <Child title={title} /> }`,
			want: "title:title,",
		},
		{
			name: "裸sig变量调用形态_透传getter",
			src: `package main
sig title = ""
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { <Child title={title()} /> }`,
			want: "title:title,",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			goSrc := sigPropGoSource(t, tc.src)
			line := childCallLine(t, goSrc)
			if !strings.Contains(line, tc.want) {
				t.Fatalf("生成不符合预期。want 子串: %q\n实际: %s", tc.want, line)
			}
		})
	}
}

// TestJsxSigPropNoTextHeuristic 固化：判定不再依赖被删除的文本启发式函数。
// 这是结构性断言——这些函数若被重新引入生产路径，属于回归。
func TestJsxSigPropNoTextHeuristic(t *testing.T) {
	// 通过行为间接锁定：含 '.'+'()' 的普通方法链不触发透传。
	src := `package main
type User struct { title string }
func (u User) getTitle() string { return u.title }
type ChildProps struct { sig title string }
func Child(p ChildProps) {}
func main() { u := User{}; <Child title={u.getTitle()} /> }`
	goSrc := sigPropGoSource(t, src)
	line := childCallLine(t, goSrc)
	if strings.Contains(line, "Computed") || strings.Contains(line, "title:u . getTitle,") {
		t.Fatalf("普通方法调用 u.getTitle() 不应触发透传或 Computed（无 sig 读）: %s", line)
	}
	if !strings.Contains(line, "Signal.New(") || !strings.Contains(line, "getTitle") {
		t.Fatalf("普通方法调用应生成 Signal.New(...getTitle...): %s", line)
	}
}
