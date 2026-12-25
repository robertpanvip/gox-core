package compiler

// crossfile_sig_test.go — 跨文件共享包级 sig 的回归测试。
//
// Go 同包所有文件共享符号表，sig 降级为包级 var，理应跨文件可见并读调用化。
// 修复前：跨文件 sig 因本文件 Bind==nil 未降级，编译出的 Go 把 Signal[T] 当普通值用。
// 修复后：契约快照携带包级 sig 清单，isSigRef 在 Bind==nil 时兜底补 ()；
//         本文件有声明（含遮蔽局部 var/param）时 Bind 优先，零回归。

import (
	"strings"
	"testing"
)

// TestScanPackageContracts_PackageSigs 验证快照收集了包级 sig 名，
// 且不把 struct 字段 sig / 局部 sig 误当包级 sig。
func TestScanPackageContracts_PackageSigs(t *testing.T) {
	srcA := `package main
sig count = 10
sig label = "hi"
type props struct {
    pub flag sig bool
}
func f() {
    local := 1
    _ = local
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA})
	if snap == nil {
		t.Fatal("nil snapshot")
	}
	if !snap.PackageSigs["count"] || !snap.PackageSigs["label"] {
		t.Fatalf("包级 sig 未收集: %v", snap.PackageSigs)
	}
	// struct 字段 sig 与局部变量不应进入包级清单。
	if snap.PackageSigs["flag"] {
		t.Fatal("struct 字段 sig 不应作为包级 sig")
	}
	if snap.PackageSigs["local"] {
		t.Fatal("局部变量不应作为包级 sig")
	}
}

// TestCrossFileSigReadWrite 验证跨文件 sig 读写被正确降级：
// a.gx 声明包级 sig，b.gx 裸读/裸写，产物应生成 count()/label(v)。
func TestCrossFileSigReadWrite(t *testing.T) {
	srcA := `package main
sig count = 10
sig label = "hi"
func main() { println(count, label) }
`
	srcB := `package main
func bump() {
    count = count + 1
    label = "changed"
    println(count, label)
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	res, err := CompileWithProjectContracts("b.gx", srcB, "github.com/robertpanvip/gox-core", nil, snap)
	if err != nil {
		t.Fatalf("compile b.gx: %v", err)
	}
	goSrc := res.GoSource
	// 读：count()/label()；写：count(...)/label(...)。
	if !strings.Contains(goSrc, "count()") {
		t.Errorf("跨文件 sig 读未降级为 count():\n%s", goSrc)
	}
	if !strings.Contains(goSrc, "label()") {
		t.Errorf("跨文件 sig 读未降级为 label():\n%s", goSrc)
	}
	if strings.Contains(goSrc, "count = count") {
		t.Errorf("跨文件 sig 写未降级(仍为普通赋值):\n%s", goSrc)
	}
}

// TestCrossFileSigShadowing 验证跨文件遮蔽：兄弟文件有同名包级 sig，
// 但本文件用局部 var/参数遮蔽时，局部变量不得被误判为 sig 而加 ()。
func TestCrossFileSigShadowing(t *testing.T) {
	srcA := `package main
sig count = 10
sig label = "hi"
func main() { println(count, label) }
`
	srcB := `package main
func f(count int) {
    count = count + 1
    println(count)
}
func g() {
    label := "local"
    label = label + "!"
    println(label)
    println(count, label)
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	res, err := CompileWithProjectContracts("b.gx", srcB, "github.com/robertpanvip/gox-core", nil, snap)
	if err != nil {
		t.Fatalf("compile b.gx: %v", err)
	}
	goSrc := res.GoSource
	// 遮蔽的 count（参数）与 label（局部 var）不得加 ()。
	if strings.Contains(goSrc, "count() =") || strings.Contains(goSrc, "count = count()") {
		t.Errorf("参数遮蔽的 count 被误判为 sig:\n%s", goSrc)
	}
	if strings.Contains(goSrc, "label() =") || strings.Contains(goSrc, "label = label()") {
		t.Errorf("局部遮蔽的 label 被误判为 sig:\n%s", goSrc)
	}
	// g() 末尾 println(count, label) 中 label 已被局部遮蔽，也应保持裸读。
	// 仅验证没有把局部赋值写成 sig 调用即可（上面两条），这里确保产物非空。
	if goSrc == "" {
		t.Fatal("empty GoSource")
	}
}

// TestCrossFileSigNoSnapshot 验证无快照时（单文件模式）行为不变：
// 本文件包级 sig 仍由 Bind 正常降级，不依赖跨文件清单。
func TestCrossFileSigNoSnapshot(t *testing.T) {
	src := `package main
sig count = 10
func main() { println(count) }
`
	res, err := Compile("main.gx", src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !strings.Contains(res.GoSource, "count()") {
		t.Errorf("单文件 sig 应正常降级:\n%s", res.GoSource)
	}
}

// TestCrossFileSigAndConstInJsx 验证 JSX 插值里的跨文件 sig/const 也正确降级。
// 这是 vidpeek 拆分实际踩到的坑：JSX 求值 getter 走 token 流路径，
// 跨文件名字在 resolver 查不到 binding，旧实现既不补 sig 的 () 也不做 const 的 p_ 改名。
func TestCrossFileSigAndConstInJsx(t *testing.T) {
	srcA := `package main
sig fullscreen = false
const C_BG = "#0b0b0d"
func main() {}
`
	srcB := `package main
func View() *scene.Instance {
    return <div bg={C_BG} opacity={fullscreen}/>
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	// 补 scene import（JSX 产物需要），走 CompileWithProjectContracts。
	srcBFull := "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n" + srcB[len("package main\n"):]
	res, err := CompileWithProjectContracts("b.gx", srcBFull, "github.com/robertpanvip/gox-core", nil, snap)
	if err != nil {
		t.Fatalf("compile b.gx jsx: %v", err)
	}
	goSrc := res.GoSource
	if !strings.Contains(goSrc, "p_C_BG") {
		t.Errorf("JSX 里跨文件 const 未降级为 p_C_BG:\n%s", goSrc)
	}
	if !strings.Contains(goSrc, "fullscreen()") {
		t.Errorf("JSX 里跨文件 sig 未补 () 取值:\n%s", goSrc)
	}
}

// TestCrossFileComponentNameCase 验证跨文件组件函数（Stage → p_Stage）与 struct 类型名
// （PopoverProps 保持原名）的取舍：BFunc 降级、BType 不降级。
// 回归 vidpeek 拆分：app.gx 调用 stage.gx 的 Stage 组件，必须降级为 p_Stage 才能链接。
func TestCrossFileComponentNameCase(t *testing.T) {
	srcA := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func Stage() *scene.Instance { return <div/> }
type StageProps struct { pub w string }
`
	srcB := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func View() *scene.Instance { return <div><Stage/></div> }
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	if snap.NameCase["Stage"] != "p_Stage" {
		t.Fatalf("组件函数 Stage 应收集降级 p_Stage，实际 %q", snap.NameCase["Stage"])
	}
	if _, ok := snap.NameCase["StageProps"]; ok {
		t.Fatal("struct 类型名 StageProps 不应进入 nameCase（跨文件按原名匹配）")
	}
}

// TestCrossFileVoidFuncInJsxLambda 验证 JSX 插值箭头函数调用跨文件无返回值函数时
// 仍生成 void lambda（func() {...}），不被误推成有返回值（如把参数字面量 4 推成 int）。
// 回归自 resolveTree(frag) 引入后 fragment 的 inferEngine 看不到宿主/兄弟文件函数声明。
func TestCrossFileVoidFuncInJsxLambda(t *testing.T) {
	srcA := `package main
sig threads = 4
func setThreads(n int) { threads = n }
func pick(e string) { println(e) }
func main() {}
`
	srcB := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func View() *scene.Instance {
    return <div onClick={() => setThreads(4)}><span onClick={() => pick("x")}>hi</span></div>
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	if !snap.PackageVoidFuncs["setThreads"] || !snap.PackageVoidFuncs["pick"] {
		t.Fatalf("跨文件无返回值函数未收集: %v", snap.PackageVoidFuncs)
	}
	res, err := CompileWithProjectContracts("b.gx", srcB, "github.com/robertpanvip/gox-core", nil, snap)
	if err != nil {
		t.Fatalf("compile b.gx: %v", err)
	}
	goSrc := res.GoSource
	if strings.Contains(goSrc, "func() int {return setThreads(4)}") ||
		strings.Contains(goSrc, "func() any {return pick(") {
		t.Errorf("void 箭头函数被误推成有返回值:\n%s", goSrc)
	}
	if !strings.Contains(goSrc, "func() {setThreads(4)}") {
		t.Errorf("未生成 void lambda func() {setThreads(4)}:\n%s", goSrc)
	}
	if res.InvalidGo {
		t.Errorf("产物不是合法 Go:\n%s", goSrc)
	}
}
