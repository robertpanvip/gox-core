package typecheck

// methodsig_bykey_test.go —— 方法真实签名查询的守门测试（底座唯一实现）。
//
// MethodSignatureByPath 按 import path + 类型名 + 方法名返回 go/types 的真实签名，
// 供 gxcore 方法调用 hover 替换硬编码的空壳签名 `func (pkg.T) m()`。
// 覆盖：带参数/返回、指针接收者、别名接收者、方法不存在（decided=false）、
// 包加载失败（decided=false）。

import "testing"

// 带参数 + 返回：应给出完整签名，不是空壳 `func()`。
func TestMethodSignatureByParamsAndResult(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Thing int\nfunc (t Thing) DoWork(x int, y string) bool { return true }\n",
	}
	sig, decided := MethodSignatureByPath(byPathLookup(pkgs), "foo", "Thing", "DoWork")
	if !decided {
		t.Fatalf("decided=false, want true")
	}
	want := "func(x int, y string) bool"
	if sig != want {
		t.Fatalf("sig = %q, want %q", sig, want)
	}
}

// 指针接收者方法：也应能查到真实签名。
func TestMethodSignatureByPointerReceiver(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Thing struct{ n int }\nfunc (t *Thing) Set(n int) { t.n = n }\n",
	}
	sig, decided := MethodSignatureByPath(byPathLookup(pkgs), "foo", "Thing", "Set")
	if !decided {
		t.Fatalf("decided=false, want true")
	}
	if want := "func(n int)"; sig != want {
		t.Fatalf("sig = %q, want %q", sig, want)
	}
}

// 别名接收者：type Alias = Thing，查 Alias 的方法应解析到 Thing 的方法集。
func TestMethodSignatureByAliasReceiver(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Thing int\nfunc (t Thing) Do(x int) bool { return true }\ntype Alias = Thing\n",
	}
	sig, decided := MethodSignatureByPath(byPathLookup(pkgs), "foo", "Alias", "Do")
	if !decided {
		t.Fatalf("decided=false, want true")
	}
	if want := "func(x int) bool"; sig != want {
		t.Fatalf("sig = %q, want %q", sig, want)
	}
}

// pub 小写方法降级首字母大写：GX 源码 doWork → Go 的 DoWork，按原名也能查到。
func TestMethodSignatureByPubLowerName(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Thing int\nfunc (t Thing) DoWork(v int) string { return \"\" }\n",
	}
	// 传 GX 侧的小写方法名 doWork，应命中降级后的 DoWork。
	sig, decided := MethodSignatureByPath(byPathLookup(pkgs), "foo", "Thing", "doWork")
	if !decided {
		t.Fatalf("decided=false, want true (pub lower-name compat)")
	}
	if want := "func(v int) string"; sig != want {
		t.Fatalf("sig = %q, want %q", sig, want)
	}
}

// 方法不存在：decided=false，调用方回退硬编码文本。
func TestMethodSignatureByMissingMethod(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Thing int\nfunc (t Thing) Do() {}\n",
	}
	_, decided := MethodSignatureByPath(byPathLookup(pkgs), "foo", "Thing", "Missing")
	if decided {
		t.Fatalf("decided=true, want false (method missing)")
	}
}

// 包加载失败：decided=false。
func TestMethodSignatureByMissingPackage(t *testing.T) {
	_, decided := MethodSignatureByPath(byPathLookup(map[string]string{}), "foo", "Thing", "Do")
	if decided {
		t.Fatalf("decided=true, want false (package missing)")
	}
}
