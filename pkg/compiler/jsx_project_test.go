package compiler

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestParseJSXPureSyntax 锁定统一语法层的契约：ParseJSX 只做纯语法解析，
// 保留原始文本与条件指令形态，不提前做语义转换。
func TestParseJSXPureSyntax(t *testing.T) {
	// 条件指令属性：统一 AST 保留原始属性形态，不聚合成 cond 子节点。
	n := syntaxapi.ParseJSX("<Loading if={loading} /><Error else />", syntaxapi.NoPos)
	if n == nil {
		t.Fatal("ParseJSX 返回 nil")
	}
	// 注意这是并列两个根元素，ParseJSX 解析第一个；验证第一个的 if 属性保留。
	if len(n.Attrs) != 1 || n.Attrs[0].Name != "if" || n.Attrs[0].Value != "loading" {
		t.Errorf("if 属性未原样保留: %+v", n.Attrs)
	}

	// 多行纯空白文本：统一 AST 保留原文（不 NormalizeText，那是投影层职责）。
	m := syntaxapi.ParseJSX("<div>\n   <span>a</span>\n</div>", syntaxapi.NoPos)
	if m == nil || len(m.Children) == 0 {
		t.Fatal("多行样本解析失败")
	}
	foundRawWS := false
	for _, c := range m.Children {
		if c.Kind == syntaxapi.JSXChildText && (c.Text == "\n   " || c.Text == "\n") {
			foundRawWS = true
		}
	}
	if !foundRawWS {
		t.Errorf("统一 AST 应保留原始空白文本，实际 children=%+v", m.Children)
	}
}

// TestJSXProjectSemantics 锁定语义投影：统一 AST → JsxNodeI 时附加
// 具体节点类型 / 契约 / 属性类型 / 条件 fold，且文本被规范化。
func TestJSXProjectSemantics(t *testing.T) {
	cases := []struct {
		name, raw    string
		wantNodeType string // "*compiler.DivNode" 等，或 "" 表示基类
		wantName     string
		wantContract string
		hasCond      bool
	}{
		{"div-contract", "<div class=\"a\">x</div>", "*compiler.DivNode", "div", "DivProps", false},
		{"component", "<My.Widget foo={1}>x</My.Widget>", "*compiler.JsxNode", "My.Widget", "", false},
		{"attr-contract", "<div style={{fontSize: 12}}>x</div>", "*compiler.DivNode", "div", "DivProps", false},
		{"attr-fold", "<div><A if={ok}/><B else/></div>", "*compiler.DivNode", "div", "DivProps", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tree := parseJsxTree(c.raw)
			if tree == nil {
				t.Fatal("parseJsxTree 返回 nil")
			}
			b := tree.ElemBase()
			if b.Name != c.wantName {
				t.Errorf("name=%q want %q", b.Name, c.wantName)
			}
			if b.ContractType != c.wantContract {
				t.Errorf("contract=%q want %q", b.ContractType, c.wantContract)
			}
			gotType := nodeTypeName(tree)
			if gotType != c.wantNodeType {
				t.Errorf("node type=%q want %q", gotType, c.wantNodeType)
			}
			if c.hasCond {
				found := false
				for _, ch := range b.Children {
					if ch.Kind == JsxChildCond {
						found = true
					}
				}
				if !found {
					t.Errorf("期望 fold 出 JsxChildCond, children=%+v", b.Children)
				}
			}
		})
	}

	// 属性类型：style 应从契约读到 scene.Style（而非弱类型空串）。
	tree := parseJsxTree("<div style={{fontSize: 12}}>x</div>")
	for _, a := range tree.ElemAttrs() {
		if a.Name == "style" && a.ValueType == "" {
			t.Errorf("style 属性应附加契约类型，实际 ValueType 为空")
		}
	}
}

// TestJSXProjectTextNormalized 锁定：投影层对元素子节点文本做 NormalizeText，
// 多行纯空白被丢弃（统一 AST 保留原文，投影层负责规范化）。
func TestJSXProjectTextNormalized(t *testing.T) {
	tree := parseJsxTree("<div>\n   <span>a</span>\n</div>")
	if tree == nil {
		t.Fatal("nil tree")
	}
	for _, c := range tree.ElemChildren() {
		if c.Kind == JsxChildText && c.Text == "\n   " {
			t.Errorf("元素子节点的纯空白文本应被投影层丢弃，实际=%q", c.Text)
		}
	}
}

func nodeTypeName(n JsxNodeI) string {
	switch n.(type) {
	case *DivNode:
		return "*compiler.DivNode"
	case *SpanNode:
		return "*compiler.SpanNode"
	case *ButtonNode:
		return "*compiler.ButtonNode"
	case *JsxNode:
		return "*compiler.JsxNode"
	default:
		return "other"
	}
}
