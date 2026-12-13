// analyzer.go —— GX 语义查询的公共接口契约。
//
// 背景：syntax.Analysis（token 流语义层）正被 compiler.AstAnalysis（AST 语义层）
// 取代。二者的对外查询能力一致——这一致性由阶段 0 冻结的契约快照
// （compiler/analysis_contract_test.go 的 golden）保证。
//
// 本接口把这份查询契约定为中立契约：syntax / compiler / check / module / LSP
// 都只依赖本接口，不依赖任一具体实现。这样阶段 D 切换实现时调用点零改动，
// 阶段 F 删除 syntax 包时本接口仍留在中立包，不受影响。
package syntaxapi

// Analyzer 是 GX 语义查询契约。所有方法均为只读查询（除 MergeDiags 按 Code
// 去重合入外部诊断）。坐标类方法有两套：token 下标（AtTok/TypeAt 系列，内部
// 使用）与 GX 行列（AtGx 系列，跨 sourcemap 的消费方使用）。
type Analyzer interface {
	// 函数签名索引
	FuncSig(name string) (FuncSig, bool)
	FuncSigAtTok(idx int) (FuncSig, bool)
	FuncSigAtGx(line, col int) (FuncSig, bool)

	// 类型查询（token 下标驱动）
	TypeAtGx(name string, line, col int) (Type, bool)
	TypeAt(name string, idx int) Type
	TypeAtShadowed(name string, idx int) Type

	// 守卫 / else 收窄（源码位置驱动）
	GuardAt(p Pos) (Guard, bool)
	ElseShadowAt(p Pos) (ElseShadow, bool)

	// 诊断
	Diagnostics() []GXDiagnostic
	MergeDiags(diags []GXDiagnostic)

	// 符号与命名类型
	Symbols() []Symbol
	NamedType(name string) (Type, bool)
}
