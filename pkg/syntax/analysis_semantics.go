// analysis_semantics.go —— 精简语义入口：只构建 GX 语义层（Analysis），
// 不跑任何 desugar/emit/诊断 pass。
//
// 背景：替代前端（pkg/frontast）用只读 AST 生成 GoSource/SourceMap，但下游
// （CLI/LSP/check）消费的 Result.Analysis 需要符号表 / 收窄事实 / 函数签名 /
// 命名类型别名。历史上 frontast 曾需跑完整 token 管线（含所有被丢弃的
// desugar + emit）只为拿到 Analysis；阶段 D 起生产已切到 frontast.AstAnalysis，
// 本入口仅作语法测试/对拍基准保留。
//
// 实证（zz_light_analysis_spike_test，2026-12-13）：Analysis 的语义字段
// （symbols/facts/guards/sigs/namedTypes/posToIdx）只在 Analyze() 与返回类型
// 推断中写入，后续 transform 只追加 diags，不改语义。因此把「Analyze 之前的
// token 形态」精确复现即可拿到等价语义查询能力，无需跑后续管线。
//
// 诊断不在此入口产生——由替代前端在 AST 上自行诊断并通过 MergeDiags 合入。
package syntax

// AnalyzeSemantics 从 GX 源码构建语义层（符号/收窄/函数签名/命名类型），
// 跳过所有代码生成与诊断 pass。供替代前端复用权威语义查询能力。
//
// token 变换序列严格对齐 compileWithoutFrontend 中 Analyze() 之前的形态：
//
//	collectAndStripFieldDefaults → 收集/降级 sig 字段 → Bind → stripDefaults
//	→ collectSignalTypes → transformSignals → Analyze → transformFuncReturnInfer
//
// 返回的 Analysis 自带「语义诊断」（返回类型推断失败 / 递归推断失败等，
// 由 transformFuncReturnInfer 产生）；token desugar 过程中的结构诊断
// （signal-deep-write / style-unknown-prop 等）不在此入口产生，调用方用
// MergeDiags 合入 AST 侧诊断。
func AnalyzeSemantics(src string) *Analysis {
	toks := New(src).AllTokens()
	collectAndStripFieldDefaults(toks)
	signalDecls := collectSignalFieldDecls(toks)
	buildSignalFieldTable(toks, signalDecls)
	toks = downgradeSignalFields(toks, signalDecls)
	bindings := Bind(toks)
	toks, _ = stripDefaults(toks)
	sigTypes := collectSignalTypes(toks)
	toks = transformSignals(toks, bindings)
	an := Analyze(toks)
	transformFuncReturnInfer(toks, an, bindings, sigTypes)
	return an
}
