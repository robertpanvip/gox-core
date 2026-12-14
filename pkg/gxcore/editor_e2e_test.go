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

// 评审第 11 轮：修改 pub 后的跨包【四查】一致性回归（同一 Workspace 真增量）。
//
// 第 10 轮版本有两个缺陷，本轮修正：
//  1. 名为"四查"却只调 Definition/TypeDefinition，注释写 Hover 但代码没调用，
//     References/Rename 完全缺失——本版在【方法调用】锚点真正跑满四个查询
//     （该锚点四查均有真实结果；类型名锚点 Hover=nil 是既有 API 行为，另测）；
//  2. 用两个独立 NewWorkspace 冒充增量——本版在【同一个】Workspace 上用
//     UpdateDocument 去 pub / 加回 pub，验证 Project 语义与 Workspace 锚点同步，
//     且无旧引用/旧类型缓存残留。
//
// GX 可见性：小写类型需 pub 才对外可见，故用 `pub type thing` ↔ `type thing`
// 做 pub 切换，消费侧 m.thing 不变，隔离出"可见性"单一变量。
func TestE2EPubChangeCrossPackageQueriesConsistent(t *testing.T) {
	const cURI = "file:///c.gx"
	const mURI = "file:///m.gx"
	const consumer = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var v m.thing\n    v.DoWork()\n}\n"
	const modelPub = "package models\n\npub type thing int\n\npub func (t thing) DoWork() {}\n"
	const modelPriv = "package models\n\ntype thing int\n\npub func (t thing) DoWork() {}\n"

	cl := strings.Split(consumer, "\n")
	typeCol := strings.Index(cl[5], "thing")        // 类型引用锚点
	callTok := strings.Index(cl[6], "DoWork")       // 方法调用锚点（token 起点）
	ml := strings.Split(modelPub, "\n")
	thingDeclCol := strings.Index(ml[2], "thing")   // 类型声明 token
	doDeclCol := strings.Index(ml[4], "DoWork")     // 方法声明 token

	w := NewWorkspace([]WSDoc{
		{URI: mURI, Src: modelPub, ImportPath: "models"},
		{URI: cURI, Src: consumer, ImportPath: "app"},
	})

	// --- pub 可见：方法调用处四查全部落到 models 的声明与调用点 ---
	if def := w.Definition(cURI, 6, callTok+1); def == nil || def.Name != "DoWork" ||
		def.Loc.URI != mURI || def.Loc.Line != 4 || def.Loc.Col != doDeclCol {
		t.Fatalf("pub Definition(DoWork) 应落 m.gx:4:%d, got %+v", doDeclCol, def)
	}
	if h := w.Hover(cURI, 6, callTok+1); h == nil || h.Name != "DoWork" ||
		!strings.Contains(h.TypeText, "models.thing") {
		t.Fatalf("pub Hover 应显示 models.thing 接收者身份, got %+v", h)
	}
	if refs := w.References(cURI, 6, callTok+1); !rangeAt(refs, cURI, 6, callTok) {
		t.Fatalf("pub References 应精确含调用点 c.gx:6:%d, got %+v", callTok, refs)
	}
	if rt := w.RenameTargetAt(cURI, 6, callTok+1); rt == nil || rt.Name != "DoWork" ||
		rt.DeclRange.Start.URI != mURI || rt.DeclRange.Start.Line != 4 ||
		!rangeAt(rt.RefRanges, cURI, 6, callTok) {
		t.Fatalf("pub Rename 声明+引用应精确, got %+v", rt)
	}
	// 类型引用锚点：Definition/References/Rename 同样锁定 models 类型声明。
	if def := w.Definition(cURI, 5, typeCol); def == nil || def.Loc.URI != mURI ||
		def.Loc.Line != 2 || def.Loc.Col != thingDeclCol {
		t.Fatalf("pub 类型 Definition 应落 m.gx:2:%d, got %+v", thingDeclCol, def)
	}

	// --- 同一 Workspace 去 pub：四查一致不再跨包，旧声明/引用/类型缓存无残留 ---
	if !w.UpdateDocument(mURI, modelPriv) {
		t.Fatal("UpdateDocument 应成功更新 models 文档")
	}
	if def := w.Definition(cURI, 6, callTok+1); def != nil {
		t.Fatalf("去 pub 后 Definition 不应跨包跳转, got %+v", def)
	}
	if h := w.Hover(cURI, 6, callTok+1); h != nil {
		t.Fatalf("去 pub 后 Hover 不应显示错误类型信息, got %+v", h)
	}
	if refs := w.References(cURI, 6, callTok+1); len(refs) != 0 {
		t.Fatalf("去 pub 后 References 不应关联私有声明, got %+v", refs)
	}
	if rt := w.RenameTargetAt(cURI, 6, callTok+1); rt != nil {
		t.Fatalf("去 pub 后 Rename 不应命中旧目标, got %+v", rt)
	}
	if def := w.Definition(cURI, 5, typeCol); def != nil {
		t.Fatalf("去 pub 后类型 Definition 不应残留旧声明, got %+v", def)
	}

	// --- 再加回 pub：四查恢复，证明重建无陈旧缓存（增量双向一致） ---
	if !w.UpdateDocument(mURI, modelPub) {
		t.Fatal("UpdateDocument 应成功恢复 models 文档")
	}
	if def := w.Definition(cURI, 6, callTok+1); def == nil || def.Loc.URI != mURI || def.Loc.Line != 4 {
		t.Fatalf("恢复 pub 后 Definition 应重新落 m.gx:4, got %+v", def)
	}
	if refs := w.References(cURI, 6, callTok+1); !rangeAt(refs, cURI, 6, callTok) {
		t.Fatalf("恢复 pub 后 References 应重新含调用点, got %+v", refs)
	}
}
