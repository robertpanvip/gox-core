// embedded_ambiguity_test.go —— P1-B 回归：嵌入字段提升的歧义必须按 Go 语义处理。
//
// 评审 P1-B：旧 memberBindingInTables 用 for range 遍历嵌入字段表（map 迭代序随机），
// 首个递归命中即返回。当结构体嵌入两个都含同名成员的类型时，Go 要求判为歧义，
// 旧实现却随机选一个 → 类型推断、IDE 跳转、重命名都可能指向错误成员且不稳定。
//
// 整改后：同层多候选记录到 Resolver.ambiguities、MemberBinding 返回 nil（不随机选），
// 直接字段优先、浅层优先，处理顺序排序消除 map 序依赖。
package compiler

import "testing"

func TestEmbeddedFieldAmbiguity(t *testing.T) {
	t.Run("同层双嵌入同名_判歧义且不随机绑定", func(t *testing.T) {
		src := `package main
type A struct { X string }
type B struct { X string }
type S struct { A; B }
func main() { var s S; _ = s.X }
`
		fe := ParseContext(src)
		cands := fe.Resolver.AmbiguousMember("S", "X")
		if len(cands) != 2 {
			t.Fatalf("期望 2 个歧义候选，得到 %d", len(cands))
		}
		// 歧义时选择器字段不得被随机绑定。
		walk(fe.Root, func(n *Node) bool {
			if n.Kind == NSelector {
				if v, ok := n.View.(*SelectorView); ok && v.Field != nil && v.Field.Name == "X" {
					if v.Field.Bind != nil {
						t.Fatalf("歧义成员 s.X 不应被绑定到 %q", v.Field.Bind.Name)
					}
				}
			}
			return true
		})
	})

	t.Run("直接字段优先于提升", func(t *testing.T) {
		src := `package main
type A struct { X string }
type B struct { X string }
type S struct { A; B; X string }
func main() { var s S; _ = s.X }
`
		r := ParseContext(src).Resolver
		if got := r.AmbiguousMember("S", "X"); got != nil {
			t.Fatalf("直接声明 X 应消解歧义，得到 %d 个候选", len(got))
		}
	})

	t.Run("单层嵌入正常提升", func(t *testing.T) {
		src := `package main
type A struct { X string }
type S struct { A }
func main() { var s S; _ = s.X }
`
		r := ParseContext(src).Resolver
		if got := r.AmbiguousMember("S", "X"); got != nil {
			t.Fatalf("单层嵌入无歧义，得到 %d 个候选", len(got))
		}
	})

	t.Run("浅层优先于深层", func(t *testing.T) {
		// S 直接嵌入 A（A 有 X），A 又嵌入 C（C 也有 X）：浅层 A.X 胜出，无歧义。
		src := `package main
type C struct { X string }
type A struct { C; X string }
type S struct { A }
func main() { var s S; _ = s.X }
`
		r := ParseContext(src).Resolver
		if got := r.AmbiguousMember("S", "X"); got != nil {
			t.Fatalf("浅层 A.X 应胜出，得到 %d 个候选", len(got))
		}
	})

	t.Run("消除map迭代序依赖_100次稳定", func(t *testing.T) {
		src := `package main
type A struct { X string }
type B struct { X string }
type S struct { A; B }
func main() { var s S; _ = s.X }
`
		for i := 0; i < 100; i++ {
			cands := ParseContext(src).Resolver.AmbiguousMember("S", "X")
			if len(cands) != 2 {
				t.Fatalf("第 %d 次解析候选数=%d，期望恒为 2", i, len(cands))
			}
		}
	})
}
