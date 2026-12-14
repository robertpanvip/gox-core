package gxcore

import (
	"strings"
	"testing"
)

// editor_e2e_test.go —— 评审第 7 轮 P1-⑤：端到端编辑器查询守门。
// 不只检查 TypeKey / typeDeclInfo，而是验证 Definition / Hover / References /
// Rename 四类编辑器操作的【实际结果】，覆盖本轮整改核心：跨文件 import 作用域
// 与别名链展开委托 Project 之后，编辑器查询仍落到正确的包/文件。

// e2eFooSrc 声明 Thing 及其 pub 方法 DoWork；两个消费文件用相同 alias m 指向不同包，
// 但两个被导入包各自声明一份（源码相同、身份不同，正是跨文件作用域要区分的场景）。
const e2eFooSrc = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"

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

	// --- Definition：别名变量的类型定义 + 方法调用定义，分别落到各自声明包 ---
	// a.gx line 7 "    var a TA"，光标在 TA → 展开别名到 app/models.Thing。
	lineA := strings.Split(srcA, "\n")[7]
	defTypeA := w.TypeDefinition("file:///e2e_a.gx", 7, strings.Index(lineA, "TA"))
	if defTypeA == nil || defTypeA.Name != "Thing" || defTypeA.Loc.URI != "file:///e2e_appmodels.gx" {
		t.Fatalf("a.gx TA 类型定义应落到 app/models.Thing, got %+v", defTypeA)
	}
	// b.gx 同样光标在 TB → 展开到 thirdparty/models.Thing（不同文件不同包）。
	lineB := strings.Split(srcB, "\n")[7]
	defTypeB := w.TypeDefinition("file:///e2e_b.gx", 7, strings.Index(lineB, "TB"))
	if defTypeB == nil || defTypeB.Name != "Thing" || defTypeB.Loc.URI != "file:///e2e_third.gx" {
		t.Fatalf("b.gx TB 类型定义应落到 thirdparty/models.Thing, got %+v", defTypeB)
	}

	// a.DoWork() / b.DoWork() 方法定义各自落到对应包。
	lineAM := strings.Split(srcA, "\n")[8] // "    a.DoWork()"
	defMA := w.Definition("file:///e2e_a.gx", 8, strings.Index(lineAM, "DoWork"))
	if defMA == nil || defMA.Name != "DoWork" || defMA.Loc.URI != "file:///e2e_appmodels.gx" {
		t.Fatalf("a.gx a.DoWork() 应落到 app/models.DoWork, got %+v", defMA)
	}
	lineBM := strings.Split(srcB, "\n")[8]
	defMB := w.Definition("file:///e2e_b.gx", 8, strings.Index(lineBM, "DoWork"))
	if defMB == nil || defMB.Name != "DoWork" || defMB.Loc.URI != "file:///e2e_third.gx" {
		t.Fatalf("b.gx b.DoWork() 应落到 thirdparty/models.DoWork, got %+v", defMB)
	}

	// --- Hover：方法调用的类型文本非空且含正确接收者方法名 ---
	hoverA := w.Hover("file:///e2e_a.gx", 8, strings.Index(lineAM, "DoWork"))
	if hoverA == nil || hoverA.Name != "DoWork" || !strings.Contains(hoverA.TypeText, "DoWork") {
		t.Fatalf("a.DoWork() Hover 应含方法签名, got %+v", hoverA)
	}

	// --- References / Rename：从 a.gx 的方法调用点查引用与重命名，应含声明侧 ---
	refsA := w.References("file:///e2e_a.gx", 8, strings.Index(lineAM, "DoWork"))
	if len(refsA) == 0 {
		t.Fatal("a.DoWork() References 不应为空")
	}
	rtA := w.RenameTargetAt("file:///e2e_a.gx", 8, strings.Index(lineAM, "DoWork"))
	if rtA == nil || rtA.Name != "DoWork" {
		t.Fatalf("a.DoWork() RenameTarget 应为 DoWork, got %+v", rtA)
	}
	if rtA.DeclRange.Start.URI != "file:///e2e_appmodels.gx" {
		t.Fatalf("a.gx 方法 Rename 声明应在 app/models, got %+v", rtA.DeclRange)
	}
	// 关键：a.gx 的 rename 不得混入 b.gx 的调用点（两者是不同包的不同方法）。
	for _, r := range rtA.RefRanges {
		if r.Start.URI == "file:///e2e_b.gx" {
			t.Fatalf("a.gx 方法 Rename 不应含 b.gx 调用点（跨包串味）, got %+v", rtA.RefRanges)
		}
	}
}
