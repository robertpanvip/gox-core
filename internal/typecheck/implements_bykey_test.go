package typecheck

// implements_bykey_test.go —— 统一类型判定的守门测试（以 typecheck 为唯一底座）。
//
// ImplementsByPath 是「按 import path + 类型名判定 implements」的底层入口，
// 供 gxcore 权威层委托。这些测试锁定它必须覆盖权威层此刻的全部语义：
// 同包别名等价、签名不符拒绝、泛型实例化按实参替换、跨包别名递归、失败 decided=false。

import "testing"

// byPathLookup 从一组虚拟包构造 Lookup（path → Go 源码文件）。
func byPathLookup(pkgs map[string]string) Lookup {
	return func(path string) ([]File, bool) {
		src, ok := pkgs[path]
		if !ok {
			return nil, false
		}
		return []File{{Name: path + ".go", Src: src}}, true
	}
}

// 同包别名等价：Alias=int，Impl.work(x Alias) 满足 Worker.work(x int)。
func TestImplementsByPathAlias(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Worker interface { work(x int) bool }\n" +
			"type Alias = int\ntype Impl int\nfunc (i Impl) work(x Alias) bool { return true }\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "foo", "Worker", "foo", "Impl")
	if !decided || !ok {
		t.Fatalf("ImplementsByPath(Worker,Impl) = %v,%v, want true,true", ok, decided)
	}
}

// 签名不符拒绝：Bad.work() 无参数，不满足 Worker.work(x int)。
func TestImplementsByPathSignatureMismatch(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Worker interface { work(x int) bool }\n" +
			"type Bad int\nfunc (b Bad) work() bool { return false }\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "foo", "Worker", "foo", "Bad")
	if !decided || ok {
		t.Fatalf("ImplementsByPath(Worker,Bad) = %v,%v, want false,true", ok, decided)
	}
}

// 泛型实例化按实参替换：IntBox=Box[int] 满足 Getter，StrBox=Box[string] 不满足。
func TestImplementsByPathGenericInstantiation(t *testing.T) {
	pkgs := map[string]string{
		"app": "package app\n\n" +
			"type Getter interface { get() int }\n" +
			"type Box[T any] struct { v T }\n" +
			"func (b Box[T]) get() T { return b.v }\n" +
			"type IntBox = Box[int]\ntype StrBox = Box[string]\n",
	}
	for _, c := range []struct {
		cand string
		want bool
	}{{"IntBox", true}, {"StrBox", false}} {
		ok, decided := ImplementsByPath(byPathLookup(pkgs), "app", "Getter", "app", c.cand)
		if !decided {
			t.Fatalf("ImplementsByPath(Getter,%s) 未判定", c.cand)
		}
		if ok != c.want {
			t.Errorf("ImplementsByPath(Getter,%s) = %v, want %v", c.cand, ok, c.want)
		}
	}
}

// 跨包别名递归：lib.Alias=int；app.Worker.work(x f.Alias) 被 Impl.work(x int) 满足，
// 但 Wrong.work(x f.Real) 不被满足（Real 是独立具名类型）。
func TestImplementsByPathCrossPackageAlias(t *testing.T) {
	pkgs := map[string]string{
		"mod.com/lib": "package lib\n\ntype Alias = int\ntype Real int\n",
		"mod.com/app": "package app\n\nimport f \"mod.com/lib\"\n" +
			"type Worker interface { work(x f.Alias) bool }\n" +
			"type Impl int\nfunc (i Impl) work(x int) bool { return true }\n" +
			"type Wrong int\nfunc (w Wrong) work(x f.Real) bool { return true }\n",
	}
	for _, c := range []struct {
		cand string
		want bool
	}{{"Impl", true}, {"Wrong", false}} {
		ok, decided := ImplementsByPath(byPathLookup(pkgs), "mod.com/app", "Worker", "mod.com/app", c.cand)
		if !decided {
			t.Fatalf("ImplementsByPath(Worker,%s) 未判定（递归 importer 失败）", c.cand)
		}
		if ok != c.want {
			t.Errorf("ImplementsByPath(Worker,%s) = %v, want %v", c.cand, ok, c.want)
		}
	}
}

// 失败安全：包不存在时用 decided=false 告诉调用方回退轻量判定。
func TestImplementsByPathUndecidedOnMissingPackage(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Impl int\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "foo", "Missing", "foo", "Impl")
	if decided || ok {
		t.Fatalf("接口类型不存在应 decided=false，得到 %v,%v", ok, decided)
	}
	ok, decided = ImplementsByPath(byPathLookup(pkgs), "nope", "Worker", "foo", "Impl")
	if decided || ok {
		t.Fatalf("包不存在应 decided=false，得到 %v,%v", ok, decided)
	}
}

// 指针接收者方法集：*T 的方法只在指针方法集，ImplementsByPath 须同时检查 T 与 *T。
func TestImplementsByPathPointerReceiver(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\ntype Worker interface { work() }\n" +
			"type Impl int\nfunc (i *Impl) work() {}\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "foo", "Worker", "foo", "Impl")
	if !decided || !ok {
		t.Fatalf("指针接收者应判为实现（检查 *T）：%v,%v", ok, decided)
	}
}

// code review P1-2：候选类型的嵌入成员缺失导致方法集不完整时，不能给权威 false。
// `type Impl struct{ missing.Base }` 中 Base 本应通过嵌入贡献 Run()，依赖缺失后
// 该方法不进方法集——若只检查现有方法集会误判"完整"并给出假权威 false。
func TestImplementsByPathEmbeddedMemberMissingUndecided(t *testing.T) {
	pkgs := map[string]string{
		"app": "package app\n\nimport \"example.com/missing\"\n" +
			"type Worker interface { Run() }\n" +
			"type Impl struct { missing.Base }\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "app", "Worker", "app", "Impl")
	if decided {
		t.Fatalf("嵌入成员依赖缺失时不应给权威结论，得到 ok=%v decided=%v", ok, decided)
	}
}

// 对照：嵌入成员完整且真的贡献了 Run()，应给出权威 true（不误伤正常嵌入）。
func TestImplementsByPathEmbeddedMemberCompleteDecided(t *testing.T) {
	pkgs := map[string]string{
		"example.com/base": "package base\n\ntype Base struct{}\nfunc (Base) Run() {}\n",
		"app": "package app\n\nimport \"example.com/base\"\n" +
			"type Worker interface { Run() }\n" +
			"type Impl struct { base.Base }\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "app", "Worker", "app", "Impl")
	if !decided || !ok {
		t.Fatalf("完整嵌入成员应判为实现：%v,%v", ok, decided)
	}
}
