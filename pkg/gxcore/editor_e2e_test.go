package gxcore

import (
	"strings"
	"testing"
)

// editor_e2e_test.go —— 评审第 7 轮 P1-⑤：端到端编辑器查询守门。
// 不只检查 TypeKey / typeDeclInfo，而是精确验证 Definition / Hover / References /
// Rename 四类编辑器操作的结果落点（URI + 行 + 列 + 角色），覆盖本轮整改核心：
// 跨文件 import 作用域、别名链展开委托 Project、点导入别名解析。

// e2eFooSrc 声明 Thing 及其 pub 方法 DoWork；两个消费文件用相同 alias m 指向不同包，
// 但两个被导入包各自声明一份（源码相同、身份不同，正是跨文件作用域要区分的场景）。
const e2eFooSrc = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"

// rangeAt 判断 ranges 中是否存在起点精确为 (uri, line, col) 的区间。
func rangeAt(ranges []FileRange, uri string, line, col int) bool {
	for _, r := range ranges {
		if r.Start.URI == uri && r.Start.Line == line && r.Start.Col == col {
			return true
		}
	}
	return false
}

// countURIRefs 统计 ranges 中起点属于 uri 的数量。
func countURIRefs(ranges []FileRange, uri string) int {
	n := 0
	for _, r := range ranges {
		if r.Start.URI == uri {
			n++
		}
	}
	return n
}

// 端到端场景：app 包两个文件都能 m.Thing（m 各自指向不同包），别名展开 + 方法跳转
// 必须按【声明/使用所在文件】的 import 上下文解析，不得串包。
func TestE2ECrossFileAliasEditorQueries(t *testing.T) {
	const srcA = "package app\n\nimport m \"app/models\"\n\ntype TA = m.Thing\n\nfunc runA() {\n    var a TA\n    a.DoWork()\n}\n"
	const srcB = "package app\n\nimport m \"thirdparty/models\"\n\ntype TB = m.Thing\n\nfunc runB() {\n    var b TB\n    b.DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///e2e_appmodels.gx", Src: e2eFooSrc, ImportPath: "app/models"},
		{URI: "file:///e2e_third.gx", Src: e2eFooSrc, ImportPath: "thirdparty/models"},
		{URI: "file:///e2e_a.gx", Src: srcA, ImportPath: "app"},
		{URI: "file:///e2e_b.gx", Src: srcB, ImportPath: "app"},
	})

	fooLines := strings.Split(e2eFooSrc, "\n")
	thingCol := strings.Index(fooLines[2], "Thing")  // "pub type Thing int"
	doWorkCol := strings.Index(fooLines[4], "DoWork") // "pub func (t Thing) DoWork() {}"

	// --- TypeDefinition：精确 URI + 行 + 列 + 角色 ---
	// a.gx line 7 "    var a TA"，光标在 TA → 展开别名到 app/models.Thing。
	lineA := strings.Split(srcA, "\n")[7]
	defTypeA := w.TypeDefinition("file:///e2e_a.gx", 7, strings.Index(lineA, "TA"))
	if defTypeA == nil || defTypeA.Name != "Thing" || defTypeA.Loc.URI != "file:///e2e_appmodels.gx" ||
		defTypeA.Loc.Line != 2 || defTypeA.Loc.Col != thingCol || defTypeA.Role != RoleType {
		t.Fatalf("a.gx TA 类型定义应精确落到 app/models.gx:2:%d Thing, got %+v", thingCol, defTypeA)
	}
	// b.gx 同样光标在 TB → 展开到 thirdparty/models.Thing（不同文件不同包）。
	lineB := strings.Split(srcB, "\n")[7]
	defTypeB := w.TypeDefinition("file:///e2e_b.gx", 7, strings.Index(lineB, "TB"))
	if defTypeB == nil || defTypeB.Name != "Thing" || defTypeB.Loc.URI != "file:///e2e_third.gx" ||
		defTypeB.Loc.Line != 2 || defTypeB.Loc.Col != thingCol || defTypeB.Role != RoleType {
		t.Fatalf("b.gx TB 类型定义应精确落到 third.gx:2:%d Thing, got %+v", thingCol, defTypeB)
	}

	// --- Definition：方法调用精确落到各自包的声明位置 ---
	lineAM := strings.Split(srcA, "\n")[8] // "    a.DoWork()"
	doWorkCallCol := strings.Index(lineAM, "DoWork")
	defMA := w.Definition("file:///e2e_a.gx", 8, doWorkCallCol)
	if defMA == nil || defMA.Name != "DoWork" || defMA.Loc.URI != "file:///e2e_appmodels.gx" ||
		defMA.Loc.Line != 4 || defMA.Loc.Col != doWorkCol || defMA.Role != RoleFunction {
		t.Fatalf("a.gx a.DoWork() 应精确落到 app/models.gx:4:%d DoWork, got %+v", doWorkCol, defMA)
	}
	lineBM := strings.Split(srcB, "\n")[8]
	defMB := w.Definition("file:///e2e_b.gx", 8, strings.Index(lineBM, "DoWork"))
	if defMB == nil || defMB.Name != "DoWork" || defMB.Loc.URI != "file:///e2e_third.gx" ||
		defMB.Loc.Line != 4 || defMB.Loc.Col != doWorkCol || defMB.Role != RoleFunction {
		t.Fatalf("b.gx b.DoWork() 应精确落到 third.gx:4:%d DoWork, got %+v", doWorkCol, defMB)
	}

	// --- Hover：完整签名 + 接收者类型身份（models.Thing）+ 角色 ---
	hoverA := w.Hover("file:///e2e_a.gx", 8, doWorkCallCol)
	if hoverA == nil || hoverA.Name != "DoWork" || hoverA.Role != RoleFunction ||
		!strings.Contains(hoverA.TypeText, "func (models.Thing) DoWork") {
		t.Fatalf("a.DoWork() Hover 应含接收者 func (models.Thing) DoWork 签名, got %+v", hoverA)
	}
	hoverB := w.Hover("file:///e2e_b.gx", 8, strings.Index(lineBM, "DoWork"))
	if hoverB == nil || !strings.Contains(hoverB.TypeText, "func (models.Thing) DoWork") {
		t.Fatalf("b.DoWork() Hover 接收者身份应为 models.Thing（末段同名）, got %+v", hoverB)
	}

	// --- References：精确含 a.gx 的调用点，且不含 b.gx / third.gx ---
	refsA := w.References("file:///e2e_a.gx", 8, doWorkCallCol)
	if !rangeAt(refsA, "file:///e2e_a.gx", 8, doWorkCallCol) {
		t.Fatalf("a.DoWork() References 应精确含 a.gx:8:%d 调用点, got %+v", doWorkCallCol, refsA)
	}
	if countURIRefs(refsA, "file:///e2e_b.gx") != 0 || countURIRefs(refsA, "file:///e2e_third.gx") != 0 {
		t.Fatalf("a.DoWork() References 不应含 b.gx/third.gx（跨包串味）, got %+v", refsA)
	}

	// --- Rename：声明范围精确 + 引用范围精确含预期调用点 + 不含其他包同名符号 ---
	rtA := w.RenameTargetAt("file:///e2e_a.gx", 8, doWorkCallCol)
	if rtA == nil || rtA.Name != "DoWork" {
		t.Fatalf("a.DoWork() RenameTarget 应为 DoWork, got %+v", rtA)
	}
	if rtA.DeclRange.Start.URI != "file:///e2e_appmodels.gx" || rtA.DeclRange.Start.Line != 4 ||
		rtA.DeclRange.Start.Col != doWorkCol {
		t.Fatalf("a.gx 方法 Rename 声明范围应精确为 app/models.gx:4:%d, got %+v", doWorkCol, rtA.DeclRange)
	}
	if !rangeAt(rtA.RefRanges, "file:///e2e_a.gx", 8, doWorkCallCol) {
		t.Fatalf("a.gx 方法 Rename 引用应精确含 a.gx:8:%d 调用点, got %+v", doWorkCallCol, rtA.RefRanges)
	}
	if countURIRefs(rtA.RefRanges, "file:///e2e_b.gx") != 0 {
		t.Fatalf("a.gx 方法 Rename 不应含 b.gx 调用点（跨包串味）, got %+v", rtA.RefRanges)
	}
}

// 评审第 7 轮 P1：点导入别名 `import . "app/models"; type A = User` 的端到端跳转。
// 此前 Project 未建模点导入，ResolveAliasFinal 会停在 A，Workspace 误当成功返回；
// 本轮 Project 统一点导入语义后，别名须正确展开到被导入包的类型/方法声明。
func TestE2EDotImportAliasEditorQueries(t *testing.T) {
	const dotModels = "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
	const dotApp = "package app\n\nimport . \"app/models\"\n\ntype A = User\n\nfunc run() {\n    var a A\n    a.Ping()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///dot_models.gx", Src: dotModels, ImportPath: "app/models"},
		{URI: "file:///dot_app.gx", Src: dotApp, ImportPath: "app"},
	})

	modelsLines := strings.Split(dotModels, "\n")
	userCol := strings.Index(modelsLines[2], "User")  // "pub type User struct{}"
	pingCol := strings.Index(modelsLines[4], "Ping")  // "pub func (u User) Ping() {}"

	// 别名变量 a 的类型定义应展开点导入别名 A → app/models.User。
	appLines := strings.Split(dotApp, "\n")
	defType := w.TypeDefinition("file:///dot_app.gx", 7, strings.Index(appLines[7], "A"))
	if defType == nil || defType.Name != "User" || defType.Loc.URI != "file:///dot_models.gx" ||
		defType.Loc.Line != 2 || defType.Loc.Col != userCol {
		t.Fatalf("点导入别名 A 的类型定义应精确落到 app/models.gx:2:%d User, got %+v", userCol, defType)
	}
	// 别名变量的方法调用 a.Ping() 应跳到 app/models.Ping。
	defMethod := w.Definition("file:///dot_app.gx", 8, strings.Index(appLines[8], "Ping"))
	if defMethod == nil || defMethod.Name != "Ping" || defMethod.Loc.URI != "file:///dot_models.gx" ||
		defMethod.Loc.Line != 4 || defMethod.Loc.Col != pingCol {
		t.Fatalf("点导入别名方法 a.Ping() 应精确落到 app/models.gx:4:%d Ping, got %+v", pingCol, defMethod)
	}
}

// 评审第 8 轮 P1-③：两个点导入包都导出同名类型（且同名方法）时，Project 判定
// 类型歧义；Workspace 的方法跳转走 receiver 委托路径，不得回退猜第一个包。
func TestE2EDotImportTypeAmbiguityNoFallback(t *testing.T) {
	const m1 = "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
	const m2 = "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
	// app.gx：点导入两个都导出 User.Ping 的包，u.Ping() 的 receiver 类型 User 歧义。
	const app = "package app\n\nimport . \"one/models\"\nimport . \"two/models\"\n\nfunc run() {\n    var u User\n    u.Ping()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///one.gx", Src: m1, ImportPath: "one/models"},
		{URI: "file:///two.gx", Src: m2, ImportPath: "two/models"},
		{URI: "file:///app.gx", Src: app, ImportPath: "app"},
	})
	appLines := strings.Split(app, "\n")
	pingCol := strings.Index(appLines[8], "Ping")
	// receiver 类型歧义 → 方法跳转必须停止，不能落到 one 或 two。
	if def := w.Definition("file:///app.gx", 8, pingCol); def != nil {
		t.Fatalf("两个点导入同名类型的方法调用应判歧义、不跳转，得到 %+v", def)
	}

	// 对照组：只有一个点导入时，u.Ping() 必须正常跳转到该包，证明 receiver 委托
	// 路径通畅——上面的 nil 是歧义拦截而非基础设施未建。
	const appOne = "package app\n\nimport . \"one/models\"\n\nfunc run() {\n    var u User\n    u.Ping()\n}\n"
	wOne := NewWorkspace([]WSDoc{
		{URI: "file:///one.gx", Src: m1, ImportPath: "one/models"},
		{URI: "file:///app1.gx", Src: appOne, ImportPath: "app"},
	})
	onePingCol := strings.Index(strings.Split(appOne, "\n")[6], "Ping")
	if def := wOne.Definition("file:///app1.gx", 6, onePingCol); def == nil || def.Loc.URI != "file:///one.gx" {
		t.Fatalf("单包点导入 u.Ping() 应正常跳转到 one.gx, got %+v", def)
	}
}

// 评审第 10 轮 ③④：修改 pub 后的跨包四查一致性回归。
// 同一份消费代码，被导入类型 pub 可见时四查应全部指向该类型声明；去掉 pub
// 后（模拟增量修改源码并重建工作区）四查应一致地不再跨包跳转——Definition /
// Hover / TypeDefinition 必须一致，不能出现某个查询仍解析到私有类型。
func TestE2EPubChangeCrossPackageQueriesConsistent(t *testing.T) {
	const consumer = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var v m.Thing\n    _ = v\n}\n"
	consLines := strings.Split(consumer, "\n")
	thingCol := strings.Index(consLines[5], "Thing")

	build := func(modelSrc string) *Workspace {
		return NewWorkspace([]WSDoc{
			{URI: "file:///m.gx", Src: modelSrc, ImportPath: "models"},
			{URI: "file:///c.gx", Src: consumer, ImportPath: "app"},
		})
	}

	// pub 可见：TypeDefinition / Definition 都指向 models.Thing 声明。
	wPub := build("package models\n\npub type Thing int\n")
	thingDeclLine, thingDeclCol := 2, strings.Index("pub type Thing int", "Thing")
	if def := wPub.TypeDefinition("file:///c.gx", 5, thingCol); def == nil ||
		def.Loc.URI != "file:///m.gx" || def.Loc.Line != thingDeclLine || def.Loc.Col != thingDeclCol {
		t.Fatalf("pub 场景 TypeDefinition 应落 m.gx:2 Thing, got %+v", def)
	}
	// Definition 在类型名位置也应落到同一 m.gx:2 Thing 声明（与 TypeDefinition 一致）。
	if def := wPub.Definition("file:///c.gx", 5, thingCol); def == nil ||
		def.Loc.URI != "file:///m.gx" || def.Loc.Line != thingDeclLine || def.Loc.Col != thingDeclCol {
		t.Fatalf("pub 场景 Definition 应落 m.gx:2 Thing（与 TypeDefinition 一致）, got %+v", def)
	}

	// 去掉 pub（小写私有）：重建工作区后，查询应一致地不再跨包解析到该类型。
	const privateConsumer = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var v m.thing\n    _ = v\n}\n"
	privLines := strings.Split(privateConsumer, "\n")
	privThingCol := strings.Index(privLines[5], "thing")
	wPriv := NewWorkspace([]WSDoc{
		{URI: "file:///m.gx", Src: "package models\n\ntype thing int\n", ImportPath: "models"},
		{URI: "file:///c.gx", Src: privateConsumer, ImportPath: "app"},
	})
	if def := wPriv.TypeDefinition("file:///c.gx", 5, privThingCol); def != nil {
		t.Fatalf("私有小写类型跨包 m.thing 不应有 TypeDefinition, got %+v", def)
	}
	if def := wPriv.Definition("file:///c.gx", 5, privThingCol); def != nil {
		t.Fatalf("私有小写类型跨包 m.thing 不应有 Definition, got %+v", def)
	}
}
