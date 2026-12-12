package frontast

import "testing"

// findSelector 返回第一个字段名为 name 的选择器节点（测试辅助）。
func findSelector(t *testing.T, root *Node, name string) *Node {
	t.Helper()
	var found *Node
	walk(root, func(n *Node) bool {
		if found != nil || n.Kind != NSelector {
			return found == nil
		}
		sv, _ := n.View.(*SelectorView)
		if sv != nil && sv.Field != nil && sv.Field.Name == name {
			found = n
			return false
		}
		return true
	})
	if found == nil {
		t.Fatalf("未找到选择器字段 %q", name)
	}
	return found
}

// selectorField 返回名为 name 的选择器的字段叶（真正挂 Bind 的节点）。
func selectorField(t *testing.T, root *Node, name string) *Node {
	t.Helper()
	sel := findSelector(t, root, name)
	sv, _ := sel.View.(*SelectorView)
	if sv == nil || sv.Field == nil {
		t.Fatalf("选择器 %q 无字段叶", name)
	}
	return sv.Field
}

// findShortDecl 返回 := 短声明中名为 name 的 LHS 节点（测试辅助）。
func findShortDecl(t *testing.T, root *Node, name string) *Node {
	t.Helper()
	var found *Node
	walk(root, func(n *Node) bool {
		if found != nil {
			return false
		}
		if n.Kind != NAssign {
			return true
		}
		v, _ := n.View.(*AssignView)
		if v == nil || v.Op == nil || v.Op.Text() != ":=" {
			return true
		}
		for _, l := range v.LHS {
			if l.Kind == NIdent && l.Name == name {
				found = l
				return false
			}
		}
		return true
	})
	if found == nil {
		t.Fatalf("未找到短声明 %q", name)
	}
	return found
}

// TestProjectCrossFileSymbols 同包多文件：文件 A 的函数/类型，文件 B 可直接引用。
func TestProjectCrossFileSymbols(t *testing.T) {
	fileA := "package p\ntype Point struct { X int; Y int }\nfunc Origin() Point { return Point{} }\n"
	fileB := "package p\nfunc f() { pt := Origin(); _ = pt.X }\n"
	proj := NewProject()
	proj.AddPackage("app/p", "p", fileA, fileB)
	proj.Link()

	// 所有文件 round-trip 无损。
	for _, fu := range proj.Package("app/p").Files {
		src := fileA
		if fu == proj.Package("app/p").Files[1] {
			src = fileB
		}
		if got := Print(fu.Root); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
	rootB := proj.Package("app/p").Files[1].Root
	// Origin() 跨文件解析成函数，返回类型 Point 传给 pt。
	pt := findShortDecl(t, rootB, "pt")
	if got := pt.Bind.Type.String(); got != "Point" {
		t.Errorf("pt 类型 = %q want Point", got)
	}
	xsel := findSelector(t, rootB, "X")
	xf := selectorField(t, rootB, "X")
	if xf.Bind == nil || xf.Bind.Kind != BField {
		t.Fatalf("pt.X 应绑定为字段，got %v", xf.Bind)
	}
	if got := TypeOf(xsel).String(); got != "int" {
		t.Errorf("pt.X 类型 = %q want int", got)
	}
}

// TestProjectCrossPackageCall 跨包函数调用：import 别名 → 目标包导出函数，
// 返回类型（含省略返回类型）沿调用链传播到调用方。
func TestProjectCrossPackageCall(t *testing.T) {
	models := "package models\nfunc Make() int { return 42 }\nfunc Name() string { return \"x\" }\nfunc NoRet() { return }\n"
	mainSrc := "package main\nimport m \"app/models\"\nfunc f() {\n a := m.Make()\n b := m.Name()\n}\n"
	proj := NewProject()
	proj.AddPackage("app/models", "models", models)
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	root := proj.Package("app/main").Files[0].Root
	if got := Print(root); got != mainSrc {
		t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, mainSrc)
	}
	a := findShortDecl(t, root, "a")
	if got := a.Bind.Type.String(); got != "int" {
		t.Errorf("a 类型 = %q want int", got)
	}
	b := findShortDecl(t, root, "b")
	if got := b.Bind.Type.String(); got != "string" {
		t.Errorf("b 类型 = %q want string", got)
	}
	makeField := selectorField(t, root, "Make")
	if makeField.Bind == nil || makeField.Bind.Kind != BFunc {
		t.Fatalf("m.Make 应绑定为跨包函数，got %v", makeField.Bind)
	}
}

// TestProjectCrossPackageMembers 跨包类型成员判定：字段、方法、sig 字段。
func TestProjectCrossPackageMembers(t *testing.T) {
	models := "package models\ntype User struct { Name string; sig Age int }\nfunc (u User) Greet() string { return u.Name }\n"
	mainSrc := "package main\nimport \"app/models\"\nfunc f() {\n m := models.User{}\n _ = m.Name\n _ = m.Age\n _ = m.Greet()\n}\n"
	proj := NewProject()
	proj.AddPackage("app/models", "models", models)
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	root := proj.Package("app/main").Files[0].Root
	m := findShortDecl(t, root, "m")
	if got := m.Bind.Type.String(); got != "models.User" {
		t.Errorf("m 类型 = %q want models.User", got)
	}
	// 字段 Name / sig Age
	nameSel := findSelector(t, root, "Name")
	nameField := selectorField(t, root, "Name")
	if nameField.Bind == nil || nameField.Bind.Kind != BField {
		t.Fatalf("m.Name 应为字段，got %v", nameField.Bind)
	}
	if got := TypeOf(nameSel).String(); got != "string" {
		t.Errorf("m.Name 类型 = %q want string", got)
	}
	ageSel := findSelector(t, root, "Age")
	ageField := selectorField(t, root, "Age")
	if ageField.Bind == nil || ageField.Bind.Kind != BField || !ageField.Bind.IsSig() {
		t.Fatalf("m.Age 应为 sig 字段，got %v", ageField.Bind)
	}
	if got := TypeOf(ageSel).String(); got != "Signal[int]" {
		t.Errorf("m.Age 类型 = %q want Signal[int]", got)
	}
	// 方法 Greet
	greetSel := findSelector(t, root, "Greet")
	greetField := selectorField(t, root, "Greet")
	if greetField.Bind == nil || greetField.Bind.Kind != BFunc {
		t.Fatalf("m.Greet 应为方法，got %v", greetField.Bind)
	}
	if got := TypeOf(greetSel).String(); got != "func() string" {
		t.Errorf("m.Greet 类型 = %q want func() string", got)
	}
}

// TestProjectDeclOrderAndRelink 同包声明顺序倒置（使用文件在前、声明在后）与 Link 幂等。
func TestProjectDeclOrderAndRelink(t *testing.T) {
	helper := "package p\nfunc Use() Item { return Item{ V: 9 } }\n"
	def := "package p\ntype Item struct { V int }\nfunc (i Item) Get() int { return i.V }\n"
	mainSrc := "package main\nimport \"app/p\"\nfunc f() {\n x := p.Use()\n _ = x.V\n _ = x.Get()\n}\n"
	proj := NewProject()
	proj.AddPackage("app/p", "p", helper, def) // 使用文件在前，声明在后
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	root := proj.Package("app/main").Files[0].Root
	if got := Print(root); got != mainSrc {
		t.Errorf("round-trip 有损: %q", got)
	}
	x := findShortDecl(t, root, "x")
	if x.Bind == nil {
		t.Fatal("x 未绑定类型")
	}
	if got := x.Bind.Type.String(); got != "p.Item" && got != "Item" {
		t.Errorf("x 类型 = %q want p.Item/Item", got)
	}
	if vf := selectorField(t, root, "V"); vf.Bind == nil || vf.Bind.Kind != BField {
		t.Errorf("x.V 应为字段，got %v", vf.Bind)
	}
	if gf := selectorField(t, root, "Get"); gf.Bind == nil || gf.Bind.Kind != BFunc {
		t.Errorf("x.Get 应为方法，got %v", gf.Bind)
	}
	// Link 幂等：再跑一次不破坏绑定与 round-trip。
	proj.Link()
	if got := Print(root); got != mainSrc {
		t.Errorf("二次 Link round-trip 有损: %q", got)
	}
}

// TestProjectExports 导出边界：大写/pub 导出，小写不导出。
func TestProjectExports(t *testing.T) {
	src := "package p\npub func PubFn() {}\nfunc privateFn() {}\ntype Thing struct{}\nvar count = 1\n"
	proj := NewProject()
	proj.AddPackage("app/p", "p", src)
	proj.Link()
	pkg := proj.Package("app/p")
	for _, name := range []string{"PubFn", "Thing"} {
		if pkg.Export(name) == nil {
			t.Errorf("导出符号 %q 查不到", name)
		}
	}
	for _, name := range []string{"privateFn", "count"} {
		if pkg.Export(name) != nil {
			t.Errorf("非导出符号 %q 不应在 Export 中", name)
		}
		if pkg.Lookup(name) == nil {
			t.Errorf("非导出符号 %q 应能在本包 Lookup 到", name)
		}
	}
}

// TestProjectNoEffectOnStandaloneParse 单文件 Parse 行为不受影响（无项目上下文）。
func TestProjectNoEffectOnStandaloneParse(t *testing.T) {
	src := "package p\nfunc g() int { return 1 }\nvar x = g()\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Errorf("round-trip 有损: %q", got)
	}
	r := ResolveOf(root)
	if r.project != nil || r.pkg != nil {
		t.Error("单文件 Parse 不应挂 project/pkg")
	}
	var x *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.Name == "x" {
			x = n
			return false
		}
		return true
	})
	if x != nil && TypeOf(x).String() != "int" {
		t.Errorf("单文件 var x=g() 应推 int，got %q", TypeOf(x).String())
	}
}
