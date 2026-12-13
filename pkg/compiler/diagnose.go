// diagnose.go —— compiler 的只读诊断通道（旁路，不改树、不碰生成产物）。
//
// 背景：旧 compiler 对「用了却没导入的组件」不报错，直接生成 Button(...) 交给
// Go 类型检查器；compiler 此前连组件调用都不生成（原样透传），更没有诊断。
// 本文件补上这个能力：大写 / 含 '.' 的标签一律按【组件库组件】识别，本文件
// 既无同名声明、也无任何 import 时给出带坐标诊断。
//
// 口径（单文件保守）：
//   - 小写原生元素（div/span/path…）走 runtime/scene 预置的强类型 Props 契约，
//     不是组件，不参与本诊断（它们已在建树期按具体节点类型强类型化）。
//   - <For> 等内置控制组件豁免——它们是语言内建 opcode，不是组件库组件。
//   - 组件名在本文件有声明（func/type/var/const）或有 import（别名/包名）→ 不报。
//   - 本文件存在任意 import → 不报（保守，避免把经 import 引入、本文件无法
//     静态判定的组件误报；宁可漏报也不误伤）。
//   - 否则报 jsx-comp-undeclared。
//
// 严格只读：Diagnose 不修改任何节点、不污染 Print(Parse(src))，也不影响
// GenerateGoFromTree 的字符串产物。组件 Props 的字段级强类型校验属于后续切片
// （需注入组件库契约），本通道只负责「组件是否已声明/可导入」这一层。
package compiler

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Diag 是 compiler 的一条只读诊断。
type Diag struct {
	Code    string        // 稳定诊断码，如 "jsx-comp-undeclared"
	Message string        // 可读消息（含修法提示）
	Pos     syntaxapi.Pos // GX 源码坐标（行/列/偏移）
}

// DiagSeed 是建树期就地捕获的诊断候选：只有码 + 消息，坐标在建树期拿不到
// （JSX 整块是单个 token，块内属性/子节点无独立 Pos），由 Diagnose 收集时
// 统一补 NJsx token 坐标（与既有 jsx-comp-undeclared 口径一致）。
type DiagSeed struct {
	Code    string
	Message string
}

// Diagnose 对 root 做单文件保守诊断，返回诊断列表（只读，不修改树）。
// 当前覆盖：未声明 / 未导入的 JSX 组件；<For each> 非列表类型（for-not-list）。
//
// Resolver 复用：优先取根节点已挂载的共享 Resolver（frontend_context.go），
// 仅当树未经解析时才补做一次全量 Resolve，避免编译链路重复语义解析。
func Diagnose(root *Node) []Diag {
	if root == nil {
		return nil
	}
	return diagnoseTree(root, resolverFor(root))
}

// DiagnoseWithContext 在给定的前端上下文上做诊断：与 Emitter / AstAnalysis 共享
// 同一棵树与同一个 Resolver。等价于 Diagnose(ctx.Root)，但明确表达共享意图。
func DiagnoseWithContext(ctx *FrontendContext) []Diag {
	if ctx == nil || ctx.Root == nil {
		return nil
	}
	return diagnoseTree(ctx.Root, ctx.Resolver)
}

// diagnoseTree 是 Diagnose 的实现主体，接受外部注入的 Resolver。
func diagnoseTree(root *Node, r *Resolver) []Diag {
	declared, hasImport := collectFileSymbols(root)
	var out []Diag
	walk(root, func(n *Node) bool {
		if n.Kind == NJsx && n.JsxInfo != nil {
			collectCompDiags(n, n.JsxInfo, declared, hasImport, &out)
			collectForDiags(n, n.JsxInfo, r, &out)
			// 建树期就地捕获的形态诊断（attr-unknown / attr-unsupported /
			// event-handler-signature / jsx-control-statement / jsx-block-comment）。
			collectTreeIssues(n, n.JsxInfo, &out)
		}
		// 语句层建树期诊断（NReturn 的 jsx-multi-root / jsx-return-if）。
		for _, seed := range n.Issues {
			out = append(out, Diag{Code: seed.Code, Message: seed.Message, Pos: n.Tok.Pos})
		}
		return true
	})
	// 补齐 compiler 侧其余诊断（sig 安全 / 词法 / is 守卫 / 契约冲突）。
	collectMoreDiags(root, r, &out)
	return out
}

// collectForDiags 对 <For> 的 each 表达式做 for-not-list 诊断（对齐 compiler
// .reportForNotList）：根标识符类型静态可判为 map / string / 返回 map 的函数时报错。
// 严格保守——类型拿不到或判不出（如切片 getter、未知类型）一律不报，避免误伤。
func collectForDiags(owner *Node, info JsxNodeI, r *Resolver, out *[]Diag) {
	if r == nil || info.ElemName() != "For" {
		return
	}
	for _, a := range info.ElemAttrs() {
		if a.Name != "each" || a.Kind != JsxAttrExpr {
			continue
		}
		coll := forEachCollTypeFront(a.Value, owner, r)
		if coll == "" || !isNonListFront(coll) {
			return
		}
		*out = append(*out, Diag{
			Code: "for-not-list",
			Message: "<For> 需要列表，但 each 的类型 " + coll +
				" 不是列表；请先转成切片再用 <For> 渲染",
			Pos: owner.Tok.Pos,
		})
		return
	}
}

// forEachCollTypeFront 返回 each 表达式根标识符的集合类型文本（对齐 compiler
// .forEachCollType），拿不到返回空。owner 是 NJsx 节点，作 LookupFrom 的作用域上下文。
func forEachCollTypeFront(eachExpr string, owner *Node, r *Resolver) string {
	root := rootIdentOf(eachExpr)
	if root == "" {
		return ""
	}
	b := r.LookupFrom(owner, root)
	if b == nil {
		return ""
	}
	t := b.Type
	// sig 变量类型被包成 Signal[T]：拆一层泛型取内层。
	if t.Kind == TGeneric && len(t.Elem) > 0 {
		t = t.Elem[0]
	}
	// 函数值 / getter（func() T）：取结果类型再判（对齐 compiler 补查 FuncResult）；
	// 返回切片（如 func() []int 的 rows getter）不是 map/string，不会误报。
	if t.Kind == TFunc && len(t.Elem) > 0 {
		t = t.Elem[len(t.Elem)-1]
	}
	text := strings.TrimSpace(t.String())
	// 裸 map 字面量推断（m := map[K]V{}）：Binding.Type 只有 "map"，回看声明的
	// NCompositeLit 子节点拼出完整 map[K]V（对齐 compiler 拿到的完整文本）。
	if text == "map" && b.Decl != nil {
		if full := compositeMapTypeText(b.Decl); full != "" {
			return full
		}
	}
	return text
}

// compositeMapTypeText 从 `m := map[K]V{...}` 的 assign 声明里取初始化式 NCompositeLit，
// 拼出 '{' 之前的 map[K]V 文本；非 map 字面量返回空。
func compositeMapTypeText(decl *Node) string {
	for _, c := range decl.Children {
		if c.Kind != NCompositeLit || len(c.Children) == 0 || c.Children[0].Name != "map" {
			continue
		}
		var b strings.Builder
		for _, k := range c.Children {
			if k.Kind == NPunct && k.Text() == "{" {
				break
			}
			b.WriteString(k.Text())
		}
		return b.String()
	}
	return ""
}

// isNonListFront 报告类型文本是否为已知的「非列表」形态（对齐 compiler
// forEachCollType 的 HasPrefix(map[) / ==string 判据）。只认确定形态，其余 false。
func isNonListFront(coll string) bool {
	s := strings.TrimSpace(coll)
	return strings.HasPrefix(s, "map[") || s == "string"
}

// collectFileSymbols 收集本文件所有声明名（含局部，保守起见）与 import 情况。
// 返回 (声明名集合, 是否存在任意 import)。
func collectFileSymbols(root *Node) (map[string]bool, bool) {
	declared := map[string]bool{}
	hasImport := false
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NFunc, NVar, NConst, NType:
			if n.Name != "" {
				declared[n.Name] = true
			}
		case NImport:
			hasImport = true
			// import alias 与路径末段（默认包名）都算「可能提供该名字」。
			for _, c := range n.Children {
				switch c.Kind {
				case NIdent:
					if c.Name != "" {
						declared[c.Name] = true
					}
				case NLit:
					if path, err := strconv.Unquote(c.Tok.Text); err == nil {
						if i := strings.LastIndex(path, "/"); i >= 0 {
							path = path[i+1:]
						}
						if path != "" {
							declared[path] = true
						}
					}
				}
			}
		}
		return true
	})
	return declared, hasImport
}

// jsxBuiltinControl 报告 name 是否为语言内建的控制组件（非组件库组件，豁免诊断）。
func jsxBuiltinControl(name string) bool {
	switch name {
	case "For":
		return true
	}
	return false
}

// collectCompDiags 递归遍历 JsxInfo 旁挂树，对每个组件节点按保守口径判定。
// 坐标取 NJsx 叶子 token——整个 JSX 块是单个 token，块内嵌套组件共用该坐标。
func collectCompDiags(owner *Node, info JsxNodeI, declared map[string]bool, hasImport bool, out *[]Diag) {
	if info == nil {
		return
	}
	if info.IsComponent() {
		name := info.ElemName()
		head := strings.SplitN(name, ".", 2)[0] // ui.Button → ui（import 别名/包名）
		if !jsxBuiltinControl(name) && !declared[name] && !declared[head] && !hasImport {
			*out = append(*out, Diag{
				Code: "jsx-comp-undeclared",
				Message: "组件 <" + name + "> 未声明也未导入：" +
					"大写标签按组件库组件识别，请先 import 组件库或在本文件定义该组件",
				Pos: owner.Tok.Pos,
			})
		}
	}
	for _, c := range info.ElemChildren() {
		if c.Kind == JsxChildElement && c.Node != nil {
			collectCompDiags(owner, c.Node, declared, hasImport, out)
		}
	}
}
