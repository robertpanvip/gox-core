package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestQuestionRoundTrip 验证 `?` 错误传播语法无损：? 后缀与元组返回类型作为
// 语义节点挂树后，printer 逐叶输出应与源码逐字节相等。
func TestQuestionRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"assign-tuple", "package main\n\nfunc fetch(s string) (string, error) { return s, nil }\nfunc handle(s string) (string, error) {\n    data := fetch(s)?\n    return data, nil\n}\n"},
		{"stmt-form", "package main\n\nfunc save() (int, error) { return 0, nil }\nfunc handle() error {\n    save()?\n    return nil\n}\n"},
		{"multi-result", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle() (int, string, error) {\n    n := f()?\n    return n, \"ok\", nil\n}\n"},
		{"in-if", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle(x int) (int, error) {\n    if x > 0 {\n        a := f()?\n        return a, nil\n    }\n    return 0, nil\n}\n"},
		{"in-for", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle() error {\n    for i := 0; i < 3; i++ {\n        f()?\n    }\n    return nil\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 不一致\n--- got ---\n%q\n--- want ---\n%q", got, c.src)
			}
		})
	}
}

// TestQuestionNodeStructure 验证 question 不是 token 透传，而是建立了语义节点：
// 语句带 HasQuestion 标记、QMarkFrom 为 ? 的原始下标、返回列表为 NResultList。
func TestQuestionNodeStructure(t *testing.T) {
	src := "package main\n\nfunc fetch(s string) (string, error) { return s, nil }\nfunc handle(s string) (string, error) {\n    data := fetch(s)?\n    return data, nil\n}\n"
	root := Parse(src)

	if countKind(root, NResultList) < 2 {
		t.Error("元祖返回类型未建立 NResultList 节点")
	}
	var q *Node
	walk(root, func(n *Node) bool {
		if n.HasQuestion {
			q = n
			return false
		}
		return true
	})
	if q == nil {
		t.Fatal("未标记 HasQuestion 语句节点")
	}
	want := -1
	for i, tok := range compiler.New(src).AllTokens() {
		if tok.Text == "?" {
			want = i
		}
	}
	if q.QMarkFrom != want {
		t.Errorf("QMarkFrom=%d，期望 ? 原始下标 %d", q.QMarkFrom, want)
	}
	if countKind(q, NQuestion) != 1 {
		t.Error("语句节点下未挂 NQuestion 叶")
	}
}

// TestQuestionLowerParity 对拍：question 语句 desugar 产物必须与 compiler.Compile
// 逐字节一致。覆盖赋值/语句形式、基础类型零值、多返回值、外部函数、if/for 内嵌、
// 多 question、与 pub/union 混合。
func TestQuestionLowerParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"assign-string", "package main\n\nfunc fetch(s string) (string, error) { return s, nil }\nfunc handle(s string) (string, error) {\n    data := fetch(s)?\n    return data, nil\n}\n"},
		{"assign-int", "package main\n\nfunc parse(s string) (int, error) { return 0, nil }\nfunc handle(s string) (int, error) {\n    n := parse(s)?\n    return n, nil\n}\n"},
		{"multi-result", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle() (int, string, error) {\n    n := f()?\n    return n, \"ok\", nil\n}\n"},
		{"stmt-tuple", "package main\n\nfunc save() (int, error) { return 0, nil }\nfunc handle() error {\n    save()?\n    return nil\n}\n"},
		{"single-error", "package main\n\nfunc save() error { return nil }\nfunc handle() error {\n    save()?\n    return nil\n}\n"},
		{"external-assign", "package main\n\nimport \"strconv\"\nfunc handle(s string) (int, error) {\n    n := strconv.Atoi(s)?\n    return n, nil\n}\n"},
		{"two-questions", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc g() (int, error) { return 2, nil }\nfunc handle() (int, error) {\n    a := f()?\n    b := g()?\n    return a + b, nil\n}\n"},
		{"question-in-if", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle(x int) (int, error) {\n    if x > 0 {\n        a := f()?\n        return a, nil\n    }\n    return 0, nil\n}\n"},
		{"question-in-for", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle() error {\n    for i := 0; i < 3; i++ {\n        f()?\n    }\n    return nil\n}\n"},
		{"question-in-else", "package main\n\nfunc f() (int, error) { return 1, nil }\nfunc handle(x int) (int, error) {\n    if x > 0 {\n        return 0, nil\n    } else {\n        a := f()?\n        return a, nil\n    }\n}\n"},
		{"question-pub", "package main\n\nfunc Fetch() (int, error) { return 1, nil }\npub func Handle() (int, error) {\n    n := Fetch()?\n    return n, nil\n}\n"},
		{"union-question", "package main\n\nfunc f(x int|string) (int, error) { return 1, nil }\nfunc handle(x int|string) (int, error) {\n    n := f(x)?\n    return n, nil\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, res.GoSource)
			}
		})
	}
}
