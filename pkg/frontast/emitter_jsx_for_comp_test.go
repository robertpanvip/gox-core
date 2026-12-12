package frontast

import (
	"strings"
	"testing"
)

// TestEmitterJSXForItemIntoCompProps 验证 For item 传进组件 props 时的"两量模型"：
// 只看 props 字段是不是 sig（量①，查 AST 组件契约）与传入值是不是 item 信号（量②）。
//   - item 进普通字段：求值成死字符串 → 逃逸，回退 ForGetterOf 值快照；
//   - item 进 sig 字段：信号传信号、透传保鲜 → 不逃逸，保持 ForGetterOfSignal。
//
// 对齐 compiler.nodeHasItemInCompProps。
func TestEmitterJSXForItemIntoCompProps(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantFor string // 期望的 For 工厂（逃逸维度）
		banFor  string
	}{
		{"普通字段→逃逸", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
type CardProps struct { name string }
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users} key={(u) => u.id}>{(u User) => <li><Card name={u.name}/></li>}</For></ul>
}
`, "scene.ForGetterOf[", "scene.ForGetterOfSignal"},
		{"sig字段→保鲜", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
type CardProps struct { sig name string }
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users} key={(u) => u.id}>{(u User) => <li><Card name={u.name}/></li>}</For></ul>
}
`, "scene.ForGetterOfSignal", "scene.ForGetterOf["},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			if !strings.Contains(got, c.wantFor) {
				t.Errorf("应含 %q，got:\n%s", c.wantFor, got)
			}
			if strings.Contains(got, c.banFor) {
				t.Errorf("不应含 %q，got:\n%s", c.banFor, got)
			}
		})
	}
}

// TestEmitterJSXForPubType 验证 For 元素类型的 pub 降级：源码大写类型 User 降级到
// Go 后是 p_User（结构体声明已降级），For 的泛型参数/函数签名也必须同步降级，
// 否则产物里 type p_User 与 []User 并存、Go 编译不过。对齐 compiler 下游 caseMap pass。
// 用无 key 场景隔离 pub 这一维（避开 typed key / 表达式二次改写的独立遗留）。
func TestEmitterJSXForPubType(t *testing.T) {
	cases := []struct{ name, src string }{
		{"显式注解类型", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users}>{(u User) => <li>{u.name}</li>}</For></ul>
}
`},
		{"推断元素类型", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users}>{(u) => <li>{u.name}</li>}</For></ul>
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			if !strings.Contains(got, "p_User") {
				t.Errorf("类型应降级为 p_User，got:\n%s", got)
			}
			if strings.Contains(got, "[]User") || strings.Contains(got, "[User]") {
				t.Errorf("不应残留未降级的大写类型 User，got:\n%s", got)
			}
			assertGoParity(t, c.src)
		})
	}
}

// TestEmitterJSXForTypedKey 验证 <For key> 的零装箱快路径（对齐 compiler.inferForKeyType）：
//   - key body 是「参数(.字段)*」selector 链时，沿 resolver.fieldTable 推断具体 K；
//     elemType 与 K 都 comparable → ForGetterOfSignalTyped[T,K]（K 写死，不进 any 盒子）。
//   - 单标识符 key（u=>u）、多级 selector 链（u.inner.code）同样走快路径。
//   - 元素类型含不可比较字段（[]string）时保守回退通用 ForGetterOfSignal，绝不误切。
//   - 叠加组件 sig 字段场景，同时锁定「成型表达式被二次 tokenize 多补 ()」的修复。
//
// 四个场景全部 token 级对拍 compiler。
func TestEmitterJSXForTypedKey(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"selector推断int+组件sig字段", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
type CardProps struct { sig name string }
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users} key={(u)=>u.id}>{(u User) => <li><Card name={u.name}/></li>}</For></ul>
}
`},
		{"单标识符key快路径", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int }
func main() {
	sig users = []User{{1}}
	_ = <ul><For each={users} key={(u)=>u}>{(u User) => <li>{u.id}</li>}</For></ul>
}
`},
		{"多级selector链", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Inner struct { code string }
type User struct { inner Inner }
func main() {
	sig users = []User{}
	_ = <ul><For each={users} key={(u)=>u.inner.code}>{(u User) => <li>{u.inner.code}</li>}</For></ul>
}
`},
		{"不可比较元素保守回退", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { tags []string }
func main() {
	sig users = []User{}
	_ = <ul><For each={users} key={(u)=>u.tags}>{(u User) => <li>x</li>}</For></ul>
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}
