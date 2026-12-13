// frontend_context.go —— 统一前端上下文：一棵 AST + 一个 Resolver，多个消费者共享。
//
// 背景（评审 P0-A）：Parse 返回时已完成一次完整 Resolve，但生产编译链路里
// AstAnalysis（经 Diagnose）、Emitter（NewEmitCtx）、Diagnose 各自再 Resolve 一次，
// 一次编译最多触发四次全量语义解析。Resolver 的输出只依赖 AST（不依赖 imports /
// contracts，二者在 Analysis/Emit 层注入），因此可以安全地只构建一次并共享。
//
// 约束：
//   - 旧公开 API（Parse / Resolve / ResolveOf / NewEmitCtx / Diagnose）签名与行为
//     不变，内部委托到共享实现，外部调用点零改动。
//   - Resolver 只在建树后构建一次（挂到根节点 feCtx）；任何消费者不得触发第二次
//     全量 Resolve，只能读同一实例。
package compiler

import (
	"sync/atomic"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// FrontendContext 持有一棵解析完成的 AST 与其唯一的 Resolver。
// Root 经 ParseContext 建出后即只读；Resolver 已完成作用域/绑定/类型推断，
// 消费者（AstAnalysis / Emitter / Diagnose / gxcore）共享同一实例。
type FrontendContext struct {
	// Root 是解析完成的语法树根（NFile），含 View / Bind / InferredType 全部旁挂。
	Root *Node
	// Resolver 是 Root 唯一的语义解析结果（scope.go Resolve 的产物）。
	Resolver *Resolver
	// Source 是建树时的原始源码；经 Resolve(root) 手工解析的树此字段为空。
	Source string
}

// parseCountForTest 是测试专用计数钩子：parseOnly 每次建树 +1，供「一次
// NewQuery 恰好一次 Parse」等回归测试断言（见 gxcore 与本包的前端测试）。
// 用 atomic 原因同 resolveCountForTest：写在生产热路径，并发编译时普通 int
// 的 ++ 会被 -race 判定为 data race（评审 P1-2）。
var parseCountForTest atomic.Int64

// ParseCountForTest 返回累计建树次数（仅测试消费，配合差值断言）。
func ParseCountForTest() int { return int(parseCountForTest.Load()) }

// parseOnly 做不解析的建树：tokenize + parse + annotate，不做名字解析。
// 供 ParseContext 复用；Resolve 由调用方按需触发一次。
func parseOnly(src string) *Node {
	parseCountForTest.Add(1)
	toks := syntaxapi.New(src).AllTokens()
	p := &parser{toks: toks}
	root := p.parseFile()
	// 注入文件视图（保存原始源码，供位置/类型查询切片），再投影整棵树。
	root.View = &FileView{Source: src}
	annotate(root)
	return root
}

// ParseContext 从 GX 源码构建前端上下文：tokenize + parse + annotate + resolve
// 各执行一次。返回的 Root 与 Resolver 由 AstAnalysis / Emitter / Diagnose 共享，
// 是「一棵 AST、一套语义事实」的入口。
func ParseContext(src string) *FrontendContext {
	root := parseOnly(src)
	ctx := &FrontendContext{Root: root, Source: src}
	ctx.Resolver = resolveTree(root)
	root.feCtx = ctx
	return ctx
}

// CtxOf 从任意节点反查其所属树的前端上下文（沿 Parent 走到根）。
// 树未经 ParseContext/Resolve 处理时返回 nil。
func CtxOf(n *Node) *FrontendContext {
	if n == nil {
		return nil
	}
	root := n
	for root.Parent != nil {
		root = root.Parent
	}
	return root.feCtx
}

// resolverFor 返回节点所属树的 Resolver：优先取已挂载的共享实例（零成本），
// 否则补做一次解析并挂载。消费者一律经此取 Resolver，不得自行 Resolve。
func resolverFor(n *Node) *Resolver {
	if n == nil {
		return nil
	}
	if ctx := CtxOf(n); ctx != nil && ctx.Resolver != nil {
		return ctx.Resolver
	}
	return ResolveOf(n)
}
