package compiler

// external_type.go —— 建树阶段「外部包方法实参期望类型」的真实类型查询注入点。
//
// 设计铁律（延续 AST 只读 + 旁路生成）：类型在建树阶段（InferTypes → Resolve 之后）
// 查出来旁挂到节点 InferredType，emit 只读旁挂，不在 emit 期偷看 token、不读磁盘。
//
// 查询走 internal/typecheck 的 go/types 底座：数据源是可插拔的 typecheck.Lookup
// 纯函数（磁盘 DiskLookup / wasm embedstd.Lookup），服务端与浏览器共用同一份查询逻辑，
// 不 fork go list 子进程——故 js/wasm 可用。
//
// 注入协议：
//   - 默认注入磁盘查询器（开箱即用，服务端 examples/CLI 直接拿到真实类型）；
//   - wasm/IDE 侧在会话初始化时调 SetExternalTypeQuery(NewExternalTypeQuery(embedstd.Lookup()))
//     换成虚拟 FS 查询器；embedstd 数据未就绪时该 Lookup 返回 false → 自动回退文本法；
//   - 任何环节查不到（包缺失/签名不可信）都回退 compiler 的文本签名法，零行为回归。

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// ExternalTypeQuery 在建树阶段查外部包 ctorFn 构造的 receiver 上 methodName 方法
// 第 argIdx 个实参的期望类型文本（同包类型去限定，如 WindowConfig）。
// 第二返回值为 false 表示不可信/查不到，调用方应回退文本法。
type ExternalTypeQuery func(importPath, ctorFn, methodName string, argIdx int) (string, bool)

var (
	extTypeQueryMu sync.RWMutex
	// defaultLookup 缓存默认磁盘查询器的 Lookup，供 ResetExternalTypeQuery 重建 importer 时复用。
	defaultLookup                   = diskLookup()
	extTypeQuery  ExternalTypeQuery = NewExternalTypeQuery(defaultLookup)
)

// ResetExternalTypeQuery 重建默认磁盘查询器，丢弃其持有的持久 go/types 类型图。
//
// importer 为复用而持久缓存依赖包的类型图；当被查询包源码在会话内变更（依赖升级、
// 生成代码刷新）时，需要重建以取回新签名。重建后回退链自动生效：新 importer 为空，
// 首次查询会重新Check。并发安全——重建与查询经同一把 extTypeQueryMu 串行化。
//
// 注意：wasm/IDE 侧若注入了自定义查询器（embedstd.Lookup），重建默认查询器会
// 覆盖该注入；此类宿主应在源码变更后自行重新注入自己的查询器。
func ResetExternalTypeQuery() {
	fresh := NewExternalTypeQuery(defaultLookup)
	extTypeQueryMu.Lock()
	extTypeQuery = fresh
	extTypeQueryMu.Unlock()
}

// InvalidateExternalTypeCache 一次性使两条类型查询路径的缓存失效：
//   - syntaxapi 的文本签名/go list 目录缓存（按 importPath 定向，空串清全部）；
//   - compiler 的持久 go/types importer 类型图（全量重建）。
//
// 这是源码变更后的统一失效入口，调用方无需了解内部有两套缓存。并发安全。
func InvalidateExternalTypeCache(importPath string) {
	syntaxapi.InvalidateGoSigCache(importPath)
	ResetExternalTypeQuery()
}

// SetExternalTypeQuery 注入外部类型查询器。传 nil 表示关闭真实类型查询、纯走文本法
// （用于测试隔离或工具链不可用的环境）。并发安全。
func SetExternalTypeQuery(fn ExternalTypeQuery) {
	extTypeQueryMu.Lock()
	extTypeQuery = fn
	extTypeQueryMu.Unlock()
}

// currentExternalTypeQuery 返回当前注入的查询器（并发安全，供测试保存/恢复）。
func currentExternalTypeQuery() ExternalTypeQuery {
	extTypeQueryMu.RLock()
	defer extTypeQueryMu.RUnlock()
	return extTypeQuery
}

// queryExternalType 从当前注入的查询器取类型。并发安全；未注入时返回 false。
func queryExternalType(importPath, ctorFn, methodName string, argIdx int) (string, bool) {
	extTypeQueryMu.RLock()
	fn := extTypeQuery
	extTypeQueryMu.RUnlock()
	if fn == nil {
		return "", false
	}
	return fn(importPath, ctorFn, methodName, argIdx)
}

// NewExternalTypeQuery 用给定 Lookup 构造查询器（磁盘或 wasm 虚拟 FS 通用）。
// lookup 为 nil 时返回 nil（等价关闭）。内部持一个持久 Importer 复用类型图，
// 用互斥锁串行化访问——Importer 并发不安全，而建树/IDE 场景可能并发触发。
func NewExternalTypeQuery(lookup typecheck.Lookup) ExternalTypeQuery {
	if lookup == nil {
		return nil
	}
	imp := typecheck.NewImporter(lookup)
	var mu sync.Mutex
	return func(importPath, ctorFn, methodName string, argIdx int) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		return imp.MethodParamTypeByPath(importPath, ctorFn, methodName, argIdx)
	}
}

// diskLookup 构造服务端 Lookup：本仓库 gox 包从 module 根读源码、标准库从 GOROOT 读，
// 二者拼成完整闭包（对齐 embedstd 生成后的虚拟 FS 结构）。wasm 下 runtime.GOROOT()
// 通常为空或不含源码 → 返回 nil，查询器随之关闭、自动回退文本法。
func diskLookup() typecheck.Lookup {
	goroot := runtime.GOROOT()
	repo := repoRoot()
	if goroot == "" || repo == "" {
		return nil
	}
	const mod = "github.com/robertpanvip/gox-core/"
	std := typecheck.DiskLookup(filepath.Join(goroot, "src"), runtime.GOOS, runtime.GOARCH)
	gox := typecheck.FSRoot(os.DirFS(repo), func(p string) string {
		return strings.TrimPrefix(p, mod)
	}, runtime.GOOS, runtime.GOARCH)
	return func(p string) ([]typecheck.File, bool) {
		if strings.HasPrefix(p, mod) {
			return gox(p)
		}
		return std(p)
	}
}

// repoRoot 从当前工作目录向上找含 go.mod 的目录作为 module 根。
// 找不到返回空串（调用方据此关闭磁盘查询）。
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !st.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
