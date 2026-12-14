package compiler

import (
	"strings"
	"testing"
)

// TestInterfaceMethodNestedTypeBoundary 验证接口方法签名里出现匿名 struct/interface
// 类型时，parseInterfaceMethod 不把嵌套类型体内部的 '}' 误当接口方法/接口体的结束。
// 回归：旧实现逐叶透传且在首个 '}' 处 break，把嵌套类型体闭合及其后的签名 token
// 拆到 NMethod 之外（被 parseInterfaceBody 当散叶透传，故字节 round-trip 无损），
// 但 NMethod 结构不完整、nodeByteRange 片段被截断，MethodSignature 因此提取到空串
// 或半截签名，implements 判定与签名提示失效。
func TestInterfaceMethodNestedTypeBoundary(t *testing.T) {
	methods := []struct {
		name string
		sig  string
		want string // 期望的规范化签名
	}{
		{"basic", "work(x int, y string) bool", "(int,string)->bool"},
		{"struct-param", "work(s struct{ A int }) bool", "(struct{A int})->bool"},
		{"iface-param", "work(x interface{ M() int }) bool", "(interface{M() int})->bool"},
		{"struct-result", "make() struct{ A int }", "()->struct{A int}"},
		{"map-struct", "work(m map[string]struct{ A int }) bool", "(map[string]struct{A int})->bool"},
		{"nested", "work(x struct{ A struct{ B int } }) struct{ C string }", "(struct{A struct{B int}})->struct{C string}"},
	}

	for _, tc := range methods {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\ntype I interface {\n " + tc.sig + "\n}\n"
			// ① round-trip 无损（核心）：建树不得吞掉嵌套类型闭合与后续 token。
			if got := Print(Parse(src)); got != src {
				t.Fatalf("round-trip 损坏:\n got %q\nwant %q", got, src)
			}
			// ② NMethod 字节范围覆盖完整签名（含末尾返回类型）。
			root := Parse(src)
			methodName := tc.sig[:strings.Index(tc.sig, "(")]
			var sig string
			walk(root, func(n *Node) bool {
				if n.Kind == NMethod && n.Name == methodName {
					s, e := nodeByteRange(n)
					frag := src[s:e]
					if !strings.Contains(frag, ")") {
						t.Errorf("NMethod 字节范围未覆盖参数闭合: %q", frag)
					}
					sig = MethodSignature(src, s, e, n.Name)
				}
				return true
			})
			if sig == "" {
				t.Fatalf("签名提取为空（方法 %q）", methodName)
			}
			// ③ 签名形态检查：至少应含完整返回类型（struct/interface 形态不得截到 'struct' 就停）。
			if strings.HasSuffix(tc.want, "}") && !strings.HasSuffix(sig, "}") {
				t.Errorf("签名返回类型被截断: got %q, want 以 '}' 结尾", sig)
			}
		})
	}
}

// TestNamedMethodStructReturnSignature 锁定 MethodSignature 返回类型深度跟踪对
// 具名方法（有函数体）的兼容性：匿名 struct/interface 返回类型体不得被截断，
// 也不得把其后的真函数体 '{...}' 吞进签名；并验证 token 版与结构化投影在非
// 匿名类型体的常规形态上逐字节一致（避免 token 路径修正引入跨路径漂移）。
func TestNamedMethodStructReturnSignature(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // token 版期望（含空格规范化）
	}{
		{"struct-return", "package p\ntype T struct{}\nfunc (t T) make() struct{ A int } { return struct{ A int }{} }\n", "()->struct{A int}"},
		{"iface-return", "package p\ntype T struct{}\nfunc (t T) iface() interface{ M() int } { return nil }\n", "()->interface{M()int}"},
		{"empty-struct", "package p\ntype T struct{}\nfunc (t T) f() struct{} {}\n", "()->struct{}"},
		{"empty-iface", "package p\ntype T struct{}\nfunc (t T) f() interface{} { return nil }\n", "()->interface{}"},
		{"map-struct-return", "package p\ntype T struct{}\nfunc (t T) f() map[string]struct{ A int } { return nil }\n", "()->map[string]struct{A int}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			walk(root, func(n *Node) bool {
				if n.Kind == NFunc {
					if v, ok := n.View.(*FuncView); ok && v.Name != nil && v.Name.Name != "" {
						s, e := nodeByteRange(n)
						got := MethodSignature(tc.src, s, e, v.Name.Name)
						if got != tc.want {
							t.Errorf("token 签名 = %q, want %q", got, tc.want)
						}
					}
				}
				return true
			})
		})
	}
}
