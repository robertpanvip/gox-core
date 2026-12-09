package gxcore

import (
	"strings"
	"testing"
)

// implsig_test.go —— 结构化 implements 按签名精确匹配守门。
// 当前 Implementations 只判「接口方法名集合 ⊆ 候选方法名集合」，
// 同名但参数/返回类型不同的方法会被误判为实现。

// iface: Worker 接口要求 work(x int) bool；候选 A 签名吻合，B 无参，C 返回类型不同。
const implSigSrc = "package foo\n\npub type Worker interface {\n    pub work(x int) bool\n}\n\npub type A int\npub func (a A) work(x int) bool { return true }\n\npub type B int\npub func (b B) work() bool { return true }\n\npub type C int\npub func (c C) work(x int) int { return 1 }\n\npub type D int\npub func (d D) work(x string) bool { return true }\n"

// TestImplementationsSignatureMatch 只有签名完全匹配的方法才算实现。
// A: work(int) bool ✓；B: work() ✗ 参数数不同；C: work(int) int ✗ 返回不同；
// D: work(string) bool 参数类型不同。当前按名集合会把 A/B/C/D 全算实现。
func TestImplementationsSignatureMatch(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///implsig.gx", Src: implSigSrc}})
	line := strings.Split(implSigSrc, "\n")[2] // "pub type Worker interface {"
	impls := w.Implementations("file:///implsig.gx", 2, strings.Index(line, "Worker"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["A"] {
		t.Fatalf("签名匹配的 A 应算实现，得到 %v", names)
	}
	if names["B"] || names["C"] || names["D"] {
		t.Fatalf("签名不同的 B/C/D 不应算实现，得到 %v", names)
	}
}

// TestMethodSignatureExtraction 白盒：确认签名提取对接口/具名方法、命名/无名参数、
// 复合类型与返回类型的规范化结果一致。
func TestMethodSignatureExtraction(t *testing.T) {
	cases := []struct {
		decl string
		name string
		want string
	}{
		{"work(x int, y string) bool", "work", "(int,string)->bool"},
		{"work()", "work", "()->"},
		{"pub func (a A) work(x int, y string) bool {", "work", "(int,string)->bool"},
		{"pub func (b B) ping() {", "ping", "()->"},
		{"work(x []int) []string", "work", "([]int)->[]string"},
		{"work(v *Thing) *Other", "work", "(*Thing)->*Other"},
		{"work(int, string) bool", "work", "(int,string)->bool"},
	}
	for _, c := range cases {
		got := methodSignature(c.decl, 0, len(c.decl), c.name)
		if got != c.want {
			t.Errorf("methodSignature(%q) = %q, want %q", c.decl, got, c.want)
		}
	}
}

// implDiffParamNamesSrc：接口与实现参数名不同，但类型相同，应算实现。
const implDiffParamNamesSrc = "package foo\n\npub type Worker interface {\n    pub work(x int, y string) bool\n}\n\npub type Impl int\npub func (i Impl) work(a int, b string) bool { return true }\n"

func TestImplementationsDifferentParamNames(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///implpn.gx", Src: implDiffParamNamesSrc}})
	line := strings.Split(implDiffParamNamesSrc, "\n")[2]
	impls := w.Implementations("file:///implpn.gx", 2, strings.Index(line, "Worker"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["Impl"] {
		t.Fatalf("参数名不同但类型相同的实现应匹配，得到 %v", names)
	}
}

// implSharedParamTypeSrc：接口与实现都用共享类型写法 x, y int，签名应一致匹配。
const implSharedParamTypeSrc = "package foo\n\npub type Worker interface {\n    pub work(x, y int) bool\n}\n\npub type Impl int\npub func (i Impl) work(a, b int) bool { return true }\n"

func TestImplementationsSharedParamType(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///implsp.gx", Src: implSharedParamTypeSrc}})
	line := strings.Split(implSharedParamTypeSrc, "\n")[2]
	impls := w.Implementations("file:///implsp.gx", 2, strings.Index(line, "Worker"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["Impl"] {
		t.Fatalf("共享类型写法一致的签名应匹配，得到 %v", names)
	}
}

// TestMethodSignatureQualifiedAndCustomTypes 自定义类型、限定类型、共享自定义类型。
func TestMethodSignatureQualifiedAndCustomTypes(t *testing.T) {
	cases := []struct {
		decl string
		name string
		want string
	}{
		{"pub func (a A) work(t Thing) bool {", "work", "(Thing)->bool"},
		{"pub func (a A) work(t f.Thing) bool {", "work", "(f.Thing)->bool"},
		{"pub func (a A) work(x, y Thing) bool {", "work", "(Thing,Thing)->bool"},
		{"pub func (a A) work(x *Thing, y []string) {", "work", "(*Thing,[]string)->"},
	}
	for _, c := range cases {
		got := methodSignature(c.decl, 0, len(c.decl), c.name)
		if got != c.want {
			t.Errorf("methodSignature(%q) = %q, want %q", c.decl, got, c.want)
		}
	}
}
