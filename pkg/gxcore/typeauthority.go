package gxcore

// typeauthority.go —— 类型权威层的 gxcore 门面（docs/24 §10.23）。
//
// GX = Go 语法 + 语法糖，降级产物是等价的标准 Go 源码（compiler.Compile）。
// 既然 Go 类型系统本就是 GX 的类型系统，implements / 别名等价 / 泛型实例化的
// 「类型身份」判定统一由 internal/typecheck 的 go/types 底座承担——全仓唯一一套
// go/types 实现（Lookup 虚拟 FS + 递归 importer + 跨会话缓存，wasm 可用）。
//
// 本文件只保留 gxcore 的门面：
//   - 把 workspace 的 GX 文档现场降级成 Go 源码，构造 typecheck.Lookup；
//   - 委托 typecheck.ImplementsByPath 做身份判定；
//   - 权威层失败（decided=false）时调用方回退轻量签名图，零行为回归。
//
// 位置 / 导航仍由 gxcore 轻量图负责；权威层只回答「这两个类型是否等价/实现」。
// 对外 API（AuthorityImplements / authorityReady）签名与语义保持不变。

import (
	"sync"

	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// typeAuthority 是 Workspace 的门面，懒缓存降级后的 Go 源码，并发安全。
//
// P1-1：除源码缓存外，还持有一个持久 Importer（go/types 类型图）。此前每次
// AuthorityImplements/AuthorityMethodSignature 都经 gxLookup() 新建 Importer，
// 源码缓存虽命中但类型图全部重建。现在类型图跨查询复用：
//   - importer 内部会回调 gxLookup()，而 gxLookup() 持 mu 访问 goCache；为避免
//     importer 调用期间与源码缓存互相持锁，用独立的 impMu 串行化 importer 访问
//     （Importer 并发不安全），importer 调用期间不持 mu。
//   - Workspace 是不可变快照：源码变更 = 重建 Workspace = 新建 typeAuthority =
//     全新 Importer，旧类型图随旧快照一起释放，天然满足"变更即失效、跨工作区
//     不共享"的缓存协议。
type typeAuthority struct {
	w       *Workspace
	mu      sync.Mutex
	goCache   map[string][]typecheck.File // identity → 降级后的 Go 源文件（含失败否定的空切片）
	goPartial map[string]bool             // identity → 该包有文档降级失败被跳过（部分包）

	impMu    sync.Mutex             // 串行化 importer 访问（Importer 并发不安全）
	importer *typecheck.Importer    // 持久类型图，跨查询复用；nil 表示尚未创建
}

func newTypeAuthority(w *Workspace) *typeAuthority {
	return &typeAuthority{w: w, goCache: map[string][]typecheck.File{}, goPartial: map[string]bool{}}
}

// withImporter 在 impMu 保护下用持久 Importer 执行 fn，确保 Importer 访问串行化。
// 注意：importer 内部回调 gxLookup() 会取 mu，这里只持 impMu、不持 mu，故不死锁。
func (a *typeAuthority) withImporter(fn func(*typecheck.Importer)) {
	a.impMu.Lock()
	defer a.impMu.Unlock()
	if a.importer == nil {
		// completeness 回调报告某包是否有文档在降级时被跳过。srcImporter.Import
		// 在加载该包时会调用它并记入类型会话；只取 mu，不取 impMu，避免自锁。
		completeness := func(path string) bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return !a.goPartial[path]
		}
		a.importer = typecheck.NewImporterWithCompleteness(a.gxLookup(), completeness)
	}
	fn(a.importer)
}

// gxLookup 构造委托给 typecheck 底座所需的 Lookup：
// 按 import path / identity 找到 workspace 的 group，把该组每份 GX 文档降级成
// 标准 Go 源码。降级失败（非法 Go）的文档跳过；全部失败时返回 false，让
// typecheck.ImplementsByPath 给出 decided=false，调用方回退轻量图。
//
// 注意：GX 运行时注入包（signal/list/scene…）在工作区无源码，lookup 返回 false，
// typecheck 的 types.Config.Error 回调会收集但不中断——类型声明仍进 scope；
// 只要这些无关依赖没被卷进目标接口/候选的方法签名，implements 判定不受影响。
// 若目标签名确实引用了未解析依赖，P1-2 的可信度闸门会给 decided=false 回退轻量图。
func (a *typeAuthority) gxLookup() typecheck.Lookup {
	return func(path string) ([]typecheck.File, bool) {
		a.mu.Lock()
		files, cached := a.goCache[path]
		a.mu.Unlock()
		if cached {
			return files, len(files) > 0
		}

		g := a.resolveGroup(path)
		if g == nil || len(g.docs) == 0 {
			a.mu.Lock()
			a.goCache[path] = nil
			a.mu.Unlock()
			return nil, false
		}
		files = make([]typecheck.File, 0, len(g.docs))
		partial := false
		for _, d := range g.docs {
			res, err := compiler.Compile(d.URI, d.Src)
			if err != nil || res == nil || res.InvalidGo {
				partial = true // 任一文档降级失败 → 部分包，方法集不可信
				continue
			}
			files = append(files, typecheck.File{Name: d.URI, Src: res.GoSource})
		}
		a.mu.Lock()
		a.goCache[path] = files
		a.goPartial[path] = partial
		a.mu.Unlock()
		return files, len(files) > 0
	}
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

// AuthorityImplements 用统一 go/types 底座判定 cand 类型是否实现 iface 接口。
// 第二个返回值 decided=false 表示权威层不可用/失败，调用方应回退轻量匹配。
//
// 同时检查 T 与 *T：GX 轻量索引按方法名集合判定、不区分值/指针接收者，权威层
// 覆盖指针接收者方法集以保持等价语义（Go 中指针方法只在 *T 方法集）。
func (w *Workspace) AuthorityImplements(iface, cand typeKey) (bool, bool) {
	a := w.authority
	if a == nil {
		return false, false
	}
	var ok, decided bool
	a.withImporter(func(im *typecheck.Importer) {
		ok, decided = im.ImplementsByPath(iface.pkg, iface.name, cand.pkg, cand.name)
	})
	return ok, decided
}

// authorityReady 供诊断/测试：权威层是否能成功加载给定 identity 的包。
func (w *Workspace) authorityReady(identity string) bool {
	if w.authority == nil {
		return false
	}
	files, ok := w.authority.gxLookup()(identity)
	return ok && len(files) > 0
}

// AuthorityMethodSignature 用统一 go/types 底座取方法的真实签名文本（含参数类型
// 与返回类型），供方法调用 hover 替换硬编码空壳签名。decided=false 表示底座不可用，
// 调用方回退到自己的兜底文本，保证零行为回归。
func (w *Workspace) AuthorityMethodSignature(recv typeKey, method string) (sig string, decided bool) {
	a := w.authority
	if a == nil {
		return "", false
	}
	a.withImporter(func(im *typecheck.Importer) {
		sig, decided = im.MethodSignatureByPath(recv.pkg, recv.name, method)
	})
	return sig, decided
}
