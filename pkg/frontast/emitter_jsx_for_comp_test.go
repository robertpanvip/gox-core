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
