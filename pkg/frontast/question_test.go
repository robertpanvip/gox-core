package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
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
	for i, tok := range syntaxapi.New(src).AllTokens() {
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
