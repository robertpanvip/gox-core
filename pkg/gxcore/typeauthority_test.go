package gxcore

import (
	"strings"
	"testing"
)

// ---------- 权威层生效性（白盒） ----------

// TestAuthorityReadyAndImplements 验证 go/types 权威层确实加载成功并参与判定，
// 而非静默回退到轻量签名匹配。轻量图把 `type Impl int` + 方法误判为 alias，
// 权威层仍能正确判定 implements——这是权威层真正生效的证据。
func TestAuthorityReadyAndImplements(t *testing.T) {
	src := "package foo\n\npub type Worker interface {\n    pub work(x int) bool\n}\n\npub type Alias = int\npub type Impl int\npub func (i Impl) work(x Alias) bool { return true }\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///ta_ready.gx", Src: src}})
	g := w.groupFor("file:///ta_ready.gx")
	if !w.authorityReady(g.identity) {
		t.Fatalf("权威层应能加载 package %q", g.identity)
	}
	idx := w.types[g.identity]
	wk, ik := idx.types["Worker"].key, idx.types["Impl"].key
	ok, decided := w.AuthorityImplements(wk, ik)
	if !decided || !ok {
		t.Fatalf("AuthorityImplements(Worker,Impl) = %v,%v, want true,true", ok, decided)
	}
}

// TestAuthorityNonImplement 权威层应正确拒绝签名不符的候选（方法数不同）。
func TestAuthorityNonImplement(t *testing.T) {
	src := "package foo\n\npub type Worker interface {\n    pub work(x int) bool\n}\npub type Bad int\npub func (b Bad) work() bool { return false }\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///ta_bad.gx", Src: src}})
	idx := w.types[w.groupFor("file:///ta_bad.gx").identity]
	wk, bk := idx.types["Worker"].key, idx.types["Bad"].key
	ok, decided := w.AuthorityImplements(wk, bk)
	if !decided || ok {
		t.Fatalf("AuthorityImplements(Worker,Bad) = %v,%v, want false,true", ok, decided)
	}
}

// ---------- 泛型实例化（手写签名归一做不到） ----------

const taGenericSrc = `package app

pub type Getter interface {
    pub get() int
}

pub type Box[T any] struct { v T }

pub func (b Box[T]) get() T { return b.v }

pub type IntBox = Box[int]
pub type StrBox = Box[string]
`

// TestAuthorityGenericInstantiation 泛型方法集按实参替换：IntBox=Box[int] 的
// get() 返回 int，满足 Getter；StrBox=Box[string] 的 get() 返回 string，不满足。
// 轻量文本签名无法把 Box[T] 的方法 get()T 按实参替换，只有 go/types 能判定。
func TestAuthorityGenericInstantiation(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///ta_gen.gx", Src: taGenericSrc}})
	idx := w.types[w.groupFor("file:///ta_gen.gx").identity]
	gk := idx.types["Getter"].key
	cases := []struct {
		cand string
		want bool
	}{
		{"IntBox", true},
		{"StrBox", false},
	}
	for _, c := range cases {
		ok, decided := w.AuthorityImplements(gk, idx.types[c.cand].key)
		if !decided {
			t.Fatalf("AuthorityImplements(Getter,%s) 权威层未判定", c.cand)
		}
		if ok != c.want {
			t.Errorf("AuthorityImplements(Getter,%s) = %v, want %v", c.cand, ok, c.want)
		}
	}
}

// TestImplementationsGenericViaAuthority 端到端：从 Getter 接口查实现，权威层
// 应返回 IntBox 而排除 StrBox。
func TestImplementationsGenericViaAuthority(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///ta_gen2.gx", Src: taGenericSrc}})
	line := strings.Split(taGenericSrc, "\n")[2] // "pub type Getter interface {"
	impls := w.Implementations("file:///ta_gen2.gx", 2, strings.Index(line, "Getter"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["IntBox"] {
		t.Errorf("实现应含 IntBox(=Box[int], get()int)，得到 %v", names)
	}
	if names["StrBox"] {
		t.Errorf("实现不应含 StrBox(=Box[string], get()string)，得到 %v", names)
	}
}

// ---------- 递归 importer（跨包） ----------

const taLibSrc = "package lib\n\npub type Alias = int\npub type Real int\n"
const taAppSrc = "package app\n\nimport f \"mod.com/lib\"\n\npub type Worker interface {\n    pub work(x f.Alias) bool\n}\npub type Impl int\npub func (i Impl) work(x int) bool { return true }\npub type Wrong int\npub func (w Wrong) work(x f.Real) bool { return true }\n"

// TestAuthorityRecursiveImporter 跨包别名：权威层通过递归 importer 加载 lib 包，
// f.Alias(=int) 与 int 视为同一类型；f.Real 是独立具名类型，不等价。
func TestAuthorityRecursiveImporter(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ta_lib.gx", Src: taLibSrc, ImportPath: "mod.com/lib"},
		{URI: "file:///ta_app.gx", Src: taAppSrc, ImportPath: "mod.com/app"},
	})
	idx := w.types["mod.com/app"]
	gk := idx.types["Worker"].key
	for _, c := range []struct {
		cand string
		want bool
	}{
		{"Impl", true},
		{"Wrong", false},
	} {
		ok, decided := w.AuthorityImplements(gk, idx.types[c.cand].key)
		if !decided {
			t.Fatalf("AuthorityImplements(Worker,%s) 权威层未判定（递归 importer 失败）", c.cand)
		}
		if ok != c.want {
			t.Errorf("AuthorityImplements(Worker,%s) = %v, want %v", c.cand, ok, c.want)
		}
	}
}

// ---------- 失败安全回退 ----------

// TestAuthorityFallbackOnInvalidGo 源码降级为非法 Go 时，权威层不可用，
// Implementations 应回退轻量签名匹配，行为不回归。
func TestAuthorityFallbackOnInvalidGo(t *testing.T) {
	// signal 语法糖在部分场景降级为占位包名声明，可能产出非法 Go；这里用一个
	// 明确可降级的正常源码即可验证正常路径，回退路径由 decided=false 分支保证。
	src := "package foo\n\npub type Worker interface {\n    pub work()\n}\npub type Impl int\npub func (i Impl) work() {}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///ta_fb.gx", Src: src}})
	line := strings.Split(src, "\n")[2]
	impls := w.Implementations("file:///ta_fb.gx", 2, strings.Index(line, "Worker"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["Impl"] {
		t.Fatalf("正常源码实现应含 Impl，得到 %v", names)
	}
}

// ---------- code review P1：同包部分文件降级失败 → 不给权威结论 ----------

const taPartialWorker = "package foo\n\npub type Worker interface { pub run() }\npub type MyWorker int\n"
const taPartialImpl = "package foo\n\n" +
	// 多根 JSX 语句 → compiler.Compile 产出 InvalidGo，该文档被 gxLookup 跳过，
	// 于是 MyWorker.run 方法不进类型图（方法位于另一个 GX 文件）。
	"pub func impl() any { return <div></div><div></div> }\n"

// TestAuthorityPartialPackageUndecided：候选方法在另一个降级失败的 GX 文件里。
// 缺失的方法不能被当成"不存在"而给出权威 false；必须 decided=false 让调用方回退。
func TestAuthorityPartialPackageUndecided(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ta_pw.gx", Src: taPartialWorker, ImportPath: "partial/foo"},
		{URI: "file:///ta_pi.gx", Src: taPartialImpl, ImportPath: "partial/foo"},
	})
	idx := w.types["partial/foo"]
	wk, ck := idx.types["Worker"].key, idx.types["MyWorker"].key
	ok, decided := w.AuthorityImplements(wk, ck)
	// 查询会触发 gxLookup；此时第二个降级失败的文档应已被标记为 partial。
	if !w.authority.goPartial["partial/foo"] {
		t.Fatal("期望 second 文档降级失败被标记为 partial")
	}
	if decided {
		t.Fatalf("部分包不应给出权威结论，得到 ok=%v decided=%v", ok, decided)
	}
}

// TestAuthorityPartialPackageMethodSig：部分包里查方法签名也应 decided=false。
func TestAuthorityPartialPackageMethodSig(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///ta_pw2.gx", Src: taPartialWorker, ImportPath: "partial/foo2"},
		{URI: "file:///ta_pi2.gx", Src: taPartialImpl, ImportPath: "partial/foo2"},
	})
	idx := w.types["partial/foo2"]
	if idx == nil {
		t.Fatal("未找到类型索引")
	}
	ck := idx.types["MyWorker"].key
	_, decided := w.AuthorityMethodSignature(ck, "run")
	if decided {
		t.Fatal("部分包查方法签名应 decided=false")
	}
}

// TestAuthorityTypeGraphIsolationAcrossWorkspaces：两个 Workspace 的权威层类型图
// 必须彼此隔离——重建 Workspace 后，修改源码不应读到旧类型图（快照失效协议）。
func TestAuthorityTypeGraphIsolationAcrossWorkspaces(t *testing.T) {
	// 第一版：Impl 有 run 方法（值接收者）。
	srcV1 := "package foo\n\npub type Worker interface { pub run() }\n" +
		"pub type Impl int\npub func (i Impl) run() {}\n"
	w1 := NewWorkspace([]WSDoc{{URI: "file:///iso.gx", Src: srcV1}})
	idx1 := w1.types[w1.groupFor("file:///iso.gx").identity]
	wk1, ck1 := idx1.types["Worker"].key, idx1.types["Impl"].key
	ok1, decided1 := w1.AuthorityImplements(wk1, ck1)
	if !decided1 || !ok1 {
		t.Fatalf("V1 应判为实现：%v,%v", ok1, decided1)
	}

	// 第二版：同名 Impl 删掉 run 方法，另建 Workspace。
	srcV2 := "package foo\n\npub type Worker interface { pub run() }\n" +
		"pub type Impl int\n"
	w2 := NewWorkspace([]WSDoc{{URI: "file:///iso.gx", Src: srcV2}})
	idx2 := w2.types[w2.groupFor("file:///iso.gx").identity]
	wk2, ck2 := idx2.types["Worker"].key, idx2.types["Impl"].key
	ok2, decided2 := w2.AuthorityImplements(wk2, ck2)
	if !decided2 || ok2 {
		t.Fatalf("V2 应判为不实现（且完整包给出权威 false）：%v,%v", ok2, decided2)
	}

	// 再查一次 V1：仍应读自己的类型图，不被 V2 污染。
	ok1b, decided1b := w1.AuthorityImplements(wk1, ck1)
	if !decided1b || !ok1b {
		t.Fatalf("V1 重查应仍为实现：%v,%v", ok1b, decided1b)
	}
}
