// frontend.go —— 可插拔前端钩子：让生产编译入口可在不改动任何调用点的前提下
// 切换到替代前端（如 pkg/frontast 的只读 AST 前端）。
//
// 设计：compiler.Compile* 的全部公开入口最终汇聚到 compileWithModeContracts。
// 在该函数最顶部检查 activeFrontend：非 nil 即委托，nil 时走既有 token 流管线。
// 生产入口（CLI/LSP/CABI）默认通过 frontast.InstallDefaultFrontend 装 AST 前端；
// 库直用与单元测试不装钩子，保持旧管线零回归。
// 钩子类型是函数值而非接口，避免 compiler 反向 import frontast 造成循环依赖。
package gxsyntax

// CompileFrontend 是与 compileWithModeContracts 同签名的编译前端。
type CompileFrontend func(file, src, module string, imports map[string]ImportInfo, contracts *PackageContracts) (*Result, error)

var activeFrontend CompileFrontend

// SetFrontend 安装编译前端。传入 nil 恢复默认 token 流管线。
// 非并发安全：应在程序初始化阶段（首个 Compile 之前）调用一次。
func SetFrontend(f CompileFrontend) { activeFrontend = f }

// FrontendInstalled 报告当前是否安装了替代前端。
func FrontendInstalled() bool { return activeFrontend != nil }

// CompileWithoutFrontend 绕过钩子直接走原始 token 流管线。供替代前端复用权威
// 语义层（Result.Analysis）时调用，避免委托递归。
func CompileWithoutFrontend(file, src, module string, imports map[string]ImportInfo, contracts *PackageContracts) (*Result, error) {
	return compileWithoutFrontend(file, src, module, imports, contracts)
}
