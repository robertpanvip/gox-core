package gxcore

// typeauthority.go —— go/types 类型权威层（docs/24 §10.23）。
//
// GX = Go 语法 + 语法糖，降级产物是等价的标准 Go 源码（compiler.Compile）。
// 既然 Go 类型系统本就是 GX 的类型系统，本层把 workspace 的文档按单文件降级、
// 交给 go/types 做**类型身份**判定（接口实现、别名等价、泛型实例化、类型等价），
// 弥补轻量类型图按文本归一无法覆盖的语义（如 `type A = B` 与 B 的完全等价、
// `Box[int]` 的方法集按实参替换）。
//
// 设计原则：
//   - 权威层只做「类型身份判定」，位置/导航仍由 gxcore 的轻量图负责；
//   - 懒加载 + 缓存 + 并发安全（LSP 并发调用），按 identity 缓存 go/types.Package；
//   - importer 递归：GX 包从 workspace 源码现场降级 Check，std/外部包回退
//     importer.Default；找不到依赖时 Check 带 Error 回调容忍，仍产出可用 Package；
//   - 任何失败（降级非法、依赖缺失、类型查不到）返回 decided=false，调用方安全
//     回退轻量签名匹配，零行为回归。
//
// 注意：拼接源码含多个 package clause，直接降级非法；必须按 g.docs 单文档分别
// 降级，再作为同包多文件一起 Check（go/types 标准用法）。

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"sync"
	"unicode"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// typeAuthority 是 Workspace 的 go/types 权威层，懒加载、并发安全、可选。
type typeAuthority struct {
	w       *Workspace
	fset    *token.FileSet
	imp     *gxImporter
	mu      sync.Mutex
	pkgs    map[string]*types.Package // 缓存：identity/import-path → Check 出的包
	loading map[string]bool           // 防递归环
	failed  map[string]bool           // 加载失败（避免反复重试）
	std     types.Importer            // 标准库/已安装包回退
}

func newTypeAuthority(w *Workspace) *typeAuthority {
	a := &typeAuthority{
		w:       w,
		fset:    token.NewFileSet(),
		pkgs:    map[string]*types.Package{},
		loading: map[string]bool{},
		failed:  map[string]bool{},
		std:     importer.Default(),
	}
	a.imp = &gxImporter{auth: a}
	return a
}

// gxImporter 实现 types.Importer：GX 包从 workspace 源码降级 Check，
// 其余（std/GOROOT/三方）回退 importer.Default。
type gxImporter struct {
	auth *typeAuthority
}

func (imp *gxImporter) Import(path string) (*types.Package, error) {
	if p := imp.auth.loadPackage(path); p != nil {
		return p, nil
	}
	if p, err := imp.auth.std.Import(path); err == nil {
		return p, nil
	}
	return nil, fmt.Errorf("gx authority: unresolved import %q", path)
}

// resolveGroup 把 import path / identity 解析到 workspace 的 group。
// 优先 identity 精确匹配，再完整 import 路径，最后路径末段（兼容旧调用）。
func (a *typeAuthority) resolveGroup(path string) *wsGroup {
	if g := a.w.groups[path]; g != nil {
		return g
	}
	if g := a.w.byImportPath[path]; g != nil {
		return g
	}
	return a.w.groupForImportPath(path)
}

// loadPackage 加载（并缓存）一个 GX 包的 go/types.Package。
// 返回 nil 表示不可用；失败结果会被缓存，避免同一坏包反复降级 Check。
func (a *typeAuthority) loadPackage(path string) (pkg *types.Package) {
	a.mu.Lock()
	if p := a.pkgs[path]; p != nil {
		a.mu.Unlock()
		return p
	}
	if a.failed[path] || a.loading[path] {
		a.mu.Unlock()
		return nil
	}
	a.loading[path] = true
	a.mu.Unlock()

	ok := false
	func() {
		// Check 内部会递归调用 importer.Import → loadPackage，可能 panic；兜住后
		// 按失败处理，绝不让权威层把 LSP 打崩。
		defer func() { _ = recover() }()
		g := a.resolveGroup(path)
		if g == nil || len(g.docs) == 0 {
			return
		}
		files := make([]*ast.File, 0, len(g.docs))
		for _, d := range g.docs {
			res, err := compiler.Compile(d.URI, d.Src)
			if err != nil || res == nil || res.InvalidGo {
				continue
			}
			af, perr := parser.ParseFile(a.fset, d.URI, res.GoSource, 0)
			if perr != nil {
				continue
			}
			files = append(files, af)
		}
		if len(files) == 0 {
			return
		}
		conf := types.Config{
			Importer: a.imp,
			// GX 注入的运行时包（signal/list/vdom…）在工作区无源码、std 也无此包，
			// 相关 import 解析失败；但只要 Error 收集而不中断，接口/类型声明仍进
			// scope，Implements 判定不受这些无关依赖影响。
			Error: func(error) {},
		}
		p, _ := conf.Check(g.identity, a.fset, files, nil)
		if p != nil {
			pkg = p
			ok = true
		}
	}()

	a.mu.Lock()
	a.loading[path] = false
	if ok {
		a.pkgs[path] = pkg
	} else {
		a.failed[path] = true
		pkg = nil
	}
	a.mu.Unlock()
	return pkg
}

// lookupTypeName 在包 scope 查类型名。GX 的 pub 声明降级时首字母大写，
// 故先按原名查、再按大写首字母查，双向覆盖。
func lookupTypeName(p *types.Package, name string) types.Object {
	if p == nil || name == "" {
		return nil
	}
	if o := p.Scope().Lookup(name); o != nil {
		return o
	}
	r := []rune(name)
	if len(r) > 0 && unicode.IsLower(r[0]) {
		r[0] = unicode.ToUpper(r[0])
		if o := p.Scope().Lookup(string(r)); o != nil {
			return o
		}
	}
	return nil
}

// AuthorityImplements 用 go/types 判定 cand 类型是否实现 iface 接口。
// 第二个返回值 decided=false 表示权威层不可用/失败，调用方应回退轻量匹配。
//
// 同时检查 T 与 *T：GX 轻量索引按方法名集合判定、不区分值/指针接收者，权威层
// 覆盖指针接收者方法集以保持等价语义（Go 中指针方法只在 *T 方法集）。
func (w *Workspace) AuthorityImplements(iface, cand typeKey) (bool, bool) {
	a := w.authority
	if a == nil {
		return false, false
	}
	ip := a.loadPackage(iface.pkg)
	if ip == nil {
		return false, false
	}
	cp := a.loadPackage(cand.pkg)
	if cp == nil {
		return false, false
	}
	iObj := lookupTypeName(ip, iface.name)
	cObj := lookupTypeName(cp, cand.name)
	if iObj == nil || cObj == nil {
		return false, false
	}
	ifaceType, ok := iObj.Type().Underlying().(*types.Interface)
	if !ok {
		return false, false
	}
	ct := cObj.Type()
	if types.Implements(ct, ifaceType) {
		return true, true
	}
	if basicOK(ct) && types.Implements(types.NewPointer(ct), ifaceType) {
		return true, true
	}
	return false, true
}

// basicOK 排除无法取指针的类型（如接口自身、类型参数未实例化等）。
func basicOK(t types.Type) bool {
	if t == nil {
		return false
	}
	if _, isIface := t.Underlying().(*types.Interface); isIface {
		return false
	}
	// 未实例化的泛型类型（TypeParams.Len()>0）不能取指针做 Implements，跳过。
	if named, ok := t.(*types.Named); ok && named.TypeParams() != nil && named.TypeParams().Len() > 0 {
		return false
	}
	return true
}

// authorityReady 供诊断/测试：权威层是否能成功加载给定 identity 的包。
func (w *Workspace) authorityReady(identity string) bool {
	if w.authority == nil {
		return false
	}
	return w.authority.loadPackage(identity) != nil
}
