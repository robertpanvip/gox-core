package gxcore

import (
	"os"
	"strings"
	"testing"
)

// dumpTree 输出可读的树文本，便于断言与调试（对齐 GoParserTest 的 .txt 期望树）。
func dumpTree(a *AST) string {
	var b strings.Builder
	var walk func(idx int, depth int)
	walk = func(idx int, depth int) {
		n := &a.Nodes[idx]
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString(n.Kind.String())
		if n.Name != "" {
			b.WriteString("(" + n.Name + ")")
		}
		b.WriteString("\n")
		for _, ci := range n.Children {
			walk(ci, depth+1)
		}
	}
	walk(0, 0)
	return b.String()
}

func readFile(p string) ([]byte, error) { return os.ReadFile(p) }

func findKind(a *AST, kind NodeKind) []*Node {
	var out []*Node
	for i := range a.Nodes {
		if a.Nodes[i].Kind == kind {
			out = append(out, &a.Nodes[i])
		}
	}
	return out
}

func TestParsePackageAndImport(t *testing.T) {
	src := `package main

import (
    "fmt"
    scene "github.com/robertpanvip/gox-core/runtime/scene"
)

func main() {
    fmt.Println("hi")
}
`
	a := Parse(src)
	pkg := findKind(a, NPackageClause)
	if len(pkg) != 1 || pkg[0].Name != "main" {
		t.Fatalf("package = %v, want main", pkg)
	}
	specs := findKind(a, NImportSpec)
	if len(specs) != 2 {
		t.Fatalf("import specs = %d, want 2", len(specs))
	}
	fn := findKind(a, NFunctionDecl)
	if len(fn) != 1 || fn[0].Name != "main" {
		t.Fatalf("func decl = %v, want main", fn)
	}
	if len(findKind(a, NBlock)) < 1 {
		t.Fatal("want a BLOCK in function body")
	}
}

func TestParseFuncSignatureAndBlock(t *testing.T) {
	src := `pub func Greet(name string) string {
    return name
}
`
	a := Parse(src)
	fn := findKind(a, NFunctionDecl)
	if len(fn) != 1 || fn[0].Name != "Greet" {
		t.Fatalf("func = %v, want Greet", fn)
	}
	if !fn[0].IsDeclaration || !fn[0].Named {
		t.Fatal("Greet should be a named declaration")
	}
	if len(findKind(a, NPubModifier)) != 1 {
		t.Fatal("want PUB_MODIFIER")
	}
	sig := findKind(a, NSignature)
	if len(sig) != 1 {
		t.Fatal("want SIGNATURE")
	}
	if len(findKind(a, NParameterList)) != 1 {
		t.Fatal("want PARAMETER_LIST")
	}
	if len(findKind(a, NResultList)) != 1 {
		t.Fatal("want RESULT_LIST")
	}
}

func TestParseMethodReceiver(t *testing.T) {
	src := `pub func (f file) open() string { return "x" }
`
	a := Parse(src)
	m := findKind(a, NMethodDecl)
	if len(m) != 1 || m[0].Name != "open" {
		t.Fatalf("method = %v, want open", m)
	}
	if len(findKind(a, NReceiver)) != 1 {
		t.Fatal("want RECEIVER")
	}
}

func TestParseTypeStructInterface(t *testing.T) {
	src := `type Point struct {
    X int
    Y int
}

type reader interface {
    pub open() string
}
`
	a := Parse(src)
	if len(findKind(a, NStructType)) != 1 {
		t.Fatal("want STRUCT_TYPE")
	}
	if len(findKind(a, NInterfaceType)) != 1 {
		t.Fatal("want INTERFACE_TYPE")
	}
	fields := findKind(a, NFieldDecl)
	if len(fields) != 2 {
		t.Fatalf("fields = %d, want 2", len(fields))
	}
}

func TestParseEnum(t *testing.T) {
	src := `pub enum Color { Red, Green, Blue }
enum status { pending, done }
`
	a := Parse(src)
	enums := findKind(a, NEnumDecl)
	if len(enums) != 2 {
		t.Fatalf("enums = %d, want 2", len(enums))
	}
	members := findKind(a, NEnumMember)
	if len(members) != 5 {
		t.Fatalf("members = %d, want 5", len(members))
	}
	wantNames := map[string]bool{"Red": true, "Green": true, "Blue": true, "pending": true, "done": true}
	for _, m := range members {
		if !wantNames[m.Name] {
			t.Errorf("unexpected member %q", m.Name)
		}
	}
	if len(findKind(a, NPubModifier)) != 1 {
		t.Fatal("want exactly one PUB_MODIFIER (pub enum only)")
	}
}

func TestParseSigLetShortVar(t *testing.T) {
	src := `func main() {
    sig count = 0
    let doubled = count * 2
    x := mayFail()
    label := scene.Get[string](props, "label")
}
`
	a := Parse(src)
	if len(findKind(a, NSignalDecl)) != 1 || findKind(a, NSignalDecl)[0].Name != "count" {
		t.Fatal("want SIGNAL_DECL count")
	}
	if len(findKind(a, NLetDecl)) != 1 || findKind(a, NLetDecl)[0].Name != "doubled" {
		t.Fatal("want LET_DECL doubled")
	}
	shorts := findKind(a, NShortVarDecl)
	if len(shorts) != 2 {
		t.Fatalf("short var decls = %d, want 2", len(shorts))
	}
	if len(findKind(a, NCallExpr)) < 1 {
		t.Fatal("want at least one CALL_EXPR")
	}
}

func TestParseIfForGuardErrorProp(t *testing.T) {
	src := `func f(v int) {
    if v is int {
        let x = v
    }
    for i := 0; i < 10; i++ {
        let y = i
    }
    z := mayFail()?
}
`
	a := Parse(src)
	if len(findKind(a, NIfStmt)) != 1 {
		t.Fatal("want IF_STATEMENT")
	}
	if len(findKind(a, NTypeGuard)) != 1 {
		t.Fatal("want TYPE_GUARD (is)")
	}
	if len(findKind(a, NForStmt)) != 1 {
		t.Fatal("want FOR_STATEMENT")
	}
	if len(findKind(a, NErrorProp)) != 1 {
		t.Fatal("want ERROR_PROP_EXPR (?)")
	}
}

func TestParseJSXAndTemplate(t *testing.T) {
	src := "func view() *scene.Instance {\n    return <div class=\"stat\"><span>{label()}</span></div>\n}\n"
	a := Parse(src)
	if len(findKind(a, NJSXElement)) < 1 {
		t.Fatalf("want JSX_ELEMENT, tree:\n%s", dumpTree(a))
	}
	if len(findKind(a, NJSXAttribute)) < 1 {
		t.Fatal("want JSX_ATTRIBUTE")
	}

	src2 := "func g() {\n    let s = `hi ${name}`\n}\n"
	a2 := Parse(src2)
	if len(findKind(a2, NTemplateExpr)) != 1 {
		t.Fatalf("want TEMPLATE_EXPR, tree:\n%s", dumpTree(a2))
	}
	if len(findKind(a2, NInterpolation)) != 1 {
		t.Fatal("want INTERPOLATION")
	}
}

func TestNodeIDStable(t *testing.T) {
	src := `pub func Greet(name string) string {
    return name
}
`
	a1, a2 := Parse(src), Parse(src)
	if a1.Size() != a2.Size() {
		t.Fatalf("size drift: %d vs %d", a1.Size(), a2.Size())
	}
	for i := range a1.Nodes {
		if a1.Nodes[i].ID != a2.Nodes[i].ID {
			t.Fatalf("node[%d] id drift: %d vs %d", i, a1.Nodes[i].ID, a2.Nodes[i].ID)
		}
	}
	// byID 反查一致
	for i := range a1.Nodes {
		n := a1.NodeByID(a1.Nodes[i].ID)
		if n == nil || n.Kind != a1.Nodes[i].Kind {
			t.Fatalf("NodeByID(%d) mismatch", a1.Nodes[i].ID)
		}
	}
}

func TestNodeIDUnaffectedByOtherInsertion(t *testing.T) {
	// 在函数后面追加另一个函数，前面函数的节点 id 不应变化。
	base := "func A() {}\n"
	more := "func A() {}\nfunc B() {}\n"
	a1, a2 := Parse(base), Parse(more)
	n1 := findKind(a1, NFunctionDecl)[0]
	n2 := findKind(a2, NFunctionDecl)[0]
	if n1.ID != n2.ID {
		t.Fatalf("A id drift after inserting B: %d vs %d", n1.ID, n2.ID)
	}
}

func TestNavigationParentChildren(t *testing.T) {
	src := "func main() {\n    sig count = 0\n}\n"
	a := Parse(src)
	fn := findKind(a, NFunctionDecl)[0]
	children := a.Children(fn.ID)
	if len(children) == 0 {
		t.Fatal("function has no children")
	}
	for _, c := range children {
		if a.Parent(c.ID) == nil || a.Parent(c.ID).ID != fn.ID {
			t.Fatalf("child %v parent mismatch", c.Kind)
		}
	}
}

func TestParseErrorTolerance(t *testing.T) {
	// 编辑中间态：未闭合括号/JSX/模板串，不崩且产出非空树。
	cases := []string{
		"func f( {\n",
		"pub func G() {\n    return <div>\n",
		"enum E { A, B\n",
		"package \nfunc {\n",
		"let x = `unterminated\n",
		"",
	}
	for _, src := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Parse panicked on %q: %v", src, r)
				}
			}()
			a := Parse(src)
			if a == nil || a.Root() == nil || a.Size() == 0 {
				t.Fatalf("empty tree on %q", src)
			}
		}()
	}
}

func TestUTF16Offsets(t *testing.T) {
	// 非 BMP 字符（emoji）占 2 个 UTF-16 code unit。
	src := "let s = 😀 x\n"
	a := Parse(src)
	decl := findKind(a, NLetDecl)
	if len(decl) != 1 {
		t.Fatalf("want LET_DECL, tree:\n%s", dumpTree(a))
	}
	// 全文件 UTF-16 长度 = 字节长度里 emoji 4 字节按 2 计。
	if got := a.Root().EndUTF16; got != utf16Offset(src) {
		t.Fatalf("EndUTF16 = %d, want %d", got, utf16Offset(src))
	}
	if utf16Offset("😀") != 2 {
		t.Fatal("emoji should be 2 UTF-16 units")
	}
}

// TestParseRealExamples 用 gox-core 自带样例做 smoke：真实 GX 代码不崩、节点数合理。
// 这是"不臆造 AST"的守卫——parser 必须能处理语言核心仓的真实输入。
func TestParseRealExamples(t *testing.T) {
	paths := []string{
		"../../examples/hello.gx",
		"../../examples/pub.gx",
		"../../examples/enum.gx",
		"../../examples/jsx.gx",
		"../../examples/jsxapp-full.gx",
		"../../examples/typecheck.gx",
		"../../examples/collections.gx",
	}
	for _, p := range paths {
		b, err := readFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		a := Parse(string(b))
		if a == nil || a.Size() < 3 {
			t.Errorf("%s: too few nodes (%v)", p, a)
			continue
		}
		if a.Root().Kind != NFile {
			t.Errorf("%s: root is %v, want FILE", p, a.Root().Kind)
		}
		// 每个 NodeID 唯一（byID 反查一致）
		seen := map[NodeID]bool{}
		for i := range a.Nodes {
			if seen[a.Nodes[i].ID] {
				t.Errorf("%s: duplicate node id %d", p, a.Nodes[i].ID)
			}
			seen[a.Nodes[i].ID] = true
		}
	}
}

// TestNodeRangesClosed 守门：结构节点的区间必须包含其整棵子树。
// 回归场景：parseFunc 曾用 endOf(matchBraceFrom) 只算到 '{'，导致 FUNCTION_DECL
// 的 end 小于子节点 BLOCK 的 end，破坏 PsiBuilder 所需的严格嵌套。
func TestNodeRangesClosed(t *testing.T) {
	src := "package main\n\nfunc greet(name string) string {\n\treturn fmt.Sprintf(\"Hello\", name)\n}\n"
	a := Parse(src)
	for i := range a.Nodes {
		n := &a.Nodes[i]
		for _, ci := range n.Children {
			if ci < 0 || ci >= len(a.Nodes) {
				continue
			}
			c := &a.Nodes[ci]
			if c.Start < n.Start || c.End > n.End {
				t.Errorf("node %s [%d,%d) does not contain child %s [%d,%d)",
					n.Kind, n.Start, n.End, c.Kind, c.Start, c.End)
			}
			if c.StartUTF16 < n.StartUTF16 || c.EndUTF16 > n.EndUTF16 {
				t.Errorf("UTF16: node %s [%d,%d) does not contain child %s [%d,%d)",
					n.Kind, n.StartUTF16, n.EndUTF16, c.Kind, c.StartUTF16, c.EndUTF16)
			}
		}
	}
}
