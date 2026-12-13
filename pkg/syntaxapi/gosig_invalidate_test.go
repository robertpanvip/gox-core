package syntaxapi

// gosig_invalidate_test.go —— 外部 Go 包签名缓存失效入口的行为守护。
//
// 验证 InvalidateGoSigCache 的两种模式：
//  1. 空 importPath 全量清空三套缓存；
//  2. 非空 importPath 仅定向清除该包，其他包缓存不受影响。

import "testing"

func TestInvalidateGoSigCacheAll(t *testing.T) {
	// 手动填充三套缓存，模拟一次真实查询后的状态。
	const (
		ip  = "github.com/robertpanvip/gox-core/runtime/app"
		dir = "/fake/app"
	)
	listDirCache.Store(ip, dir)
	funcSigCache.Store(dir, map[string][]string{"Open": {"WindowConfig"}})
	pkgTypeInfoCache.Store(dir, &pkgTypeInfo{})

	InvalidateGoSigCache("")

	if _, ok := listDirCache.Load(ip); ok {
		t.Fatal("listDirCache not cleared by full invalidation")
	}
	if _, ok := funcSigCache.Load(dir); ok {
		t.Fatal("funcSigCache not cleared by full invalidation")
	}
	if _, ok := pkgTypeInfoCache.Load(dir); ok {
		t.Fatal("pkgTypeInfoCache not cleared by full invalidation")
	}
}

func TestInvalidateGoSigCacheScoped(t *testing.T) {
	const (
		ipA  = "example.com/a"
		dirA = "/fake/a"
		ipB  = "example.com/b"
		dirB = "/fake/b"
	)
	// 填两份包的缓存。
	listDirCache.Store(ipA, dirA)
	funcSigCache.Store(dirA, map[string][]string{"A": {"int"}})
	pkgTypeInfoCache.Store(dirA, &pkgTypeInfo{})
	listDirCache.Store(ipB, dirB)
	funcSigCache.Store(dirB, map[string][]string{"B": {"string"}})
	pkgTypeInfoCache.Store(dirB, &pkgTypeInfo{})
	defer InvalidateGoSigCache("") // 清理，避免污染其他测试

	// 只失效 A。
	InvalidateGoSigCache(ipA)

	if _, ok := listDirCache.Load(ipA); ok {
		t.Fatal("scoped invalidation removed wrong listDirCache entry (A)")
	}
	if _, ok := funcSigCache.Load(dirA); ok {
		t.Fatal("scoped invalidation removed wrong funcSigCache entry (A)")
	}
	if _, ok := pkgTypeInfoCache.Load(dirA); ok {
		t.Fatal("scoped invalidation removed wrong pkgTypeInfoCache entry (A)")
	}
	// B 必须保留。
	if _, ok := listDirCache.Load(ipB); !ok {
		t.Fatal("scoped invalidation dropped untouched listDirCache entry (B)")
	}
	if _, ok := funcSigCache.Load(dirB); !ok {
		t.Fatal("scoped invalidation dropped untouched funcSigCache entry (B)")
	}
	if _, ok := pkgTypeInfoCache.Load(dirB); !ok {
		t.Fatal("scoped invalidation dropped untouched pkgTypeInfoCache entry (B)")
	}
}
