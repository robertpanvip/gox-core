package compiler

import "testing"

// methodSigOfType 从 Project 语义表取某类型某方法的规范化签名（语义层实际采用值）。
func methodSigOfType(t *testing.T, src, typeName string) string {
	t.Helper()
	p := NewProject()
	p.AddFile("p", "a.gx", src)
	p.Link()
	sem := p.typeSemantics[TypeKey{Package: "p", Name: typeName}]
	if sem == nil {
		t.Fatalf("类型 %s 无语义对象", typeName)
	}
	m := sem.Methods["work"]
	if m == nil {
		t.Fatalf("类型 %s 无 work 方法语义", typeName)
	}
	return m.Sig
}

// TestNamedMethodSignatureParity 验证具名方法与接口方法对同一签名文本产出
// 完全一致的规范化签名（单一权威口径）。
//
// 回归：具名方法签名走结构化投影 MethodSignatureOfFuncView，在匿名类型、
// variadic、方向通道、数组、多返回值等形态下产出错误签名（最严重的是
// `work() (int,error)` → `()->((,int,,,error,))`），而接口方法走 token 权威版
// MethodSignature 完全正确。两条路径不一致时，implements 判定的轻量回退
// （go/types 权威层不可用时）会因签名不等而误判类型未实现接口。
func TestNamedMethodSignatureParity(t *testing.T) {
	cases := []struct {
		name string
		sig  string // 方法签名正文（含方法名 work，不含函数体）
		want string // 规范化签名（token 权威版口径）
	}{
		{"basic", "work(x int, y string) bool", "(int,string)->bool"},
		{"struct-param", "work(x struct{ A int }) bool", "(struct{A int})->bool"},
		{"struct-result", "work() struct{ A int }", "()->struct{A int}"},
		{"iface-param", "work(x interface{ M() int }) bool", "(interface{M()int})->bool"},
		{"map-struct", "work(m map[string]struct{ A int }) bool", "(map[string]struct{A int})->bool"},
		{"variadic", "work(xs ...int) bool", "(...int)->bool"},
		{"recv-chan", "work(ch <-chan int) bool", "(<-chan int)->bool"},
		{"send-chan", "work(ch chan<- int) bool", "(chan<- int)->bool"},
		{"array", "work(a [3]int) bool", "([3]int)->bool"},
		{"func-type", "work(f func(int) string) bool", "(func(int)string)->bool"},
		{"ptr", "work(p *T) bool", "(*T)->bool"},
		{"generic", "work(x Box[int]) bool", "(Box[int])->bool"},
		{"selector", "work(x pkg.T) bool", "(pkg.T)->bool"},
		{"multi-result", "work() (int, error)", "()->(int,error)"},
		{"named-multi-result", "work(a, b int) (x int, err error)", "(int,int)->(x int,err error)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ifaceSig := methodSigOfType(t, "package p\ntype I interface { "+tc.sig+" }\n", "I")
			namedSig := methodSigOfType(t, "package p\ntype T struct{}\nfunc (t T) "+tc.sig+" { panic(0) }\n", "T")
			if ifaceSig != namedSig {
				t.Errorf("签名双口径: 接口方法=%q 具名方法=%q", ifaceSig, namedSig)
			}
			if namedSig != tc.want {
				t.Errorf("具名方法签名 = %q, want %q", namedSig, tc.want)
			}
		})
	}
}
