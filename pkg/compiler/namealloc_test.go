package compiler

import "testing"

func TestNameManagerAlloc(t *testing.T) {
	m := NewNameManager()
	if got := m.Alloc("app"); got != "app" {
		t.Fatalf("首次分配应为 base，得到 %q", got)
	}
	if got := m.Alloc("app"); got != "app2" {
		t.Fatalf("base 占用后应分配 base2，得到 %q", got)
	}
	if got := m.Alloc("app"); got != "app3" {
		t.Fatalf("连续冲突应递增后缀，得到 %q", got)
	}
	// 分配后立即占用：查询应命中
	if !m.IsUsed("app") || !m.IsUsed("app2") || !m.IsUsed("app3") {
		t.Fatalf("已分配名应登记为占用")
	}
	// 不同 base 互不干扰
	if got := m.Alloc("scene"); got != "scene" {
		t.Fatalf("不同 base 应从自身 base 开始，得到 %q", got)
	}
}

func TestNameManagerReserveThenAlloc(t *testing.T) {
	m := NewNameManager()
	// 源码已有变量 app / app2，生成时只占 app3
	m.ReserveAll("app", "app2")
	if got := m.Alloc("app"); got != "app3" {
		t.Fatalf("已占用 app/app2 后应分配 app3，得到 %q", got)
	}
}

func TestNameManagerReserveSkipsKeywordAndEmpty(t *testing.T) {
	m := NewNameManager()
	m.Reserve("")
	m.Reserve("func") // Go 关键字不参与冲突
	if m.IsUsed("") || m.IsUsed("func") {
		t.Fatalf("空串与关键字不应登记为占用")
	}
	if got := m.Alloc("func"); got != "func" {
		t.Fatalf("关键字不应阻塞分配，得到 %q", got)
	}
}

func TestNameManagerAllocNStart(t *testing.T) {
	m := NewNameManager()
	// base 空闲时直接返回 base，与 start 无关
	if got := m.AllocN("x", 10); got != "x" {
		t.Fatalf("base 空闲应得到 x，得到 %q", got)
	}
	// base 占用后按 start 起点找后缀：start<2 归一化为 2
	m2 := NewNameManager()
	m2.ReserveAll("x", "x1")
	if got := m2.AllocN("x", 1); got != "x2" {
		t.Fatalf("AllocN start=1 应得到 x2，得到 %q", got)
	}
	m3 := NewNameManager()
	m3.Reserve("x")
	if got := m3.AllocN("x", 10); got != "x10" {
		t.Fatalf("AllocN start=10 应得到 x10，得到 %q", got)
	}
}

func TestNameManagerReserveIdentsSkip(t *testing.T) {
	toks := New(`package main
func main() {
    app := 1
    _ = app
    scene.Render()
}`).AllTokens()
	m := NewNameManager()
	m.ReserveIdents(toks, nil)
	if !m.IsUsed("app") {
		t.Fatal("局部变量 app 应被登记为占用")
	}
	// skip 回调排除包名前缀 scene
	m2 := NewNameManager()
	m2.ReserveIdents(toks, func(i int, tk Token) bool {
		return tk.Text == "scene"
	})
	if m2.IsUsed("scene") {
		t.Fatal("skip 排除的 scene 不应占用")
	}
	if got := m2.Alloc("app"); got != "app2" {
		t.Fatalf("app 已占用应分配 app2，得到 %q", got)
	}
}

// TestNameManagerSharedAcrossUses 展示同一管理器可用于包名/变量名/函数名，
// 且占用名跨类别共享（同名只分配一次无冲突名）。
func TestNameManagerSharedAcrossUses(t *testing.T) {
	m := NewNameManager()
	m.Reserve("window") // 源码已有局部变量 window
	if got := m.Alloc("window"); got != "window2" { // 包别名
		t.Fatalf("包名与变量名冲突应分配 window2，得到 %q", got)
	}
	if got := m.Alloc("genD"); got != "genD" { // 函数名（无冲突）
		t.Fatalf("函数名无冲突应得到 base，得到 %q", got)
	}
	if got := m.Alloc("genD"); got != "genD2" { // 再生成同名函数
		t.Fatalf("函数名冲突应分配 genD2，得到 %q", got)
	}
}
