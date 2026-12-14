package compiler

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// receiverOldTokenName 是修复前的 token 重扫口径，仅作对拍参考：
// 结构化投影在旧口径已覆盖的形态（具名/指针/泛型/包限定）上必须逐字节一致，
// 而对匿名/blank 形态则修复为非空（旧口径为空是 bug）。
func receiverOldTokenName(recv *Node, src string) string {
	s, e := nodeByteRange(recv)
	if s < 0 || e > len(src) || s >= e {
		return ""
	}
	toks := syntaxapi.New(src[s:e]).AllTokens()
	var meaningful []syntaxapi.Token
	for _, t := range toks {
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		meaningful = append(meaningful, t)
	}
	varName := -1
	for i, t := range meaningful {
		if t.Kind == syntaxapi.Ident && t.Text != "_" {
			varName = i
			break
		}
	}
	if varName < 0 || varName+1 >= len(meaningful) {
		return ""
	}
	var typ strings.Builder
	for _, t := range meaningful[varName+1:] {
		if t.Text == ")" || t.Text == "{" {
			break
		}
		typ.WriteString(t.Text)
	}
	return CoreTypeText(typ.String())
}

// TestReceiverTypeNameOfProjection 直接验证结构化投影的返回值：
//   - 旧口径已覆盖形态：与 token 口径逐字节一致（无回归）
//   - 匿名/blank 形态：修复为正确核心类型名（旧口径为空是 bug）
func TestReceiverTypeNameOfProjection(t *testing.T) {
	cases := []struct {
		name       string
		recvExpr   string
		want       string
		oldCovered bool // 旧 token 口径是否已覆盖该形态
	}{
		{"named", "t T", "T", true},
		{"ptr", "t *T", "T", true},
		{"generic-ptr", "t *T[P]", "T", true},
		{"named-generic", "t T[P]", "T", true},
		{"selector", "t pkg.T", "pkg.T", true},
		{"anonymous", "T", "T", false},
		{"blank", "_ T", "T", false},
		{"anonymous-ptr", "*T", "T", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\ntype T struct{}\nfunc (" + tc.recvExpr + ") M() {}\n"
			root := Parse(src)
			var recv *Node
			walk(root, func(n *Node) bool {
				if n.Kind == NFunc {
					if v, ok := n.View.(*FuncView); ok && v.Recv != nil {
						recv = v.Recv
					}
				}
				return true
			})
			if recv == nil {
				t.Fatal("未找到 receiver 节点")
			}
			got := ReceiverTypeNameOf(recv)
			if got != tc.want {
				t.Errorf("ReceiverTypeNameOf(%q) = %q, want %q", tc.recvExpr, got, tc.want)
			}
			old := receiverOldTokenName(recv, src)
			if tc.oldCovered {
				if got != old {
					t.Errorf("与旧 token 口径漂移: (%q) structured=%q old=%q", tc.recvExpr, got, old)
				}
			} else if old != "" {
				t.Errorf("旧口径本应漏判 (%q) 却得到 old=%q", tc.recvExpr, old)
			}
		})
	}
}

// TestReceiverMethodSemantics 验证 receiver 类型名投影贯通到方法语义表。
// 回归：匿名 (T) / blank (_ T) receiver 的旧 token 提取为空，导致方法未挂到类型，
// 进而跨包/方法表达式解析拿不到方法。修复后所有合法 receiver 形态都应绑定成功。
func TestReceiverMethodSemantics(t *testing.T) {
	cases := []struct {
		name     string
		recvExpr string
	}{
		{"named", "t T"},
		{"ptr", "t *T"},
		{"anonymous", "T"},
		{"blank", "_ T"},
		{"anonymous-ptr", "*T"},
		{"generic-ptr", "t *T[P]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decl := "type T struct{}"
			if tc.name == "generic-ptr" {
				decl = "type T[P any] struct{}"
			}
			src := "package p\n" + decl + "\nfunc (" + tc.recvExpr + ") M() {}\n"
			p := NewProject()
			p.AddFile("app/p", "app/p#0", src)
			p.Link()
			sem := p.TypeSemanticsOf(TypeKey{Package: "app/p", Name: "T"})
			if sem == nil {
				t.Fatal("T 语义不应为 nil")
			}
			if sem.Methods["M"] == nil {
				t.Fatalf("receiver=%q 的方法 M 未挂到 T 语义表", tc.recvExpr)
			}
			if got := sem.Methods["M"].Recv; got != (TypeKey{Package: "app/p", Name: "T"}) {
				t.Errorf("方法 Recv = %+v, want T", got)
			}
		})
	}
}
