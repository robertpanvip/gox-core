package frontast

// 降级 passes：在语法树上完成 GX → Go 的语义改写。每个 pass 只遍历树、读节点语义、
// 改节点，不触碰 token 下标、不做全局 side-table 反查——这是前端 AST 相对 token-transform
// 的核心改进。
//
// 本垂直切片已实现的 pass：
//   - union（代码生成型 tree-to-tree）：所有类型位置 A|B → any；函数参数的联合额外
//     注入 switch 类型守卫。panic 消息用原始函数名，故必须在 pubonly 之前执行。
//   - pubonly：无 pub 大写声明 → p_ 前缀；pub 声明 → 大写导出、消除 pub 关键字
//   - sig（代码生成型 tree-to-tree）：sig 声明 → var + Signal.New + import 注入；
//     sig 读写调用化。产物含新语句/新 import，全程在树上构造子树，无 token 下标补丁。
//
// 后续阶段（不在本切片）：其余约 27 个 transform（question/enum/jsx/collections…）。
//
// 每个 pass 用对拍测试（Lower vs compiler.Compile）保证字节等价。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// Lower 依次执行所有已实现的降级 pass。
// 顺序约束：typeguard 先于 union（typeguard 需读参数联合成员算 else 排除法 Narrow，
// union 会擦除联合）；union 先于 pubonly（守卫 panic 消息用原始函数名）；question 先于
// pubonly（被调函数形态按原始名查表、零值按原始签名）；pubonly 先于 sig
// （pub 提升影响声明名，sig 引用调用化在其后按最终名字判定）。
// activeContracts 保存本次 Lower 调用持有的外部契约快照（同包兄弟文件预扫描结果）。
// 通过 LowerWithContracts 设置，pass（主要是 lowerJSX/lowerFieldDefaults）在需要时读取；
// Lower 结束时恢复原值，保证嵌套调用/并发场景不串扰。
var activeContracts *compiler.ContractSnapshot

// activeImports 保存本次 Lower 调用的跨文件 import 来源表（key 为未加引号的
// import path），由 LowerWithProject/LowerWithImports 设置。lowerExternal 与
// lowerCompositeFields 据此对 ImportGX 来源的包按被导入方导出表精确还原符号/
// 字段名（对齐 compiler.promoteGXFields / transformExternal 的 GX 分支）。
var activeImports map[string]compiler.ImportInfo

// activeGXExports 在每次 lowerAll 开头由 activeImports + 源码 import 声明算出，
// 键为源码实际使用的包名/别名，值为该 GX 包的导出表（小写原名 → 导出名）。
var activeGXExports map[string]map[string]string

// sourceIdents 保存本次 Lower 调用在 Parse 后（任何 pass 前）源码里的标识符名集合。
// 用于 import 别名冲突判定：只有源码真正写过的名字才算「占用」，pass 生成的
// 引用（fmt.Sprint/scene.Render 等）不算。与 compiler.ReconcileImports 的
// ReserveIdents 语义一致，且不受各 pass 是否打 Gen 标记影响。
var sourceIdents map[string]bool

// lowerCtx 是本次 Lower 调用的统一语义上下文：在 lowerAll 开头（任何 pass 前）
// 一次性从原始树收集，供跨 pass 场景共享。它消除各 pass 零散、时机错配地收集
// 同一份信息导致的三类偏差：pub 降级名形态（User vs p_User）、struct 字段类型
// 表（typed key 推断）、函数形参期望类型表（genD 复合取址）、sig 变量/字段集合
// （构造点 Computed 判定）。与 compiler 的 Bindings + caseMap 一次性分析对齐。
type lowerCtx struct {
	nameMap        map[string]string            // 原名 → 降级名（大写私有 → p_X；pub → upperFirst）
	declared       map[string]bool              // 降级后声明名集合
	structFields   map[string]map[string]string // 降级类型名 → 字段名 → 字段类型文本（sig 未降级）
	sigFieldByType map[string]map[string]bool   // 类型名（原名+降级名）→ sig 字段名集合（逃逸判定用）
	funcParamTypes map[string][]string          // 降级函数名 → 形参类型文本列表（含 '*'）
	sigVars        map[string]bool              // sig 变量名集合
	sigFields      map[string]string            // sig 字段名 → 原始类型文本
}

var activeLowerCtx *lowerCtx

// rename 把原名映射为降级名（已是降级名则幂等）。对齐 lowerPub 的降级规则。
func (c *lowerCtx) rename(name string) string {
	if name == "" || c == nil {
		return name
	}
	if c.declared[name] {
		return name
	}
	if d, ok := c.nameMap[name]; ok {
		return d
	}
	return name
}

// renameTypeText 把类型文本里的标识符按 nameMap 降级（保留 '*'/'[]'/'.' 等结构）。
func (c *lowerCtx) renameTypeText(t string) string {
	if c == nil || t == "" {
		return t
	}
	toks := compiler.New(t).AllTokens()
	var b strings.Builder
	last := 0
	for _, tk := range toks {
		if tk.Kind == compiler.EOF {
			break
		}
		if tk.Kind == compiler.Ident {
			b.WriteString(t[last:tk.Pos.Offset])
			b.WriteString(c.rename(tk.Text))
			last = tk.Pos.Offset + len(tk.Text)
		}
	}
	b.WriteString(t[last:])
	return b.String()
}

// collectLowerCtx 在 lowerAll 开头（原始树、任何 pass 前）一次性收集统一语义上下文。
func collectLowerCtx(root *Node) *lowerCtx {
	c := &lowerCtx{
		nameMap:        map[string]string{},
		declared:       map[string]bool{},
		structFields:   map[string]map[string]string{},
		sigFieldByType: map[string]map[string]bool{},
		funcParamTypes: map[string][]string{},
		sigVars:        map[string]bool{},
		sigFields:      map[string]string{},
	}
	// 第一遍：声明 → nameMap / declared（与 lowerPub 同一降级规则）。
	walk(root, func(n *Node) bool {
		if !isDeclNode(n.Kind) {
			return true
		}
		d := declNameNode(n)
		if d == nil {
			return true
		}
		raw := d.Name
		down := raw
		if n.IsPub {
			down = upperFirst(raw)
		} else if isUpperStart(raw) {
			down = "p_" + raw
		}
		c.nameMap[raw] = down
		c.declared[down] = true
		return true
	})
	// 第二遍：struct 字段 / 函数形参 / sig 集合。
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NType:
			tn := c.rename(n.Name)
			for _, b := range n.Children {
				if b.Kind != NBlock {
					continue
				}
				for _, f := range b.Children {
					if f.Kind != NField || f.Name == "" {
						continue
					}
					ft := fdFieldTypeText(f)
					// 原名与降级名都注册：字段链推断按源码原名查表，emitted 类型
					// 判定按降级名查表（对齐 compiler 分析期/emitted 双阶段）。
					for _, key := range []string{tn, n.Name} {
						if c.structFields[key] == nil {
							c.structFields[key] = map[string]string{}
						}
						c.structFields[key][f.Name] = ft
					}
					if f.IsSig {
						c.sigFields[f.Name] = ft
						for _, key := range []string{tn, n.Name} {
							if c.sigFieldByType[key] == nil {
								c.sigFieldByType[key] = map[string]bool{}
							}
							c.sigFieldByType[key][f.Name] = true
						}
					}
				}
			}
		case NFunc:
			fn := c.rename(n.Name)
			var paren *Node
			for _, ch := range n.Children {
				if ch.Kind == NParen {
					paren = ch
					break
				}
			}
			if paren != nil {
				var types []string
				for _, seg := range fdParenSegs(paren.Children) {
					t := paramSegType(paren.Children, seg[0], seg[1])
					types = append(types, c.renameTypeText(t))
				}
				c.funcParamTypes[fn] = types
			}
		case NVar:
			if n.IsSig && n.Name != "" {
				c.sigVars[n.Name] = true
			}
		}
		return true
	})
	return c
}

// LowerWithProject 是 frontast 的完整降级入口：同时携带跨文件 import 来源表
// （GX 导出表）与同包组件契约快照。imports 的 key 是未加引号的 import path，
// 与 compiler.CompileWithProject 一致；contracts 与 LowerWithContracts 一致。
// 任一为 nil 时等价于对应的单能力入口；两者都 nil 等价于 Lower(root)。
func LowerWithProject(root *Node, imports map[string]compiler.ImportInfo, contracts *compiler.ContractSnapshot) *Node {
	prevImp, prevCon := activeImports, activeContracts
	activeImports, activeContracts = imports, contracts
	defer func() { activeImports, activeContracts = prevImp, prevCon }()
	return lowerAll(root)
}

// LowerWithImports 与 Lower 相同，但注入跨文件 import 来源表（GX 导出表）。
// imports 为 nil 时等价于 Lower(root)。
func LowerWithImports(root *Node, imports map[string]compiler.ImportInfo) *Node {
	return LowerWithProject(root, imports, nil)
}

// LowerWithContracts 与 Lower 相同，但注入同包兄弟文件的组件契约快照。
// 命中契约的组件 JSX（<Card .../>）据此生成强类型调用 Card(CardProps{...})。
// snap 为 nil 时等价于 Lower(root)。
func LowerWithContracts(root *Node, snap *compiler.ContractSnapshot) *Node {
	return LowerWithProject(root, nil, snap)
}

func Lower(root *Node) *Node {
	return lowerAll(root)
}

func lowerAll(root *Node) *Node {
	// 在任何 pass 前收集源码标识符（此时树里全是源码节点，无生成引用）。
	sourceIdents = collectSourceIdents(root)
	// 统一语义上下文：在原始树上一次性收集 pub 降级名 / struct 字段 / 函数形参
	// / sig 集合，供跨 pass 场景共享（对齐 compiler 的 Bindings + caseMap）。
	prevCtx := activeLowerCtx
	activeLowerCtx = collectLowerCtx(root)
	defer func() { activeLowerCtx = prevCtx }()
	// 由跨文件 import 来源表 + 源码 import 声明，算出「包名 → GX 导出表」。
	activeGXExports = buildGXExports(root)
	// let 短声明语法糖最先降级（`let name = expr` → `name := expr`），
	// 与 compiler.transformSignals 内的 transformLetDecls 时机一致（Analyze 之前）。
	lowerLet(root)
	// lambda 先展开为 func 字面量：body 里的联合/is/引用需被后续 pass 处理。
	lowerLambda(root)
	// return infer 补全省略的返回类型（签名收集/错误传播依赖它）。
	lowerReturnInfer(root)
	lowerDefaults(root)
	lowerTypeGuard(root)
	lowerUnion(root)
	lowerQuestion(root)
	lowerPub(root)
	lowerDestructure(root)
	lowerTemplate(root) // 展开模板插值，使其中的 selector 能被随后的 external 提升
	lowerSignalFields(root)
	lowerFieldDefaults(root)
	lowerExternal(root)
	lowerCompositeFields(root)
	lowerPtrArgs(root) // 指针形参的具名字面量实参补 '&'（在 pub 降名后，签名与调用点名字一致）
	lowerEnum(root)
	lowerObjectLit(root)
	lowerCollections(root)
	if hasSig(root) {
		lowerSig(root)
	}
	lowerJSX(root)
	// import 归一化最后执行：各 pass 分散注入的 import 在此统一按 deps 顺序重建，
	// 去除多余空行并复用源码已有别名（对齐 compiler.ReconcileImports）。
	lowerReconcileImports(root)
	return root
}

// ---------------------------------------------------------------------------
// sig 降级（代码生成型 tree-to-tree 变换）
//
// 产物格式（与 compiler.Compile 字节对齐）：
//   - 注入 import：package 后插入 `import Signal "..."\n\n`
//   - 声明：sig name = expr → var name = Signal.New(expr)
//   - 读：name → name()
//   - 简单赋值：name = expr → name(expr)
//   - 复合赋值：name += expr → name(name() + expr)
//
// 顺序要点：赋值改写先做（把 NAssign 整段换成 NCall），并把新节点标记「已改写」，
// 再做读调用化时跳过这些节点与其左值，避免 count(count + 1) 被二次改成 count(count()() + 1)。
// ---------------------------------------------------------------------------

const signalImportPath = "github.com/robertpanvip/gox-core/runtime/signal"

// markGen 递归给一个子树打「降级生成」标记，供 lowerReconcileImports 识别并统一归一化 import。
func markGen(n *Node) {
	if n == nil {
		return
	}
	n.Gen = true
	for _, c := range n.Children {
		markGen(c)
	}
}

// lowerLet 把 let 声明降级为标准 Go（对应 compiler.transformLetDecls）：
//   - `let name = expr`  → `name := expr`（丢弃 let 关键字与其后空白，'=' 改 ':='）
//   - `let name T = expr` → `var name T = expr`（let 关键字改 var，其余原样）
func lowerLet(root *Node) {
	walk(root, func(n *Node) bool {
		if n.Kind != NVar || !n.IsLet {
			return true
		}
		// 找 '='；无 '=' 的非声明形态放行。
		eq := -1
		for i, c := range n.Children {
			if c.Kind == NPunct && c.Tok.Text == "=" {
				eq = i
				break
			}
		}
		if eq < 0 {
			return true
		}
		// 名字之后到 '=' 之间有非 trivia → 带类型标注。
		hasType := false
		nameSeen := false
		for i, c := range n.Children {
			if nameSeen && i >= eq {
				break
			}
			if c.Kind == NKeyword && c.Tok.Text == "let" {
				continue
			}
			if !nameSeen {
				if c.Kind == NIdent {
					nameSeen = true
				}
				continue
			}
			if c.Kind != NTrivia {
				hasType = true
				break
			}
		}
		if hasType {
			for _, c := range n.Children {
				if c.Kind == NKeyword && c.Tok.Text == "let" {
					setText(c, "var")
				}
			}
			return true
		}
		// 无类型：`let name = expr` → `name := expr`。
		// compiler 产物 = 名字 token + " " + ":=" + 原 '=' 之后的全部子节点（含空白与表达式）。
		nameIdx := -1
		for i, c := range n.Children {
			if c.Kind == NIdent {
				nameIdx = i
				break
			}
		}
		if nameIdx < 0 {
			return true
		}
		pos := n.Children[nameIdx].From
		// compiler 产物 = name + " " + ":=" + eq 之后的原样（含空白与表达式）。
		out := []*Node{n.Children[nameIdx]}
		out = append(out, &Node{Kind: NTrivia, Tok: tokSpace(" ", pos), From: pos, To: pos + 1})
		out = append(out, &Node{Kind: NPunct, Tok: tokOp(":=", pos), From: pos, To: pos + 1})
		for i := eq + 1; i < len(n.Children); i++ {
			out = append(out, n.Children[i])
		}
		for _, c := range out {
			c.Parent = n
		}
		n.Children = out
		return true
	})
}

func hasSig(root *Node) bool {
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig {
			found = true
			return false
		}
		return true
	})
	return found
}

// lowerSig 主流程。
func lowerSig(root *Node) {
	// 1) 收集 sig 名字
	sigNames := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig {
			if d := declNameNode(n); d != nil {
				sigNames[d.Name] = true
			}
		}
		return true
	})

	// 2) 注入 import Signal（在 package 后、第一个声明前）。
	// 仅当存在「无类型」sig 声明时注入——带类型 sig 走 var any 分支，不产生 Signal.New。
	needSignalImport := false
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig && !sigDeclHasType(n) {
			needSignalImport = true
			return false
		}
		return true
	})
	if needSignalImport {
		injectSignalImport(root)
	}

	// 3) 声明改写：sig → var + Signal.New 包裹
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig {
			lowerSigDecl(n)
		}
		return true
	})

	// 4) 赋值改写：name = expr → name(expr)；name += expr → name(name() + expr)
	//    先做赋值，因为赋值节点整体会被换成调用节点。
	walk(root, func(n *Node) bool {
		if n.Kind == NAssign {
			lowerSigAssign(n, sigNames)
		}
		return true
	})

	// 4.5) 自增/自减改写：name++ → name(name() + 1)、name-- → name(name() - 1)。
	//      叶子序列扫描（++ / -- 是散叶子，非 NAssign），必须在读调用化之前。
	lowerSigIncDec(root, sigNames)

	// 4.8) 字段名位置保护：复合字面量 `T{x: v}` 里 `:` 左边的标识符是字段名，
	//      不是 sig 变量读，不能调用化（对齐 compiler：caseMap 只作用于引用位）。
	protectFieldKeyLeaves(root)

	// 4.9) 形参遮蔽保护：`sig count = 0` 全局，但 `func f(count int)` 的形参遮蔽它，
	//      函数体内 `count` 是局部参数，不应调用化（对齐 compiler Bindings 作用域）。
	protectShadowedParamRefs(root, sigNames)

	// 5) 读调用化：其余 sig 标识符引用 → name()。
	//    跳过声明名与已调用化标记（赋值左值、复合赋值插入的 read）。
	//    注意不能跳过整棵赋值子树——RHS 里的 sig 读仍需调用化。
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && sigNames[n.Name] && !isDeclName(n) && !n.CallConverted {
			appendCallSuffix(n)
		}
		return true
	})
}

// protectShadowedParamRefs 把函数体内被形参遮蔽的 sig 同名引用标记 CallConverted。
// 例如 `sig count = 0; func f(count int) { return count }`——函数体里的 count 是局部
// 形参，不是全局 sig，不应调用化（对齐 compiler 的 Bindings 作用域判定）。
func protectShadowedParamRefs(root *Node, sigNames map[string]bool) {
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		// 收集本函数形参名（含 receiver）——只关心与 sig 同名的。
		shadowed := map[string]bool{}
		for _, ch := range n.Children {
			if ch.Kind != NParen {
				continue
			}
			for _, seg := range fdParenSegs(ch.Children) {
				name, _ := objParamNameType(ch.Children, seg[0], seg[1])
				if name != "" && sigNames[name] {
					shadowed[name] = true
				}
			}
		}
		if len(shadowed) == 0 {
			return true
		}
		// 标记函数体内（排除形参声明节点自身）所有同名 NIdent。
		walk(n, func(x *Node) bool {
			if x != n && x.Kind == NIdent && shadowed[x.Name] && !isDeclName(x) {
				x.CallConverted = true
			}
			return true
		})
		return false // 已处理本函数，避免嵌套函数重复
	})
}

// protectFieldKeyLeaves 把 struct 字面量字段名位置（Type{x: v} 中 ':' 左边的 x）
// 标记 CallConverted，避免 lowerSig 读调用化把字段 x 误补成 x()（compiler 只改写引用位）。
// 只针对已知 struct 类型的字面量：map[int]int{n:2} 的 key、switch case n:、slice s[a:b]
// 的 ':' 左边是表达式，不在 struct 字面量内，须正常调用化。
func protectFieldKeyLeaves(root *Node) {
	ctx := activeLowerCtx
	if ctx == nil || len(ctx.structFields) == 0 {
		return
	}
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" && n.Kind != NTrivia {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for k, l := range leaves {
		if l.Kind != NIdent {
			continue
		}
		nx := nextSigLeaf(leaves, k+1)
		if nx < 0 || nx >= len(leaves) || leaves[nx].Text() != ":" {
			continue
		}
		// 向前找最近的未匹配 '{'（跳过内层配对），其前显著 token 须是已知 struct 类型名。
		depth := 0
		openIdx := -1
		for j := k - 1; j >= 0; j-- {
			tx := leaves[j].Text()
			if leaves[j].Kind == NTrivia {
				continue
			}
			if tx == "}" || tx == ")" || tx == "]" {
				depth++
			} else if tx == "{" || tx == "(" || tx == "[" {
				if depth == 0 {
					if tx == "{" {
						openIdx = j
					}
					break
				}
				depth--
			}
		}
		if openIdx < 0 || openIdx == 0 {
			continue
		}
		// '{' 前显著 token。
		prev := -1
		for j := openIdx - 1; j >= 0; j-- {
			if leaves[j].Kind != NTrivia {
				prev = j
				break
			}
		}
		if prev < 0 || leaves[prev].Kind != NIdent {
			continue
		}
		if _, ok := ctx.structFields[leaves[prev].Text()]; ok {
			l.CallConverted = true
		}
	}
}

// sigDeclHasType 判断 sig 声明是否带显式类型标注（`sig n int = 1`）。
// 名字之后、'=' 之前存在非 trivia 子节点即视为带类型。
func sigDeclHasType(n *Node) bool {
	nameSeen := false
	for _, c := range n.Children {
		if c.Kind == NKeyword && c.Tok.Text == "sig" {
			continue
		}
		if !nameSeen {
			if c.Kind == NIdent {
				nameSeen = true
			}
			continue
		}
		if c.Kind == NPunct && c.Tok.Text == "=" {
			return false
		}
		if c.Kind != NTrivia {
			return true
		}
	}
	return false
}

// lowerSigDecl 把 sig 声明改写为 var + Signal.New(expr)。
// 带类型形态（`sig n int = 1`）走 compiler 的历史分支：`var n any int = expr`——
// 名字后插 ` any`，不包 Signal.New、不注入 Signal import（与 compiler.rewriteSignalsByTree 对齐）。
func lowerSigDecl(n *Node) {
	// sig 关键字 → var
	for _, c := range n.Children {
		if c.Kind == NKeyword && c.Tok.Text == "sig" {
			setText(c, "var")
		}
	}
	// 带类型 sig：`var n any <type> = expr`，在名字节点后插 ` any `。
	if sigDeclHasType(n) {
		nameIdx := -1
		for i, c := range n.Children {
			if c.Kind == NIdent && i > 0 {
				nameIdx = i
				break
			}
		}
		if nameIdx >= 0 {
			pos := n.Children[nameIdx].From
			ins := []*Node{
				{Kind: NTrivia, Tok: tokSpace(" ", pos), From: pos, To: pos + 1},
				{Kind: NIdent, Tok: tokIdent("any", pos), Name: "any", From: pos, To: pos + 1},
			}
			for _, c := range ins {
				c.Parent = n
			}
			n.Children = append(n.Children[:nameIdx+1], append(ins, n.Children[nameIdx+1:]...)...)
		}
		return
	}
	// 找到 '=' 后第一个非 trivia 子节点，包一层 Signal.New(...)
	eq := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && c.Tok.Text == "=" {
			eq = i
			break
		}
	}
	if eq < 0 {
		return
	}
	val := -1
	for i := eq + 1; i < len(n.Children); i++ {
		if n.Children[i].Kind != NTrivia {
			val = i
			break
		}
	}
	if val < 0 {
		return
	}
	orig := n.Children[val]
	wrap := signalNewCall(orig)
	wrap.Parent = n
	n.Children[val] = wrap
}

// signalNewCall 构造 Signal.New(expr) 子树。
func signalNewCall(expr *Node) *Node {
	pos := expr.From
	sel := &Node{Kind: NSelector, From: pos, To: expr.To}
	sigId := &Node{Kind: NIdent, Tok: tokIdent("Signal", pos), Name: "Signal", From: pos, To: pos + 1, Gen: true}
	dot := &Node{Kind: NPunct, Tok: tokOp(".", pos), From: pos, To: pos + 1}
	newId := &Node{Kind: NIdent, Tok: tokIdent("New", pos), Name: "New", From: pos, To: pos + 1}
	sel.Children = []*Node{sigId, dot, newId}
	grp := &Node{Kind: NParen, From: pos, To: expr.To}
	lp := &Node{Kind: NPunct, Tok: tokOp("(", pos), From: pos, To: pos + 1}
	rp := &Node{Kind: NPunct, Tok: tokOp(")", pos), From: expr.To, To: expr.To + 1}
	grp.Children = []*Node{lp, expr, rp}
	call := &Node{Kind: NCall, From: pos, To: expr.To}
	call.Children = []*Node{sel, grp}
	for _, c := range call.Children {
		c.Parent = call
		for _, g := range c.Children {
			g.Parent = c
		}
	}
	expr.Parent = grp
	return call
}

// lowerSigIncDec 在叶子序列上识别 sig 变量的 name++ / name--，改写为 setter 调用：
// name++ → name(name() + 1)、name-- → name(name() - 1)（对齐 compiler.ExSignalIncDec）。
// 必须在读调用化（步骤 5）之前，并把标识符标记 CallConverted 防止二次包裹。
func lowerSigIncDec(root *Node, sigNames map[string]bool) {
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for i := 0; i < len(leaves); i++ {
		id := leaves[i]
		if id.Kind != NIdent || !sigNames[id.Name] || id.CallConverted {
			continue
		}
		opIdx := nextSigLeaf(leaves, i+1)
		if opIdx < 0 || opIdx >= len(leaves) {
			continue
		}
		op := leaves[opIdx].Text()
		if op != "++" && op != "--" {
			continue
		}
		binOp := "+"
		if op == "--" {
			binOp = "-"
		}
		name := id.Text()
		setText(id, name+"("+name+"() "+binOp+" 1)")
		id.CallConverted = true
		leaves[opIdx].Dropped = true
	}
}

// lowerSigAssign 把 sig 赋值改写为调用形式，整段替换 NAssign 节点。
func lowerSigAssign(n *Node, sigNames map[string]bool) {
	if len(n.Children) == 0 {
		return
	}
	// 左值必须是 sig 标识符
	left := firstNonTrivia(n.Children)
	if left == nil || left.Kind != NIdent || !sigNames[left.Name] {
		return
	}
	// 找赋值运算符（Kind==NAssign 的叶）
	opIdx, opText := -1, ""
	for i, c := range n.Children {
		if c.Kind == NAssign {
			opIdx, opText = i, c.Tok.Text
			break
		}
	}
	if opIdx < 0 {
		return
	}
	// 收集运算符后的子节点，去掉首尾紧邻的纯空格 trivia：compiler 产物里
	// `count = 5` → `count(5)`，赋值符两侧空格都不保留，表达式内部空格保留。
	var rawRhs []*Node
	for i := opIdx + 1; i < len(n.Children); i++ {
		rawRhs = append(rawRhs, n.Children[i])
	}
	rhs := trimEdgeSpaces(rawRhs)

	// 左值作为调用 head，标记已调用化，避免读调用化阶段把它变成 count()。
	left.CallConverted = true

	var call *Node
	if opText == "=" {
		// name = expr → name(expr)。保留 RHS 尾部行内空格（compiler.rhsSegment
		// 不吞尾空格，如 `count = 5        // write` → `count(5        )`）。
		call = buildCall(left, trimLeadSpaces(rawRhs))
	} else {
		// 复合赋值：compiler 保留 RHS 至行尾的空格（signalExprEnd 不吞尾空格），
		// 产物 `count(count() + 2 )`；用 rawRhs 去前导空格、保留尾空格。
		rhs = trimLeadSpaces(rawRhs)
		// name += expr → name(name() + expr)：RHS = name() + <old rhs>
		readHead := cloneIdent(left)  // 独立的名字副本（一个节点不能有两个父）
		readHead.CallConverted = true // 它已是 name() 里的名字，不要再包一层
		read := buildSimpleCall(readHead)
		sp := &Node{Kind: NTrivia, Tok: tokSpace(" ", left.To), From: left.To, To: left.To + 1}
		binOp := "+"
		switch opText {
		case "-=":
			binOp = "-"
		case "*=":
			binOp = "*"
		case "/=":
			binOp = "/"
		case "%=":
			binOp = "%"
		}
		plus := &Node{Kind: NPunct, Tok: tokOp(binOp, left.To), From: left.To, To: left.To + 1}
		sp2 := &Node{Kind: NTrivia, Tok: tokSpace(" ", left.To), From: left.To, To: left.To + 1}
		call = buildCall(left, append([]*Node{read, sp, plus, sp2}, rhs...))
	}
	replaceSelf(n, call)
}

// buildCall 构造 head(args...) 节点，保留 args 中的 trivia。
func buildCall(head *Node, args []*Node) *Node {
	call := &Node{Kind: NCall, From: head.From, To: head.To}
	grp := &Node{Kind: NParen, From: head.To, To: head.To}
	lp := &Node{Kind: NPunct, Tok: tokOp("(", head.To), From: head.To, To: head.To + 1}
	rp := &Node{Kind: NPunct, Tok: tokOp(")", head.To), From: head.To, To: head.To + 1}
	grp.Children = append([]*Node{lp}, args...)
	grp.Children = append(grp.Children, rp)
	call.Children = []*Node{head, grp}
	head.Parent = call
	for _, c := range grp.Children {
		c.Parent = grp
	}
	grp.Parent = call
	return call
}

// buildSimpleCall 构造 name()（读调用化）。
func buildSimpleCall(id *Node) *Node {
	return buildCall(id, nil)
}

// appendCallSuffix 就地给标识符补 ()：父节点中把 n 换成 n()。
func appendCallSuffix(n *Node) {
	parent := n.Parent
	if parent == nil {
		return
	}
	call := buildSimpleCall(n) // 会把 n.Parent 改为 call，故替换必须用事先保存的 parent
	for i, c := range parent.Children {
		if c == n {
			parent.Children[i] = call
			call.Parent = parent
			break
		}
	}
}

// injectSignalImport 在 package 后、第一个非 trivia 顶层节点前插入 import Signal。
// 产物：`package main\n\nimport Signal "..."\n\n<first decl>`
func injectSignalImport(root *Node) {
	// 构造两个换行 + import + 两个换行的片段
	// package 子句后已有 \n\n（作为 root 的 trivia 子节点），我们在其后插入
	// `import Signal "..."\n\n`，即：package\n\n[import\n\n]decl
	imp := &Node{Kind: NImport}
	imp.Children = []*Node{
		{Kind: NKeyword, Tok: tokIdent("import", 0), From: 0, To: 1},
		{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 1, To: 2},
		{Kind: NIdent, Tok: tokIdent("Signal", 2), Name: "Signal", From: 2, To: 3},
		{Kind: NTrivia, Tok: tokSpace(" ", 3), From: 3, To: 4},
		{Kind: NLit, Tok: tokString("\""+signalImportPath+"\"", 4), From: 4, To: 5},
	}
	nlAfter := &Node{Kind: NTrivia, Tok: tokNewline(5), From: 5, To: 6}
	nlAfter2 := &Node{Kind: NTrivia, Tok: tokNewline(6), From: 6, To: 7}
	seq := []*Node{imp, nlAfter, nlAfter2}
	for _, c := range seq {
		c.Parent = root
		markGen(c)
	}

	// 插入位置：跳过 package 节点及其后的换行 trivia，到第一个声明前
	insert := -1
	for i, c := range root.Children {
		if c.Kind == NPackage {
			insert = i + 1
			break
		}
	}
	if insert < 0 {
		return
	}
	for insert < len(root.Children) && root.Children[insert].Kind == NTrivia {
		insert++
	}
	root.Children = append(root.Children[:insert], append(seq, root.Children[insert:]...)...)
}

// cloneIdent 复制一个标识符叶（含 Name/TextOverride），供同一名字多处出现时用。
func cloneIdent(n *Node) *Node {
	c := &Node{Kind: n.Kind, Tok: n.Tok, Name: n.Name, From: n.From, To: n.To}
	if n.TextOverride != nil {
		setText(c, *n.TextOverride)
	}
	return c
}

// trimEdgeSpaces 去掉首尾紧邻的纯空格 trivia（保留换行与内部空格）。
func trimEdgeSpaces(cs []*Node) []*Node {
	start, end := 0, len(cs)
	for start < end && isSpaceTrivia(cs[start]) {
		start++
	}
	for end > start && isSpaceTrivia(cs[end-1]) {
		end--
	}
	return cs[start:end]
}

// trimLeadSpaces 只去掉开头的纯空格 trivia，保留尾部空格（复合赋值字节对齐用）。
func trimLeadSpaces(cs []*Node) []*Node {
	start := 0
	for start < len(cs) && isSpaceTrivia(cs[start]) {
		start++
	}
	return cs[start:]
}

func isSpaceTrivia(n *Node) bool {
	return n != nil && n.Kind == NTrivia && n.Tok.Kind == compiler.Space
}

func firstNonTrivia(cs []*Node) *Node {
	for _, c := range cs {
		if c.Kind != NTrivia {
			return c
		}
	}
	return nil
}

// isDeclNode 判断是否为带名字、受 pubonly 约束的声明节点。
// func/var/type/field 的名字按同一套规则降级（无 pub 大写 → p_，pub 消除关键字）。
func isDeclNode(k NodeKind) bool {
	return k == NFunc || k == NVar || k == NType || k == NField || k == NMethod
}

// lowerPub 实现 pubonly 语义，一次遍历收集 + 一次遍历改写：
//   - 有 pub 的声明：名字提升为大写，pub 关键字叶标记 Dropped（其后空格保留）
//   - 无 pub 的大写声明：名字 + 引用加 p_ 前缀
//   - 小写声明：原样
//
// 相对 compiler 的 buildCaseMap：这里从树的声明节点直接读 IsPub/Name，无需 Bindings
// side table；引用改写也在同一棵树遍历中完成，不靠 emit 阶段按文本查 caseMap（那会因
// pub 提升与无 pub 大写同名而冲突，需 NoLower 补丁——树上按节点判定天然无此问题）。
func lowerPub(root *Node) {
	privateNames := map[string]bool{}
	pubNames := map[string]bool{}

	// 第一遍：从声明节点收集私有名 / pub 名
	walk(root, func(n *Node) bool {
		if !isDeclNode(n.Kind) {
			return true
		}
		d := declNameNode(n)
		if d == nil {
			return true
		}
		if n.IsPub {
			pubNames[d.Name] = true
		} else if isUpperStart(d.Name) {
			privateNames[d.Name] = true
		}
		return true
	})

	// 第二遍：改写声明名、消除 pub 关键字、改写引用
	walk(root, func(n *Node) bool {
		switch {
		case isDeclNode(n.Kind):
			d := declNameNode(n)
			if d == nil {
				return true
			}
			if n.IsPub {
				setText(d, upperFirst(n.Name))
			} else if privateNames[d.Name] {
				setText(d, "p_"+d.Name)
			}
			if n.IsPub {
				// pub 关键字 Dropped，其后 trivia（空格）保留 → 产物前导空格，
				// 与 compiler 里 pub 被 Skip、space token 仍在的字节表现一致。
				for _, c := range n.Children {
					if c.Kind == NKeyword && c.Tok.Text == "pub" {
						c.Dropped = true
					}
				}
			}
		case n.Kind == NIdent:
			if isDeclName(n) {
				return true // 声明名已在上面处理
			}
			if pubNames[n.Name] {
				setText(n, upperFirst(n.Name))
			} else if privateNames[n.Name] {
				setText(n, "p_"+n.Name)
			}
		}
		return true
	})
}

// declNameNode 返回声明节点的标识符子节点（名字）。
func declNameNode(n *Node) *Node {
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" {
			return c
		}
	}
	return nil
}

// isDeclName 判断标识符节点是否是其父声明的名字节点。
func isDeclName(n *Node) bool {
	if n.Parent == nil || !isDeclNode(n.Parent.Kind) {
		return false
	}
	return declNameNode(n.Parent) == n
}

func setText(n *Node, text string) {
	if n == nil {
		return
	}
	n.TextOverride = &text
}

func isUpperStart(s string) bool {
	if s == "" {
		return false
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) == string(r[:1]) && strings.ToLower(string(r[:1])) != string(r[:1])
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToLower(string(r[:1])) + string(r[1:])
}

// ---------------------------------------------------------------------------
// union 降级（代码生成型 tree-to-tree 变换）
//
// 产物格式（与 compiler.Compile 字节对齐）：
//   - 所有类型位置 A|B → any（union 节点整段塌缩为 any 叶，含 trivia 的位置保持）
//   - 仅函数参数的联合注入入口守卫：插在函数体 '{' 之后，多个参数按声明顺序合并
//     成一段，段首一个换行；每个守卫形如：
//         switch p.(type) {
//             case A, B:
//             default:
//                 panic("gx: Func: p expects A|B, got a non-matching type")
//          }
//
// 该 pass 必须在 pubonly 之前：panic 消息用原始函数名（如 Show，非 p_Show）。
// ---------------------------------------------------------------------------

// unionGuard 描述一个联合参数的守卫信息。
type unionGuard struct {
	param     string   // 参数名
	members   []string // 联合成员文本（用于 case 与 panic 消息）
	funcName  string   // 所属函数名（原始名，pub 降级前）
	block     *Node    // 函数体 NBlock，守卫插入目标（具名/方法函数）
	braceNode *Node    // 匿名 func 的 body '{' 叶（散叶子形态，直接定位注入点）
	braceFrom int      // 函数体 '{' 的 From，作为生成 token 的锚点
}

// collectAnonFuncUnionGuards 收集匿名 func 字面量 `func(v A|B) {...}` 的联合参数守卫。
// parser 把匿名 func 建成 NCall{ident "func", NParen(含 NUnion)}，body 的 '{' 是
// 散叶子，位于该 NCall 所在语句之后。守卫插到该 '{' 之后。
func collectAnonFuncUnionGuards(root *Node) []unionGuard {
	var guards []unionGuard
	walk(root, func(n *Node) bool {
		if n.Kind != NCall || len(n.Children) == 0 {
			return true
		}
		head := n.Children[0]
		if head.Kind != NIdent || head.Text() != "func" {
			return true
		}
		// 找参数 paren（含 NUnion）
		var params *Node
		for _, c := range n.Children {
			if c.Kind == NParen {
				params = c
				break
			}
		}
		if params == nil {
			return true
		}
		// 找 NCall 所在语句节点（向上到 NAssign/NExprStmt），再在其父 Children
		// 中定位紧随其后的 punct '{'（跳过 trivia）。
		stmt := n
		for stmt.Parent != nil && stmt.Parent.Kind != NBlock && stmt.Parent.Kind != NFile {
			stmt = stmt.Parent
		}
		if stmt.Parent == nil {
			return true
		}
		siblings := stmt.Parent.Children
		idx := -1
		for i, c := range siblings {
			if c == stmt {
				idx = i
				break
			}
		}
		// 从语句节点内部找 NCall 的直接位置：NCall 可能在 stmt 内嵌较深，
		// 但若 stmt 本身含 func 字面量，其后的 '{' 仍在 siblings 里紧邻 stmt。
		brace := -1
		if idx >= 0 {
			for j := idx + 1; j < len(siblings); j++ {
				c := siblings[j]
				if c.Kind == NTrivia {
					continue
				}
				if c.Kind == NPunct && c.Text() == "{" {
					brace = j
				}
				break // 第一个显著节点即判定
			}
		}
		if brace < 0 {
			return true
		}
		braceNode := siblings[brace]
		for i, c := range params.Children {
			if c.Kind != NUnion {
				continue
			}
			members := unionMembers(c)
			if len(members) < 2 {
				continue
			}
			for _, pname := range paramNamesBefore(params, i) {
				guards = append(guards, unionGuard{
					param: pname, members: members, funcName: "anonymous",
					braceNode: braceNode, braceFrom: braceNode.From,
				})
			}
		}
		return true
	})
	return guards
}

// lowerUnion 主流程：先收集守卫（擦除前），再擦除所有 union → any，最后注入守卫。
func lowerUnion(root *Node) {
	var guards []unionGuard
	// 1) 收集：遍历每个函数，找参数 NParen 的联合，绑定「参数名 → union」。
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		// 泛型函数（func f[T any](...)）的联合参数编译器不生成守卫（绑定层无法
		// 可靠解析类型参数），保持纯擦除即可，跳过守卫收集。
		hasTypeParams := false
		for _, c := range n.Children {
			if c.Kind == NTypeParams {
				hasTypeParams = true
				break
			}
		}
		if hasTypeParams {
			return true
		}
		fnName := n.Name
		if fnName == "" {
			fnName = "anonymous"
		}
		var params, body *Node
		for _, c := range n.Children {
			if c.Kind == NParen && !c.IsRecv && params == nil {
				params = c
			}
			if c.Kind == NBlock && body == nil {
				body = c
			}
		}
		if params == nil || body == nil {
			return true
		}
		braceFrom := blockBraceFrom(body)
		// 参数列表里每个 NUnion：往前找共享类型的所有参数名（a, b int|string）。
		for i, c := range params.Children {
			if c.Kind != NUnion {
				continue
			}
			members := unionMembers(c)
			if len(members) < 2 {
				continue
			}
			for _, pname := range paramNamesBefore(params, i) {
				guards = append(guards, unionGuard{
					param: pname, members: members, funcName: fnName,
					block: body, braceFrom: braceFrom,
				})
			}
		}
		return true
	})
	// 1b) 匿名 func 字面量 `func(v int|string) {...}`：parser 建成 NCall{func, paren}
	// + 散叶子 body '{'，不在 NFunc 里，单独收集守卫。
	guards = append(guards, collectAnonFuncUnionGuards(root)...)

	// 2) 擦除所有 union 节点为 any（参数/返回值/var/字段一视同仁）。
	var unions []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NUnion {
			unions = append(unions, n)
		}
		return true
	})
	for _, u := range unions {
		anyId := &Node{Kind: NIdent, Tok: tokIdent("any", u.From), From: u.From, To: u.To}
		anyId.Name = "any"
		replaceSelf(u, anyId)
	}

	// 3) 注入守卫：按注入锚点聚合（具名/方法按 NBlock，匿名 func 按 '{' 叶），
	//    从后往前插入避免区间漂移（树上无下标，仅顺序稳定）。
	if len(guards) == 0 {
		return
	}
	// 3a) 具名/方法函数：按 NBlock 聚合，插到块首 '{' 之后。
	byBlock := map[*Node][]unionGuard{}
	var blockOrder []*Node
	// 3b) 匿名 func：按 '{' 叶聚合，插到该叶在父 Children 中位置之后。
	byBrace := map[*Node][]unionGuard{}
	var braceOrder []*Node
	for _, g := range guards {
		if g.braceNode != nil {
			if _, ok := byBrace[g.braceNode]; !ok {
				braceOrder = append(braceOrder, g.braceNode)
			}
			byBrace[g.braceNode] = append(byBrace[g.braceNode], g)
			continue
		}
		if g.block == nil {
			continue
		}
		if _, ok := byBlock[g.block]; !ok {
			blockOrder = append(blockOrder, g.block)
		}
		byBlock[g.block] = append(byBlock[g.block], g)
	}
	for _, blk := range blockOrder {
		gs := byBlock[blk]
		block := buildUnionGuardBlock(gs)
		braceIdx := -1
		for i, c := range blk.Children {
			if c.Kind == NPunct && c.Text() == "{" {
				braceIdx = i
				break
			}
		}
		if braceIdx < 0 {
			continue
		}
		tail := append([]*Node{}, blk.Children[braceIdx+1:]...)
		for _, n := range block {
			n.Parent = blk
		}
		blk.Children = append(append(append([]*Node{}, blk.Children[:braceIdx+1]...), block...), tail...)
	}
	for _, brace := range braceOrder {
		gs := byBrace[brace]
		block := buildUnionGuardBlock(gs)
		parent := brace.Parent
		if parent == nil {
			continue
		}
		idx := -1
		for i, c := range parent.Children {
			if c == brace {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		tail := append([]*Node{}, parent.Children[idx+1:]...)
		for _, n := range block {
			n.Parent = parent
		}
		parent.Children = append(append(append([]*Node{}, parent.Children[:idx+1]...), block...), tail...)
	}
}

// blockBraceFrom 返回块节点 '{' 的 From。
func blockBraceFrom(blk *Node) int {
	for _, c := range blk.Children {
		if c.Kind == NPunct && c.Text() == "{" {
			return c.From
		}
	}
	return blk.From
}

// unionMembers 提取联合节点的成员文本（跳过 trivia 与 '|'，拼标识符/符号）。
// 用 nodeFlatText 递归取子树文本，支持复合成员 pkg.Type / []T / *T / map[K]V / T[Args]。
func unionMembers(u *Node) []string {
	var members []string
	var cur strings.Builder
	for _, c := range u.Children {
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && c.Text() == "|" {
			if cur.Len() > 0 {
				members = append(members, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteString(nodeFlatText(c))
	}
	if cur.Len() > 0 {
		members = append(members, cur.String())
	}
	return members
}

// paramNamesBefore 从参数列表里 union 节点的位置往前，收集共享该类型的所有参数名。
// 例如 (a, b int|string) 中 union 前是 b、逗号、a，返回 ["a","b"]（声明顺序）。
func paramNamesBefore(params *Node, unionIdx int) []string {
	var names []string
	for j := unionIdx - 1; j >= 0; j-- {
		c := params.Children[j]
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && c.Text() == "," {
			continue
		}
		if c.Kind == NIdent {
			names = append(names, c.Text())
			continue
		}
		// 遇到 '(' 或其它类型节点则停止。
		break
	}
	// 逆序收集，翻转为声明顺序。
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}
	return names
}

// buildUnionGuardBlock 为一个函数体的所有联合参数生成守卫 token 节点序列。
func buildUnionGuardBlock(gs []unionGuard) []*Node {
	p := gs[0].braceFrom
	var out []*Node
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: p, To: p + 1}
	}
	// 段首换行（整个守卫段一个）。
	out = append(out, leaf(NTrivia, tokNewline(p)))
	for _, g := range gs {
		// switch <param>.(type) {
		out = append(out,
			leaf(NIdent, tokIdent("switch", p)), leaf(NTrivia, tokSpace(" ", p)),
			leaf(NIdent, tokIdent(g.param, p)), leaf(NPunct, tokOp(".", p)),
			leaf(NPunct, tokOp("(", p)), leaf(NIdent, tokIdent("type", p)),
			leaf(NPunct, tokOp(")", p)), leaf(NTrivia, tokSpace(" ", p)),
			leaf(NPunct, tokOp("{", p)), leaf(NTrivia, tokNewline(p)),
		)
		// case A, B, C:
		out = append(out, leaf(NTrivia, tokSpace("    ", p)), leaf(NIdent, tokIdent("case", p)), leaf(NTrivia, tokSpace(" ", p)))
		for i, m := range g.members {
			if i > 0 {
				out = append(out, leaf(NPunct, tokOp(",", p)), leaf(NTrivia, tokSpace(" ", p)))
			}
			out = append(out, leaf(NIdent, tokIdent(m, p)))
		}
		out = append(out, leaf(NPunct, tokOp(":", p)), leaf(NTrivia, tokNewline(p)))
		// default: panic("gx: Func: p expects A|B, got a non-matching type")
		msg := "gx: " + g.funcName + ": " + g.param + " expects " + strings.Join(g.members, "|") + ", got a non-matching type"
		out = append(out,
			leaf(NTrivia, tokSpace("    ", p)), leaf(NIdent, tokIdent("default", p)),
			leaf(NPunct, tokOp(":", p)), leaf(NTrivia, tokNewline(p)),
			leaf(NTrivia, tokSpace("        ", p)), leaf(NIdent, tokIdent("panic", p)),
			leaf(NPunct, tokOp("(", p)), leaf(NLit, tokString(strconv.Quote(msg), p)),
			leaf(NPunct, tokOp(")", p)), leaf(NTrivia, tokNewline(p)),
		)
		out = append(out, leaf(NTrivia, tokSpace(" ", p)), leaf(NPunct, tokOp("}", p)), leaf(NTrivia, tokNewline(p)))
	}
	return out
}

// ---------------------------------------------------------------------------
// question 降级（语句级 tree-to-tree 变换：`f(args)?` → 取错 + 提前 return）
//
// 产物格式（与 compiler.Compile 字节对齐，见 compiler/question.go）：
//   赋值形式：  data , __gx_err_N := fetch(s)\nif __gx_err_N != nil {\n
//               [    ]return <零值>, __gx_err_N\n}\n
//   语句形式：  _, __gx_err_N := save()   （tuple）或 __gx_err_N := save()（单 error）
//
// N 是 `?` 的原始 token 下标（节点 QMarkFrom），与编译器一致。
// 零值按【当前函数】返回签名中除末尾 error 外的每个类型生成，与编译器 questionZero 一致。
// 被调函数形态（tuple/single-error/unknown）从树内函数表查，用于决定赋值左值形式。
// ---------------------------------------------------------------------------

// qShape 是被调函数返回形态（对应 compiler.questionCalleeShape）。
type qShape int

const (
	qUnknownShape   qShape = iota // 签名查不到（外部/方法）：宽松按 tuple 处理
	qTupleShape                   // (T, error)
	qSingleErrShape               // 单 error
	qVoidShape                    // 无返回值
)

// collectFuncSigs 从树收集函数名 → 返回类型列表（按声明顺序）。
// 返回列表来自 NResultList（括号元组）或单类型节点（parseType 结果）。
func collectFuncSigs(root *Node) map[string][]string {
	sigs := map[string][]string{}
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc || n.Name == "" {
			return true
		}
		var results []string
		for _, c := range n.Children {
			if c.Kind == NResultList {
				results = resultListTypes(c)
				break
			}
		}
		if results == nil {
			// 单返回类型：函数体前的最后一个非 trivia、非 paren、非 block 子节点。
			for _, c := range n.Children {
				if c.Kind == NTrivia || c.Kind == NParen || c.Kind == NBlock || c.Kind == NKeyword || c.Kind == NIdent {
					continue
				}
				results = resultTypesFrom(c)
				break
			}
		}
		sigs[n.Name] = results
		return true
	})
	return sigs
}

// resultListTypes 从括号返回列表提取类型文本序列（跳过 trivia 与逗号）。
func resultListTypes(n *Node) []string {
	var out []string
	for _, c := range n.Children {
		if c.Kind == NTrivia || (c.Kind == NPunct && c.Text() == ",") {
			continue
		}
		if c.Kind == NPunct && (c.Text() == "(" || c.Text() == ")") {
			continue
		}
		out = append(out, nodeText(c))
	}
	return out
}

// resultTypesFrom 从单个类型节点提取类型文本（标识符或联合→首成员）。
func resultTypesFrom(n *Node) []string {
	if n == nil {
		return nil
	}
	return []string{nodeText(n)}
}

// nodeText 返回节点输出文本（内部节点拼所有非 trivia 叶）。
func nodeText(n *Node) string {
	if len(n.Children) == 0 {
		return n.Text()
	}
	var b strings.Builder
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		b.WriteString(nodeText(c))
	}
	return b.String()
}

// shapeFromResults 由返回类型列表判定被调函数形态。
func shapeFromResults(results []string) qShape {
	if len(results) == 0 {
		return qVoidShape
	}
	if len(results) == 1 && results[0] == "error" {
		return qSingleErrShape
	}
	if len(results) >= 2 && results[len(results)-1] == "error" {
		return qTupleShape
	}
	return qUnknownShape
}

// questionCalleeName 从语句的调用节点提取被调函数名（最后一段标识符）。
// stmt 的右值里含 NCall；取 NCall 的第一个子节点（selector 链末段或标识符）文本。
func questionCalleeName(stmt *Node) string {
	var call *Node
	walk(stmt, func(n *Node) bool {
		if n.Kind == NCall {
			call = n
			return false
		}
		return true
	})
	if call == nil || len(call.Children) == 0 {
		return ""
	}
	head := call.Children[0]
	if head.Kind == NSelector && len(head.Children) > 0 {
		// selector 链取最后一段标识符
		name := ""
		walk(head, func(n *Node) bool {
			if n.Kind == NIdent {
				name = n.Name
			}
			return true
		})
		return name
	}
	return head.Name
}

// enclosingFuncResults 返回语句所属函数的返回类型列表。从语句向上找 NFunc。
func enclosingFuncResults(stmt *Node, sigs map[string][]string) []string {
	for a := stmt.Parent; a != nil; a = a.Parent {
		if a.Kind == NFunc {
			if r, ok := sigs[a.Name]; ok {
				return r
			}
		}
	}
	return nil
}

// lowerQuestion 主流程：对所有 HasQuestion 语句做语句级 desugar。
func lowerQuestion(root *Node) {
	sigs := collectFuncSigs(root)
	var sites []*Node
	walk(root, func(n *Node) bool {
		if (n.Kind == NAssign || n.Kind == NExprStmt) && n.HasQuestion {
			sites = append(sites, n)
		}
		return true
	})
	// 从后往前替换（按树遍历顺序，父节点替换不影响尚未处理的兄弟节点指针）。
	for i := len(sites) - 1; i >= 0; i-- {
		desugarQuestion(sites[i], sigs)
	}
}

// desugarQuestion 把一条 `?` 语句展开成「取错赋值 + if 提前 return」节点序列。
func desugarQuestion(stmt *Node, sigs map[string][]string) {
	n := stmt.QMarkFrom
	errVar := "__gx_err_" + strconv.Itoa(n)
	results := enclosingFuncResults(stmt, sigs)
	if len(results) == 0 || results[len(results)-1] != "error" {
		// 无法传播（非 error 结尾）——保守保留原语句（与 compiler 报错不同，切片只覆盖合法形态）。
		return
	}
	callee := questionCalleeName(stmt)
	shape := shapeFromResults(sigs[callee])
	_, _ = callee, shape

	// 提取调用表达式子节点（NCall）与赋值左值。
	var callNode *Node
	walk(stmt, func(x *Node) bool {
		if x.Kind == NCall {
			callNode = x
			return false
		}
		return true
	})
	if callNode == nil {
		return
	}

	// ① 取错赋值语句的头部叶子。
	var head []*Node
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: n, To: n + 1}
	}
	if stmt.Kind == NAssign {
		// 赋值形式：left , err := call。左值原文已含其后空格 trivia，直接接 ','，
		// 与 compiler 的 `in[lhsFrom:lhsTo] + ","` 一致（lhsTo 到赋值符前，含尾部空格）。
		lhs := append([]*Node{}, stmtLhsLeaves(stmt)...)
		head = append(head, lhs...)
		head = append(head,
			leaf(NPunct, tokOp(",", n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NIdent, tokIdent(errVar, n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NPunct, tokOp(":=", n)),
			leaf(NTrivia, tokSpace(" ", n)))
	} else if shape == qSingleErrShape {
		// 语句形式 + 单 error：err := call
		head = append(head,
			leaf(NIdent, tokIdent(errVar, n)), leaf(NTrivia, tokSpace(" ", n)),
			leaf(NPunct, tokOp(":=", n)), leaf(NTrivia, tokSpace(" ", n)))
	} else {
		// 语句形式 + tuple/unknown：_, err := call
		head = append(head,
			leaf(NIdent, tokIdent("_", n)), leaf(NPunct, tokOp(",", n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NIdent, tokIdent(errVar, n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NPunct, tokOp(":=", n)),
			leaf(NTrivia, tokSpace(" ", n)))
	}

	// 调用表达式：深拷贝调用子树（避免与原文共享父指针），并用原文 trivia 保留。
	callClone := cloneSubtree(callNode)
	head = append(head, callClone)
	// 调用后换行（编译器 tokNewline）。
	head = append(head, leaf(NTrivia, tokNewline(n)))

	// ② if err != nil { 节点（构造为 NIf，Children 是叶子序列，printer 逐叶输出）。
	guard := &Node{Kind: NIf, From: n, To: n + 1}
	guard.Children = append(guard.Children,
		leaf(NIdent, tokIdent("if", n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NIdent, tokIdent(errVar, n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NPunct, tokOp("!=", n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NIdent, tokIdent("nil", n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NPunct, tokOp("{", n)), leaf(NTrivia, tokNewline(n)))

	// ③ return 参数：当前函数除末尾 error 外各返回位的零值 + err。
	//    复杂类型零值需要在块首插入 var 声明（decls），这里一并构造。
	var retArgs []*Node
	var decls []*Node
	seq := n
	for r := 0; r < len(results)-1; r++ {
		z, d := questionZeroNodes(results[r], seq)
		decls = append(decls, d...)
		if len(retArgs) > 0 {
			retArgs = append(retArgs, leaf(NPunct, tokOp(",", n)), leaf(NTrivia, tokSpace(" ", n)))
		}
		retArgs = append(retArgs, z...)
		seq++
	}
	if len(retArgs) > 0 {
		retArgs = append(retArgs, leaf(NPunct, tokOp(",", n)), leaf(NTrivia, tokSpace(" ", n)))
	}
	retArgs = append(retArgs, leaf(NIdent, tokIdent(errVar, n)))

	guard.Children = append(guard.Children, decls...)
	guard.Children = append(guard.Children,
		leaf(NTrivia, tokSpace("    ", n)), leaf(NIdent, tokIdent("return", n)),
		leaf(NTrivia, tokSpace(" ", n)))
	guard.Children = append(guard.Children, retArgs...)
	guard.Children = append(guard.Children,
		leaf(NTrivia, tokNewline(n)), leaf(NPunct, tokOp("}", n)), leaf(NTrivia, tokNewline(n)))
	for _, c := range guard.Children {
		c.Parent = guard
	}
	head = append(head, guard)

	replaceSelfWithMany(stmt, head)
}

// stmtLhsLeaves 返回赋值语句左值部分的叶子（赋值符之前），保留原文 trivia 顺序。
func stmtLhsLeaves(stmt *Node) []*Node {
	var out []*Node
	for _, c := range stmt.Children {
		if c.Kind == NAssign && c.Tok.Text != "" && isAssignOpText(c.Tok.Text) {
			break
		}
		out = append(out, cloneSubtree(c))
	}
	// 左值尾部可能有空格 trivia（如 `data `）——保留。
	return out
}

func isAssignOpText(s string) bool {
	switch s {
	case "=", ":=", "+=", "-=", "*=", "/=", "%=":
		return true
	}
	return false
}

// questionZeroNodes 按类型生成 return 零值叶子与可选 var 声明叶子。
// 与 compiler.questionZero 一致：基础类型用字面量，指针/切片/map/chan/func/any 用 nil，
// 复杂/未知类型用 `var __gx_z_N T` 声明 + 变量名。
func questionZeroNodes(typ string, seq int) (value, decl []*Node) {
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: seq, To: seq + 1}
	}
	switch typ {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"uintptr", "byte", "rune", "float32", "float64", "complex64", "complex128":
		return []*Node{leaf(NLit, tokNumber("0", seq))}, nil
	case "string":
		return []*Node{leaf(NLit, tokString(`""`, seq))}, nil
	case "bool":
		return []*Node{leaf(NIdent, tokIdent("false", seq))}, nil
	case "error":
		return []*Node{leaf(NIdent, tokIdent("nil", seq))}, nil
	}
	t := strings.TrimSpace(typ)
	if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") ||
		strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "func(") || t == "any" || t == "interface{}" {
		return []*Node{leaf(NIdent, tokIdent("nil", seq))}, nil
	}
	z := "__gx_z_" + strconv.Itoa(seq)
	decl = []*Node{
		leaf(NTrivia, tokSpace("    ", seq)), leaf(NIdent, tokIdent("var", seq)),
		leaf(NTrivia, tokSpace(" ", seq)), leaf(NIdent, tokIdent(z, seq)),
		leaf(NTrivia, tokSpace(" ", seq)), leaf(NIdent, tokIdent(t, seq)),
		leaf(NTrivia, tokNewline(seq)),
	}
	return []*Node{leaf(NIdent, tokIdent(z, seq))}, decl
}

// cloneSubtree 深拷贝一个子树（含 TextOverride/Name/语义标记），父指针-safe。
func cloneSubtree(n *Node) *Node {
	if n == nil {
		return nil
	}
	c := *n
	c.Children = make([]*Node, 0, len(n.Children))
	for _, ch := range n.Children {
		cc := cloneSubtree(ch)
		cc.Parent = &c
		c.Children = append(c.Children, cc)
	}
	return &c
}

// ---------------------------------------------------------------------------
// typeguard 降级（代码生成型 tree-to-tree：`is` 守卫 → Go comma-ok 类型断言）
//
// 产物格式（与 compiler.Compile 字节对齐，见 compiler/typeguard.go）：
//   简单：  `if x is T { body }` → `if <bind>, <ok> := x.(T); <ok> { x := <v>; body }`
//   取反：  → `if _, <ok> := x.(T); !<ok> { body }`（不注入 shadow）
//   尾部：  → `if <bind>, <ok> := x.(T); <ok> && <tail> { ... }`（tail 内 recv→v）
//   前置：  → `if <bind>, <ok> := x.(T); <lead> && <ok> { ... }`
//   else：  else 块首注入 `x := x.(<Narrow>);`，Narrow=联合减去守卫成员（仅单一具体类型）
//
// <v>/<ok> 后缀 = if 关键字的原始行列（如 4_5 → __gx_v_4_5），frontast 直接用 Tok.Pos，
// 比编译器的 token 下标漂移更稳。bind 在 condUses/negated 时为 '_'，否则为 <v>。
// ---------------------------------------------------------------------------

// lowerTypeGuard 主流程：对所有含 NTypeGuard 的 if 做 comma-ok 改写。
// 先收集每个 recv 的联合声明成员（用于 else 排除法），再逐个 desugar。
func lowerTypeGuard(root *Node) {
	unions := collectUnionParams(root)
	var ifs []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NIf && childKind(n, NTypeGuard) != nil {
			ifs = append(ifs, n)
		}
		return true
	})
	for i := len(ifs) - 1; i >= 0; i-- {
		desugarTypeGuard(ifs[i], unions)
	}
}

// childKind 返回节点首个指定类别的子节点。
func childKind(n *Node, k NodeKind) *Node {
	for _, c := range n.Children {
		if c.Kind == k {
			return c
		}
	}
	return nil
}

// collectUnionParams 扫描所有函数参数，收集被声明为联合类型的变量名 → 成员文本列表。
// 参数形态（parseFunc）：NFunc.Children 里 NParen，其子节点中 NIdent 后紧跟 NUnion。
func collectUnionParams(root *Node) map[string][]string {
	out := map[string][]string{}
	walk(root, func(n *Node) bool {
		if n.Kind != NParen {
			return true
		}
		for i := 0; i < len(n.Children); i++ {
			id := n.Children[i]
			if id.Kind != NIdent || id.Name == "" || id.Name == "_" {
				continue
			}
			// 向后跳过 trivia 找 NUnion（形如 `x int|string`）。
			for j := i + 1; j < len(n.Children); j++ {
				c := n.Children[j]
				if c.Kind == NTrivia {
					continue
				}
				if c.Kind == NUnion {
					out[id.Name] = unionMemberTexts(c)
				}
				break
			}
		}
		return true
	})
	return out
}

// unionMemberTexts 提取 NUnion 中各成员的文本（大写标识符，联合成员为类型名）。
func unionMemberTexts(u *Node) []string {
	var out []string
	walk(u, func(n *Node) bool {
		if n.Kind == NIdent && n.Name != "" {
			out = append(out, n.Name)
		}
		return true
	})
	return out
}

// desugarTypeGuard 改写单个 if 节点：条件段落换成 comma-ok 断言，块首注入 shadow。
func desugarTypeGuard(ifNode *Node, unions map[string][]string) {
	g := childKind(ifNode, NTypeGuard)
	if g == nil {
		return
	}
	// 后缀取 if 关键字的原始行列。
	line, col := 1, 1
	for _, c := range ifNode.Children {
		if c.Kind == NKeyword && c.Text() == "if" {
			line, col = c.Tok.Pos.Line, c.Tok.Pos.Col
			break
		}
	}
	suffix := strconv.Itoa(line) + "_" + strconv.Itoa(col)
	vName, okName := "__gx_v_"+suffix, "__gx_ok_"+suffix

	recv := g.Name
	recvToks := g.RecvToks
	negated := g.GuardNegated
	typ := strings.TrimSpace(g.GuardType)

	// 定位 then 块与 else 块。
	thenBlock := childKind(ifNode, NBlock)
	elseBlock := findElseBlock(ifNode)
	isChain := len(recvToks) > 1
	chainText := strings.Join(recvToks, ".")
	var thenUses bool
	if isChain {
		thenUses = blockUsesChain(thenBlock, chainText)
	} else {
		thenUses = blockUsesName(thenBlock, recv)
	}
	condUses := thenUses || tailUsesName(g.GuardTail, recv)
	if negated {
		thenUses, condUses = false, false
	}
	bindName := vName
	if !condUses || negated {
		bindName = "_"
	}

	off := ifNode.From
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
	}
	sp := func() *Node { return leaf(NTrivia, tokSpace(" ", off)) }

	// 构造条件替换序列：`bind, ok := recv.(T); <cond>`。
	var repl []*Node
	repl = append(repl, leaf(NIdent, tokIdent(bindName, off)), leaf(NPunct, tokOp(",", off)), sp(),
		leaf(NIdent, tokIdent(okName, off)), sp(), leaf(NPunct, tokOp(":=", off)), sp())
	// recv 链：原始文本按 . 连接成 token。
	for i, rt := range recvToks {
		if i > 0 {
			repl = append(repl, leaf(NPunct, tokOp(".", off)))
		}
		repl = append(repl, leaf(NIdent, tokIdent(rt, off)))
	}
	repl = append(repl, leaf(NPunct, tokOp(".", off)), leaf(NPunct, tokOp("(", off)))
	// 目标类型：可能是复合（如 *Item / []T），按空白拆成多个 token。
	for _, tt := range strings.Fields(typ) {
		repl = append(repl, leaf(NIdent, tokIdent(tt, off)))
	}
	repl = append(repl, leaf(NPunct, tokOp(")", off)), leaf(NPunct, tokOp(";", off)), sp())

	// 条件主体。
	if g.GuardLead != "" {
		repl = append(repl, textLeaves(g.GuardLead, off)...)
		repl = append(repl, sp(), leaf(NPunct, tokOp("&&", off)), sp())
	}
	if negated {
		repl = append(repl, leaf(NPunct, tokOp("!", off)), leaf(NIdent, tokIdent(okName, off)))
	} else {
		repl = append(repl, leaf(NIdent, tokIdent(okName, off)))
		if g.GuardTail != "" {
			repl = append(repl, sp())
			repl = append(repl, tailLeaves(g.GuardTail, recv, vName, off)...)
		}
	}
	// 条件后接 ` {` 的空格：parser 把它吞进了 NTypeGuard 末尾 trivia，替换时需补回。
	// tail 形态的尾部文本自带该空格，仅非 tail 形态补。
	if g.GuardTail == "" {
		repl = append(repl, sp())
	}
	replaceSelfWithMany(g, repl)

	// then 块首 shadow：`recv := v;`（单标识符守卫且用到 recv）。
	if !negated && thenUses && len(recvToks) == 1 && thenBlock != nil {
		injectAtBlockStart(thenBlock, recvShadowNodes(recv, vName, off))
	}
	// selector 守卫（len>1）：不注入 shadow，改为在 then 块内把 recv 链的读替换为 v。
	if !negated && thenUses && isChain && thenBlock != nil {
		rewriteChainReads(thenBlock, recvToks, vName, off)
	}
	// else 块首排除法 shadow：`recv := recv.(Narrow);`。
	if !negated && elseBlock != nil && blockUsesName(elseBlock, recv) {
		if narrow := elseNarrow(recv, typ, unions); narrow != "" {
			injectAtBlockStart(elseBlock, recvTypeAssertNodes(recv, narrow, off))
		}
	}
}

// findElseBlock 在 if 节点中定位 else 关键字之后的 NBlock（不含 else-if 嵌套情形）。
func findElseBlock(ifNode *Node) *Node {
	seenElse := false
	for _, c := range ifNode.Children {
		if c.Kind == NKeyword && c.Text() == "else" {
			seenElse = true
			continue
		}
		if seenElse && c.Kind == NBlock {
			return c
		}
	}
	return nil
}

// blockUsesName 判断块内是否出现名为 name 的标识符叶。
func blockUsesName(block *Node, name string) bool {
	if block == nil || name == "" {
		return false
	}
	found := false
	walk(block, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}

// tailUsesName 判断尾部条件文本中是否出现标识符 name（用词法切分，避免子串误判）。
func tailUsesName(tail, name string) bool {
	if tail == "" || name == "" {
		return false
	}
	for _, t := range compiler.New(tail).AllTokens() {
		if t.Kind == compiler.Ident && t.Text == name {
			return true
		}
	}
	return false
}

// textLeaves 把一段源码文本词法化成叶节点序列（用于 lead 原样保留）。
func textLeaves(s string, off int) []*Node {
	var out []*Node
	for _, t := range compiler.New(s).AllTokens() {
		if t.Kind == compiler.EOF {
			continue
		}
		out = append(out, &Node{Kind: classifyLeaf(t), Tok: t, From: off, To: off + 1})
	}
	return out
}

// tailLeaves 把尾部条件词法化，并把 recv 标识符读替换为 vName（写目标保持不变，切片内
// 尾部不会是写目标）。
func tailLeaves(s, recv, vName string, off int) []*Node {
	var out []*Node
	toks := compiler.New(s).AllTokens()
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind == compiler.EOF {
			continue
		}
		if t.Kind == compiler.Ident && t.Text == recv {
			out = append(out, &Node{Kind: NIdent, Tok: tokIdent(vName, off), From: off, To: off + 1})
			continue
		}
		out = append(out, &Node{Kind: classifyLeaf(t), Tok: t, From: off, To: off + 1})
	}
	return out
}

// recvShadowNodes 构造 `recv := v;` 的叶节点序列（不含块首空格）。
func recvShadowNodes(recv, v string, off int) []*Node {
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
	}
	return []*Node{
		leaf(NTrivia, tokSpace(" ", off)), leaf(NIdent, tokIdent(recv, off)),
		leaf(NTrivia, tokSpace(" ", off)), leaf(NPunct, tokOp(":=", off)),
		leaf(NTrivia, tokSpace(" ", off)), leaf(NIdent, tokIdent(v, off)),
		leaf(NPunct, tokOp(";", off)),
	}
}

// recvTypeAssertNodes 构造 `recv := recv.(Narrow);` 的叶节点序列。
func recvTypeAssertNodes(recv, narrow string, off int) []*Node {
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
	}
	return []*Node{
		leaf(NTrivia, tokSpace(" ", off)), leaf(NIdent, tokIdent(recv, off)),
		leaf(NTrivia, tokSpace(" ", off)), leaf(NPunct, tokOp(":=", off)),
		leaf(NTrivia, tokSpace(" ", off)), leaf(NIdent, tokIdent(recv, off)),
		leaf(NPunct, tokOp(".", off)), leaf(NPunct, tokOp("(", off)),
		leaf(NIdent, tokIdent(narrow, off)), leaf(NPunct, tokOp(")", off)),
		leaf(NPunct, tokOp(";", off)),
	}
}

// injectAtBlockStart 在块的首个子节点（'{'）之后插入节点序列。
func injectAtBlockStart(block *Node, nodes []*Node) {
	if block == nil || len(nodes) == 0 {
		return
	}
	next := make([]*Node, 0, len(block.Children)+len(nodes))
	next = append(next, block.Children[0])
	for _, nn := range nodes {
		nn.Parent = block
		next = append(next, nn)
	}
	next = append(next, block.Children[1:]...)
	block.Children = next
}

// elseNarrow 计算 else 分支的排除法收窄类型：recv 联合成员减去守卫类型后若恰好剩
// 一个具体类型则返回它，否则返回空（不注入 shadow，与编译器 canAssertSingle 一致）。
func elseNarrow(recv, guarded string, unions map[string][]string) string {
	members := unions[recv]
	if len(members) == 0 {
		return ""
	}
	var rest []string
	for _, m := range members {
		if m != guarded {
			rest = append(rest, m)
		}
	}
	if len(rest) == 1 {
		return rest[0]
	}
	return ""
}

// blockUsesChain 判断块内是否出现与 recvToks 匹配的 selector 链读。
// 链在树上表现为 NSelector 节点（b . val）；把其文本拼成 "b.val" 与 chain 比对。
func blockUsesChain(block *Node, chain string) bool {
	if block == nil || chain == "" {
		return false
	}
	recvToks := strings.Split(chain, ".")
	// 使用判定：读写均算（与编译器 chainUsedInRange 一致），故 includeWrites=true。
	_, runs := chainLeafRuns(block, recvToks, true)
	return len(runs) > 0
}

// selectorText 拼接 NSelector 子树中的标识符文本（b . val → "b.val"）。
func selectorText(n *Node) string {
	var parts []string
	walk(n, func(x *Node) bool {
		if x.Kind == NIdent && x.Name != "" {
			parts = append(parts, x.Name)
		}
		return true
	})
	return strings.Join(parts, ".")
}

// flatLeaves 按 printer 输出顺序收集子树中的所有叶节点（含 trivia 叶）。
func flatLeaves(n *Node, out *[]*Node) {
	if len(n.Children) == 0 {
		*out = append(*out, n)
		return
	}
	for _, c := range n.Children {
		flatLeaves(c, out)
	}
}

// chainLeafRuns 在叶序列中找出与 recvToks 匹配的连续标识符链（中间允许 trivia 与 '.'）。
// 返回匹配到的叶子区间 [start,end)；includeWrites=false 时排除写目标（链后紧跟赋值/自增
// 运算符），=true 时读写均算（供"是否使用"判定）。
func chainLeafRuns(block *Node, recvToks []string, includeWrites bool) ([]*Node, [][2]int) {
	if block == nil || len(recvToks) < 2 {
		return nil, nil
	}
	var leaves []*Node
	flatLeaves(block, &leaves)
	var runs [][2]int
	for i := 0; i < len(leaves); i++ {
		k := i
		ok := true
		for ri, rt := range recvToks {
			// 每个链成员前跳过 trivia；成员之间还允许 '.' 分隔符。
			for k < len(leaves) && leaves[k].Kind == NTrivia {
				k++
			}
			if ri > 0 && k < len(leaves) && leaves[k].Text() == "." {
				k++
				for k < len(leaves) && leaves[k].Kind == NTrivia {
					k++
				}
			}
			if k >= len(leaves) || leaves[k].Kind != NIdent || leaves[k].Name != rt {
				ok = false
				break
			}
			k++
		}
		if !ok {
			continue
		}
		// 写目标判定：链后第一个非 trivia 叶是赋值/自增运算符则跳过（仅替换时排除）。
		if !includeWrites {
			nk := k
			for nk < len(leaves) && leaves[nk].Kind == NTrivia {
				nk++
			}
			if nk < len(leaves) {
				switch leaves[nk].Text() {
				case "=", "+=", "-=", "*=", "/=", "%=", "++", "--":
					continue
				}
			}
		}
		runs = append(runs, [2]int{i, k})
		i = k - 1
	}
	return leaves, runs
}

// rewriteChainReads 把块内匹配的 selector 链读替换为单个 vName 叶。
// 做法：把链首叶 TextOverride 成 vName，其余叶（含 '.' 与 trivia）标记 Dropped。
func rewriteChainReads(block *Node, recvToks []string, vName string, off int) {
	leaves, runs := chainLeafRuns(block, recvToks, false)
	for _, r := range runs {
		for j := r[0]; j < r[1]; j++ {
			if j == r[0] {
				leaves[j].TextOverride = newText(vName)
			} else {
				leaves[j].Dropped = true
			}
		}
	}
}

// ---------------------------------------------------------------------------
// external 降级（标识符级 tree-to-tree：selector 右侧大小写还原）
//
// 对应 compiler.transformExternal：GX 书写与 Go 大小写解耦，selector 右侧的
// 小写标识符按下述规则还原（产物与 compiler.Compile 字节对齐）：
//   - 左侧是 import 包（含别名）：Go 包符号机械 upperFirst（http.get→http.Get）；
//     GX 来源包按导出表查（受控子集无跨文件契约，走 upperFirst 兜底）。
//   - 右侧是自己的私有字段（小写 NField，非 pub）：保持原样（p.name）。
//   - 右侧是自己的 pub 字段/符号：还原为导出名（p.age→p.Age，对应 pub Age）。
//   - 左侧是变量的其它小写字段/方法（含链尾）：机械 upperFirst（p.foo→p.Foo）。
//   - 已是大写：不动。
//
// 该 pass 与 pubonly 的分工：pubonly 改声明名与普通引用（p_ 前缀 / pub 提升），
// external 只改 selector 右侧字段；必须在 pubonly 之后执行，此时字段声明的
// 原始 IsPub/Name 语义仍保留在节点上（pubonly 只改 TextOverride，不改 Name）。
// ---------------------------------------------------------------------------

// lowerExternal 主流程：收集私有字段/pub 名/包名，改写所有 NSelector 右侧。
func lowerExternal(root *Node) {
	privateFields := map[string]bool{}
	pubNames := map[string]bool{}
	importPkgs := map[string]bool{}

	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NField:
			if !n.IsPub && n.Name != "" {
				privateFields[n.Name] = true
			}
		case NImport:
			pkg := importPackageName(n)
			if pkg != "" {
				importPkgs[pkg] = true
			}
		}
		if isDeclNode(n.Kind) && n.IsPub && n.Name != "" {
			pubNames[upperFirst(n.Name)] = true
		}
		return true
	})

	walk(root, func(n *Node) bool {
		if n.Kind != NSelector {
			return true
		}
		// 右侧标识符：取最后一个 NIdent 子节点（链 p.name.inner 的 inner）。
		var sel *Node
		for _, c := range n.Children {
			if c.Kind == NIdent {
				sel = c
			}
		}
		if sel == nil || sel.Name == "" || !isLowerStart(sel.Name) {
			return true
		}
		// 左侧：第一个子节点是标识符 / NSelector / NParen 等。
		var left *Node
		if len(n.Children) > 0 {
			left = n.Children[0]
		}
		if left != nil && left.Kind == NIdent && importPkgs[left.Name] {
			// import 包符号。GX 来源严格查被导入方导出表（不猜测），对齐
			// compiler.transformExternal 的 ImportGX 分支；Go 来源维持机械 upperFirst。
			if exports, ok := activeGXExports[left.Name]; ok {
				if real, exists := exports[sel.Name]; exists {
					setText(sel, real)
				} else if _, isExport := exports[upperFirst(sel.Name)]; isExport {
					// 书写方已用导出名：原样保留。
				}
				// 未命中（私有符号/拼写错误）：保持书写原样交 Go 检查，不做诊断。
				return true
			}
			setText(sel, upperFirst(sel.Name))
			return true
		}
		// 自己的私有字段：保持小写。
		if privateFields[sel.Name] {
			return true
		}
		// 自己的 pub 字段/符号：用导出名。
		if pubNames[upperFirst(sel.Name)] {
			setText(sel, upperFirst(sel.Name))
			return true
		}
		// 变量 receiver 的其它小写字段/方法：机械 upperFirst。
		setText(sel, upperFirst(sel.Name))
		return true
	})
}

// importPackageName 从 NImport 节点取包名：有别名用别名，否则取路径最后一段
// （去掉引号，net/http → http；github.com/x/y → y）。
func importPackageName(n *Node) string {
	alias := ""
	path := ""
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" && alias == "" {
			alias = c.Name
		}
		if c.Kind == NLit && strings.HasPrefix(c.Text(), "\"") {
			path = strings.Trim(c.Text(), "\"`")
		}
	}
	if alias != "" {
		return alias
	}
	if path == "" {
		return ""
	}
	seg := path
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	return seg
}

// importPackagePath 从 NImport 节点取未加引号的 import 路径（供 GX 来源表查表）。
func importPackagePath(n *Node) string {
	for _, c := range n.Children {
		if c.Kind == NLit && (strings.HasPrefix(c.Text(), "\"") || strings.HasPrefix(c.Text(), "`")) {
			return strings.Trim(c.Text(), "\"`")
		}
	}
	return ""
}

// buildGXExports 从 activeImports（key=import path）+ 源码 import 声明，建立
// 「源码包名/别名 → 被导入方导出表」的映射，只收录 Origin==ImportGX 的条目。
// 与 compiler.collectScopeWithImports 的 Pkg 覆盖语义一致（别名优先）。
func buildGXExports(root *Node) map[string]map[string]string {
	out := map[string]map[string]string{}
	if len(activeImports) == 0 {
		return out
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NImport {
			return true
		}
		path := importPackagePath(n)
		info, ok := activeImports[path]
		if !ok || info.Origin != compiler.ImportGX || len(info.Exports) == 0 {
			return true
		}
		pkg := importPackageName(n)
		if pkg != "" {
			out[pkg] = info.Exports
		}
		return true
	})
	return out
}

// isLowerStart 判断首字符是否小写字母/下划线。
func isLowerStart(s string) bool {
	if s == "" {
		return false
	}
	r := []rune(s)
	c := r[0]
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 0x4e00 && c <= 0x9fff)
}

// ---------------------------------------------------------------------------
// destructure 降级（语句级 tree-to-tree：`{ a, b } := rhs` → 逐字段赋值）
//
// 产物格式（与 compiler.Compile 字节对齐，见 compiler/destructure.go）：
//   短声明单标识符 rhs：  name := p.name\nage := p.age\n
//   var 形态：            var name = p.name\nvar age = p.age\n
//   复杂 rhs（非单 Ident）：__gx_ds_N_M := rhs\nname := __gx_ds_N_M.name\n...
//     N = rhs 首 token 原始下标（DsRhsFrom），M = 字段数。
//
// 生成的 selector 右侧字段名用解构名小写原样（如 name），由后续 lowerExternal
// 按 receiver 形态提升（any→p.Name / 私有字段保持 p.name / pub 字段→p.Age），
// 与 compiler 的 external pass 一致。故本 pass 必须在 lowerExternal 之前。
// rhs 只保留非 trivia token（compiler 去空格），复杂 rhs 的 `f()+1` 无空格。
// ---------------------------------------------------------------------------

// lowerDestructure 主流程：对所有 NDestructure 节点逐字段 desugar。
func lowerDestructure(root *Node) {
	var sites []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NDestructure {
			sites = append(sites, n)
		}
		return true
	})
	for i := len(sites) - 1; i >= 0; i-- {
		desugarDestructure(sites[i])
	}
}

// desugarDestructure 把一条解构语句展开成逐字段赋值节点序列。
func desugarDestructure(n *Node) {
	if n.Parent == nil || len(n.DsNames) == 0 {
		return
	}
	off := n.DsRhsFrom
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
	}
	sp := func() *Node { return leaf(NTrivia, tokSpace(" ", off)) }

	// rhs token：节点内从 DsRhsFrom 起的显著 token（去 trivia），保留原文文本。
	rhsToks := destructureRhsTokens(n, off)
	if len(rhsToks) == 0 {
		return
	}

	// base：简单单标识符 rhs 直接复用；复杂 rhs 先存临时变量。
	base := rhsToks
	prefix := []*Node{}
	complexRhs := !(len(rhsToks) == 1 && rhsToks[0].Kind == compiler.Ident)
	if complexRhs {
		tmp := "__gx_ds_" + strconv.Itoa(n.DsRhsFrom) + "_" + strconv.Itoa(len(n.DsNames))
		leafAt := func(k NodeKind, t compiler.Token) *Node {
			return &Node{Kind: k, Tok: t, From: off, To: off + 1}
		}
		prefix = append(prefix,
			leafAt(NIdent, tokIdent(tmp, off)), sp(),
			leafAt(NPunct, tokOp(":=", off)), sp())
		for _, rt := range rhsToks {
			prefix = append(prefix, leafAt(classifyLeaf(rt), rt))
		}
		prefix = append(prefix, leafAt(NTrivia, tokNewline(off)))
		base = []compiler.Token{tokIdent(tmp, off)}
	}

	// 逐字段生成 `<var >name :=|= base.name\n`。
	var repl []*Node
	repl = append(repl, prefix...)
	for _, nm := range n.DsNames {
		if n.DsUseVar {
			repl = append(repl, leaf(NIdent, tokIdent("var", off)), sp())
		}
		repl = append(repl, leaf(NIdent, tokIdent(nm, off)), sp())
		if n.DsUseVar {
			repl = append(repl, leaf(NPunct, tokOp("=", off)))
		} else {
			repl = append(repl, leaf(NPunct, tokOp(":=", off)))
		}
		repl = append(repl, sp())
		// 字段访问包成 NSelector，供后续 lowerExternal 提升字段名（p.name→p.Name）。
		sel := &Node{Kind: NSelector, From: off, To: off + 1}
		for _, bt := range base {
			sel.Add(leaf(classifyLeaf(bt), bt))
		}
		sel.Add(leaf(NPunct, tokOp(".", off)))
		fieldLeaf := leaf(NIdent, tokIdent(nm, off))
		fieldLeaf.Name = nm
		sel.Add(fieldLeaf)
		repl = append(repl, sel)
		repl = append(repl, leaf(NTrivia, tokNewline(off)))
	}
	for _, r := range repl {
		r.Parent = n
	}
	replaceSelfWithMany(n, repl)
}

// destructureRhsTokens 提取 destructure 节点的右值 token（从 DsRhsFrom 起，去 trivia）。
func destructureRhsTokens(n *Node, off int) []compiler.Token {
	var out []compiler.Token
	for _, c := range n.Children {
		if c.From < n.DsRhsFrom || c.Kind == NTrivia {
			continue
		}
		if c.Tok.Kind != compiler.EOF && c.Tok.Text != "" {
			out = append(out, c.Tok)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// template 降级（标识符/字面量级 tree-to-tree：反引号模板 → 字符串拼接）
//
// 产物格式（与 compiler.Compile 字节对齐，见 compiler/template.go）：
//   `hello ${name}`  →  "hello "+fmt.Sprint(name)
//   `n=${x}` 且 x 静态可判为 int  →  "n="+strconv.Itoa(x)
//   纯静态段用 strconv.Quote 生成双引号字面量；段间用 '+' 连接；全插值退化为单段。
//   import "fmt"/"strconv" 由编译器 ReconcileImports 注入：package 首换行后补 '\n'
//   + 每个 `import "path"\n`；源码已导入则复用不重复。
//
// int 特化受控子集：扫描 `x := <整数字面量>` 声明的 x 视为 int，插值若为单个此类
// 标识符或整数字面量用 strconv.Itoa，其余用 fmt.Sprint。复杂类型推断不在切片内。
// ---------------------------------------------------------------------------

// lowerTemplate 主流程：展开所有模板 lit，收集并注入 fmt/strconv import。
func lowerTemplate(root *Node) {
	intVars := collectIntVars(root)
	existing := collectImportPaths(root)
	needFmt, needStrconv := false, false

	// 先展开所有模板 lit。
	walk(root, func(n *Node) bool {
		if n.Kind == NLit && n.Tok.Kind == compiler.Template {
			expanded, usesFmt, usesStrconv := expandTemplateLit(n, intVars)
			needFmt = needFmt || usesFmt
			needStrconv = needStrconv || usesStrconv
			if len(expanded) > 0 && n.Parent != nil {
				for _, r := range expanded {
					r.Parent = n.Parent
				}
				replaceSelfWithMany(n, expanded)
			}
		}
		return true
	})

	// 注入 import（编译器 deps 顺序 strconv 在 fmt 之前）。
	var paths []string
	if needStrconv && !existing["strconv"] {
		paths = append(paths, "strconv")
	}
	if needFmt && !existing["fmt"] {
		paths = append(paths, "fmt")
	}
	if len(paths) > 0 {
		injectTemplateImports(root, paths)
	}
}

// collectIntVars 收集 `x := <整数字面量>` 声明的 x（int 特化受控子集）。
func collectIntVars(root *Node) map[string]bool {
	out := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind != NAssign {
			return true
		}
		var lhs string
		var rhsInt bool
		for _, c := range n.Children {
			if c.Kind == NIdent && lhs == "" && c.Name != "_" {
				lhs = c.Name
			}
			if c.Kind == NLit && c.Tok.Kind == compiler.Number {
				rhsInt = true
			}
		}
		if lhs != "" && rhsInt {
			out[lhs] = true
		}
		return true
	})
	return out
}

// collectImportPaths 收集源码已导入的包路径末段（fmt/strconv 判重复用）。
func collectImportPaths(root *Node) map[string]bool {
	out := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind == NImport {
			if p := importPackageName(n); p != "" {
				out[p] = true
			}
		}
		return true
	})
	return out
}

// expandTemplateLit 把一个模板 lit 展开成字符串拼接节点序列，返回 (节点, 用fmt, 用strconv)。
func expandTemplateLit(n *Node, intVars map[string]bool) ([]*Node, bool, bool) {
	body := n.Tok.Text
	if len(body) >= 2 && body[0] == '`' && body[len(body)-1] == '`' {
		body = body[1 : len(body)-1]
	}
	parts := splitTemplateParts(body)
	off := n.From

	var segs [][]*Node
	needFmt, needStrconv := false, false
	for _, part := range parts {
		if part.isExpr {
			inner := compiler.New(part.text).AllTokens()
			if len(inner) > 0 && inner[len(inner)-1].Kind == compiler.EOF {
				inner = inner[:len(inner)-1]
			}
			pkg, fn := "fmt", "Sprint"
			if templateExprIsInt(inner, intVars) {
				pkg, fn = "strconv", "Itoa"
			}
			if pkg == "fmt" {
				needFmt = true
			} else {
				needStrconv = true
			}
			leaf := func(k NodeKind, t compiler.Token) *Node {
				return &Node{Kind: k, Tok: t, From: off, To: off + 1}
			}
			seg2 := []*Node{
				leaf(NIdent, tokIdent(pkg, off)), leaf(NPunct, tokOp(".", off)),
				leaf(NIdent, tokIdent(fn, off)), leaf(NPunct, tokOp("(", off)),
			}
			// 用 parser 建内插表达式树（selector 建成 NSelector），使后续 external
			// 能提升其中字段大小写；round-trip 有损时回退到散叶子（受控边界）。
			if expr := parseInnerExpr(inner); expr != nil {
				seg2 = append(seg2, expr)
			} else {
				for _, it := range inner {
					seg2 = append(seg2, leaf(classifyLeaf(it), it))
				}
			}
			seg2 = append(seg2, leaf(NPunct, tokOp(")", off)))
			segs = append(segs, seg2)
		} else if part.text != "" {
			leaf := func(k NodeKind, t compiler.Token) *Node {
				return &Node{Kind: k, Tok: t, From: off, To: off + 1}
			}
			segs = append(segs, []*Node{leaf(NLit, tokString(strconv.Quote(part.text), off))})
		}
	}

	// 用 + 连接。
	var out []*Node
	leaf := func(k NodeKind, t compiler.Token) *Node {
		return &Node{Kind: k, Tok: t, From: off, To: off + 1}
	}
	for i, seg := range segs {
		if i > 0 {
			out = append(out, leaf(NPunct, tokOp("+", off)))
		}
		out = append(out, seg...)
	}
	if len(out) == 0 {
		out = []*Node{leaf(NLit, tokString(`""`, off))}
	}
	return out, needFmt, needStrconv
}

// templateExprIsInt 受控判定：整数字面量，或单个被 collectIntVars 判为 int 的标识符。
func templateExprIsInt(inner []compiler.Token, intVars map[string]bool) bool {
	sig := make([]compiler.Token, 0, len(inner))
	for _, t := range inner {
		if t.Kind != compiler.Space && t.Kind != compiler.Comment && t.Kind != compiler.Newline {
			sig = append(sig, t)
		}
	}
	if len(sig) == 1 {
		if sig[0].Kind == compiler.Number {
			return true
		}
		if sig[0].Kind == compiler.Ident && intVars[sig[0].Text] {
			return true
		}
	}
	return false
}

// tplPart 模板段（静态文本或 ${...} 表达式）。
type tplPart struct {
	text   string
	isExpr bool
}

// splitTemplateParts 按 ${...} 把模板 body 切成静态段与表达式段（与 compiler.parseTemplateParts 一致）。
func splitTemplateParts(body string) []tplPart {
	var parts []tplPart
	var lit strings.Builder
	for i := 0; i < len(body); {
		if body[i] == '$' && i+1 < len(body) && body[i+1] == '{' {
			parts = append(parts, tplPart{text: lit.String()})
			lit.Reset()
			exprStart := i + 2
			j := exprStart
			depth := 1
			for j < len(body) && depth > 0 {
				c := body[j]
				switch c {
				case '"', '\'', '`':
					q := c
					j++
					for j < len(body) {
						if q != '`' && body[j] == '\\' {
							j += 2
							continue
						}
						if body[j] == q {
							j++
							break
						}
						j++
					}
					continue
				case '{':
					depth++
				case '}':
					depth--
				}
				j++
			}
			if depth == 0 {
				parts = append(parts, tplPart{text: body[exprStart : j-1], isExpr: true})
				i = j
			} else {
				lit.WriteString(body[i:])
				i = len(body)
			}
			continue
		}
		lit.WriteByte(body[i])
		i++
	}
	parts = append(parts, tplPart{text: lit.String()})
	return parts
}

// injectTemplateImports 在 package 首换行后插入额外空行 + import 行（与 compiler.injectImportSpecs 一致）。
func injectTemplateImports(root *Node, paths []string) {
	insert := -1
	for i, c := range root.Children {
		if c.Kind == NPackage {
			// package 节点之后的第一个换行 trivia 之后插入。
			insert = i + 1
			for insert < len(root.Children) && root.Children[insert].Kind == NTrivia {
				if root.Children[insert].Tok.Kind == compiler.Newline {
					insert++
					break
				}
				insert++
			}
			break
		}
	}
	if insert < 0 {
		return
	}
	seq := []*Node{}
	seq = append(seq, &Node{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1})
	for _, p := range paths {
		seq = append(seq, &Node{Kind: NImport, Children: []*Node{
			{Kind: NKeyword, Tok: tokIdent("import", 0), From: 0, To: 1},
			{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 0, To: 1},
			{Kind: NLit, Tok: tokString(strconv.Quote(p), 0), From: 0, To: 1},
			{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1},
		}})
	}
	for _, c := range seq {
		c.Parent = root
		markGen(c)
	}
	root.Children = append(root.Children[:insert], append(seq, root.Children[insert:]...)...)
}

// parseInnerExpr 用 frontast parser 把插值 token 序列解析为表达式节点。
// 这样 selector（p.name）建成 NSelector，供 external pass 提升字段大小写。
// 仅当解析后 Print 无损还原原文时才采用，否则返回 nil 回退到散叶子。
func parseInnerExpr(toks []compiler.Token) *Node {
	if len(toks) == 0 {
		return nil
	}
	// 去 EOF。
	trimmed := make([]compiler.Token, 0, len(toks))
	for _, t := range toks {
		if t.Kind != compiler.EOF {
			trimmed = append(trimmed, t)
		}
	}
	if len(trimmed) == 0 {
		return nil
	}
	p := &parser{toks: trimmed}
	expr := p.parseExpr(0)
	// 验证无损：把整棵子树按 Children 顺序拼文本（跳过 nil Tok 的内部节点递归）。
	if nodeFlatText(expr) != rawTokenText(trimmed) {
		return nil
	}
	return expr
}

// nodeFlatText 返回节点子树拼接的文本（printer 语义）。
func nodeFlatText(n *Node) string {
	if n == nil {
		return ""
	}
	if len(n.Children) == 0 {
		return n.Text()
	}
	var b strings.Builder
	for _, c := range n.Children {
		b.WriteString(nodeFlatText(c))
	}
	return b.String()
}

// rawTokenText 拼接 token 文本。
func rawTokenText(toks []compiler.Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.Text)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// enum 降级（代码生成型 tree-to-tree：enum 声明 → type/const/String/Parse）
//
// 产物格式与 compiler.transformEnum + genEnumCode 字节对齐：
//   pub enum color { red, green } →
//     type Color int
//     const ( ColorRed Color = iota; ColorGreen Color = iota )
//     func (x Color) String() string { switch ... }  [int: strconv.Itoa]
//     func ParseColor(s string) (Color, bool) { switch ... }
//   点号引用 color.red → ColorRed；裸类型 color → Color。
//
// pubonly 语义（默认）：pub → upperFirst；无 pub 大写 → p_ 前缀；无 pub 小写 → 原样。
// 常量前缀 = 类型名；parse 函数名 parse/Parse + upperFirst(原名)。
// 别名检测（成员值相同跳过重复 case）用简单显式值比较；iota/位标志表达式求值为长尾边界。
// ---------------------------------------------------------------------------

// enumRef 记录一个 enum 的命名映射，供引用改写。
type enumRef struct {
	name       string // GX 原名（小写书写）
	typeName   string // 生成的 Go 类型名
	constPref  string // 常量前缀
	members    map[string]bool
	memberList []EnumMemberInfo // 保序成员列表（代码生成用）
	parseName  string
	underlying string
}

// lowerEnum 主流程：收集 enum，改写引用，生成代码替换声明，注入 strconv import。
func lowerEnum(root *Node) {
	var enums []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NEnum {
			enums = append(enums, n)
		}
		return true
	})
	if len(enums) == 0 {
		return
	}
	refs := map[string]*enumRef{}
	for _, e := range enums {
		r := buildEnumRef(e)
		refs[r.name] = r
		// 私有大写 enum（Status）兼容小写书写（status.Active）：别名注册。
		if lower := lowerFirst(r.name); lower != r.name {
			refs[lower] = r
		}
	}
	// 第一遍：点号 enum.member → 常量名（命中后跳过子节点，避免 left ident 被当裸类型改）。
	walk(root, func(n *Node) bool {
		if n.Kind == NSelector {
			rewriteEnumSelector(n, refs)
			return false // selector 内部已处理，不再下钻
		}
		return true
	})
	// 第二遍：叶子序列级 enum.member 改写（覆盖调用参数里被 parseParenGroup 透传成散叶子的情况）。
	walk(root, func(n *Node) bool {
		rewriteEnumDottedInChildren(n.Children, refs)
		return true
	})
	// 第三遍：裸类型/parse 名 → 导出名（排除 selector 子节点与 enum 声明内部）。
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name != "" {
			isSelChild := n.Parent != nil && n.Parent.Kind == NSelector
			if r := refs[n.Name]; r != nil && !isSelChild && n.Parent != nil && n.Parent.Kind != NEnum && n.Parent.Kind != NEnumMember {
				setText(n, r.typeName)
			}
		}
		return true
	})
	// 生成代码替换 enum 声明节点。
	needStrconv := false
	for _, e := range enums {
		r := refs[e.Name]
		code := genEnumCodeGo(r)
		leaves := codeTokenLeaves(code, e.From)
		for _, l := range leaves {
			l.Parent = e
		}
		replaceSelfWithMany(e, leaves)
		if r.underlying == "int" {
			needStrconv = true
		}
	}
	if needStrconv && !collectImportPaths(root)["strconv"] {
		injectTemplateImports(root, []string{"strconv"})
	}
}

// buildEnumRef 从 NEnum 节点构造命名映射。
func buildEnumRef(e *Node) *enumRef {
	name := e.Name
	base := name
	switch {
	case e.IsPub:
		base = upperFirst(name)
	case isUpperStart(name):
		base = "p_" + name
	}
	underlying := e.EnumUnderlying
	if underlying == "" {
		underlying = "int"
	}
	parsePrefix := "parse"
	if e.IsPub {
		parsePrefix = "Parse"
	}
	members := map[string]bool{}
	for _, m := range e.EnumMembers {
		members[m.Name] = true
	}
	return &enumRef{
		name: name, typeName: base, constPref: base, members: members,
		memberList: e.EnumMembers,
		parseName:  parsePrefix + upperFirst(name), underlying: underlying,
	}
}

// rewriteEnumSelector 把 enum.member 点号引用改写成裸常量名。
func rewriteEnumSelector(sel *Node, refs map[string]*enumRef) {
	var right *Node
	for _, c := range sel.Children {
		if c.Kind == NIdent {
			right = c
		}
	}
	if right == nil || right.Name == "" {
		return
	}
	// 左侧枚举名：selector 第一个 NIdent 子节点。
	var leftName string
	for _, c := range sel.Children {
		if c.Kind == NIdent {
			leftName = c.Name
			break
		}
	}
	r := refs[leftName]
	if r == nil || !r.members[right.Name] {
		return
	}
	// 整段 selector 替换为常量名叶（改写第一个 ident 文本，清空其余）。
	constName := r.constPref + upperFirst(right.Name)
	setText(sel.Children[0], constName)
	sel.Children[0].Name = constName
	for i := 1; i < len(sel.Children); i++ {
		sel.Children[i].Dropped = true
	}
}

// genEnumCodeGo 移植 compiler.genEnumCode，生成 Go 代码字符串。
func genEnumCodeGo(r *enumRef) string {
	var b strings.Builder
	p, t := r.constPref, r.typeName
	ml := r.memberList
	fmt.Fprintf(&b, "type %s %s\n", t, r.underlying)
	b.WriteString("const (\n")
	lastExpr := "iota"
	for _, m := range ml {
		cn := p + upperFirst(m.Name)
		fmt.Fprintf(&b, "\t%s %s", cn, t)
		val := strings.TrimSpace(m.Value)
		if r.underlying == "string" {
			if val == "" {
				val = strconv.Quote("")
			}
			fmt.Fprintf(&b, " = %s\n", val)
			continue
		}
		if val != "" {
			lastExpr = val
		}
		fmt.Fprintf(&b, " = %s\n", lastExpr)
	}
	b.WriteString(")\n")

	// duplicateValue：成员值与更早成员相同者跳过 String()/Parse() 的 case（别名）。
	// 受控实现：按显式值文本比较；省略值用 iota 序号。复杂表达式求值归边界。
	dup := make([]bool, len(ml))
	seenVal := map[string]bool{}
	iotaN := 0
	for i, m := range ml {
		v := strings.TrimSpace(m.Value)
		if v == "" {
			v = strconv.Itoa(iotaN)
		}
		iotaN++
		if seenVal[v] {
			dup[i] = true
		} else {
			seenVal[v] = true
		}
	}

	// String()
	if r.underlying == "string" {
		fmt.Fprintf(&b, "func (x %s) String() string { return string(x) }\n", t)
	} else {
		fmt.Fprintf(&b, "func (x %s) String() string {\n\tswitch x {\n", t)
		for i, m := range ml {
			if dup[i] {
				continue
			}
			cn := p + upperFirst(m.Name)
			fmt.Fprintf(&b, "\tcase %s:\n\t\treturn %s\n", cn, strconv.Quote(m.Name))
		}
		b.WriteString("\t}\n\treturn strconv.Itoa(int(x))\n}\n")
	}

	// Parse()
	fmt.Fprintf(&b, "func %s(s string) (%s, bool) {\n\tswitch s {\n", r.parseName, t)
	seenKey := map[string]bool{}
	for _, m := range ml {
		cn := p + upperFirst(m.Name)
		var key string
		if r.underlying == "string" {
			v := strings.TrimSpace(m.Value)
			if v != "" {
				key = v
			} else {
				key = strconv.Quote(m.Name)
			}
		} else {
			key = strconv.Quote(m.Name)
		}
		if seenKey[key] {
			continue
		}
		seenKey[key] = true
		fmt.Fprintf(&b, "\tcase %s:\n\t\treturn %s, true\n", key, cn)
	}
	zero := "0"
	if r.underlying == "string" {
		zero = `""`
	}
	fmt.Fprintf(&b, "\t}\n\treturn %s, false\n}\n", zero)
	return b.String()
}

// codeTokenLeaves 用 compiler.Lexer 把代码字符串词法化成叶子节点序列（printer 无损输出）。
func codeTokenLeaves(code string, off int) []*Node {
	var out []*Node
	for _, t := range compiler.New(code).AllTokens() {
		if t.Kind == compiler.EOF {
			continue
		}
		out = append(out, &Node{Kind: classifyLeaf(t), Tok: t, From: off, To: off + 1})
	}
	return out
}

// rewriteEnumDottedInChildren 在节点的直接 Children 叶子序列里改写 enum.member 点号引用。
// 覆盖调用参数等被 parseParenGroup 透传成散叶子的场景。命中后把首叶 Name 设为常量名
// （避免后续裸类型改写重复处理），其余叶子 Dropped。
func rewriteEnumDottedInChildren(cs []*Node, refs map[string]*enumRef) {
	// 收集连续显著叶（跳 trivia/Dropped），记录其在 cs 的下标。
	type sigLeaf struct {
		idx  int
		node *Node
	}
	var sigs []sigLeaf
	for i, c := range cs {
		if c == nil || c.Dropped || c.Kind == NTrivia {
			continue
		}
		sigs = append(sigs, sigLeaf{idx: i, node: c})
	}
	for i := 0; i+2 < len(sigs); i++ {
		a, dot, b := sigs[i], sigs[i+1], sigs[i+2]
		if a.node.Kind != NIdent || dot.node.Text() != "." || b.node.Kind != NIdent {
			continue
		}
		r := refs[a.node.Name]
		if r == nil || !r.members[b.node.Name] {
			continue
		}
		constName := r.constPref + upperFirst(b.node.Name)
		setText(a.node, constName)
		a.node.Name = constName
		dot.node.Dropped = true
		b.node.Dropped = true
		i += 2
	}
}

// ---------------------------------------------------------------------------
// collections 降级（标识符级 tree-to-tree：按需 []T → list.List[T]）
//
// 对应 compiler.transformCollections：当文件用到链式方法（xs.len()/xs.map(...) 等），
// 全局把所有切片类型 []T 提升为 list.List[T]，注入 runtime/list import；
// 方法名大小写由 external pass 处理（小写 chainMethods → 大写）。
//
// 触发判定：NCall 的 callee 是 NSelector 且右侧方法名（小写）在 chainMethods。
// 受控子集：简单切片类型 []T / 复合字面量 []T{...}（parser 已建成 NSliceType/NCompositeLit）。
// 复杂 receiver（list.Of 包裹）、map/filter 融合、嵌套复杂类型归边界。
// ---------------------------------------------------------------------------

// chainMethods GX 小写方法名集合（对应 compiler.chainMethods 的键）。
var chainMethods = map[string]string{
	"map": "Map", "filter": "Filter", "reduce": "Reduce", "forEach": "Each",
	"find": "Find", "findLast": "FindLast", "findIndex": "FindIndex", "findLastIndex": "FindLastIndex",
	"some": "Some", "every": "Every", "includes": "Includes", "indexOf": "IndexOf", "lastIndexOf": "LastIndexOf",
	"reduceRight": "ReduceRight", "flatMap": "FlatMap", "join": "Join", "concat": "Concat", "slice": "Slice",
	"at": "At", "toSorted": "ToSorted", "toReversed": "ToReversed", "with": "With", "len": "Len",
}

const listImportPath = "github.com/robertpanvip/gox-core/runtime/list"

// lowerCollections 主流程：检测链式方法 → 提升切片类型 → 注入 list import。
func lowerCollections(root *Node) {
	if hasNoCollectionsPragma(root) || !hasChainMethod(root) {
		return
	}
	// 改写链式方法名为 chainMethods 的目标值（external 的机械 upperFirst 对 forEach→Each 等不准）。
	rewriteChainMethodNames(root)
	// 提升所有 NSliceType 与 NCompositeLit 内的 [] 前缀。
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NSliceType:
			promoteSliceTypeNode(n)
			return true // 继续下钻，元素类型可能还是切片（[][]int）
		case NCompositeLit:
			promoteCompositeLit(n)
			return true
		}
		return true
	})
	if !collectImportPaths(root)["list"] {
		injectTemplateImports(root, []string{listImportPath})
	}
}

// hasChainMethod 判断文件是否用到链式方法调用。
func hasChainMethod(root *Node) bool {
	found := false
	importPkgs := collectImportPaths(root)
	walk(root, func(n *Node) bool {
		if found || n.Kind != NCall || len(n.Children) == 0 {
			return !found
		}
		callee := n.Children[0]
		if callee.Kind != NSelector {
			return true
		}
		// 右侧方法名 = selector 的最后一个 NIdent（左侧 receiver 可能是 ident/复合字面量/调用）。
		var method string
		var left *Node
		var idents []*Node
		for _, c := range callee.Children {
			if c.Kind == NIdent {
				idents = append(idents, c)
			}
		}
		if len(idents) >= 1 {
			method = idents[len(idents)-1].Name
			if len(idents) >= 2 {
				left = idents[len(idents)-2]
			}
		}
		if method == "" {
			return true
		}
		// 方法名可能是小写（external 之前）或大写（external 已提升为 Go 方法名）。
		if _, ok := chainMethods[method]; !ok && !isUpperChainMethod(method) {
			return true
		}
		// import 包名排除（fmt.println 等，虽 external 已大写，双保险）。
		if left != nil && importPkgs[left.Name] {
			return true
		}
		found = true
		return false
	})
	return found
}

// promoteSliceTypeNode 把 NSliceType 节点 `[]T` 的 Children 改成 `list . List [ T ]`。
func promoteSliceTypeNode(n *Node) {
	// 原 Children: '[' (trivia) ']' (trivia) T...。保留元素类型子树（最后一个非 trivia 子节点）。
	var elem *Node
	for _, c := range n.Children {
		if c.Kind != NTrivia && c.Text() != "[" && c.Text() != "]" {
			elem = c
			break
		}
	}
	if elem == nil {
		return
	}
	off := n.From
	leaf := func(k NodeKind, t compiler.Token) *Node {
		return &Node{Kind: k, Tok: t, From: off, To: off + 1}
	}
	n.Children = []*Node{
		leaf(NIdent, tokIdent("list", off)), leaf(NPunct, tokOp(".", off)),
		leaf(NIdent, tokIdent("List", off)), leaf(NPunct, tokOp("[", off)),
		elem, leaf(NPunct, tokOp("]", off)),
	}
	n.Children[0].Gen = true // 生成的 list 包名，供别名归一化改名
	for _, c := range n.Children {
		c.Parent = n
	}
}

// promoteCompositeLit 把 NCompositeLit 的 `[]T{...}` 前缀改为 `list.List[T]{...}`。
func promoteCompositeLit(n *Node) {
	// 原 Children: '[' (trivia) ']' (trivia) T '{' ... '}'。
	// 找第一个 '[' 与 ']' 的下标、元素类型节点、以及 '{' 的下标。
	lb, rb, brace := -1, -1, -1
	for i, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if lb < 0 && c.Text() == "[" {
			lb = i
		} else if lb >= 0 && rb < 0 && c.Text() == "]" {
			rb = i
		} else if rb >= 0 && brace < 0 && c.Text() == "{" {
			brace = i
			break
		}
	}
	if lb < 0 || rb < 0 || brace < 0 {
		return
	}
	off := n.From
	leaf := func(k NodeKind, t compiler.Token) *Node {
		return &Node{Kind: k, Tok: t, From: off, To: off + 1}
	}
	// 新 Children = '[' ']' 区间前保留 + list.List[ + 类型节点(rb+1..brace) + ] + '{' 后保留。
	prefix := []*Node{}
	for i := 0; i < lb; i++ {
		prefix = append(prefix, n.Children[i])
	}
	prefix = append(prefix,
		leaf(NIdent, tokIdent("list", off)), leaf(NPunct, tokOp(".", off)),
		leaf(NIdent, tokIdent("List", off)), leaf(NPunct, tokOp("[", off)))
	prefix[len(prefix)-4].Gen = true // 生成的 list 包名，供别名归一化改名
	for i := rb + 1; i < brace; i++ {
		prefix = append(prefix, n.Children[i])
	}
	prefix = append(prefix, leaf(NPunct, tokOp("]", off)))
	for i := brace; i < len(n.Children); i++ {
		prefix = append(prefix, n.Children[i])
	}
	n.Children = prefix
	for _, c := range n.Children {
		c.Parent = n
	}
}

// isUpperChainMethod 判断大写方法名是否是 chainMethods 的 Go 方法名（external 提升后形态）。
func isUpperChainMethod(s string) bool {
	for _, goName := range chainMethods {
		if goName == s {
			return true
		}
	}
	return s == "MapFilter"
}

// hasNoCollectionsPragma 检测源码里的 gx:nocollections 注释（跳过集合变换）。
func hasNoCollectionsPragma(root *Node) bool {
	found := false
	walk(root, func(n *Node) bool {
		if found || n.Kind != NTrivia {
			return !found
		}
		if strings.Contains(n.Text(), "gx:nocollections") {
			found = true
			return false
		}
		return true
	})
	return found
}

// rewriteChainMethodNames 把链式调用的方法名改写成 chainMethods 的目标值。
// external 的机械 upperFirst 对 forEach→Each 等非机械映射不准，这里按映射覆盖。
func rewriteChainMethodNames(root *Node) {
	walk(root, func(n *Node) bool {
		if n.Kind != NCall || len(n.Children) == 0 {
			return true
		}
		callee := n.Children[0]
		if callee.Kind != NSelector {
			return true
		}
		var idents []*Node
		for _, c := range callee.Children {
			if c.Kind == NIdent {
				idents = append(idents, c)
			}
		}
		if len(idents) == 0 {
			return true
		}
		methodNode := idents[len(idents)-1]
		if goName, ok := chainMethods[methodNode.Name]; ok {
			setText(methodNode, goName)
		}
		return true
	})
}

// ---------------------------------------------------------------------------
// objectlit 降级（标识符级 tree-to-tree：省略类型元素补全）
//
// 对应 compiler.transformObjectLits 的省略类型补全：切片复合字面量 `[]T{ {..}, {..} }`
// 里的裸 `{...}` 元素补成 `T{...}`（编译器要求复合字面量元素显式类型）。
// 具名字面量 `T{...}` 的 pub 改写已由 lowerPub/lowerExternal 覆盖。
// 字段默认值补全与 genD mask（applyDefaults）是独立的重机制，归为边界。
// ---------------------------------------------------------------------------

// lowerObjectLit 主流程：对 []T{...} 补全省略类型的元素。
func lowerObjectLit(root *Node) {
	walk(root, func(n *Node) bool {
		if n.Kind == NCompositeLit {
			fillOmittedElementTypes(n)
		}
		return true
	})
	// 独立的裸对象字面量 `{ field: value, ... }`（:= / = / 实参 / return / 容器元素
	// / 嵌套字段值 / & 前缀）按上下文补全为匿名 struct 或具名类型，对齐
	// compiler.transformObjectLits + resolveExpectType + buildAnonymousStructType。
	expandBareObjectLits(root)
}

// fillOmittedElementTypes 把 []T{ {..}, .. } 中的裸 {...} 元素补成 T{...}。
func fillOmittedElementTypes(n *Node) {
	// 定位 Children: '[' (trivia) ']' (trivia) 类型节点 '{' ... outerClose '}'
	lb, rb, open := -1, -1, -1
	for i, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if lb < 0 && c.Text() == "[" {
			lb = i
		} else if lb >= 0 && rb < 0 && c.Text() == "]" {
			rb = i
		} else if rb >= 0 && open < 0 && c.Text() == "{" {
			open = i
			break
		}
	}
	if lb < 0 || rb < 0 || open < 0 {
		return
	}
	// 元素类型：rb+1..open 之间的非 trivia 节点的输出文本。
	var typeText string
	for i := rb + 1; i < open; i++ {
		c := n.Children[i]
		if c.Kind == NTrivia {
			continue
		}
		typeText += nodeFlatText(c)
	}
	if typeText == "" {
		return
	}

	// 扫描 open+1 .. 末尾（外层 '}' 前），找出顶层逗号分隔的元素段中，以 '{' 开头的裸元素。
	// 只处理深度 1（外层花括号内）的元素，跳过嵌套。
	var insertAt []int // 在 Children 的这些下标前插入类型名叶
	depth := 1         // 已进入外层 '{'（open）
	atElemStart := true
	elemStartIdx := -1
	hasColon := false
	for i := open + 1; i < len(n.Children); i++ {
		c := n.Children[i]
		if c.Kind == NTrivia {
			continue
		}
		tx := c.Text()
		if tx == "{" {
			if depth == 1 && atElemStart {
				elemStartIdx = i
				hasColon = false
				atElemStart = false
			}
			depth++
			continue
		}
		if tx == "}" {
			depth--
			if depth == 1 && elemStartIdx >= 0 && hasColon {
				insertAt = append(insertAt, elemStartIdx) // 具名裸元素结束，补类型
			}
			if depth == 1 {
				elemStartIdx = -1
			}
			if depth == 0 { // 外层结束
				break
			}
			continue
		}
		if tx == "," && depth == 1 {
			atElemStart = true
			elemStartIdx = -1
			continue
		}
		if tx == ":" && depth >= 2 && elemStartIdx >= 0 {
			hasColon = true
		}
		if depth == 1 {
			atElemStart = false // 元素以标识符/字面量开头（已有类型），不补
		}
	}
	if len(insertAt) == 0 {
		return
	}

	// 从后往前插入类型名叶，避免下标漂移。
	off := n.From
	for k := len(insertAt) - 1; k >= 0; k-- {
		idx := insertAt[k]
		typeLeaf := &Node{Kind: NIdent, Tok: tokIdent(typeText, off), From: off, To: off + 1, Name: typeText}
		typeLeaf.Parent = n
		n.Children = append(n.Children[:idx], append([]*Node{typeLeaf}, n.Children[idx:]...)...)
	}
}

// ---------------------------------------------------------------------------
// 裸对象字面量补全（{ field: value, ... } → 匿名 struct / 具名类型）
//
// parser 把裸 `{...}` 拆成散叶子（字段成为 exprstmt），因此这里在全局叶子序列
// 上操作，手法与 wrapExplicitSigFieldValues 一致。对齐 compiler 的
// detectObjectLits + resolveExpectType + inferValueType + buildAnonymousStructType：
//   - 前缀是 := / = / , / ( / return / : / { / & 的 `{` 才是对象字面量；
//   - 期望类型来自 var 声明 / 变量赋值 / 函数实参 / return / 容器元素；
//   - 期望类型是具名 struct → T{...}；any / 无 → struct{ f T; ... }{...}；
//   - 字段类型从字面量 / 变量声明 / 函数调用返回 / 嵌套对象反推。
// ---------------------------------------------------------------------------

// objLitEnv 汇总裸对象字面量推断所需的环境（均在 pub 降级后的树上，名字已是 emitted 形态）。
type objLitEnv struct {
	varTypes    map[string]string // 变量名 → 类型文本（var / := / 形参 / for 变量）
	funcResults map[string]string // 函数名 → 首个返回类型文本
	funcParams  map[string][]string
	structs     map[string]map[string]string // 类型名 → 字段 → 类型（lowerCtx.structFields）
	ctx         *lowerCtx
}

func collectObjLitEnv(root *Node) *objLitEnv {
	e := &objLitEnv{
		varTypes:    map[string]string{},
		funcResults: map[string]string{},
		funcParams:  map[string][]string{},
		structs:     map[string]map[string]string{},
	}
	if activeLowerCtx != nil {
		e.ctx = activeLowerCtx
		for k, v := range activeLowerCtx.funcParamTypes {
			e.funcParams[k] = v
		}
		for k, v := range activeLowerCtx.structFields {
			e.structs[k] = v
		}
	}
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NVar:
			// var/sig 声明的显式类型（AST 可靠，覆盖 var p Point）。
			if n.Name != "" {
				if t := objVarDeclType(n); t != "" {
					e.varTypes[n.Name] = t
				}
			}
		case NFunc:
			// 形参类型 → 变量环境；函数返回类型 → funcResults。
			var paren *Node
			for _, ch := range n.Children {
				if ch.Kind == NParen {
					paren = ch
					break
				}
			}
			fn := n.Name
			if e.ctx != nil {
				fn = e.ctx.rename(n.Name)
			}
			if paren != nil {
				for _, seg := range fdParenSegs(paren.Children) {
					name, typ := objParamNameType(paren.Children, seg[0], seg[1])
					if name != "" && typ != "" {
						e.varTypes[name] = typ
					}
				}
			}
			if rt := objFuncResultType(n); rt != "" {
				e.funcResults[fn] = rt
			}
		}
		return true
	})
	// 变量类型统一用叶子序列扫描（AST 节点形态多样：for 头/短声明/普通赋值
	// 的 NAssign 位置不一），识别 `name := <literal>` / `var name T` / `name = <literal>`。
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for k, l := range leaves {
		if (l.Text() == ":=" || l.Text() == "=") && l.Kind != NTrivia {
			// 左边最近标识符；右边最近字面量。
			pv := prevSigLeafAt(leaves, k)
			nx := nextSigLeaf(leaves, k+1)
			if pv != nil && nx >= 0 && nx < len(leaves) &&
				(pv.Kind == NIdent || pv.Kind == NKeyword) {
				if t := objLitTokenType(leaves[nx].Text()); t != "any" {
					if _, exists := e.varTypes[pv.Text()]; !exists {
						e.varTypes[pv.Text()] = t
					}
				}
			}
		}
		// var name TYPE：TYPE 紧跟在 name 后（无 '=' 时）。
		if l.Kind == NKeyword && l.Text() == "var" {
			nameIdx := nextSigLeaf(leaves, k+1)
			if nameIdx >= 0 && nameIdx < len(leaves) {
				typeIdx := nextSigLeaf(leaves, nameIdx+1)
				if typeIdx >= 0 && typeIdx < len(leaves) &&
					leaves[typeIdx].Text() != "=" && objIsTypeName(leaves[typeIdx]) {
					e.varTypes[leaves[nameIdx].Text()] = leaves[typeIdx].Text()
				}
			}
		}
	}
	return e
}

// objIsTypeName 判断叶子是否是基础/具名类型名（用于 var name TYPE 收集）。
func objIsTypeName(l *Node) bool {
	switch l.Text() {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"string", "bool", "byte", "rune", "float32", "float64", "any":
		return true
	}
	return (l.Kind == NIdent || l.Kind == NKeyword) && isUpperStart(l.Text())
}

// objParamNameType 从形参段提取 (name, type)。
func objParamNameType(children []*Node, from, to int) (string, string) {
	var name, typ string
	for i := from; i < to; i++ {
		c := children[i]
		if c.Kind == NTrivia {
			continue
		}
		if name == "" && c.Kind == NIdent {
			name = c.Name
			if name == "" {
				name = c.Text()
			}
			continue
		}
		if name != "" {
			typ = paramSegType(children, from, to)
			break
		}
	}
	return name, typ
}

// objFuncResultType 取函数签名的首个返回类型文本。
func objFuncResultType(n *Node) string {
	for _, c := range n.Children {
		if c.Kind != NParen {
			continue
		}
		// 跳过 paren，往后找返回类型（NFunc 的 children 顺序：keyword ident paren [result] block）。
	}
	seenParen := false
	var t strings.Builder
	for _, c := range n.Children {
		if c.Kind == NParen {
			if seenParen {
				break // 第二个 paren 是方法 receiver 或后续，停。
			}
			seenParen = true
			continue
		}
		if !seenParen || c.Kind == NTrivia || c.Kind == NBlock {
			continue
		}
		t.WriteString(nodeFlatText(c))
	}
	ts := strings.TrimSpace(t.String())
	if ts != "" {
		// 多返回值 (int, string)：取首个。
		if i := strings.Index(ts, ","); i >= 0 {
			ts = strings.TrimSpace(strings.Trim(ts[:i], "("))
		}
		ts = strings.Trim(ts, "() ")
		if isAnyLikeFront(ts) || strings.HasPrefix(ts, "interface") {
			return ""
		}
		return ts
	}
	return ""
}

// objVarDeclType 从 var/sig 声明节点取显式类型文本。
func objVarDeclType(n *Node) string {
	for _, c := range n.Children {
		if c.Kind == NTrivia || c.Kind == NKeyword {
			continue
		}
		if c.Kind == NIdent && c.Name == n.Name {
			continue
		}
		if c.Text() == "=" {
			break
		}
		t := nodeFlatText(c)
		if t != "" {
			return t
		}
	}
	return ""
}

// objAssignNameType 从赋值节点提取 (LHS 变量名, 右值简单类型)。
func objAssignNameType(n *Node) (string, string) {
	var lhs string
	var rhsNode *Node
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" && c.Name != "_" && lhs == "" {
			lhs = c.Name
			continue
		}
		if c.Kind == NAssign && rhsNode == nil {
			// 右值在其后的兄弟节点里。
		}
	}
	// 右值：取赋值节点内最后一个非 trivia 且非 LHS/assign 的子节点的文本。
	var last *Node
	for _, c := range n.Children {
		if c.Kind == NTrivia || c.Kind == NIdent || c.Kind == NAssign {
			continue
		}
		last = c
	}
	if last != nil {
		rhsNode = last
	}
	if rhsNode == nil {
		return lhs, ""
	}
	return lhs, objTypeFromExprText(nodeFlatText(rhsNode))
}

// objTypeFromExprText 从简单表达式文本反推基础类型。
func objTypeFromExprText(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(t, "\"") || strings.HasPrefix(t, "`"):
		return "string"
	case t == "true" || t == "false":
		return "bool"
	case strings.ContainsAny(t, ".eE"):
		return "float64"
	case isAllDigits(t):
		return "int"
	}
	return ""
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// expandBareObjectLits 主流程：叶子序列识别 → 推断 → setText 插入类型前缀。
func expandBareObjectLits(root *Node) {
	env := collectObjLitEnv(root)
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)

	// 两阶段：先在原始叶子序列上算出所有补全前缀（避免内层 setText 改写后
	// 外层读到复合文本导致括号深度错乱），再统一写入。
	type patch struct {
		leaf   *Node
		prefix string
	}
	var patches []patch
	for i := 0; i < len(leaves); i++ {
		c := leaves[i]
		if c.Kind != NPunct || c.Text() != "{" {
			continue
		}
		if !objLiteExprStart(leaves, i) {
			continue
		}
		closeIdx := objMatchBrace(leaves, i)
		if closeIdx < 0 {
			continue
		}
		first := nextSigLeaf(leaves, i+1)
		if first < 0 || first >= closeIdx {
			continue
		}
		if leaves[first].Text() != "}" {
			if leaves[first].Kind != NIdent && leaves[first].Kind != NKeyword {
				continue
			}
			colon := nextSigLeaf(leaves, first+1)
			if colon < 0 || colon >= closeIdx || leaves[colon].Text() != ":" {
				continue
			}
		}
		prefix := objExpectPrefix(leaves, i, env)
		if prefix == "" {
			prefix = objBuildAnonStruct(leaves, i+1, closeIdx, env)
		}
		if prefix == "" {
			continue
		}
		patches = append(patches, patch{c, prefix})
	}
	// 阶段二：统一 setText。
	for _, p := range patches {
		setText(p.leaf, p.prefix+"{")
	}
}

// objLiteExprStart 判断 leaves[idx] 的 '{' 是否处于对象字面量表达式起始位置。
func objLiteExprStart(leaves []*Node, idx int) bool {
	pv := prevSigLeafAt(leaves, idx)
	if pv == nil {
		return false
	}
	switch pv.Text() {
	case ":=", "=", ",", "(", "return", ":", "&":
		// ',' 前缀：函数实参 f(a, {...}) 要补；容器元素 []T{e1, {...}} 由
		// fillOmittedElementTypes 处理，不能再补一层。
		if pv.Text() == "," && objInContainerLiteral(leaves, idx) {
			return false
		}
		return true
	}
	return false
}

// objInContainerLiteral 判断 leaves[idx] 的 '{' 是否处于 []T{...} / map[K]V{...}
// 这类带类型前缀的容器字面量内部（作为元素/value）。
func objInContainerLiteral(leaves []*Node, idx int) bool {
	depth := 0
	for k := idx - 1; k >= 0; k-- {
		t := leaves[k].Text()
		switch t {
		case "}", ")":
			depth++
		case "{", "(":
			if depth > 0 {
				depth--
			} else if t == "{" {
				// []T{ 形态：'{' 前依次是 T、']' → prev(prev(brace)) == ']'。
				pvIdx := prevSigLeafIndex(leaves, k)
				if pvIdx < 0 { return false }
				ppv := prevSigLeafAt(leaves, pvIdx)
				if ppv != nil && ppv.Text() == "]" {
					return true
				}
				pv := prevSigLeafAt(leaves, k)
				if pv != nil && (pv.Text() == "map" || pv.Text() == "List" || pv.Text() == "list") {
					return true
				}
				return false
			}
		}
	}
	return false
}

// objMatchBrace 从 '{' 叶下标起做花/圆/方括号平衡，返回匹配 '}' 的下标。
func objMatchBrace(leaves []*Node, open int) int {
	depth := 0
	for k := open; k < len(leaves); k++ {
		switch leaves[k].Text() {
		case "{", "(", "[":
			depth++
		case "}", ")", "]":
			depth--
			if depth == 0 && leaves[k].Text() == "}" {
				return k
			}
		}
	}
	return -1
}

// objBuildAnonStruct 为 [from,to) 内的字段生成 "struct{ f T; ... }" 文本。
func objBuildAnonStruct(leaves []*Node, from, to int, env *objLitEnv) string {
	var parts []string
	for _, seg := range objTopLevelSegs(leaves, from, to) {
		colon := -1
		depth := 0
		for k := seg[0]; k < seg[1]; k++ {
			switch leaves[k].Text() {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			case ":":
				if depth == 0 {
					colon = k
				}
			}
		}
		if colon < 0 {
			continue
		}
		name := ""
		for k := seg[0]; k < colon; k++ {
			if leaves[k].Kind == NIdent || leaves[k].Kind == NKeyword {
				name = leaves[k].Text()
				break
			}
		}
		valFrom := nextSigLeaf(leaves, colon+1)
		if name == "" || valFrom < 0 || valFrom >= seg[1] {
			continue
		}
		vt := objInferValueType(leaves, valFrom, seg[1], env)
		parts = append(parts, name+" "+vt)
	}
	return "struct{ " + strings.Join(parts, "; ") + " }"
}

// objTopLevelSegs 按顶层逗号把 [from,to) 切成字段段。
func objTopLevelSegs(leaves []*Node, from, to int) [][2]int {
	var segs [][2]int
	start := -1
	depth := 0
	for i := from; i < to; i++ {
		t := leaves[i].Text()
		switch t {
		case "{", "(", "[":
			depth++
		case "}", ")", "]":
			if depth > 0 {
				depth--
			}
		case ",":
			if depth == 0 {
				if start >= 0 {
					segs = append(segs, [2]int{start, i})
				}
				start = -1
				continue
			}
		}
		if start < 0 && leaves[i].Kind != NTrivia {
			start = i
		}
	}
	if start >= 0 {
		segs = append(segs, [2]int{start, to})
	}
	return segs
}

// objInferValueType 从值叶子区间 [from,to) 反推类型文本（对齐 compiler.inferValueType）。
func objInferValueType(leaves []*Node, from, to int, env *objLitEnv) string {
	if from >= to {
		return "any"
	}
	first := nextSigLeaf(leaves, from)
	if first < 0 || first >= to {
		return "any"
	}
	last := -1
	for k := to - 1; k >= from; k-- {
		if leaves[k].Kind != NTrivia {
			last = k
			break
		}
	}
	// 嵌套裸对象（已展开为 struct{...}{...} 或 T{...}）。
	if leaves[first].Text() == "{" || leaves[first].Text() == "struct" {
		if leaves[first].Text() == "struct" {
			// 取 struct{...} 完整类型文本。
			depth := 0
			end := first
			for k := first; k < to; k++ {
				if leaves[k].Text() == "{" { depth++ }
				if leaves[k].Text() == "}" { depth--; if depth == 0 { end = k; break } }
			}
			return objLeavesText(leaves, first, end+1)
		}
		close := objMatchBrace(leaves, first)
		if close > first && close < to {
			return objBuildAnonStruct(leaves, first+1, close, env)
		}
	}
	// 函数调用 name(...) → 返回类型。
	if leaves[first].Kind == NIdent && leaves[first].Name != "" {
		lp := nextSigLeaf(leaves, first+1)
		if lp >= 0 && lp < to && leaves[lp].Text() == "(" {
			depth := 0
			rp := -1
			for k := lp; k < to; k++ {
				if leaves[k].Text() == "(" { depth++ }
				if leaves[k].Text() == ")" { depth--; if depth == 0 { rp = k; break } }
			}
			if rp >= 0 && nextSigLeaf(leaves, rp+1) >= to {
				fn := leaves[first].Name
				if rt := env.funcResults[fn]; rt != "" {
					return env.renameType(rt)
				}
			}
		}
	}
	// 单显著 token：字面量 / 标识符。
	if first == last {
		lt := leaves[first]
		switch lt.Kind {
		case NLit:
			return objLitTokenType(lt.Text())
		case NIdent:
			if t := env.varTypes[lt.Name]; t != "" {
				return env.renameType(t)
			}
			if t := env.varTypes[lt.Text()]; t != "" {
				return env.renameType(t)
			}
		case NKeyword:
			if t := env.varTypes[lt.Text()]; t != "" {
				return env.renameType(t)
			}
		}
		return objLitTokenType(leaves[first].Text())
	}
	// 复合扫描：bool / string / 浮点 / 整数。
	for k := from; k < to; k++ {
		if leaves[k].Text() == "true" || leaves[k].Text() == "false" {
			return "bool"
		}
	}
	for k := from; k < to; k++ {
		if leaves[k].Kind == NLit && strings.HasPrefix(leaves[k].Text(), "\"") {
			return "string"
		}
	}
	for k := from; k < to; k++ {
		if leaves[k].Kind == NLit && strings.ContainsAny(leaves[k].Text(), ".eEpP") {
			return "float64"
		}
	}
	for k := from; k < to; k++ {
		if leaves[k].Kind == NLit && isAllDigits(strings.Trim(leaves[k].Text(), "\"")) {
			return "int"
		}
	}
	return "any"
}

func objLitTokenType(t string) string {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "\"") || strings.HasPrefix(t, "`") {
		return "string"
	}
	if strings.HasPrefix(t, "'") {
		return "rune"
	}
	if t == "true" || t == "false" {
		return "bool"
	}
	if strings.ContainsAny(t, ".eEpP") {
		return "float64"
	}
	if isAllDigits(t) {
		return "int"
	}
	return "any"
}

// objLeavesText 拼接 [from,to) 叶文本。
func objLeavesText(leaves []*Node, from, to int) string {
	var b strings.Builder
	for k := from; k < to; k++ {
		b.WriteString(leaves[k].Text())
	}
	return b.String()
}

// renameType 用 lowerCtx 的降级规则处理类型文本。
func (e *objLitEnv) renameType(t string) string {
	if e == nil || e.ctx == nil || t == "" {
		return t
	}
	return e.ctx.renameTypeText(t)
}

// objExpectPrefix 依据 '{' 前的上下文推断期望类型前缀（返回 "TYPE" 或 ""）。
func objExpectPrefix(leaves []*Node, open int, env *objLitEnv) string {
	pv := prevSigLeafAt(leaves, open)
	if pv == nil {
		return ""
	}
	if pv.Text() == "&" {
		pv = prevSigLeafAt(leaves, prevSigLeafIndex(leaves, open))
		if pv == nil {
			return ""
		}
	}
	switch pv.Text() {
	case ":=", "=":
		return objExpectFromAssign(leaves, open, env)
	case "(":
		return objExpectFromArg(leaves, open, env)
	case ",":
		if objInContainerLiteral(leaves, open) {
			if et := objContainerElemType(leaves, open, env); et != "" {
				return et
			}
		}
		return objExpectFromArg(leaves, open, env)
	case "{":
		if et := objContainerElemType(leaves, open, env); et != "" {
			return et
		}
	case "return":
		return objExpectFromReturn(leaves, open, env)
	}
	return ""
}

func prevSigLeafIndex(leaves []*Node, idx int) int {
	for k := idx - 1; k >= 0; k-- {
		if leaves[k].Kind != NTrivia {
			return k
		}
	}
	return -1
}

// objExpectFromAssign 处理 := / = 前缀的期望类型。
func objExpectFromAssign(leaves []*Node, open int, env *objLitEnv) string {
	eqIdx := prevSigLeafIndex(leaves, open)
	if eqIdx < 0 {
		return ""
	}
	// '=' 前紧邻若是类型名（var name TYPE =）：TYPE。
	prev := prevSigLeafAt(leaves, eqIdx)
	if prev != nil && env.ctx != nil {
		pt := prev.Text()
		if _, ok := env.structs[pt]; ok {
			return env.ctx.rename(pt)
		}
		if _, ok := env.structs[env.ctx.rename(pt)]; ok {
			return env.ctx.rename(pt)
		}
	}
	// name = {...}：查变量声明类型。
	if prev != nil && (prev.Kind == NIdent || prev.Kind == NKeyword) {
		if t := env.varTypes[prev.Text()]; t != "" {
			if !isAnyLikeFront(t) {
				return env.renameType(t)
			}
		}
	}
	return ""
}

// objExpectFromArg 处理实参（f({...}) / f(a, {...})）的期望类型。
func objExpectFromArg(leaves []*Node, open int, env *objLitEnv) string {
	// 往前找调用的函数名：从 '{' 前最近的 '(' 或 ',' 往回，跳过实参内容到 '(' 前的 ident。
	idx := prevSigLeafIndex(leaves, open)
	if idx < 0 {
		return ""
	}
	// 参数序号：统计当前参数位置之前同层逗号数。
	argIdx := 0
	depth := 0
	for k := idx; k >= 0; k-- {
		t := leaves[k].Text()
		if t == ")" || t == "]" || t == "}" {
			depth++
		} else if t == "(" || t == "[" || t == "{" {
			if depth > 0 {
				depth--
			} else {
				// 找到本调用的 '('，其前是函数名。
				fnIdx := prevSigLeafIndex(leaves, k)
				if fnIdx < 0 {
					return ""
				}
				fn := leaves[fnIdx].Text()
				// selector 调用 pkg.fn / obj.fn：取最后一段。
				if f := leaves[fnIdx]; f.Kind == NIdent && f.Name != "" {
					fn = f.Name
				}
				if ptypes := env.funcParams[fn]; ptypes != nil && argIdx < len(ptypes) {
					t := ptypes[argIdx]
					if !isAnyLikeFront(t) {
						return env.renameType(t)
					}
				}
				// 运行时构造器：app.open({...}) → app.WindowConfig（按导出表/契约）。
				if rt := objRuntimeCtorType(leaves, fnIdx, open, env); rt != "" {
					return rt
				}
				return ""
			}
		} else if t == "," && depth == 0 {
			argIdx++
		}
	}
	return ""
}

// objExpectFromReturn 处理 return {...} 的期望类型。
func objExpectFromReturn(leaves []*Node, open int, env *objLitEnv) string {
	// 找所在函数：从 '{' 往前找 func 关键字，取其后的函数名，再查 funcResults。
	for k := open - 1; k >= 0; k-- {
		if leaves[k].Text() == "func" {
			nameIdx := nextSigLeaf(leaves, k+1)
			if nameIdx < 0 {
				return ""
			}
			fn := leaves[nameIdx].Text()
			if leaves[nameIdx].Kind == NIdent && leaves[nameIdx].Name != "" {
				fn = leaves[nameIdx].Name
			}
			if t := env.funcResults[fn]; t != "" && !isAnyLikeFront(t) {
				return env.renameType(t)
			}
			return ""
		}
	}
	return ""
}

// objRuntimeCtorType 识别运行时构造器调用（app.open / app.openWith / obj.render 等），
// 依据 GX 导出表或已知映射返回期望的具名类型。
func objRuntimeCtorType(leaves []*Node, fnIdx, open int, env *objLitEnv) string {
	// selector：pkg.fn，pkg 是 import 别名；查 activeGXExports 的导出表。
	if fnIdx < 1 {
		return ""
	}
	dotIdx := prevSigLeafIndex(leaves, fnIdx)
	if dotIdx < 0 || leaves[dotIdx].Text() != "." {
		return ""
	}
	pkgIdx := prevSigLeafIndex(leaves, dotIdx)
	if pkgIdx < 0 {
		return ""
	}
	pkg := strings.ToLower(leaves[pkgIdx].Text())
	fn := strings.ToLower(leaves[fnIdx].Text())
	// 已知运行时构造器映射（对齐 compiler.collectCompContracts / varCtorCall）。
	// pub 降级后 open→Open、openWith→OpenWith，故按小写比较。
	type ctor struct{ pkg, fn, typ string }
	known := []ctor{
		{"app", "open", "app.WindowConfig"},
		{"app", "openwith", "app.WindowConfig"},
	}
	for _, c := range known {
		if pkg == c.pkg && fn == c.fn {
			return c.typ
		}
	}
	return ""
}

// objContainerElemType 从裸 '{' 往外找带类型前缀的容器字面量（[]T{ / map[K]V{），
// 返回元素类型（降级后）；非容器场景返回空。
func objContainerElemType(leaves []*Node, open int, env *objLitEnv) string {
	depth := 0
	for k := open - 1; k >= 0; k-- {
		t := leaves[k].Text()
		switch t {
		case "}", ")":
			depth++
		case "{", "(":
			if depth > 0 {
				depth--
				continue
			}
			// t == '{'：可能是容器字面量开括号。
			// []T{ 形态：'{' 前依次是 T、']'、'[' → prev(prev(brace)) == ']'。
			// map[K]V{ 形态：'{' 前是 V、']'（key 闭合）、'['、map。
			pvIdx := prevSigLeafIndex(leaves, k)
			if pvIdx < 0 {
				return ""
			}
			ppv := prevSigLeafAt(leaves, pvIdx)
			if ppv != nil && ppv.Text() == "]" {
				return env.renameType(objElemTypeBefore(leaves, k, env))
			}
			return ""
		}
	}
	return ""
}

// objElemTypeBefore 提取容器 '{'（下标 brace）前的元素类型文本。
func objElemTypeBefore(leaves []*Node, brace int, env *objLitEnv) string {
	var toks []*Node
	for k := brace - 1; k >= 0; k-- {
		if leaves[k].Kind == NTrivia {
			continue
		}
		t := leaves[k].Text()
		// 元素类型在 ']'（slice 长度/空）或 map 的 ']'（key 闭合）之后。
		if t == "]" {
			break
		}
		if t == "map" || t == "{" || t == ";" {
			break
		}
		toks = append([]*Node{leaves[k]}, toks...)
	}
	var b strings.Builder
	for _, tk := range toks {
		b.WriteString(tk.Text())
	}
	typ := strings.TrimSpace(b.String())
	if typ == "" {
		return ""
	}
	return env.renameType(typ)
}

// isAnyLikeFront 判断类型是否 any / interface{}。
func isAnyLikeFront(t string) bool {
	t = strings.TrimSpace(t)
	return t == "any" || t == "interface{}" || t == "interface { }" || t == "interface {}" || strings.HasPrefix(t, "interface") || t == ""
}

// ---------------------------------------------------------------------------
// lambda 降级（代码生成型 tree-to-tree：箭头 => → func 字面量）
//
// 产物格式与 compiler.transformLambdas / buildLambdaParts 字节对齐：
//   x => x+1              → func(x int) int {return x+1}
//   (x, y int) => x+y     → func(x any,y int) int {return x+y}
//   () => 42              → func() int {return 42}
//   (x int) => { println(x) } → func(x int) { println(x) }（block body，无 return）
//   (x int|string) => x   → func(x any) any {return x}（联合→any）
//
// 受控类型推断（优先级）：参数显式标注 > body 表达式反推 > any；
// 返回类型：block body→void，void 调用/比较→void/bool，字面量/算术→类型，兜底 any。
// 上下文函数类型、集合回调元素类型、Bindings 辅助推断归边界（复杂形态）。
// ---------------------------------------------------------------------------

// lowerLambda 主流程：迭代展开所有 NLambda 节点（含 body 重解析新产生的嵌套 lambda）。
func lowerLambda(root *Node) {
	elemTypes := collectSliceElemTypes(root)
	// sig 变量类型表：lambda body 直接读 sig 变量（() => n）时用于推断函数返回类型，
	// 对齐 compiler.inferLambdaTypes 传入 sigTypes 的行为。
	sigTypes := collectSigTypes(root)
	for iter := 0; iter < 32; iter++ {
		var sites []*Node
		walk(root, func(n *Node) bool {
			if n.Kind == NLambda {
				sites = append(sites, n)
			}
			return true
		})
		if len(sites) == 0 {
			return
		}
		// 从后往前（按遍历序），内层先展开；替换用节点指针不受下标漂移影响。
		for i := len(sites) - 1; i >= 0; i-- {
			desugarLambda(sites[i], elemTypes, sigTypes)
		}
	}
}

// desugarLambda 把一个 NLambda 展开成 func 字面量节点，替换自身。
func desugarLambda(n *Node, elemTypes map[string]string, sigTypes map[string]string) {
	if n.Parent == nil {
		return
	}
	off := n.From
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
	}
	sp := func() *Node { return leaf(NTrivia, tokSpace(" ", off)) }

	// ① 参数类型推断。集合回调（xs.map/filter/forEach(x => ...)）的参数类型
	// 可从 receiver 的切片元素类型推断（受控）。
	callbackElem := lambdaCallbackElemType(n, elemTypes)
	params := n.LambdaParams
	for i := range params {
		if params[i].TypeText == "" {
			params[i].TypeText = inferLambdaParamType(params, n.LambdaBody)
			if params[i].TypeText == "" && callbackElem != "" {
				params[i].TypeText = callbackElem
			}
			if params[i].TypeText == "" {
				params[i].TypeText = "any"
			}
		} else {
			params[i].TypeText = normalizeLambdaType(params[i].TypeText)
		}
	}

	// ② 返回类型推断。
	result := ""
	if n.LambdaBlock {
		result = "" // void
	} else {
		result = inferLambdaResultType(params, n.LambdaBody)
		// body 是裸 sig 变量读（() => n）——查 sig 声明类型表，避免降级成 any。
		if result == "" || result == "any" {
			if toks := significantTokens(n.LambdaBody); len(toks) == 1 && toks[0].Kind == compiler.Ident {
				if t := sigTypes[toks[0].Text]; t != "" && t != "any" {
					result = t
				}
			}
		}
	}

	// ③ 构造 func 字面量 token 叶序列。
	var repl []*Node
	repl = append(repl, leaf(NIdent, tokIdent("func", off)), leaf(NPunct, tokOp("(", off)))
	for i, p := range params {
		if i > 0 {
			repl = append(repl, leaf(NPunct, tokOp(",", off)))
		}
		repl = append(repl, leaf(NIdent, tokIdent(p.Name, off)), sp())
		repl = append(repl, typeTextLeaves(p.TypeText, off)...)
	}
	repl = append(repl, leaf(NPunct, tokOp(")", off)))
	if result != "" {
		repl = append(repl, sp())
		repl = append(repl, typeTextLeaves(result, off)...)
	}
	// body：取 '=>' 之后的原文叶（已跳过前导 trivia）。
	// 尝试用 parser 重建成表达式树（selector→NSelector、嵌套 lambda→NLambda），
	// 使后续 external / 嵌套 lambda pass 能处理；无损失败则回退散叶子。
	bodyLeaves := lambdaBodyLeaves(n)
	if !n.LambdaBlock {
		if expr := reparseLambdaBody(bodyLeaves); expr != nil {
			bodyLeaves = []*Node{expr}
		}
	}
	if n.LambdaBlock {
		// block body 原文自带 { ... }：前面补一个空格，直接拼接，不再额外包花括号。
		repl = append(repl, sp())
		repl = append(repl, bodyLeaves...)
	} else {
		repl = append(repl, sp(), leaf(NPunct, tokOp("{", off)))
		if result != "" {
			repl = append(repl, leaf(NIdent, tokIdent("return", off)), sp())
		}
		repl = append(repl, bodyLeaves...)
		repl = append(repl, leaf(NPunct, tokOp("}", off)))
	}

	for _, r := range repl {
		r.Parent = n
	}
	replaceSelfWithMany(n, repl)
}

// lambdaBodyLeaves 返回 NLambda 中 body 部分的叶子（'=> ' 之后），继承原文 token。
func lambdaBodyLeaves(n *Node) []*Node {
	arrow := false
	bodyStarted := false
	var out []*Node
	for _, c := range n.Children {
		if !arrow {
			if c.Kind == NPunct && c.Text() == "=>" {
				arrow = true
			}
			continue
		}
		// 跳过 body 前导 trivia（'=> ' 之后的空格）。
		if !bodyStarted && (c.Kind == NTrivia || (c.Kind == NPunct && isTriviaText(c.Text()))) {
			continue
		}
		bodyStarted = true
		out = append(out, cloneSubtree(c))
	}
	return out
}

// isTriviaText 判断文本是否为排版 trivia（空格/换行）。
func isTriviaText(s string) bool {
	return s == " " || s == "\n" || s == "\t" || s == "\r\n"
}

// normalizeLambdaType 规范化类型文本：联合 A|B → any（与 union 擦除一致）。
func normalizeLambdaType(s string) string {
	if strings.Contains(s, "|") {
		return "any"
	}
	return strings.TrimSpace(s)
}

// typeTextLeaves 把类型文本词法化成叶节点序列（过滤 EOF/换行）。
func typeTextLeaves(text string, off int) []*Node {
	var out []*Node
	for _, t := range compiler.New(text).AllTokens() {
		if t.Kind == compiler.EOF || t.Kind == compiler.Newline {
			continue
		}
		out = append(out, &Node{Kind: classifyLeaf(t), Tok: t, From: off, To: off + 1})
	}
	return out
}

// inferLambdaParamType 从 body 反推参数类型（受控）。
func inferLambdaParamType(params []LambdaParamInfo, body string) string {
	toks := significantTokens(body)
	for i, t := range toks {
		// 参数名出现在二元运算中：x + <literal> / <literal> + x。
		isParam := false
		for _, p := range params {
			if t.Text == p.Name {
				isParam = true
				break
			}
		}
		if !isParam {
			continue
		}
		// len(x) → string（受控默认）
		if i >= 2 && toks[i-1].Text == "(" && toks[i-2].Text == "len" && i+1 < len(toks) && toks[i+1].Text == ")" {
			return "string"
		}
		if i+1 < len(toks) {
			switch toks[i+1].Text {
			case "+", "-", "*", "/", "%", "<", ">", "<=", ">=", "==", "!=":
				if i+2 < len(toks) {
					if lt := lambdaLiteralType(toks[i+2]); lt != "" && lt != "bool" {
						return lt
					}
				}
			}
		}
		if i >= 1 {
			switch toks[i-1].Text {
			case "+", "-", "*", "/", "%":
				if i >= 2 {
					if lt := lambdaLiteralType(toks[i-2]); lt != "" && lt != "bool" {
						return lt
					}
				}
			}
		}
	}
	return ""
}

// inferLambdaResultType 推断 lambda 返回类型（受控）。
func inferLambdaResultType(params []LambdaParamInfo, body string) string {
	toks := significantTokens(body)
	if len(toks) == 0 {
		return "any"
	}
	// void 内建调用（println/print/panic/delete/close）作为 body 顶层调用。
	first := toks[0]
	if isVoidBuiltin(first.Text) {
		return ""
	}
	// 顶层一元 ! → bool。
	if first.Text == "!" {
		return "bool"
	}
	// 顶层二元比较/逻辑（深度 0）→ bool。
	depth := 0
	for _, t := range toks {
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "<", ">", "<=", ">=", "==", "!=", "&&", "||":
			if depth == 0 {
				return "bool"
			}
		}
	}
	// 顶层算术 → 取字面量或已知参数类型。
	depth = 0
	for i, t := range toks {
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "+", "-", "*", "/", "%":
			if depth == 0 {
				// 右侧字面量
				for j := i + 1; j < len(toks); j++ {
					if lt := lambdaLiteralType(toks[j]); lt != "" && lt != "bool" {
						return lt
					}
				}
				// 左侧字面量
				for j := i - 1; j >= 0; j-- {
					if lt := lambdaLiteralType(toks[j]); lt != "" && lt != "bool" {
						return lt
					}
				}
				// 已知参数类型
				for _, p := range params {
					if p.TypeText != "" && p.TypeText != "any" {
						for j := 0; j < len(toks); j++ {
							if toks[j].Text == p.Name {
								return p.TypeText
							}
						}
					}
				}
			}
		}
	}
	// 单 token：字面量 / 参数类型 / len(...) → int。
	if len(toks) == 1 {
		if lt := lambdaLiteralType(toks[0]); lt != "" {
			return lt
		}
		for _, p := range params {
			if toks[0].Text == p.Name && p.TypeText != "" {
				return p.TypeText
			}
		}
	}
	if first.Text == "len" {
		return "int"
	}
	// 顶层字符串字面量 → string。
	depth = 0
	for _, t := range toks {
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		if depth <= 0 && (t.Kind == compiler.String || t.Kind == compiler.Template) {
			return "string"
		}
	}
	// 顶层首个字面量兜底。
	depth = 0
	for _, t := range toks {
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		if depth == 0 {
			if lt := lambdaLiteralType(t); lt != "" {
				return lt
			}
		}
	}
	return "any"
}

// significantTokens 返回去 trivia/EOF 的显著 token。
func significantTokens(s string) []compiler.Token {
	var out []compiler.Token
	for _, t := range compiler.New(s).AllTokens() {
		if t.Kind == compiler.EOF || isTrivia(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// lambdaLiteralType 返回字面量 token 的类型（int/float64/string/rune/bool），非字面量返回空。
func lambdaLiteralType(t compiler.Token) string {
	switch t.Kind {
	case compiler.Number:
		if strings.ContainsAny(t.Text, ".eEpP") {
			return "float64"
		}
		return "int"
	case compiler.String, compiler.Template:
		return "string"
	case compiler.Rune:
		return "rune"
	}
	if t.Text == "true" || t.Text == "false" {
		return "bool"
	}
	return ""
}

// isVoidBuiltin 判断是否为无返回值内建调用。
func isVoidBuiltin(s string) bool {
	switch s {
	case "print", "println", "panic", "delete", "close":
		return true
	}
	return false
}

// reparseLambdaBody 把 lambda body 的散叶子重新解析成表达式树。
// 这样 selector（p.x）建成 NSelector、嵌套 lambda（y => ...）建成 NLambda，
// 供后续 external / 嵌套展开处理。仅当解析无损（文本一致）时采用，否则返回 nil。
func reparseLambdaBody(leaves []*Node) *Node {
	if len(leaves) == 0 {
		return nil
	}
	var toks []compiler.Token
	var want strings.Builder
	for _, l := range leaves {
		if l.Tok.Kind == compiler.EOF || l.Tok.Text == "" {
			continue
		}
		toks = append(toks, l.Tok)
		want.WriteString(l.Tok.Text)
	}
	if len(toks) == 0 {
		return nil
	}
	p := &parser{toks: toks}
	expr := p.parseExpr(0)
	if nodeFlatText(expr) != want.String() {
		return nil
	}
	return expr
}

// collectSliceElemTypes 收集变量名 → 切片元素类型（受控：[]T 字面量与函数参数）。
func collectSliceElemTypes(root *Node) map[string]string {
	out := map[string]string{}
	walk(root, func(n *Node) bool {
		if n.Kind == NAssign {
			var lhs string
			for _, c := range n.Children {
				if c.Kind == NIdent && c.Name != "" && c.Name != "_" {
					lhs = c.Name
					break
				}
			}
			if lhs == "" {
				return true
			}
			// 右值复合字面量 []T{...} 或切片类型 []T。
			walk(n, func(c *Node) bool {
				if c.Kind == NCompositeLit {
					if et := compositeElemType(c); et != "" {
						out[lhs] = et
						return false
					}
				}
				if c.Kind == NSliceType {
					if et := sliceTypeElem(c); et != "" {
						out[lhs] = et
					}
				}
				return true
			})
		}
		return true
	})
	// 函数参数 xs []T。
	walk(root, func(n *Node) bool {
		if n.Kind != NParen {
			return true
		}
		for i, c := range n.Children {
			if c.Kind != NIdent || c.Name == "" || c.Name == "_" {
				continue
			}
			for j := i + 1; j < len(n.Children) && j <= i+2; j++ {
				if n.Children[j].Kind == NSliceType {
					if et := sliceTypeElem(n.Children[j]); et != "" {
						out[c.Name] = et
					}
					break
				}
			}
		}
		return true
	})
	return out
}

// sliceTypeElem 返回 NSliceType 的元素类型文本。
func sliceTypeElem(n *Node) string {
	for _, c := range n.Children {
		if c.Kind == NTrivia || c.Text() == "[" || c.Text() == "]" {
			continue
		}
		return nodeFlatText(c)
	}
	return ""
}

// compositeElemType 返回 []T{...} 复合字面量的元素类型文本。
func compositeElemType(n *Node) string {
	rb, open := -1, -1
	for i, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if rb < 0 && c.Text() == "]" {
			rb = i
		} else if rb >= 0 && open < 0 && c.Text() == "{" {
			open = i
			break
		}
	}
	if rb < 0 || open < 0 {
		return ""
	}
	var sb strings.Builder
	for i := rb + 1; i < open; i++ {
		if n.Children[i].Kind != NTrivia {
			sb.WriteString(nodeFlatText(n.Children[i]))
		}
	}
	return sb.String()
}

// lambdaCallbackElemType 若 lambda 处于 xs.<chainMethod>(lambda) 回调位置，返回 xs 的元素类型。
func lambdaCallbackElemType(n *Node, elemTypes map[string]string) string {
	// 向上找最近的 NCall。
	var call *Node
	for a := n.Parent; a != nil; a = a.Parent {
		if a.Kind == NCall {
			call = a
			break
		}
	}
	if call == nil || len(call.Children) == 0 {
		return ""
	}
	callee := call.Children[0]
	if callee.Kind != NSelector {
		return ""
	}
	// receiver：selector 第一个 ident。
	for _, c := range callee.Children {
		if c.Kind == NIdent && c.Name != "" {
			return elemTypes[c.Name]
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// return infer 降级（标识符级 tree-to-tree：省略返回类型 → 从 return 推断补全）
//
// 产物格式与 compiler.transformFuncReturnInfer 字节对齐：
//   func add(x int, y int) { return x+y }  →  func add(x int, y int) int { return x+y }
//   func f() { return 42 }                →  func f() int { return 42 }
//   func greet(s string) { return "hi"+s } →  func greet(s string) string { ... }
//   func gt(x,y int) { return x>y }        →  func gt(x,y int) bool { ... }
//
// 受控子集：单个 return（或所有 return 类型一致），类型从 return 表达式用与
// lambda 相同的受控推断得出；插入到参数 ')' 之后、body '{' 之前的 trivia 位置。
// 无返回值函数（裸 return / 无 return）不补全；多分支类型不一致归边界。
// ---------------------------------------------------------------------------

// riCandidate 是一个省略返回类型的具名函数候选（对齐 compiler.returnInferCandidate）。
type riCandidate struct {
	fn      *Node
	name    string
	params  []LambdaParamInfo
	body    string            // 函数体平坦文本（token 级分析用）
	returns []riReturnInfo    // 属于本函数的 return 语句（跳过嵌套 func）
	calls   []string          // 函数体内调用的具名函数（跳过嵌套 func / 方法调用）
	cyclic  bool              // 处于递归/互递归环中 → 保持原样
	done    bool              // 已推断（拓扑序单轮）
	result  string            // 推断出的返回类型文本
}

// riReturnInfo 是一条 return 语句（对齐 compiler.returnExprInfo）。
type riReturnInfo struct {
	segs []string // 顶层逗号切分后的表达式段（多返回值）
	bare bool     // 裸 return
}

// lowerReturnInfer 主流程：为标记 NFunc 推断并补全返回类型。
// 完整复刻 compiler.transformFuncReturnInfer 的关键能力：
//   - 多返回值：return 1, "a" → (int, string)
//   - 递归/互递归环检测 → 不推断（保持原样，对齐 compiler 诊断）
//   - 拓扑序单轮推断：被依赖的省略函数先推断，回填签名表供调用者使用
//   - lambda/func 字面量作为值返回 → 推断完整函数类型 func(x int) int
//   - 裸 return 与带值 return 混用 → 不推断
//   - 嵌套 func 字面量内的 return / 调用不计入外层函数
func lowerReturnInfer(root *Node) {
	// ① 收集所有省略返回类型的具名函数候选。
	var cands []*riCandidate
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc && n.FuncNeedsReturnInfer && n.Name != "" {
			bodyText := ""
			for _, ch := range n.Children {
				if ch.Kind == NBlock {
					bodyText = nodeFlatText(ch)
					break
				}
			}
			c := &riCandidate{fn: n, name: n.Name, params: funcParamInfos(n), body: bodyText}
			c.returns = riCollectReturns(bodyText)
			c.calls = riCalledNames(bodyText)
			cands = append(cands, c)
		}
		return true
	})
	if len(cands) == 0 {
		return
	}
	// ② 显式返回类型表 + sig 类型表（预收集，受 `return ident()` 形态）。
	funcRets := collectFuncSigs(root)
	sigTypes := collectSigTypes(root)
	byName := map[string]*riCandidate{}
	for _, c := range cands {
		if _, ok := byName[c.name]; !ok {
			byName[c.name] = c
		}
	}
	// ③ 环检测（递归/互递归 → 保持原样）+ 拓扑序（被依赖者先推断）。
	cyclic, topo := riDetectCyclesAndTopo(cands, byName)
	for _, c := range cands {
		if cyclic[c.name] {
			c.cyclic = true
		}
	}
	// ④ 拓扑序单轮推断；成功即回填签名表，供拓扑序其后的调用者立即使用。
	for _, name := range topo {
		c := byName[name]
		if c == nil || c.cyclic || c.done {
			continue
		}
		res, ok := riInferResult(c, funcRets, sigTypes)
		if !ok || res == "" {
			continue // void / 推断失败 → 不补全
		}
		c.result = res
		c.done = true
		funcRets[c.name] = splitTopLevelSegsFront(res)
	}
	// ⑤ 插入 NResultList（树节点插入，无下标漂移问题）。
	for _, c := range cands {
		if c.result != "" {
			riInsertResult(c)
		}
	}
}

// collectSigTypes 收集 sig 声明名 → 推断类型（从初始值字面量，受控）。
func collectSigTypes(root *Node) map[string]string {
	out := map[string]string{}
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig && n.Name != "" {
			for _, c := range n.Children {
				if c.Kind == NLit {
					if t := lambdaLiteralType(c.Tok); t != "" {
						out[n.Name] = t
					}
					break
				}
			}
		}
		return true
	})
	return out
}

// riToks 返回保留 Newline、过滤 Space/Comment/EOF 的显著 token（对齐 compiler 的 token 流）。
func riToks(s string) []compiler.Token {
	var out []compiler.Token
	for _, t := range compiler.New(s).AllTokens() {
		if t.Kind == compiler.EOF || t.Kind == compiler.Space || t.Kind == compiler.Comment {
			continue
		}
		out = append(out, t)
	}
	return out
}

// riNestedFuncRanges 预扫描函数体内所有嵌套 func 字面量的 body 区间 [brace, end]。
// 其中的 return 与调用属于内层函数，不计入外层。
func riNestedFuncRanges(toks []compiler.Token) [][2]int {
	var ranges [][2]int
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != compiler.Ident || toks[i].Text != "func" {
			continue
		}
		_, close, ok := riFuncParamParens(toks, i)
		if !ok {
			continue
		}
		brace := -1
		for j := close + 1; j < len(toks); j++ {
			if toks[j].Kind == compiler.Newline {
				continue
			}
			if toks[j].Text == "{" {
				brace = j
				break
			}
			if toks[j].Text == ";" || toks[j].Text == "}" {
				break
			}
		}
		if brace < 0 {
			continue
		}
		end := riMatchDelim(toks, brace, "{", "}")
		if end > brace {
			ranges = append(ranges, [2]int{brace, end})
			i = end
		}
	}
	return ranges
}

// riFuncParamParens 找 func 关键字后的参数括号 open/close（允许跳过具名函数的名字）。
func riFuncParamParens(toks []compiler.Token, fnIdx int) (int, int, bool) {
	for j := fnIdx + 1; j < len(toks); j++ {
		if toks[j].Kind == compiler.Newline {
			continue
		}
		if toks[j].Text == "(" {
			close := riMatchDelim(toks, j, "(", ")")
			return j, close, close > j
		}
		if toks[j].Kind == compiler.Ident && riIsGoIdent(toks[j].Text) && toks[j].Text != "func" {
			continue // 具名 func 声明的函数名
		}
		return 0, 0, false
	}
	return 0, 0, false
}

// riMatchDelim 找配对分隔符下标（含嵌套）。
func riMatchDelim(toks []compiler.Token, open int, l, r string) int {
	depth := 0
	for i := open; i < len(toks); i++ {
		if toks[i].Text == l {
			depth++
		}
		if toks[i].Text == r {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// riInRanges 判断 idx 是否落在任一 [from,to] 区间内（不含边界）。
func riInRanges(idx int, ranges [][2]int) bool {
	for _, rg := range ranges {
		if idx > rg[0] && idx < rg[1] {
			return true
		}
	}
	return false
}

// riIsStmtStart 判断 token 是否是语句/块起点（裸 return）。
func riIsStmtStart(t compiler.Token) bool {
	return t.Kind == compiler.Newline || t.Text == "}" || t.Text == ";"
}

// riJoinTokText 拼接 token 文本（去 Newline）。
func riJoinTokText(toks []compiler.Token) string {
	var b strings.Builder
	for _, t := range toks {
		if t.Kind == compiler.Newline {
			continue
		}
		b.WriteString(t.Text)
	}
	return b.String()
}

// riCollectReturns token 级收集属于本函数的 return 语句（跳过嵌套 func）。
func riCollectReturns(body string) []riReturnInfo {
	toks := riToks(body)
	nested := riNestedFuncRanges(toks)
	var out []riReturnInfo
	for i, t := range toks {
		if t.Kind != compiler.Ident || t.Text != "return" {
			continue
		}
		if riInRanges(i, nested) {
			continue
		}
		if i+1 >= len(toks) || riIsStmtStart(toks[i+1]) {
			out = append(out, riReturnInfo{bare: true})
			continue
		}
		end := riReturnExprEnd(toks, i+1)
		// 用 offset 从原文切片，保留 token 间空格（func(x int) 的参数空格对函数类型推断必需）。
		expr := riExprText(body, toks, i+1, end)
		out = append(out, riReturnInfo{segs: splitTopLevelSegsFront(expr)})
	}
	return out
}

// riExprText 用 token 的 offset 从原文切片，保留 token 间的原始空格。
func riExprText(src string, toks []compiler.Token, from, to int) string {
	if from >= to || from < 0 || to > len(toks) {
		return ""
	}
	start := toks[from].Pos.Offset
	end := toks[to-1].Pos.Offset + len(toks[to-1].Text)
	if start < 0 || end > len(src) || start > end {
		// 兜底：无有效 offset 时拼 token 文本。
		return riJoinTokText(toks[from:to])
	}
	return src[start:end]
}

// riReturnExprEnd 返回 return 表达式结束下标（到换行、分号或函数体 '}'）。
func riReturnExprEnd(toks []compiler.Token, from int) int {
	depth := 0
	for i := from; i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case "}":
			if depth > 0 {
				depth--
			} else {
				return i
			}
		case ";":
			if depth == 0 {
				return i
			}
		}
		if t.Kind == compiler.Newline && depth == 0 {
			return i
		}
	}
	return len(toks)
}

// riCalledNames 收集函数体内调用的具名函数（跳过嵌套 func 与方法调用 `.name()`）。
func riCalledNames(body string) []string {
	toks := riToks(body)
	nested := riNestedFuncRanges(toks)
	var out []string
	seen := map[string]bool{}
	for i, t := range toks {
		if riInRanges(i, nested) {
			continue
		}
		if t.Kind != compiler.Ident || !riIsGoIdent(t.Text) {
			continue
		}
		if i > 0 && toks[i-1].Text == "." {
			continue // 方法/字段调用
		}
		j := i + 1
		for j < len(toks) && toks[j].Kind == compiler.Newline {
			j++
		}
		if j < len(toks) && toks[j].Text == "(" && !seen[t.Text] {
			seen[t.Text] = true
			out = append(out, t.Text)
		}
	}
	return out
}

// riIsGoIdent 粗筛可能的函数名（排除关键字与非法字符），允许后续数字（f1/foo2）。
func riIsGoIdent(s string) bool {
	if s == "" {
		return false
	}
	switch s {
	case "func", "if", "else", "for", "return", "var", "sig", "let", "pub", "type",
		"struct", "range", "go", "defer", "switch", "case", "default", "break",
		"continue", "goto", "import", "package", "const", "map", "chan", "interface", "enum":
		return false
	}
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// riDetectCyclesAndTopo 在省略返回类型函数的调用图上找环（递归/互递归），
// 返回 DFS 后序拓扑序（被依赖者在前），供单轮推断按序回填签名表。
func riDetectCyclesAndTopo(cands []*riCandidate, byName map[string]*riCandidate) (map[string]bool, []string) {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	inferring := map[string]bool{}
	for name := range byName {
		inferring[name] = true
	}
	color := map[string]int{}
	cyclic := map[string]bool{}
	stack := []string{}
	var topo []string
	var visit func(string)
	visit = func(name string) {
		color[name] = gray
		stack = append(stack, name)
		if c := byName[name]; c != nil {
			for _, callee := range c.calls {
				if !inferring[callee] {
					continue
				}
				switch color[callee] {
				case gray:
					for i := len(stack) - 1; i >= 0; i-- {
						cyclic[stack[i]] = true
						if stack[i] == callee {
							break
						}
					}
				case white:
					visit(callee)
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[name] = black
		topo = append(topo, name)
	}
	for _, c := range cands {
		if color[c.name] == white {
			visit(c.name)
		}
	}
	return cyclic, topo
}

// riInferResult 从所有 return 推断统一返回类型。
// 返回值 "" 表示 void / 无法推断（调用方不补全）。
func riInferResult(c *riCandidate, funcRets map[string][]string, sigTypes map[string]string) (string, bool) {
	if len(c.returns) == 0 {
		return "", true // 无 return → void
	}
	var results []string
	hasBare := false
	for _, r := range c.returns {
		if r.bare {
			hasBare = true
			continue
		}
		var parts []string
		ok := true
		for _, seg := range r.segs {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			t := riInferSegType(seg, c.params, funcRets, sigTypes)
			if t == "" || t == "any" || t == "unknown" || t == "void" {
				ok = false
				break
			}
			parts = append(parts, t)
		}
		if !ok || len(parts) == 0 {
			return "", false // 推断失败 → 不补全
		}
		results = append(results, riJoinParts(parts))
	}
	if hasBare && len(results) > 0 {
		return "", false // 裸 return 与带值 return 混用 → 不补全
	}
	if len(results) == 0 {
		return "", true // 全裸 return → void
	}
	first := results[0]
	for _, t := range results[1:] {
		if t != first {
			return "", false // 多分支类型不一致 → 不补全
		}
	}
	return first, true
}

// riJoinParts 把多返回值片段合成类型文本：单值直接返回，多值包成 (T1, T2)。
func riJoinParts(parts []string) string {
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// riInferSegType 推断单个表达式段的类型（含 func 字面量 → 函数类型）。
func riInferSegType(expr string, params []LambdaParamInfo, funcRets map[string][]string, sigTypes map[string]string) string {
	// 1) func 字面量作为值返回 → 推断完整函数类型 func(...) T。
	if strings.HasPrefix(expr, "func") || strings.HasPrefix(expr, "func(") {
		if ft := riFuncLitTypeText(expr, params, funcRets, sigTypes); ft != "" {
			return ft
		}
	}
	// 2) 字段链：x.f（x 为函数形参/receiver）——查 struct 字段表。
	if t := riFieldChainType(expr, params); t != "" {
		return t
	}
	// 3) 受控表达式推断（字面量 / 运算 / 比较 / 参数类型）。
	if t := inferLambdaResultType(params, expr); t != "" && t != "any" && t != "unknown" {
		return t
	}
	// 4) 调用 / sig 查表（return ident() / return pkg.ident() / 裸 sig 读）。
	if ct := callResultType(expr, funcRets, sigTypes); ct != "" {
		return ct
	}
	return "any"
}

// riFieldChainType 推断 `x.f` 形态（x 为形参/receiver，f 为 struct 字段）的字段类型。
// 复用统一语义上下文 activeLowerCtx.structFields（原名与降级名均已注册）。
func riFieldChainType(expr string, params []LambdaParamInfo) string {
	toks := significantTokens(expr)
	if len(toks) != 3 || toks[0].Kind != compiler.Ident || toks[1].Text != "." || toks[2].Kind != compiler.Ident {
		return ""
	}
	recv, field := toks[0].Text, toks[2].Text
	recvType := ""
	for _, p := range params {
		if p.Name == recv {
			recvType = p.TypeText
			break
		}
	}
	if recvType == "" || activeLowerCtx == nil {
		return ""
	}
	// 类型文本可能带指针/包前缀（*P / pkg.P），取末尾标识符。
	recvType = strings.TrimLeft(strings.TrimSpace(recvType), "*&")
	if i := strings.LastIndex(recvType, "."); i >= 0 {
		recvType = recvType[i+1:]
	}
	if fields := activeLowerCtx.structFields[recvType]; fields != nil {
		if t := fields[field]; t != "" && t != "any" {
			return t
		}
	}
	return ""
}

// riFuncLitTypeText 从降级的 func 字面量文本 `func(x int) int {return x + 1 }`
// 提取函数类型 `func(x int) int`。无/any 显式结果时从 body 的 return 反推。
func riFuncLitTypeText(expr string, params []LambdaParamInfo, funcRets map[string][]string, sigTypes map[string]string) string {
	expr = strings.TrimSpace(expr)
	if !strings.HasPrefix(expr, "func(") {
		return ""
	}
	depth := 0
	close := -1
	for i := 0; i < len(expr); i++ {
		if expr[i] == '(' {
			depth++
		}
		if expr[i] == ')' {
			depth--
			if depth == 0 {
				close = i
				break
			}
		}
	}
	if close < 0 {
		return ""
	}
	paramText := expr[5:close]
	rest := strings.TrimSpace(expr[close+1:])
	brace := strings.Index(rest, "{")
	if brace < 0 {
		return ""
	}
	result := strings.TrimSpace(rest[:brace])
	body := rest[brace+1:]
	var ps []string
	for _, seg := range splitTopLevelSegsFront(paramText) {
		if p := riCollapseSpace(seg); p != "" {
			ps = append(ps, p)
		}
	}
	if result == "" || result == "any" || result == "interface{}" {
		if ri := strings.Index(body, "return"); ri >= 0 {
			sub := strings.TrimSpace(body[ri+len("return"):])
			if end := strings.IndexAny(sub, ";"); end >= 0 {
				sub = sub[:end]
			}
			if end := strings.Index(sub, "}"); end >= 0 {
				sub = sub[:end]
			}
			if rt := riInferSegType(strings.TrimSpace(sub), params, funcRets, sigTypes); rt != "" && rt != "any" {
				result = rt
			}
		}
	}
	if result == "" || result == "any" || result == "void" {
		return ""
	}
	return "func(" + strings.Join(ps, ", ") + ") " + result
}

// riCollapseSpace 把连续空白折叠成单空格并去首尾空白。
func riCollapseSpace(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// riInsertResult 把推断出的返回类型插入参数 ')' 与 body '{' 之间。
// 多返回值 (T1, T2) 由 typeTextLeaves 生成括号与逗号叶子，字节对齐 compiler。
func riInsertResult(c *riCandidate) {
	fn := c.fn
	parenIdx := -1
	for i, ch := range fn.Children {
		if ch.Kind == NParen && !ch.IsRecv {
			parenIdx = i
			break
		}
	}
	if parenIdx < 0 {
		return
	}
	insertAt := parenIdx + 1
	for insertAt < len(fn.Children) && fn.Children[insertAt].Kind == NTrivia {
		insertAt++
	}
	rl := &Node{Kind: NResultList, From: fn.From, To: fn.To}
	for _, leaf := range typeTextLeaves(c.result, fn.From) {
		rl.Add(leaf)
	}
	for _, ch := range rl.Children {
		ch.Parent = rl
	}
	rl.Parent = fn
	gap := &Node{Kind: NTrivia, Tok: tokSpace(" ", fn.From), From: fn.From, To: fn.To, Parent: fn}
	next := make([]*Node, 0, len(fn.Children)+2)
	next = append(next, fn.Children[:insertAt]...)
	next = append(next, rl, gap)
	next = append(next, fn.Children[insertAt:]...)
	fn.Children = next
}

// funcParamInfos 从 NFunc 的参数 paren 提取 (name,type) 列表，供返回类型推断用。
func funcParamInfos(fn *Node) []LambdaParamInfo {
	var out []LambdaParamInfo
	for _, c := range fn.Children {
		if c.Kind != NParen {
			continue
		}
		// 方法 receiver 括号也要纳入参数表（p P → {Name:p, TypeText:P}），
		// 供 receiver 字段链（return p.v）推断使用。
		segParams := lambdaParamInfosFromParen(c)
		out = append(out, segParams...)
	}
	return out
}

// lambdaParamInfosFromParen 从单个 NParen 提取 (name,type) 列表。
func lambdaParamInfosFromParen(c *Node) []LambdaParamInfo {
	var out []LambdaParamInfo
	segments := make([][]*Node, 1)
	for _, g := range c.Children {
		if g.Kind == NPunct && g.Text() == "," {
			segments = append(segments, nil)
			continue
		}
		if g.Kind == NTrivia || (g.Kind == NPunct && (g.Text() == "(" || g.Text() == ")")) {
			continue
		}
		segments[len(segments)-1] = append(segments[len(segments)-1], g)
	}
	for _, seg := range segments {
		if len(seg) == 0 {
			continue
		}
		info := LambdaParamInfo{Name: seg[0].Name}
		if info.Name == "" {
			info.Name = seg[0].Text()
		}
		if len(seg) > 1 {
			var tb strings.Builder
			for _, g := range seg[1:] {
				tb.WriteString(nodeFlatText(g))
			}
			info.TypeText = tb.String()
		}
		out = append(out, info)
	}
	return out
}

// callResultType 解析 return 表达式中的调用，查函数返回类型表 / sig 表。
// 支持（对齐 compiler 跨函数传播）：
//   - 裸 ident —— sig 读，查 sig 表
//   - ident(args...) / pkg.ident(args...) —— 单点调用，查函数返回表（含多返回值 tuple）
//   - 顶层二元调用链 b() + c() —— 两侧类型一致则取其一（拓扑序下被调者已回填）
func callResultType(expr string, funcRets map[string][]string, sigTypes map[string]string) string {
	toks := significantTokens(expr)
	if len(toks) == 0 {
		return ""
	}
	// 形态 3：顶层二元运算（+ - * / %），两侧分别解析，一致则取其一。
	depth := 0
	for i, t := range toks {
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case "+", "-", "*", "/", "%":
			if depth == 0 && i > 0 && i+1 < len(toks) {
				lt := callResultTypeTokens(toks[:i], funcRets, sigTypes)
				rt := callResultTypeTokens(toks[i+1:], funcRets, sigTypes)
				if lt != "" && lt == rt {
					return lt
				}
			}
		}
	}
	return callResultTypeTokens(toks, funcRets, sigTypes)
}

// callResultTypeTokens 解析单个调用 token 序列的返回类型。
func callResultTypeTokens(toks []compiler.Token, funcRets map[string][]string, sigTypes map[string]string) string {
	if len(toks) == 0 {
		return ""
	}
	// 裸 ident —— sig 读。
	if len(toks) == 1 && toks[0].Kind == compiler.Ident {
		if t, ok := sigTypes[toks[0].Text]; ok {
			return t
		}
		return ""
	}
	// ident ( ... ) 或 pkg . ident ( ... ) —— 单点调用。
	open := -1
	name := ""
	if len(toks) >= 3 && toks[0].Kind == compiler.Ident {
		if toks[1].Text == "(" {
			name, open = toks[0].Text, 1
		} else if len(toks) >= 5 && toks[1].Text == "." && toks[2].Kind == compiler.Ident && toks[3].Text == "(" {
			name, open = toks[2].Text, 3
		}
	}
	if open < 0 {
		return ""
	}
	depth := 0
	close := -1
	for i := open; i < len(toks); i++ {
		if toks[i].Text == "(" {
			depth++
		}
		if toks[i].Text == ")" {
			depth--
			if depth == 0 {
				close = i
				break
			}
		}
	}
	if close != len(toks)-1 {
		return "" // 调用后还有 token（复杂表达式）→ 交回其它路径
	}
	if t, ok := sigTypes[name]; ok {
		return t
	}
	if rets := funcRets[name]; len(rets) == 1 {
		return rets[0]
	}
	if rets := funcRets[name]; len(rets) > 1 {
		return riJoinParts(rets)
	}
	return ""
}

// ---------------------------------------------------------------------------
// signal fields 降级（标识符级 tree-to-tree：sig 字段 → Signal.Signal[T]）
//
// 产物格式与 compiler.downgradeSignalFields 字节对齐：
//   声明：type P struct { sig count int } → type p_P struct { count Signal.Signal[int] }
//   读：  p.count            → p.count()
//   写：  p.count = 1        → p.count( 1 )
//   注入：import Signal "github.com/robertpanvip/gox-core/runtime/signal"
//
// 受控子集：sig 字段声明降级 + 单级 selector 读写调用化。sigWithType 字段名全局
// 匹配（不做 receiver 类型精确归属）；多级链 / 嵌入 struct / deep write 归边界。
// ---------------------------------------------------------------------------

// lowerSignalFields 主流程：收集 sig 字段 → 降级声明 → 改写读写 → 注入 import。
func lowerSignalFields(root *Node) {
	sigFields := map[string]string{} // 字段名 → 类型文本
	walk(root, func(n *Node) bool {
		if n.Kind == NField && n.IsSig && n.Name != "" {
			// 字段类型：NField 子节点中第一个类型节点（非 sig 关键字/Name/类型）。
			for _, c := range n.Children {
				if c.Kind == NKeyword && c.Text() == "sig" {
					continue
				}
				if c.Kind == NIdent && c.Name == n.Name {
					continue
				}
				if c.Kind == NTrivia {
					continue
				}
				sigFields[n.Name] = nodeFlatText(c)
				break
			}
		}
		return true
	})
	if len(sigFields) == 0 {
		return
	}

	// ① 声明降级：sig 字段去掉 sig 关键字，类型 → Signal.Signal[T]。
	walk(root, func(n *Node) bool {
		if n.Kind != NField || !n.IsSig || n.Name == "" {
			return true
		}
		typ := sigFields[n.Name]
		if typ == "" {
			return true
		}
		// 找到 sig 关键字叶与类型节点，替换类型、Dropped sig 关键字及其后的空格。
		typeIdx := -1
		sigSeen := false
		for i, c := range n.Children {
			if c.Kind == NKeyword && c.Text() == "sig" {
				c.Dropped = true
				sigSeen = true
				continue
			}
			// sig 关键字后紧跟的排版空格也要 Dropped（编译器把 `sig ` 整个去掉）。
			if sigSeen && c.Kind == NTrivia {
				c.Dropped = true
				continue
			}
			sigSeen = false
			if c.Kind == NIdent && c.Name == n.Name {
				continue
			}
			if c.Kind == NTrivia {
				continue
			}
			if typeIdx < 0 {
				typeIdx = i
			}
		}
		if typeIdx < 0 {
			return true
		}
		// 替换类型节点为 Signal.Signal[T]（构造新子节点）。
		off := n.From
		leaf := func(k NodeKind, tok compiler.Token) *Node {
			return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
		}
		newType := &Node{Kind: NSelector, From: off, To: off + 1}
		newType.Add(leaf(NIdent, tokIdent("Signal", off)))
		newType.Add(leaf(NPunct, tokOp(".", off)))
		newType.Add(leaf(NIdent, tokIdent("Signal", off)))
		newType.Add(leaf(NPunct, tokOp("[", off)))
		for _, tt := range typeTextLeaves(typ, off) {
			newType.Add(tt)
		}
		newType.Add(leaf(NPunct, tokOp("]", off)))
		newType.Children[0].Gen = true // 生成的 Signal 包名，供别名归一化改名
		for _, c := range newType.Children {
			c.Parent = newType
		}
		newType.Parent = n
		n.Children = append(n.Children[:typeIdx], append([]*Node{newType}, n.Children[typeIdx+1:]...)...)
		return true
	})

	// ④ 构造点显式 sig 字段值包装：按 struct 类型分组避免误包；必须在 field defaults
	//   之前（默认补全的字段不走显式值路径），且在 ② 之前——wrap 需要在干净的源码
	//   叶子序列上识别 sig 字段 selector 读（p.a）并生成 Computed / 透传裸 getter，
	//   若先经 rewriteSigFieldRefs 补 () 会生成 From 重叠的括号节点，破坏叶子序列匹配。
	wrapExplicitSigFieldValues(root, sigFields)

	// ①b sig 字段自增/自减：recv.field++ → recv.field(recv.field() + 1)。
	//     必须在 rewriteSigFieldRefs 读调用化之前（否则 field 被误补成 field()++）。
	lowerSigFieldIncDec(root, sigFields)

	// ② 引用改写：selector recv.field（field 是 sig 字段）读→field()、写→field( v )。
	//    跳过已被 wrap 标记 CallConverted 的 selector（构造点里的 sig 字段读已处理）。
	//    按 receiver 真实类型判别（对齐 compiler.signalFieldTable），避免同名普通
	//    字段被误调用化；判不出时保持按名字匹配的原行为。
	recvTypes := collectRecvTypes(root)
	rewriteSigFieldRefs(root, sigFields, recvTypes)

	// ③ 注入 import Signal（有别名）。
	if !collectImportPaths(root)["signal"] && !hasSignalImport(root) {
		injectSignalFieldImport(root)
	}
}

// sigFieldsByType 收集每个 struct 类型的 sig 字段名集合（用于构造点精确包装）。
func sigFieldsByType(root *Node) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind != NType || n.Name == "" {
			return true
		}
		typeName := n.Name
		if d := declNameNode(n); d != nil {
			typeName = d.Text()
		}
		for _, c := range n.Children {
			if c.Kind != NBlock {
				continue
			}
			for _, b := range c.Children {
				if b.Kind == NField && b.IsSig && b.Name != "" {
					if out[typeName] == nil {
						out[typeName] = map[string]bool{}
					}
					out[typeName][b.Name] = true
				}
			}
		}
		return true
	})
	return out
}

// wrapExplicitSigFieldValues 对具名字面量 `T{...}` 里显式写出的 sig 字段值
// 按三档包装（对齐 compiler.buildSignalFieldValue）：
//   - 透传：值本身是 sig 变量的读 `x()`（x∈sigVars）→ 剥 () 保留 getter；
//   - 派生：值含 sig 读的表达式 → Signal.Computed(func() T { return E })；
//   - 独立值：字面量 / 裸变量 / 普通调用 → Signal.New(E)。
// 值本身已是 Signal.New/Computed → 幂等跳过。
//
// 实现用全局叶子序列按 From 排序做模式匹配（parser 把 `T{...}` 拆成散叶子，
// 类型名与 body 不在同一节点内），按顶层逗号切段、在 sig 字段值首叶 setText
// 为包装文本、其余值叶 Dropped（保持叶子数量，原地替换）。
func wrapExplicitSigFieldValues(root *Node, fieldTypes map[string]string) {
	byType := sigFieldsByType(root)
	if len(byType) == 0 {
		return
	}
	sigVars := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig && n.Name != "" {
			sigVars[n.Name] = true
		}
		return true
	})
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for i := 0; i < len(leaves); i++ {
		c := leaves[i]
		if c.Kind != NIdent || c.Name == "" {
			continue
		}
		sigSet, ok := byType[c.Text()]
		if !ok || len(sigSet) == 0 {
			continue
		}
		if pv := prevSigLeafAt(leaves, i); pv != nil && pv.Text() == "." {
			continue // 排除 selector pkg.Type{}
		}
		open := nextSigLeaf(leaves, i+1)
		if open < 0 || leaves[open].Text() != "{" {
			continue
		}
		close, depth := -1, 0
		for k := open; k < len(leaves); k++ {
			switch leaves[k].Text() {
			case "{", "(", "[":
				depth++
			case "}", ")", "]":
				depth--
				if depth == 0 && leaves[k].Text() == "}" {
					close = k
				}
			}
			if close >= 0 {
				break
			}
		}
		if close < 0 {
			continue
		}
		wrapSigValueLeaves(leaves, open+1, close, sigSet, fieldTypes, sigVars)
	}
}

// prevSigLeafAt 返回 leaves 中 idx 之前最近的非 trivia 叶（越界返回 nil）。
func prevSigLeafAt(leaves []*Node, idx int) *Node {
	for k := idx - 1; k >= 0; k-- {
		if leaves[k].Kind != NTrivia {
			return leaves[k]
		}
	}
	return nil
}

// wrapSigValueLeaves 在叶子序列 [from,to) 内按顶层逗号切段，对 `field : value`
// 的 sig 字段值按三档包装。替换用首值叶 setText + 其余值叶 Dropped。
func wrapSigValueLeaves(leaves []*Node, from, to int, sigSet map[string]bool, fieldTypes map[string]string, sigVars map[string]bool) {
	var segs [][2]int
	start := from
	depth := 0
	for i := from; i < to; i++ {
		c := leaves[i]
		if c.Kind == NTrivia {
			continue
		}
		switch c.Text() {
		case "{", "(", "[":
			depth++
		case "}", ")", "]":
			if depth > 0 {
				depth--
			}
		case ",":
			if depth == 0 {
				segs = append(segs, [2]int{start, i})
				start = i + 1
			}
		}
	}
	segs = append(segs, [2]int{start, to})
	for _, seg := range segs {
		colon := -1
		d := 0
		for k := seg[0]; k < seg[1]; k++ {
			c := leaves[k]
			if c.Kind == NTrivia {
				continue
			}
			switch c.Text() {
			case "{", "(", "[":
				d++
			case "}", ")", "]":
				if d > 0 {
					d--
				}
			case ":":
				if d == 0 {
					colon = k
				}
			}
		}
		if colon < 0 {
			continue
		}
		nameIdx := -1
		for k := seg[0]; k < colon; k++ {
			if leaves[k].Kind == NIdent {
				nameIdx = k
			}
		}
		if nameIdx < 0 || !sigSet[leaves[nameIdx].Name] {
			continue
		}
		valFrom := -1
		for k := colon + 1; k < seg[1]; k++ {
			if leaves[k].Kind != NTrivia {
				valFrom = k
				break
			}
		}
		if valFrom < 0 {
			continue
		}
		var valText strings.Builder
		for k := valFrom; k < seg[1]; k++ {
			lk := leaves[k]
			if lk.Kind == NTrivia {
				// 保留 token 间空格（对齐 compiler.exprText），跳换行/注释。
				if lk.Tok.Kind == compiler.Space {
					valText.WriteString(lk.Text())
				}
				continue
			}
			valText.WriteString(lk.Text())
		}
		val := strings.TrimSpace(valText.String())
		if val == "" {
			continue
		}
		// 幂等：已是 Signal.New/Computed。
		if strings.HasPrefix(val, "Signal.") {
			continue
		}
		// 透传档①：值本身是 sig 变量裸标识符 `x` → 直接传 getter（不包）。
		if leaves[valFrom].Kind == NIdent && sigVars[leaves[valFrom].Name] {
			nextK := valFrom + 1
			for nextK < seg[1] && leaves[nextK].Kind == NTrivia {
				nextK++
			}
			if nextK >= seg[1] {
				setText(leaves[valFrom], leaves[valFrom].Name)
				leaves[valFrom].CallConverted = true // 透传 getter，勿被 lowerSig 再补 ()
				for k := valFrom + 1; k < seg[1]; k++ {
					leaves[k].Dropped = true
				}
				continue
			}
		}
		// 透传档②：值本身是单个 sig 字段 selector 读 `recv.field`（field∈sigFields）
		// → 直接传裸 getter（不包 Computed、不补 ()），对齐 compiler 的纯 sig 读透传。
		if passIdx, ok := soleSigFieldRead(leaves, valFrom, seg[1], fieldTypes); ok {
			for k := passIdx; k < seg[1]; k++ {
				leaves[k].CallConverted = true // 透传裸 getter，勿被 rewriteSigFieldRefs 补 ()
			}
			continue
		}
		fieldType := fieldTypes[leaves[nameIdx].Name]
		if fieldType == "" {
			fieldType = "any"
		}
		wrapped := "Signal.New(" + val + ")"
		// 值快照档②：复合字面量表达式（T{...} / &T{...} / []T{...}）——
		// 对齐 compiler.isCompositeLitExpr：构造一次（Signal.New），内部的 sig 读
		// 保持 getter 透传（不补 ()），避免包成每次读都重建结构体的 Computed。
		// 必须早于派生档判定。
		if isCompositeLitExprFront(leaves, valFrom, seg[1]) {
			// 保持 Signal.New(val)，内部 sig 叶标记已处理防二次补 ()。
			for k := valFrom; k < seg[1]; k++ {
				if leaves[k].Kind == NIdent && (sigVars[leaves[k].Name] || fieldTypes[leaves[k].Name] != "") {
					leaves[k].CallConverted = true
				}
			}
			setText(leaves[valFrom], wrapped)
			for k := valFrom + 1; k < seg[1]; k++ {
				leaves[k].Dropped = true
			}
			continue
		}
		// 派生档：值含 sig 读（sig 变量裸读 或 sig 字段 selector 读）→ Computed。
		// body 里对 sig 读补 `()` 保持响应式依赖；构造点包装在 rewrite 之前，
		// 此时 selector 读尚未调用化（是 `p.a` 而非 `p.a()`）。
		if exprHasSigReadFront(val, sigVars) || exprHasSigFieldReadFront(leaves, valFrom, seg[1], fieldTypes) {
			body := addSigReadCallsFront(val, sigVars)
			body = addSigFieldReadCallsFront(body, fieldTypes)
			wrapped = "Signal.Computed(func() " + fieldType + " { return " + body + " })"
		}
		setText(leaves[valFrom], wrapped)
		leaves[valFrom].CallConverted = true // 包装文本已含 sig 读 ()，勿被 lowerSig 二次包裹
		for k := valFrom + 1; k < seg[1]; k++ {
			// Computed body 文本已含全部 sig 读 ()，标记值段内所有 sig 变量/字段叶
			// 避免 rewriteSigFieldRefs / lowerSig 二次补。
			if leaves[k].Kind == NIdent {
				if sigVars[leaves[k].Name] || fieldTypes[leaves[k].Name] != "" {
					leaves[k].CallConverted = true
				}
			}
			leaves[k].Dropped = true
		}
	}
}

// isCompositeLitExprFront 判断叶子区间 [from,to) 是复合字面量构造表达式：
// T{...} / &T{...} / []T{...} / map[K]V{...}（对齐 compiler.isCompositeLitExpr）。
// 判据：去 trivia 后以 '}' 结尾，往前找到匹配的最外层 '{'，其前有类型 token
// （标识符或 ']'）。这类表达式是「值构造一次」，sig 值应 Signal.New 快照而非 Computed。
func isCompositeLitExprFront(leaves []*Node, from, to int) bool {
	last := -1
	for i := to - 1; i >= from; i-- {
		if leaves[i].Kind != NTrivia {
			last = i
			break
		}
	}
	if last < from || leaves[last].Text() != "}" {
		return false
	}
	depth := 0
	for i := last; i >= from; i-- {
		tx := leaves[i].Text()
		if leaves[i].Kind == NTrivia {
			continue
		}
		switch tx {
		case "}", ")":
			depth++
		case "{", "(":
			depth--
			if depth == 0 {
				if i > from {
					prev := -1
					for j := i - 1; j >= from; j-- {
						if leaves[j].Kind != NTrivia {
							prev = j
							break
						}
					}
					if prev >= from && (leaves[prev].Kind == NIdent ||
						(leaves[prev].Kind == NPunct && leaves[prev].Text() == "]")) {
						return true
					}
				}
				return false
			}
		}
	}
	return false
}

// exprHasSigReadFront 判断表达式文本是否含 sig 读（sig 变量调用 x() 或 sig 字段读）。
func exprHasSigReadFront(expr string, sigVars map[string]bool) bool {
	toks := compiler.New(expr).AllTokens()
	var sig []compiler.Token
	for _, t := range toks {
		if t.Kind == compiler.EOF || t.Kind == compiler.Space || t.Kind == compiler.Newline || t.Kind == compiler.Comment {
			continue
		}
		sig = append(sig, t)
	}
	for _, t := range sig {
		if t.Kind == compiler.Ident && sigVars[t.Text] {
			return true
		}
	}
	return false
}

// addSigReadCallsFront 对表达式里的 sig 变量读补 `()`（对齐 compiler 的
// rewriteJSXInterpSignals）：`n * 2` → `n() * 2`，已是调用 `n(` 的不重复补。
func addSigReadCallsFront(expr string, sigVars map[string]bool) string {
	toks := compiler.New(expr).AllTokens()
	var out strings.Builder
	last := 0
	for i, t := range toks {
		if t.Kind == compiler.EOF {
			break
		}
		if t.Kind == compiler.Ident && sigVars[t.Text] {
			// 跳过已是调用的 `n(`（下一显著 token 是 '('）。
			j := i + 1
			for j < len(toks) && (toks[j].Kind == compiler.Space || toks[j].Kind == compiler.Newline) {
				j++
			}
			if j >= len(toks) || toks[j].Text != "(" {
				out.WriteString(expr[last:t.Pos.Offset+len(t.Text)])
				out.WriteString("()")
				last = t.Pos.Offset + len(t.Text)
			}
		}
	}
	out.WriteString(expr[last:])
	return out.String()
}

// soleSigFieldRead 判断值段 [from,to) 是否是单个 sig 字段 selector 读 `recv(.f)*.field`
// （field∈sigFields，且其后无其它表达式 token），是则返回字段名的叶子下标。
// 用于透传档：纯 sig 读应传裸 getter，不包 Computed、不补 ()。
func soleSigFieldRead(leaves []*Node, from, to int, sigFields map[string]string) (int, bool) {
	var all []int
	for k := from; k < to; k++ {
		if leaves[k].Kind == NTrivia {
			continue
		}
		all = append(all, k)
	}
	// 形态：Ident ( "." Ident )+，最后一个 Ident 是 sig 字段。
	if len(all) < 3 || len(all)%2 == 0 {
		return -1, false
	}
	for i, k := range all {
		if i%2 == 0 {
			if leaves[k].Kind != NIdent {
				return -1, false
			}
		} else if leaves[k].Text() != "." {
			return -1, false
		}
	}
	last := all[len(all)-1]
	if leaves[last].Kind == NIdent && sigFields[leaves[last].Name] != "" {
		return last, true
	}
	return -1, false
}

// exprHasSigFieldReadFront 判断值段 [from,to) 内是否存在 sig 字段 selector 读
// （`.field` 后随字段是 sig 字段）。构造点包装在 rewrite 之前调用，此时读未调用化。
func exprHasSigFieldReadFront(leaves []*Node, from, to int, sigFields map[string]string) bool {
	for k := from; k < to; k++ {
		if leaves[k].Kind != NPunct || leaves[k].Text() != "." {
			continue
		}
		j := k + 1
		for j < to && leaves[j].Kind == NTrivia {
			j++
		}
		if j < to && leaves[j].Kind == NIdent && sigFields[leaves[j].Name] != "" {
			return true
		}
	}
	return false
}

// addSigFieldReadCallsFront 对表达式文本里的 sig 字段 selector 读 `.field` 补 `()`
// （`p.a + p.b` → `p.a() + p.b()`），已是 `.field(` 的不重复补。对齐 compiler
// exprHasSignalRead 认调用式 selector 的语义。
func addSigFieldReadCallsFront(expr string, sigFields map[string]string) string {
	toks := compiler.New(expr).AllTokens()
	var out strings.Builder
	last := 0
	for i, t := range toks {
		if t.Kind == compiler.EOF {
			break
		}
		if t.Kind != compiler.Operator || t.Text != "." {
			continue
		}
		j := i + 1
		for j < len(toks) && (toks[j].Kind == compiler.Space || toks[j].Kind == compiler.Newline) {
			j++
		}
		if j >= len(toks) || toks[j].Kind != compiler.Ident || sigFields[toks[j].Text] == "" {
			continue
		}
		// 字段后已是 '(' → 不重复补。
		k := j + 1
		for k < len(toks) && (toks[k].Kind == compiler.Space || toks[k].Kind == compiler.Newline) {
			k++
		}
		if k < len(toks) && toks[k].Text == "(" {
			continue
		}
		end := toks[j].Pos.Offset + len(toks[j].Text)
		out.WriteString(expr[last:end])
		out.WriteString("()")
		last = end
	}
	out.WriteString(expr[last:])
	return out.String()
}

// hasSignalImport 检测是否已有 Signal 别名 import。
func hasSignalImport(root *Node) bool {
	found := false
	walk(root, func(n *Node) bool {
		if found || n.Kind != NImport {
			return !found
		}
		for _, c := range n.Children {
			if c.Kind == NIdent && c.Text() == "Signal" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// injectSignalFieldImport 在 package 首换行后插入 `import Signal "path"\n`（单换行，与 signal fields 产物一致）。
func injectSignalFieldImport(root *Node) {
	insert := -1
	for i, c := range root.Children {
		if c.Kind == NPackage {
			insert = i + 1
			for insert < len(root.Children) && root.Children[insert].Kind == NTrivia {
				if root.Children[insert].Tok.Kind == compiler.Newline {
					insert++
					break
				}
				insert++
			}
			break
		}
	}
	if insert < 0 {
		return
	}
	seq := []*Node{
		{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1},
		{Kind: NImport, Children: []*Node{
			{Kind: NKeyword, Tok: tokIdent("import", 0), From: 0, To: 1},
			{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 0, To: 1},
			{Kind: NIdent, Tok: tokIdent("Signal", 0), From: 0, To: 1, Name: "Signal"},
			{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 0, To: 1},
			{Kind: NLit, Tok: tokString(strconv.Quote(signalImportPath), 0), From: 0, To: 1},
			{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1},
		}},
	}
	for _, c := range seq {
		c.Parent = root
		markGen(c)
	}
	root.Children = append(root.Children[:insert], append(seq, root.Children[insert:]...)...)
}

// ---------------------------------------------------------------------------
// sig 字段读的接收者类型判别（对齐 compiler.signalFieldTable：只按 receiver
// 真实类型 + 字段表判定，不做字段名全局猜测）。
//
// sigFields 是全局「字段名→类型」集合：只要有任一 struct 声明了 sig value，
// 所有 `.value` 读都会被加 `()`。但同名普通字段（Other.value）不该调用化。
// 这里收集变量名→类型，沿 selector 链逐段查 activeLowerCtx.structFields /
// sigFieldByType，仅当明确判定接收者类型下该字段不是 sig 时跳过加 `()`；判不出
// 则保持原行为（保守，不回归既有正确用例）。
// ---------------------------------------------------------------------------

// collectRecvTypes 收集「变量名 → 降级类型名」，供 sig 字段读接收者判别。
// pub 之后调用：树上类型名已是 emitted 形态（p_Other / Box 等）。
func collectRecvTypes(root *Node) map[string]string {
	out := map[string]string{}
	// ① 函数形参：func f(p p_Box) / func (s *S) m(x T)。
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		for _, ch := range n.Children {
			if ch.Kind != NParen {
				continue
			}
			for _, seg := range fdParenSegs(ch.Children) {
				name, typ := objParamNameType(ch.Children, seg[0], seg[1])
				if name != "" && typ != "" {
					out[name] = stripPtrPrefixFront(strings.TrimSpace(typ))
				}
			}
			break
		}
		return true
	})
	// ② 叶子序列：`name := Type{...}` / `var name Type` / `name = Type{...}`。
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" && n.Kind != NTrivia {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for k, l := range leaves {
		if l.Text() == ":=" || l.Text() == "=" {
			pv := prevSigLeafAt(leaves, k)
			nx := nextSigLeaf(leaves, k+1)
			if pv != nil && nx >= 0 && nx < len(leaves) && (pv.Kind == NIdent || pv.Kind == NKeyword) {
				// 跳过 & / *：name := &Type{...}。
				t := nx
				for t < len(leaves) && (leaves[t].Text() == "&" || leaves[t].Text() == "*") {
					t++
				}
				// 切片类型：name := []Type{...} / []Type — '[' ']' 后跟元素标识符。
				if t+1 < len(leaves) && leaves[t].Text() == "[" && leaves[t+1].Text() == "]" {
					elemIdx := nextSigLeaf(leaves, t+2)
					if elemIdx >= 0 && elemIdx < len(leaves) && leaves[elemIdx].Kind == NIdent {
						out[pv.Text()] = "[]" + stripPtrPrefixFront(leaves[elemIdx].Text())
						continue
					}
				}
				// 判据：标识符后紧跟 '{'（Type{...}）或已知基础类型名。
				// pub 之后具名类型是 p_Other（小写开头），不能用 isUpperStart 判。
				after := nextSigLeaf(leaves, t+1)
				isCtor := after >= 0 && after < len(leaves) && leaves[after].Text() == "{"
				if t < len(leaves) && leaves[t].Kind == NIdent && (isCtor || objIsTypeName(leaves[t])) {
					typeName := stripPtrPrefixFront(leaves[t].Text())
					out[pv.Text()] = typeName
				}
			}
		}
	}
	// ③ 索引表达式 receiver：name[idx] 的 ']' 叶 → 元素类型。
	//    selector `rows[0].x` 的 base 是 ']' 散叶，需从 ']' 回溯到变量 rows，
	//    查其 []T / list.List[T] 类型取元素 T。用特殊 key "@idx:<From>" 存。
	for k, l := range leaves {
		if l.Text() != "]" {
			continue
		}
		depth := 0
		openIdx := -1
		for j := k - 1; j >= 0; j-- {
			tx := leaves[j].Text()
			if tx == "]" || tx == ")" || tx == "}" {
				depth++
			} else if tx == "[" || tx == "(" || tx == "{" {
				if depth == 0 {
					if tx == "[" {
						openIdx = j
					}
					break
				}
				depth--
			}
		}
		if openIdx <= 0 {
			continue
		}
		prev := -1
		for j := openIdx - 1; j >= 0; j-- {
			if leaves[j].Kind != NTrivia {
				prev = j
				break
			}
		}
		if prev < 0 {
			continue
		}
		recvType := out[leaves[prev].Text()]
		elem := sliceElemTypeFront(recvType)
		if elem != "" {
			out["@idx:"+strconv.Itoa(l.From)] = elem
		}
	}
	return out
}

// sliceElemTypeFront 从类型文本取切片/列表元素类型：[]T / list.List[T] → T。
func sliceElemTypeFront(t string) string {
	s := strings.TrimSpace(t)
	if strings.HasPrefix(s, "[]") {
		return strings.TrimSpace(s[2:])
	}
	if strings.HasPrefix(s, "list.List[") && strings.HasSuffix(s, "]") {
		return strings.TrimSpace(s[len("list.List[") : len(s)-1])
	}
	return ""
}

// stripPtrPrefixFront 去掉类型文本前导 '*' / '&' / 空格。
func stripPtrPrefixFront(s string) string {
	return strings.TrimLeft(s, "*& ")
}

// selectorTailInfo 返回 selector 链尾字段名与「进入尾字段前的接收者类型」。
// ok=false 表示无法推断（判不出时调用方保持原行为）。
func selectorTailInfo(sel *Node, recvTypes map[string]string) (tailField string, tailRecvType string, ok bool) {
	if sel == nil || sel.Kind != NSelector || len(sel.Children) < 3 {
		return "", "", false
	}
	base := sel.Children[0]
	// 字段段从 Children[1] 起（Children[0] 是接收者，本身也是 NIdent，须排除）。
	var fields []string
	for _, c := range sel.Children[1:] {
		if c.Kind == NIdent {
			fields = append(fields, c.Name)
		}
	}
	if len(fields) == 0 {
		return "", "", false
	}
	tailField = fields[len(fields)-1]
	curType := ""
	if base.Kind == NIdent {
		curType = recvTypes[base.Name]
		if curType == "" {
			curType = recvTypes[base.Text()]
		}
	} else if base.Kind == NPunct && base.Text() == "]" {
		// 索引表达式 receiver：rows[0].field 的 base 是 ']' 散叶，
		// 查 collectRecvTypes 预存的 "@idx:<From>" → 切片元素类型。
		curType = recvTypes["@idx:"+strconv.Itoa(base.From)]
	}
	if curType == "" {
		return tailField, "", false
	}
	ctx := activeLowerCtx
	if ctx == nil {
		return tailField, "", false
	}
	// 沿链传播到尾字段前的类型。
	for i := 0; i < len(fields)-1; i++ {
		ft := ctx.structFields[curType][fields[i]]
		if ft == "" {
			return tailField, "", false
		}
		curType = baseFieldTypeFront(ft, ctx)
		if curType == "" {
			return tailField, "", false
		}
	}
	return tailField, curType, true
}

// baseFieldTypeFront 从字段类型文本取「读取该字段得到的元素类型」：
// Signal.Signal[T] → T；list.List[T] → T；*T → T；具名类型按降级映射。
func baseFieldTypeFront(ft string, ctx *lowerCtx) string {
	s := strings.TrimSpace(ft)
	if strings.HasPrefix(s, "Signal.Signal[") && strings.HasSuffix(s, "]") {
		s = s[len("Signal.Signal[") : len(s)-1]
	} else if strings.HasPrefix(s, "list.List[") && strings.HasSuffix(s, "]") {
		s = s[len("list.List[") : len(s)-1]
	}
	s = strings.TrimLeft(s, "*& ")
	if strings.Contains(s, ",") {
		return ""
	}
	if ctx != nil {
		s = ctx.renameTypeText(s)
	}
	return s
}

// sigReadByTypeAllowed 判定 selector 读是否应按 sig 字段调用化：
// 能推断接收者类型时按类型表判定；判不出时保持原行为（返回 true）。
func sigReadByTypeAllowed(sel *Node, recvTypes map[string]string, sigFields map[string]string) bool {
	field, recvType, ok := selectorTailInfo(sel, recvTypes)
	if !ok || activeLowerCtx == nil {
		return true
	}
	if activeLowerCtx.sigFieldByType[recvType][field] {
		return true
	}
	if _, exists := activeLowerCtx.structFields[recvType][field]; exists {
		return false // 接收者类型已知且字段存在但非 sig → 跳过
	}
	return sigFields[field] != "" // 字段表无此字段：保守保持原行为
}

// rewriteSigFieldRefs 改写 sig 字段引用：读 recv.field → recv.field()；
// 写 recv.field = v → recv.field( v )（含复合赋值 recv.field += v → recv.field(recv.field() + v)）。
// lowerSigFieldIncDec 在叶子序列上识别 sig 字段 selector 的 recv.field++ / --，
// 改写为 recv.field(recv.field() ± 1)（对齐 compiler.ExSignalIncDec 的 selector 形态）。
func lowerSigFieldIncDec(root *Node, sigFields map[string]string) {
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for i := 0; i < len(leaves); i++ {
		fld := leaves[i]
		if fld.Kind != NIdent || sigFields[fld.Name] == "" {
			continue
		}
		// 前驱必须是 '.'，再前是 receiver（标识符或链）。
		dotIdx := prevSigLeafIndex(leaves, i)
		if dotIdx < 0 || leaves[dotIdx].Text() != "." {
			continue
		}
		// 后继必须是 ++ / --。
		opIdx := nextSigLeaf(leaves, i+1)
		if opIdx < 0 || opIdx >= len(leaves) {
			continue
		}
		op := leaves[opIdx].Text()
		if op != "++" && op != "--" {
			continue
		}
		// receiver 文本：从 '.' 前一路收集标识符与 '.'（到非 selector 边界）。
		recvEnd := dotIdx - 1
		// 跳过紧邻 receiver 前的 trivia（不纳入文本），定位真正的 receiver 起点。
		for recvEnd > 0 && leaves[recvEnd].Kind == NTrivia {
			recvEnd--
		}
		recvStart := recvEnd
		// 往前收集连续的 ident / '.'（遇到其它 token 停，不吞 trivia）。
		for recvStart > 0 {
			p := leaves[recvStart-1]
			if (p.Kind == NIdent || p.Kind == NKeyword) || p.Text() == "." {
				recvStart--
				continue
			}
			break
		}
		var recv strings.Builder
		for k := recvStart; k <= recvEnd; k++ {
			recv.WriteString(leaves[k].Text())
		}
		selText := recv.String() + "." + fld.Text()
		binOp := "+"
		if op == "--" {
			binOp = "-"
		}
		// 在 receiver 起点叶写 setter 全文，其余 selector 叶与 ++/-- Dropped。
		setText(leaves[recvStart], selText+"("+selText+"() "+binOp+" 1)")
		fld.CallConverted = true // 防止 rewriteSigFieldRefs 二次补 ()
		for k := recvStart + 1; k <= opIdx; k++ {
			leaves[k].Dropped = true
		}
	}
}

func rewriteSigFieldRefs(root *Node, sigFields map[string]string, recvTypes map[string]string) {
	// 先处理写（NAssign 左值是 selector 且字段是 sig 字段）——整段换成 NCall。
	var assigns []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NAssign {
			assigns = append(assigns, n)
		}
		return true
	})
	for i := len(assigns) - 1; i >= 0; i-- {
		rewriteSigFieldAssign(assigns[i], sigFields, recvTypes)
	}
	// 再处理读：所有剩余 NSelector 右侧是 sig 字段 → 追加 ()。
	// 用标记避免二次包裹（已改写的 selector 的父是 NCall 且其左值已处理）。
	walk(root, func(n *Node) bool {
		if n.Kind != NSelector || n.Parent == nil {
			return true
		}
		// 右侧 sig 字段。
		var right *Node
		for _, c := range n.Children {
			if c.Kind == NIdent {
				right = c
			}
		}
		if right == nil || sigFields[right.Name] == "" {
			return true
		}
		// 按 receiver 真实类型判别：同名普通字段不调用化。
		if !sigReadByTypeAllowed(n, recvTypes, sigFields) {
			return true
		}
		// 构造点包装已在 wrap 前标记 CallConverted（透传裸 getter / Computed body
		// 已补 ()），跳过避免二次包裹（这也是 selector Computed 档正确的前提）。
		if right.CallConverted || n.CallConverted {
			return true
		}
		// 排除声明节点内部（NField 内不会有 selector）。
		// 读调用化：在 selector 之后追加 ()（构造 NCall 包裹 selector + 空 paren）。
		if isSigCallNode(n) {
			return true
		}
		wrapSigRead(n)
		return false // 已包裹，不再下钻
	})
}

// isSigCallNode 判断 selector 已是 sig 调用（父是 NCall 且该 selector 是 callee）。
func isSigCallNode(n *Node) bool {
	return n.Parent != nil && n.Parent.Kind == NCall && len(n.Parent.Children) > 0 && n.Parent.Children[0] == n
}

// wrapSigRead 把 selector 读包裹成 NCall（追加空参数括号）。
func wrapSigRead(sel *Node) {
	parent := sel.Parent
	if parent == nil {
		return
	}
	call := &Node{Kind: NCall, From: sel.From, To: sel.To, Parent: parent}
	sel.Parent = call
	paren := &Node{Kind: NParen, From: sel.To, To: sel.To + 1, Parent: call,
		Children: []*Node{
			{Kind: NPunct, Tok: tokOp("(", sel.To), From: sel.To, To: sel.To + 1},
			{Kind: NPunct, Tok: tokOp(")", sel.To+1), From: sel.To + 1, To: sel.To + 2},
		}}
	paren.Children[0].Parent = paren
	paren.Children[1].Parent = paren
	call.Add(sel)
	call.Add(paren)
	// 在 parent 中用 call 替换 sel。
	for i, c := range parent.Children {
		if c == sel {
			parent.Children[i] = call
			return
		}
	}
}

// rewriteSigFieldAssign 把 sig 字段赋值改写为 Signal setter 调用。
func rewriteSigFieldAssign(n *Node, sigFields map[string]string, recvTypes map[string]string) {
	// 找 NAssign 左值 selector 与赋值运算符。
	var lhsSel *Node
	var assignOp *Node
	var rhs []*Node
	seenOp := false
	for _, c := range n.Children {
		if !seenOp && c.Kind == NSelector {
			var right *Node
			for _, g := range c.Children {
				if g.Kind == NIdent {
					right = g
				}
			}
			if right != nil && sigFields[right.Name] != "" && sigReadByTypeAllowed(c, recvTypes, sigFields) {
				lhsSel = c
				continue
			}
		}
		if !seenOp && c.Kind == NAssign && isAssignOpText(c.Text()) {
			assignOp = c
			seenOp = true
			continue
		}
		if seenOp {
			rhs = append(rhs, c)
		}
	}
	if lhsSel == nil || assignOp == nil {
		return
	}
	op := assignOp.Text()
	off := n.From
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: off, To: off + 1}
	}
	// 收集左值 selector 的原文叶（recv.field）。
	var lhsLeaves []*Node
	walk(lhsSel, func(x *Node) bool {
		if len(x.Children) == 0 && x.Tok.Text != "" {
			lhsLeaves = append(lhsLeaves, leaf(classifyLeaf(x.Tok), x.Tok))
		}
		return true
	})
	if len(lhsLeaves) == 0 {
		return
	}
	var repl []*Node
	repl = append(repl, lhsLeaves...)
	repl = append(repl, leaf(NPunct, tokOp("(", off)))
	if op == "=" {
		// p.count( 1 )：编译器产物 `( 1 )`（空格包裹）。去掉 rhs 首尾 trivia，
		// 避免与我加的空格重复；尾部 trivia（原 NAssign 的尾空格）也丢弃，使 ')' 紧跟 '}'。
		start := 0
		for start < len(rhs) && rhs[start].Kind == NTrivia {
			start++
		}
		end := len(rhs)
		for end > start && rhs[end-1].Kind == NTrivia {
			end--
		}
		repl = append(repl, leaf(NTrivia, tokSpace(" ", off)))
		repl = append(repl, rhs[start:end]...)
		repl = append(repl, leaf(NTrivia, tokSpace(" ", off)))
	} else {
		// p.count += 1 → p.count( p.count() + 1 )：复合赋值转 setter。
		// 运算符按 op 去 '=' 取（+=→+、-→- 等）；中间读 p.count() 用左值叶副本。
		binOp := strings.TrimSuffix(op, "=")
		repl = append(repl, lhsLeaves...)             // recv.field（'(' 后无空格）
		repl = append(repl, leaf(NPunct, tokOp("()", off))) // ()
		repl = append(repl, leaf(NTrivia, tokSpace(" ", off)))
		repl = append(repl, leaf(NPunct, tokOp(binOp, off)))
		repl = append(repl, leaf(NTrivia, tokSpace(" ", off)))
		repl = append(repl, rhs...) // 保留 rhs 原样（含源码前导空格，对齐 compiler.rhsSegment）
	}
	repl = append(repl, leaf(NPunct, tokOp(")", off)))
	for _, r := range repl {
		r.Parent = n
	}
	replaceSelfWithMany(n, repl)
	// 编译器 setter 改写后 ')' 紧跟 block 的 '}'：Dropped 原赋值语句后紧跟的尾空格。
	if n.Parent != nil {
		for i, c := range n.Parent.Children {
			if c.Kind == NTrivia && c.Text() == " " && i > 0 {
				prev := n.Parent.Children[i-1]
				if prev.Kind == NPunct && prev.Text() == ")" {
					c.Dropped = true
					break
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// field defaults 降级（对应 compiler.collectAndStripFieldDefaults +
// transformObjectLits 的默认值补全 + applyDefaults bitmask）。
//
// 产物格式（与 compiler.Compile 字节对齐，见探针）：
//   - struct 声明：`a string = "A"` → `a string `（Dropped '=' 与表达式，保留类型后空格与 ';'）
//   - 构造点（具名字面量 `T{...}`）：按 struct 声明顺序补缺失的有默认值字段，
//     格式 `field:value,`（无前导逗号）；sig 默认值包 Signal.New(...)。
//   - 普通默认字段 ≤5：调用点内联；>5：生成 `genD<Type>(T{...}, mask)` 函数。
//
// 受控子集：具名字面量 `T{...}`（本文件具名 struct，非 selector）；默认值表达式
// 为可词化 token 序列；mask 位按声明顺序。裸对象字面量 `{...}`（JSX 路径）、指针
// 期望类型 `&`、泛型 struct、跨文件契约归边界。
// ---------------------------------------------------------------------------

// fdField 是一个 struct 字段的默认值信息。
type fdField struct {
	name     string
	isSig    bool
	def      string // 默认值表达式源码文本（空=无默认值）
	typeText string // 字段类型文本（sig 降级后为 Signal.Signal[T]）
}

// fdStruct 是一个带默认值 struct 的收集结果。
type fdStruct struct {
	typeName string // 降级后类型名（pub 之后读，如 p_Style）
	rawName  string // 原始类型名（用于 genD 函数名）
	order    []string
	fields   map[string]*fdField
}

// fdSlot 是 applyDefaults 的一个位槽（有默认值的非 sig 字段）。
type fdSlot struct {
	name string
	bit  int
	def  string
}

// fdLayout 是 applyDefaults 的位分配（仅普通默认字段 ≥ 阈值时生成）。
type fdLayout struct {
	rawName  string
	typeName string
	slots    []fdSlot
}

const fdMinApplyFields = 6

// lowerFieldDefaults 主流程：收集 → 声明剥离 → 构造点补全 → genD 函数注入。
func lowerFieldDefaults(root *Node) {
	structs := collectFieldDefaults(root)
	if len(structs) == 0 {
		return
	}
	// 为每个 struct 构建 applyDefaults 位分配（普通默认字段 ≥ 6）。
	lays := map[string]*fdLayout{}
	for _, st := range structs {
		var slots []fdSlot
		for _, name := range st.order {
			ff := st.fields[name]
			if ff == nil || ff.def == "" || ff.isSig {
				continue
			}
			slots = append(slots, fdSlot{name: name, bit: len(slots), def: ff.def})
		}
		if len(slots) >= fdMinApplyFields {
			lays[st.typeName] = &fdLayout{rawName: st.rawName, typeName: st.typeName, slots: slots}
		}
	}

	// 构造点补全（叶子序列改写，对每个容器的 Children 扫描）。
	walk(root, func(n *Node) bool {
		if len(n.Children) > 0 {
			fdProcessChildren(n, structs, lays)
		}
		return true
	})

	// genD 函数注入（有 layout 的 struct 各生成一个，追加到 EOF 前）。
	var genNames []string
	for _, st := range structs {
		if lay := lays[st.typeName]; lay != nil {
			genNames = append(genNames, genApplyDefaultsFuncText(lay))
		}
	}
	if len(genNames) > 0 {
		injectFieldDefaultFuncs(root, genNames)
	}
}

// collectFieldDefaults 扫描所有 `type T struct { ... }`，收集字段默认值并
// 把声明里的 `= expr` 叶子标记 Dropped。返回按降级类型名索引的表。
func collectFieldDefaults(root *Node) map[string]*fdStruct {
	out := map[string]*fdStruct{}
	walk(root, func(n *Node) bool {
		if n.Kind != NType || n.Name == "" {
			return true
		}
		var body *Node
		for _, c := range n.Children {
			if c.Kind == NBlock {
				body = c
				break
			}
		}
		if body == nil {
			return true
		}
		typeName := n.Name
		if d := declNameNode(n); d != nil {
			typeName = d.Text()
		}
		st := &fdStruct{typeName: typeName, rawName: n.Name, fields: map[string]*fdField{}}
		var last *fdField
		for i := 0; i < len(body.Children); i++ {
			c := body.Children[i]
			if c.Kind == NField && c.Name != "" {
				ff := &fdField{name: c.Name, isSig: c.IsSig, typeText: fdFieldTypeText(c)}
				st.order = append(st.order, c.Name)
				st.fields[c.Name] = ff
				last = ff
				continue
			}
			if c.Kind == NTrivia {
				continue
			}
			if c.Text() == "=" && last != nil {
				text, end := fdExprText(body.Children, i+1)
				if text != "" {
					last.def = text
					// Dropped '=' 到表达式末尾（不含 ';'/'}' 与尾随换行）。
					for k := i; k <= end; k++ {
						body.Children[k].Dropped = true
					}
				}
				last = nil
			}
		}
		if len(st.order) > 0 {
			out[typeName] = st
		}
		return true
	})
	return out
}

// fdFieldTypeText 取 NField 的类型文本（跳过 sig/name/trivia/默认值）。
func fdFieldTypeText(f *Node) string {
	for _, c := range f.Children {
		if c.Kind == NKeyword && c.Text() == "sig" {
			continue
		}
		if c.Kind == NIdent && c.Name == f.Name {
			continue
		}
		if c.Kind == NTrivia {
			continue
		}
		return nodeFlatText(c)
	}
	return ""
}

// fdExprText 从 children[from] 收集默认值表达式，返回 (文本, dropEnd)。
// 文本只含首尾显著 token 之间的内容（与编译器 tokensToSource 的 TrimSpace 一致）；
// dropEnd 是表达式之后紧跟的非换行 trivia 的末位（这些空格在编译器里由
// markSkipFrom(eq, seg[1]) 一并 Skip，故声明剥离时也要 Dropped）。
func fdExprText(children []*Node, from int) (string, int) {
	first, last := -1, -1
	for i := from; i < len(children); i++ {
		c := children[i]
		if c.Kind == NTrivia {
			if c.Tok.Kind == compiler.Newline && last >= 0 {
				break
			}
			continue
		}
		if c.Text() == ";" || c.Text() == "}" {
			break
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		return "", -1
	}
	parts := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		parts = append(parts, children[i].Text())
	}
	dropEnd := last
	for k := last + 1; k < len(children); k++ {
		c := children[k]
		if c.Kind == NTrivia && c.Tok.Kind != compiler.Newline {
			dropEnd = k
		} else {
			break
		}
	}
	return strings.Join(parts, ""), dropEnd
}

// fdProcessChildren 在一个 Children 序列里找 `Ident(Type){...}` 并补全缺失字段。
func fdProcessChildren(owner *Node, structs map[string]*fdStruct, lays map[string]*fdLayout) {
	ch := owner.Children
	for i := 0; i < len(ch); i++ {
		c := ch[i]
		if c.Kind != NIdent || c.Name == "" {
			continue
		}
		st, ok := structs[c.Text()]
		if !ok {
			continue
		}
		// 排除 selector pkg.Type{}（前一个非 trivia 兄弟是 '.'）。
		if fdPrevSig(ch, i) != nil && fdPrevSig(ch, i).Text() == "." {
			continue
		}
		// 类型名后必须紧跟 '{'。
		j := i + 1
		for j < len(ch) && ch[j].Kind == NTrivia {
			j++
		}
		if j >= len(ch) || ch[j].Text() != "{" {
			continue
		}
		// 匹配 '}'（考虑嵌套括号）。
		close := -1
		depth := 0
		for k := j; k < len(ch); k++ {
			switch ch[k].Text() {
			case "{", "(", "[":
				depth++
			case "}", ")", "]":
				depth--
				if depth == 0 && ch[k].Text() == "}" {
					close = k
				}
			}
			if close >= 0 {
				break
			}
		}
		if close < 0 {
			continue
		}
		// 收集显式字段名（顶层 `ident :`）。
		seen := map[string]bool{}
		fdScanExplicitFields(ch, j+1, close, seen)
		lay := lays[c.Text()]
		// 生成缺失字段叶子（插到 '}' 前）。
		off := ch[j].From
		inserts := fdMissingFieldLeaves(st, lay, seen, off)
		// genD 包裹：把 [i, close] 换成 genD<Raw>(Type{..}, mask)。
		if lay != nil {
			var repl []*Node
			repl = append(repl, fdLeaf(NIdent, "genD"+lay.rawName, off))
			repl = append(repl, fdLeaf(NPunct, "(", off))
			for k := i; k <= close; k++ {
				repl = append(repl, ch[k])
			}
			repl = append(repl, fdLeaf(NPunct, ",", off))
			mask := uint64(0)
			for _, slot := range lay.slots {
				if seen[slot.name] {
					mask |= uint64(1) << uint(slot.bit)
				}
			}
			repl = append(repl, fdLeaf(NLit, strconv.FormatUint(mask, 10), off))
			repl = append(repl, fdLeaf(NPunct, ")", off))
			for _, r := range repl {
				r.Parent = owner
			}
			next := make([]*Node, 0, len(ch)-(close-i)+len(repl))
			next = append(next, ch[:i]...)
			next = append(next, repl...)
			next = append(next, ch[close+1:]...)
			owner.Children = next
			i += len(repl) - 1
			continue
		}
		if len(inserts) > 0 {
			for _, ins := range inserts {
				ins.Parent = owner
			}
			next := make([]*Node, 0, len(ch)+len(inserts))
			next = append(next, ch[:close]...)
			next = append(next, inserts...)
			next = append(next, ch[close:]...)
			owner.Children = next
			i += len(inserts)
			ch = owner.Children
		}
	}
}

// fdPrevSig 返回 children 中 idx 之前最近的显著（非 trivia）节点。
func fdPrevSig(children []*Node, idx int) *Node {
	for k := idx - 1; k >= 0; k-- {
		if children[k].Kind != NTrivia {
			return children[k]
		}
	}
	return nil
}

// fdScanExplicitFields 扫描 `{`..`}` 之间顶层的 `ident :` 字段名。
func fdScanExplicitFields(children []*Node, from, to int, seen map[string]bool) {
	depth := 0
	for i := from; i < to; i++ {
		c := children[i]
		if c.Kind == NTrivia {
			continue
		}
		switch c.Text() {
		case "{", "(", "[":
			depth++
			continue
		case "}", ")", "]":
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 && c.Kind == NIdent {
			j := i + 1
			for j < to && children[j].Kind == NTrivia {
				j++
			}
			if j < to && children[j].Text() == ":" {
				seen[c.Name] = true
			}
		}
	}
}

// fdMissingFieldLeaves 生成缺失默认值字段的叶子序列 `field:value,`。
func fdMissingFieldLeaves(st *fdStruct, lay *fdLayout, seen map[string]bool, off int) []*Node {
	var out []*Node
	for _, name := range st.order {
		if seen[name] {
			continue
		}
		ff := st.fields[name]
		if ff == nil || ff.def == "" {
			continue
		}
		if !ff.isSig && lay != nil {
			continue // 交给 genD 函数
		}
		out = append(out, fdLeaf(NIdent, name, off), fdLeaf(NPunct, ":", off))
		if ff.isSig {
			out = append(out, fdLeaf(NIdent, "Signal", off), fdLeaf(NPunct, ".", off),
				fdLeaf(NIdent, "New", off), fdLeaf(NPunct, "(", off))
		}
		for _, t := range compiler.New(ff.def).AllTokens() {
			if t.Kind == compiler.EOF || t.Kind == compiler.Newline {
				continue
			}
			out = append(out, &Node{Kind: classifyLeaf(t), Tok: t, From: off, To: off + 1})
		}
		if ff.isSig {
			out = append(out, fdLeaf(NPunct, ")", off))
		}
		out = append(out, fdLeaf(NPunct, ",", off))
	}
	return out
}

// fdLeaf 构造一个合成叶节点。
func fdLeaf(kind NodeKind, text string, off int) *Node {
	var tk compiler.Token
	switch kind {
	case NIdent:
		tk = tokIdent(text, off)
	case NLit:
		if len(text) > 0 && (text[0] == '"' || text[0] == '`') {
			tk = tokString(text, off)
		} else {
			tk = tokNumber(text, off)
		}
	default:
		tk = tokOp(text, off)
	}
	return &Node{Kind: kind, Tok: tk, From: off, To: off + 1}
}

// genApplyDefaultsFuncText 生成一个 applyDefaults 函数源码文本。
func genApplyDefaultsFuncText(lay *fdLayout) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func genD%s(a %s, assigned uint64) %s {\n", lay.rawName, lay.typeName, lay.typeName)
	for _, slot := range lay.slots {
		fmt.Fprintf(&b, "if assigned&(uint64(1)<<%d) == 0 { a.%s = %s }\n", slot.bit, slot.name, slot.def)
	}
	b.WriteString("return a\n}\n")
	return b.String()
}

// injectFieldDefaultFuncs 把 genD 函数追加到 EOF 节点之前（空行分隔）。
func injectFieldDefaultFuncs(root *Node, funcs []string) {
	eof := -1
	for i, c := range root.Children {
		if c.Kind == NPunct && c.Tok.Kind == compiler.EOF {
			eof = i
			break
		}
	}
	var seq []*Node
	seq = append(seq, &Node{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1})
	for _, src := range funcs {
		for _, t := range compiler.New(src).AllTokens() {
			if t.Kind == compiler.EOF {
				continue
			}
			seq = append(seq, &Node{Kind: classifyLeaf(t), Tok: t, From: 0, To: 1})
		}
	}
	for _, c := range seq {
		c.Parent = root
	}
	if eof < 0 {
		root.Children = append(root.Children, seq...)
	} else {
		next := make([]*Node, 0, len(root.Children)+len(seq))
		next = append(next, root.Children[:eof]...)
		next = append(next, seq...)
		next = append(next, root.Children[eof:]...)
		root.Children = next
	}
}

// ---------------------------------------------------------------------------
// 函数参数默认值降级（对应 compiler.collectDefaults + stripDefaults + expandDefaults）。
//
// 产物格式（与 compiler.Compile 字节对齐，见探针）：
//   - 声明：`func f(a int = 1, b string = "x")` → `func f(a int , b string )`
//     （Dropped '=' 与默认值，保留类型后空格与逗号）。
//   - 调用：`f()` → `f(1,"x")`、`f(5)` → `f(5,"x")`：按缺失的尾部参数位补默认值，
//     补的值前按需加 ','（已有实参或补多个时）。
//
// 受控子集：具名函数的参数默认值（字面量/标识符/调用表达式）；补缺失尾部位必须
// 全有默认值；调用按函数名（非 selector）查表。方法接收者、可变参数、默认值含 GX
// 语法（union/模板等）需后续 pass 处理的部分归边界。
// ---------------------------------------------------------------------------

// pdParam 是一个参数位的默认值信息。
type pdParam struct {
	hasDefault bool
	def        string // 默认值表达式源码文本
}

// lowerDefaults 主流程：收集参数默认值并剥离声明 → 调用点补齐。
func lowerDefaults(root *Node) {
	defs := collectParamDefaults(root)
	if len(defs) == 0 {
		return
	}
	expandDefaultCalls(root, defs)
}

// collectParamDefaults 扫描所有具名函数，收集参数默认值并把声明里的 `= expr` Dropped。
func collectParamDefaults(root *Node) map[string][]pdParam {
	out := map[string][]pdParam{}
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		// 方法声明 `func (t *T) f(...)`：parser 对 receiver 的解析是既有边界，
		// 这里显式跳过，避免误收集接收者里的标识符当参数名。
		// 普通函数第一个非 trivia child 是 `func` 关键字，之后是函数名 NIdent；
		// 方法则是 `func` 关键字后紧跟接收者 NParen。
		seenFuncKw := false
		for _, c := range n.Children {
			if c.Kind == NTrivia {
				continue
			}
			if !seenFuncKw {
				seenFuncKw = true // `func` 关键字
				continue
			}
			if c.Kind == NParen {
				return true // 接收者 → 方法，跳过
			}
			break
		}
		name := ""
		var params *Node
		for _, c := range n.Children {
			if c.Kind == NIdent && name == "" {
				name = c.Name
			} else if c.Kind == NParen && params == nil {
				params = c
			}
		}
		if name == "" || params == nil {
			return true
		}
		segs := fdParenSegs(params.Children)
		var list []pdParam
		changed := false
		for _, seg := range segs {
			pd := pdParam{}
			eq := -1
			d := 0
			for k := seg[0]; k < seg[1]; k++ {
				c := params.Children[k]
				if c.Kind == NTrivia {
					continue
				}
				switch c.Text() {
				case "{", "(", "[":
					d++
				case "}", ")", "]":
					if d > 0 {
						d--
					}
				case "=":
					if d == 0 && c.Kind == NPunct {
						eq = k
					}
				}
			}
			if eq >= 0 {
				text, dropEnd := pdExprText(params.Children, eq+1, seg[1])
				if text != "" {
					pd.hasDefault = true
					pd.def = text
					changed = true
					for k := eq; k <= dropEnd && k < seg[1]; k++ {
						params.Children[k].Dropped = true
					}
				}
			}
			list = append(list, pd)
		}
		if changed {
			out[name] = list
		}
		return true
	})
	return out
}

// pdExprText 在 [from, to) 内取默认值表达式文本（首尾显著 token 之间），
// 返回 (文本, dropEnd)；尾部非换行 trivia 一并纳入 dropEnd。
func pdExprText(children []*Node, from, to int) (string, int) {
	first, last := -1, -1
	for i := from; i < to; i++ {
		c := children[i]
		if c.Kind == NTrivia {
			continue
		}
		// 段由 fdSegs 按顶层逗号切好，段内的括号/逗号都属于表达式，不再截断。
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		return "", -1
	}
	parts := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		parts = append(parts, children[i].Text())
	}
	dropEnd := last
	for k := last + 1; k < to; k++ {
		c := children[k]
		if c.Kind == NTrivia && c.Tok.Kind != compiler.Newline {
			dropEnd = k
		} else {
			break
		}
	}
	return strings.Join(parts, ""), dropEnd
}

// fdParenSegs 对一个含首尾 '(' ')' 的 paren Children 按顶层逗号分段。
func fdParenSegs(children []*Node) [][2]int {
	open, close := -1, -1
	for i, c := range children {
		if c.Kind != NTrivia && c.Text() == "(" {
			open = i
			break
		}
	}
	for i := len(children) - 1; i >= 0; i-- {
		if children[i].Kind != NTrivia && children[i].Text() == ")" {
			close = i
			break
		}
	}
	if open < 0 || close <= open {
		return nil
	}
	return fdSegs(children, open+1, close)
}

// fdSegs 按顶层逗号把 children[from,to) 切成若干 [start,end) 段（跳过嵌套括号）。
func fdSegs(children []*Node, from, to int) [][2]int {
	var segs [][2]int
	start := from
	depth := 0
	any := false
	for i := from; i < to; i++ {
		c := children[i]
		if c.Kind == NTrivia {
			continue
		}
		switch c.Text() {
		case "{", "(", "[":
			depth++
			any = true
		case "}", ")", "]":
			if depth > 0 {
				depth--
			}
			any = true
		case ",":
			if depth == 0 {
				segs = append(segs, [2]int{start, i})
				start = i + 1
				any = false
			}
		default:
			any = true
		}
	}
	if start < to || any {
		segs = append(segs, [2]int{start, to})
	}
	return segs
}

// expandDefaultCalls 在调用点按缺失的尾部参数位补默认值。
func expandDefaultCalls(root *Node, defs map[string][]pdParam) {
	walk(root, func(n *Node) bool {
		if n.Kind != NCall {
			return true
		}
		var callee *Node
		var paren *Node
		for _, c := range n.Children {
			if c.Kind == NIdent && callee == nil {
				callee = c
			} else if c.Kind == NParen && paren == nil {
				paren = c
			}
		}
		if callee == nil || paren == nil {
			return true
		}
		params, ok := defs[callee.Name] // 用原始名查表（pub 只改 TextOverride）
		if !ok {
			return true
		}
		// 排除 selector/方法调用：callee 是 NSelector 时上面 callee==nil。
		segs := fdParenSegs(paren.Children)
		argc := len(segs)
		want := len(params)
		if argc >= want {
			return true
		}
		var add []*Node
		allDefault := true
		for pos := argc; pos < want; pos++ {
			pd := params[pos]
			if !pd.hasDefault {
				allDefault = false
				break
			}
			if len(add) > 0 || argc > 0 {
				add = append(add, fdLeaf(NPunct, ",", paren.From))
			}
			for _, t := range compiler.New(pd.def).AllTokens() {
				if t.Kind == compiler.EOF || t.Kind == compiler.Newline || t.Kind == compiler.Space {
					continue
				}
				add = append(add, &Node{Kind: classifyLeaf(t), Tok: t, From: paren.From, To: paren.From + 1})
			}
		}
		if !allDefault || len(add) == 0 {
			return true
		}
		// 插到 ')' 前（paren 最后一个非 trivia 节点）。
		close := -1
		for k := len(paren.Children) - 1; k >= 0; k-- {
			if paren.Children[k].Kind == NPunct && paren.Children[k].Text() == ")" {
				close = k
				break
			}
		}
		if close < 0 {
			return true
		}
		for _, a := range add {
			a.Parent = paren
		}
		next := make([]*Node, 0, len(paren.Children)+len(add))
		next = append(next, paren.Children[:close]...)
		next = append(next, add...)
		next = append(next, paren.Children[close:]...)
		paren.Children = next
		return true
	})
}

// ---------------------------------------------------------------------------
// 复合字段提升（对应 compiler.transformCompositeFields 的 Go 来源档）。
//
// `pkg.Type{field: v}` 的复合字面量字段名首字母大写（value→Value、url→Url，
// 全大写 URL 原样）。external pass 只处理 selector 右侧 x.sel，不覆盖复合字面量
// 字段名，这里补上。只识别 import 包名 . Type{...} 形态；本包类型 point{x:1}、
// map 字面量、匿名结构一律不碰。
//
// 受控子集：Go 来源包（标准库/runtime）的 upperFirst；外部 GX 模块按导出表
// 还原（promoteGXFields）、泛型实例化 Type[T]{...} 归边界。
// ---------------------------------------------------------------------------

// lowerCompositeFields 主流程：提升 import 包复合字面量的顶层字段名。
func lowerCompositeFields(root *Node) {
	imports := collectImportPaths(root)
	if len(imports) == 0 {
		return
	}
	// parser 把 `pkg.Type{...}` 拆散：selector 在一个节点内、body '{...}' 是
	// 兄弟节点。故用按 From 排序的全局叶子序列做模式匹配，不受节点分组影响。
	var leaves []*Node
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.Text() != "" {
			leaves = append(leaves, n)
		}
		return true
	})
	sortLeavesByFrom(leaves)
	for i := 0; i < len(leaves); i++ {
		// 模式：Ident(pkg) . Ident(Type) {  （pkg 是 import 名）。
		if leaves[i].Kind != NIdent || !imports[leaves[i].Name] {
			continue
		}
		p1 := nextSigLeaf(leaves, i+1)
		if p1 < 0 || leaves[p1].Text() != "." {
			continue
		}
		p2 := nextSigLeaf(leaves, p1+1)
		if p2 < 0 || leaves[p2].Kind != NIdent {
			continue
		}
		open := nextSigLeaf(leaves, p2+1)
		if open < 0 || leaves[open].Text() != "{" {
			continue
		}
		// 匹配 body 的 '}'（顶层括号深度，从 '{' 起）。
		close, depth := -1, 0
		for k := open; k < len(leaves); k++ {
			switch leaves[k].Text() {
			case "{", "(", "[":
				depth++
			case "}", ")", "]":
				depth--
				if depth == 0 && leaves[k].Text() == "}" {
					close = k
				}
			}
			if close >= 0 {
				break
			}
		}
		if close < 0 {
			continue
		}
		// body 顶层字段名 `ident :` 提升（传子切片，深度从 0 重新计）。
		// 不跳过 close：嵌套的 pkg.Type{...}（如 y.Inner{...}）会被循环单独识别，
		// 各自提升其顶层字段；外层的 promote 只看深度 0，不会重复处理内层字段。
		if exports, gx := activeGXExports[leaves[i].Name]; gx {
			promoteGXCompositeFieldLeaves(leaves[open+1:close], leaves[p2].Name, exports)
		} else {
			promoteCompositeFieldLeaves(leaves[open+1 : close])
		}
	}
}

// sortLeavesByFrom 按 From 下标升序排列叶子（stable）。
func sortLeavesByFrom(leaves []*Node) {
	sort.SliceStable(leaves, func(i, j int) bool { return leaves[i].From < leaves[j].From })
}

// nextSigLeaf 返回 leaves 中 idx 之后最近的非 trivia 叶下标。
func nextSigLeaf(leaves []*Node, idx int) int {
	for k := idx; k < len(leaves); k++ {
		if leaves[k].Kind != NTrivia {
			return k
		}
	}
	return -1
}

// flattenLeaves 递归收集节点子树的所有叶节点（非空文本），保持顺序。
func flattenLeaves(n *Node) []*Node {
	if n == nil {
		return nil
	}
	if len(n.Children) == 0 {
		if n.Text() != "" {
			return []*Node{n}
		}
		return nil
	}
	var out []*Node
	for _, c := range n.Children {
		out = append(out, flattenLeaves(c)...)
	}
	return out
}

// promoteCompositeFieldLeaves 在叶子序列里找顶层（括号深度 0）的 `ident :`，
// 把字段名叶 upperFirst（setText 用 TextOverride，不改 Name/原始 Tok）。
func promoteCompositeFieldLeaves(leaves []*Node) {
	depth := 0
	for i := 0; i < len(leaves); i++ {
		c := leaves[i]
		if c.Kind == NTrivia {
			continue
		}
		switch c.Text() {
		case "{", "(", "[":
			depth++
			continue
		case "}", ")", "]":
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 || c.Kind != NIdent {
			continue
		}
		// 跳 trivia 观察下一个显著叶是否为 ':'。
		j := i + 1
		for j < len(leaves) && leaves[j].Kind == NTrivia {
			j++
		}
		if j < len(leaves) && leaves[j].Text() == ":" {
			setText(c, upperFirst(c.Name))
		}
	}
}

// promoteGXCompositeFieldLeaves 对 GX 来源包的复合字面量，按被导入方导出表
// 严格还原顶层字段名，不猜测（对齐 compiler.promoteGXFields）。查表顺序：
//   typeName.field → upperFirst(typeName).field → typeName.upperFirst(field)
//   → upperFirst(typeName).upperFirst(field)
// 命中即用导出名；未命中（私有符号/拼写错误）保持书写原样交 Go 检查。
func promoteGXCompositeFieldLeaves(leaves []*Node, typeName string, exports map[string]string) {
	depth := 0
	for i := 0; i < len(leaves); i++ {
		c := leaves[i]
		if c.Kind == NTrivia {
			continue
		}
		switch c.Text() {
		case "{", "(", "[":
			depth++
			continue
		case "}", ")", "]":
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 || c.Kind != NIdent {
			continue
		}
		j := i + 1
		for j < len(leaves) && leaves[j].Kind == NTrivia {
			j++
		}
		if j >= len(leaves) || leaves[j].Text() != ":" {
			continue
		}
		field := c.Name
		keys := []string{
			typeName + "." + field,
			upperFirst(typeName) + "." + field,
			typeName + "." + upperFirst(field),
			upperFirst(typeName) + "." + upperFirst(field),
		}
		for _, k := range keys {
			if real, ok := exports[k]; ok {
				setText(c, real)
				break
			}
		}
	}
}

// ---------------------------------------------------------------------------
// JSX → scene opcode 模板（对应 compiler.transformJSXScene 的静态子集）。
//
// JSX 在 Lexer 层已是单个 token（Kind==JSX，Text 为 `<div>...</div>` 原文），
// parser 把它当 NPunct 叶子透传（round-trip 无损）。这里在树上定位这些叶子，
// 解析出「原生元素 + 静态字符串/bool 属性 + 文本子节点 + 嵌套元素 + 自闭合」，
// 生成与 compiler.genSceneExpr 字节一致的 scene.Render(scene.Template{...}) 字符串，
// 再用 Lexer 词化成叶子序列替换原 JSX 叶子，并按需注入 scene import。
//
// 受控子集（静态、无需 ctx）：原生小写元素；字符串属性（`k="v"`）、bool 属性
// （`disabled`）；纯文本子节点；嵌套元素；自闭合 `<br/>`。属性 key 经
// styleKeyCamelToKebab（fontSize→font-size），字符串值经 normalizeStringLit。
// 边界：插值 {expr}（OpDynChild+getter）、事件 on*、style 对象、组件 <Card>、
// <For>/条件、ref、可选属性 ?=、JSX 内 Go 控制语句/注释诊断、跨行排版换行吞并、
// return 多根诊断——这些依赖组件契约/sig 表/诊断 ctx，暂不在此静态 pass 内处理。
// ---------------------------------------------------------------------------

const sceneImportPath = "github.com/robertpanvip/gox-core/runtime/scene"

// jsxElem 是静态 JSX 子树的中间表示。
type jsxElem struct {
	name     string
	isComp   bool // 大写开头的复合组件（<Card/>），走契约/Props 分流
	attrs    []jsxElemAttr
	children []jsxElemChild
}
type jsxElemAttr struct {
	key      string
	val      string // 已 strip 引号的原始内容 / kind=2 时是 expr 原文
	kind     int    // 0=string 1=bool 2=expr
	optional bool   // ?= 可选属性（→ OpOptAttr）
	event    bool   // on* 事件属性（→ OpEvent）
}
type jsxElemChild struct {
	text string   // kind=0 文本 / kind=2 插值表达式原文
	elem *jsxElem // kind=1
	kind int      // 0=text 1=elem 2=expr
}

// lowerJSX 主流程：定位 JSX 叶子 → 静态解析 → 生成 + 词化替换 → 注入 import。
// lowerPtrArgs 为期望指针类型的调用实参补 '&'（对应 compiler.adaptPtrCompositeArgs）。
// 函数形参声明为 `*T`，调用点对应实参是具名字面量 `T{...}` 时，compiler 补成 `&T{...}`。
func lowerPtrArgs(root *Node) {
	// 1) 收集函数签名：函数名 → 形参类型列表（段内去掉参数名后的文本，如 "*Props"/"int"）。
	sigs := map[string][]string{}
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc || n.Name == "" {
			return true
		}
		var paren *Node
		for _, c := range n.Children {
			if c.Kind == NParen {
				paren = c
				break
			}
		}
		if paren == nil {
			return true
		}
		var types []string
		for _, seg := range fdParenSegs(paren.Children) {
			types = append(types, paramSegType(paren.Children, seg[0], seg[1]))
		}
		sigs[n.Name] = types
		return true
	})

	// 2) 遍历调用点，按实参位置查形参类型，对 `*T` + `T{...}` 实参补 '&'。
	walk(root, func(n *Node) bool {
		if n.Kind != NCall || len(n.Children) == 0 || n.Parent == nil {
			return true
		}
		callee := n.Children[0]
		if callee.Kind != NIdent || callee.Name == "" {
			return true
		}
		types, ok := sigs[callee.Name]
		if !ok {
			return true
		}
		var paren *Node
		for _, c := range n.Children {
			if c.Kind == NParen {
				paren = c
				break
			}
		}
		if paren == nil {
			return true
		}
		segs := fdParenSegs(paren.Children)
		for ai, seg := range segs {
			if ai >= len(types) {
				break
			}
			expect := types[ai]
			if !strings.HasPrefix(expect, "*") {
				continue
			}
			elem := strings.TrimSpace(strings.TrimPrefix(expect, "*"))
			if elem == "" {
				continue
			}
			// 实参段首非 trivia 是标识符且==elem，下一非 trivia 是 '{'，且前面没有 '&'。
			first := -1
			for i := seg[0]; i < seg[1]; i++ {
				if paren.Children[i].Kind != NTrivia {
					first = i
					break
				}
			}
			if first < 0 {
				continue
			}
			id := paren.Children[first]
			if id.Kind != NIdent {
				continue
			}
			second := -1
			for i := first + 1; i < seg[1]; i++ {
				if paren.Children[i].Kind != NTrivia {
					second = i
					break
				}
			}
			if second < 0 {
				continue
			}
			// 两种实参形态都需要在最外层加 '&'（期望 *T）：
			//  1) 裸具名字面量 `T{...}`：段首是 elem，第二个是 '{'；
			//  2) genD 包裹 `genDT(T{...}, mask)`：段首以 "genD" 开头，段内出现 elem 后跟 '{'
			//     （field defaults pass 已把 T{...} 包成 genDT，取址须放最外层）。
			matched := false
			if id.Text() == elem && paren.Children[second].Text() == "{" {
				matched = true
			} else if strings.HasPrefix(id.Text(), "genD") && paren.Children[second].Text() == "(" {
				for i := second + 1; i < seg[1]; i++ {
					ci := paren.Children[i]
					if ci.Kind != NIdent || ci.Text() != elem {
						continue
					}
					k := i + 1
					for k < seg[1] && paren.Children[k].Kind == NTrivia {
						k++
					}
					if k < seg[1] && paren.Children[k].Text() == "{" {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
			// 已有 '&' 前缀（段首之前的有效 token）→ 跳过。
			if first > 0 {
				p := first - 1
				for p >= 0 && paren.Children[p].Kind == NTrivia {
					p--
				}
				if p >= 0 && paren.Children[p].Text() == "&" {
					continue
				}
			}
			pos := id.From
			amp := &Node{Kind: NPunct, Tok: tokOp("&", pos), From: pos, To: pos + 1, Gen: true}
			amp.Parent = paren
			paren.Children = append(paren.Children[:first], append([]*Node{amp}, paren.Children[first:]...)...)
			// 插入一个节点后，后续段的绝对下标整体 +1，重新分段。
			segs = fdParenSegs(paren.Children)
		}
		return true
	})
}

// paramSegType 从一个形参段的 children[from,to) 提取类型文本：
// 跳过参数名（首个标识符）与其后空白，剩余部分拼成类型（保留 '*' 等）。
func paramSegType(children []*Node, from, to int) string {
	var sigs []string
	for i := from; i < to; i++ {
		c := children[i]
		if c.Kind == NTrivia {
			continue
		}
		// 复合类型节点（NPtrType/NSliceType 等）用 flatText 展开其文本，
		// 保持与旧叶子序列（'*' punct + ident）一致的提取结果。
		if len(c.Children) > 0 {
			sigs = append(sigs, nodeFlatText(c))
		} else {
			sigs = append(sigs, c.Text())
		}
	}
	if len(sigs) == 0 {
		return ""
	}
	// `p *Props` → 去掉 p，剩 `*Props`；`n int` → `int`；`*Props`（无名参数）→ `*Props`。
	// 若第一段是标识符且后面还有 token，视为参数名（联合/指针类型里 '*' 会紧跟，标识符也可能是类型本身）。
	if len(sigs) > 1 && sigs[0] != "*" && isLowerStart(sigs[0]) {
		sigs = sigs[1:]
	}
	var b strings.Builder
	for _, s := range sigs {
		b.WriteString(s)
	}
	return b.String()
}

// reconcileDep 是一条运行时依赖（占位包名 → 导入路径），顺序与 compiler.ReconcileImports 一致。
type reconcileDep struct {
	placeholder string
	path        string
}

var reconcileDeps = []reconcileDep{
	{placeholder: "list", path: listImportPath},
	{placeholder: "scene", path: sceneImportPath},
	{placeholder: "Signal", path: signalImportPath},
	{placeholder: "strconv", path: "strconv"},
	{placeholder: "fmt", path: "fmt"},
}

// lowerReconcileImports 统一归一化 package 后的 import 区域，与 compiler.ReconcileImports 对齐。
//
// frontast 的各降级 pass 分散注入 import（signal fields / template / enum / collections / jsx / sig），
// 每次都在 package 后插一个空行 trivia，导致多条 import 之间出现多余空行；且后注入的排前面，
// 顺序与 compiler 固定的 deps 顺序相反。本 pass 在管线末尾：
//  1. 收集源码已有的 import（path → 别名）；
//  2. 对每个用到的运行时依赖：源码已导入则复用其别名（必要时把生成引用里的占位包名改名），
//     否则一次性注入规范 import；
//  3. 删除 package 区域所有 Gen 标记的 import / trivia，按 deps 顺序重建规范块。
// collectSourceIdents 收集源码里出现过的标识符名（Parse 后、降级前调用）。
// 对齐 compiler.importManager.ReserveIdents：源码标识符占用占位包名时，
// 生成的 runtime import 需分配无冲突别名（scene→scene2）。
func collectSourceIdents(root *Node) map[string]bool {
	out := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind == NTrivia {
			return true
		}
		tx := n.Text()
		if tx == "" || len(tx) > 64 || !isGoIdentFront(tx) {
			return true
		}
		// Signal.xxx：用户明确要用 Signal 包本身，不占用（对齐 compiler 例外）。
		if tx == "Signal" {
			if p := n.Parent; p != nil {
				for i, c := range p.Children {
					if c == n && i+1 < len(p.Children) {
						nx := p.Children[i+1]
						if nx.Kind == NPunct && nx.Text() == "." {
							return true
						}
					}
				}
			}
		}
		out[tx] = true
		return true
	})
	return out
}

func lowerReconcileImports(root *Node) {
	pkgIdx := -1
	for i, c := range root.Children {
		if c.Kind == NPackage {
			pkgIdx = i
			break
		}
	}
	if pkgIdx < 0 {
		return
	}

	// package 后的 import 区域：连续的 NTrivia / NImport 顶层节点，直到第一个声明。
	regionStart := pkgIdx + 1
	regionEnd := regionStart
	for regionEnd < len(root.Children) {
		k := root.Children[regionEnd].Kind
		if k == NTrivia || k == NImport {
			regionEnd++
			continue
		}
		break
	}

	// 源码已有 import：path → 别名（无显式别名用路径末段）。Gen 节点不算源码。
	srcAlias := map[string]string{}
	for i := regionStart; i < regionEnd; i++ {
		n := root.Children[i]
		if n.Kind != NImport || n.Gen {
			continue
		}
		alias, path := importAliasPath(n)
		if path == "" {
			continue
		}
		name := alias
		if name == "" {
			name = pkgNameFromImportPath(path)
		}
		srcAlias[path] = name
	}

	// 用到的运行时依赖：从区域内 Gen import 的 path 收集（去重）。
	used := map[string]bool{}
	for i := regionStart; i < regionEnd; i++ {
		n := root.Children[i]
		if n.Kind == NImport && n.Gen {
			_, path := importAliasPath(n)
			if path != "" {
				used[path] = true
			}
		}
	}
	if len(used) == 0 {
		return
	}

	// 源码占用的标识符名：用 Parse 后收集的 sourceIdents（不受 pass 生成节点干扰），
	// 加上源码已有 import 别名。运行时依赖若用同名占位别名会冲突，
	// compiler.ReconcileImports 经 NameManager.Alloc 分配无冲突名（scene2 等）。
	occupied := map[string]bool{}
	for name := range sourceIdents {
		occupied[name] = true
	}
	for _, name := range srcAlias {
		occupied[name] = true
	}

	// 对每个用到的依赖：源码已导入则复用别名并改名生成引用；否则准备注入规范 import。
	// 占位名被源码占用时分配 base2/base3…，同步改生成引用。
	var inject []reconcileDep
	renames := map[string]string{}
	for _, d := range reconcileDeps {
		if !used[d.path] {
			continue
		}
		if actual, ok := srcAlias[d.path]; ok {
			if actual != d.placeholder {
				renames[d.placeholder] = actual
			}
			continue // 源码已导入，不重复注入
		}
		if occupied[d.placeholder] {
			alias := d.placeholder
			for k := 2; ; k++ {
				candidate := d.placeholder + strconv.Itoa(k)
				if !occupied[candidate] {
					alias = candidate
					break
				}
			}
			occupied[alias] = true
			renames[d.placeholder] = alias
			inject = append(inject, reconcileDep{placeholder: alias, path: d.path})
			continue
		}
		inject = append(inject, d)
	}
	if len(renames) > 0 {
		renameGenPackageRefs(root, renames)
	}

	// 重建 import 区域：保留源码 trivia / 源码 import，移除所有 Gen 节点，
	// 在第一条源码换行 trivia 之后插入按 deps 顺序排列的规范 import（紧邻无空行）。
	kept := make([]*Node, 0, len(root.Children))
	for i, c := range root.Children {
		if i >= regionStart && i < regionEnd && c.Gen {
			continue
		}
		kept = append(kept, c)
	}
	root.Children = kept

	if len(inject) == 0 {
		return
	}
	insert := -1 // 第一个源码换行 trivia 之后
	for i := pkgIdx + 1; i < len(root.Children); i++ {
		if root.Children[i].Kind == NTrivia && root.Children[i].Tok.Kind == compiler.Newline && !root.Children[i].Gen {
			insert = i + 1
			break
		}
	}
	if insert < 0 {
		insert = pkgIdx + 1
	}
	seq := []*Node{
		{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1, Gen: true}, // package 后空行
	}
	for _, d := range inject {
		seq = append(seq, canonicalImportNode(d))
	}
	for _, c := range seq {
		c.Parent = root
		markGen(c)
	}
	root.Children = append(root.Children[:insert], append(seq, root.Children[insert:]...)...)
}

// canonicalImportNode 构造一条规范 import（import [alias ]"path"\n），与 compiler.injectImportSpecs 一致：
// 别名与路径默认包名相同时省略显式别名。
func canonicalImportNode(d reconcileDep) *Node {
	ch := []*Node{
		{Kind: NKeyword, Tok: tokIdent("import", 0), From: 0, To: 1},
		{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 0, To: 1},
	}
	if d.placeholder != pkgNameFromImportPath(d.path) {
		ch = append(ch,
			&Node{Kind: NIdent, Tok: tokIdent(d.placeholder, 0), Name: d.placeholder, From: 0, To: 1},
			&Node{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 0, To: 1},
		)
	}
	ch = append(ch,
		&Node{Kind: NLit, Tok: tokString(strconv.Quote(d.path), 0), From: 0, To: 1},
		&Node{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1},
	)
	n := &Node{Kind: NImport, Children: ch, Gen: true}
	for _, c := range ch {
		c.Parent = n
	}
	return n
}

// importAliasPath 提取一条 import 的显式别名与路径。
func importAliasPath(n *Node) (alias, path string) {
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" && alias == "" {
			alias = c.Name
		}
		if c.Kind == NLit {
			s := c.Text()
			if strings.HasPrefix(s, "\"") || strings.HasPrefix(s, "`") {
				path = strings.Trim(s, "\"`")
			}
		}
	}
	return
}

// pkgNameFromImportPath 取导入路径末段作为默认包名。
func pkgNameFromImportPath(path string) string {
	seg := path
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	return seg
}

// renameGenPackageRefs 把降级生成的包名引用（Gen 标识符 + 后跟 '.'）按 renames 改名，
// 与 compiler.ReconcileImports 的占位别名替换一致（只动生成 token，不动源码引用）。
func renameGenPackageRefs(root *Node, renames map[string]string) {
	walk(root, func(n *Node) bool {
		if n.Kind != NIdent || !n.Gen {
			return true
		}
		// 用 Text() 而非 Name：局部 leaf helper 构造的生成标识符 Tok.Text 有值但 Name 为空。
		actual := renames[n.Text()]
		if actual == "" {
			return true
		}
		// 后跟 '.'（作为包名使用）才改名，避免误伤同名生成标识符。
		if p := n.Parent; p != nil {
			for i, c := range p.Children {
				if c == n && i+1 < len(p.Children) {
					nx := p.Children[i+1]
					if nx.Kind == NPunct && nx.Text() == "." {
						n.Name = actual
						n.TextOverride = newText(actual)
					}
				}
			}
		}
		return true
	})
}

// jsxGenCtx 承载 JSX 代码生成需要的跨 pass 语义：
//   - sigNames/sigFields：getter 里的 sig 读补 `()`；
//   - declared：本文件声明名集合（lowerPub 之后的文本），用来判定组件/类型名
//     在本文件是否被降级为 p_（对齐 compiler emit 阶段的 caseMap，只含本文件声明）；
//   - contracts：同包兄弟文件契约快照（nil 表示无跨文件契约）。
type jsxGenCtx struct {
	sigNames  map[string]bool
	sigFields map[string]bool
	declared  map[string]bool
	contracts *compiler.ContractSnapshot
	elemTypes map[string]string // 变量名 → 切片元素类型（<For each={xs}> 类型推断）
	lctx      *lowerCtx         // 统一语义上下文（pub 降级 / struct 字段表）
}

// goDeclName 对齐 compiler emitWithCase 的 pubonly 大小写：本文件无 pub 大写声明
// 在 emit 时降为 p_ 前缀。这里 lowerPub 已改写声明文本，故查当前声明集合判定。
func (c *jsxGenCtx) goDeclName(name string) string {
	if name == "" {
		return name
	}
	if c.declared[name] {
		return name // 本文件已有同名（pub 提升或小写），保持
	}
	if p := "p_" + name; c.declared[p] {
		return p // 本文件该大写声明已降为 p_
	}
	return name // 跨文件符号：caseMap 不含，保持原样
}

// typedPropsType 返回组件名对应的强类型 props 类型名；未命中契约返回 ""。
func (c *jsxGenCtx) typedPropsType(compName string) string {
	if c.contracts == nil {
		return ""
	}
	// 组件名可能是限定名 ui.Card，取最后一段查表（对齐 compCallTokens）。
	short := compName
	if idx := strings.LastIndex(short, "."); idx >= 0 {
		short = short[idx+1:]
	}
	return c.contracts.Comps[short]
}

func lowerJSX(root *Node) {
	var jsxLeaves []*Node
	ctx := &jsxGenCtx{
		sigNames:  map[string]bool{},
		sigFields: map[string]bool{},
		declared:  map[string]bool{},
		contracts: activeContracts,
		elemTypes: collectSliceElemTypes(root),
		lctx:      activeLowerCtx,
	}
	walk(root, func(n *Node) bool {
		if n.Kind == NPunct && n.Tok.Kind == compiler.JSX {
			jsxLeaves = append(jsxLeaves, n)
		}
		if n.Kind == NVar && n.IsSig && n.Name != "" {
			ctx.sigNames[n.Name] = true
			// sig 集合变量（sig xs = []T{...}）供 <For each={xs}> 元素类型推断。
			if _, exists := ctx.elemTypes[n.Name]; !exists {
				walk(n, func(c *Node) bool {
					if c.Kind == NCompositeLit {
						if et := compositeElemType(c); et != "" {
							ctx.elemTypes[n.Name] = et
							return false
						}
					}
					if c.Kind == NSliceType {
						if et := sliceTypeElem(c); et != "" {
							ctx.elemTypes[n.Name] = et
						}
					}
					return true
				})
			}
		}
		if n.Kind == NField && n.IsSig && n.Name != "" {
			ctx.sigFields[n.Name] = true
		}
		if isDeclNode(n.Kind) {
			if d := declNameNode(n); d != nil {
				ctx.declared[d.Text()] = true
			}
		}
		return true
	})
	if len(jsxLeaves) == 0 {
		return
	}
	changed := false
	for _, leaf := range jsxLeaves {
		elem, ok := parseStaticJSX(leaf.Tok.Text)
		if !ok {
			continue // 非静态子集形态，保留原文（边界）
		}
		parent := leaf.Parent
		if parent == nil {
			continue
		}
		var code string
		if elem.name == "For" {
			// 根 <For>：compiler.genSceneExpr 直接返回 forTokens（无外层 scene.Render）。
			if expr, ok := forGetterExprFront(elem, ctx); ok {
				code = expr
			} else {
				code = genStaticSceneExpr(elem, ctx)
			}
		} else if elem.isComp {
			// 根 <Card/>：compiler.genSceneExpr 直接返回 compCallTokens（无 scene.Render
			// 包装），对齐 emptyprops——空/默认 props 组件在根位置直接发射调用。
			code = genCompCall(elem, ctx)
		} else {
			code = genStaticSceneExpr(elem, ctx)
		}
		repl := codeTokenLeaves(code, leaf.From)
		// 生成叶子打 Gen：让 lowerReconcileImports 的别名归一化能识别 scene 等
		// 生成引用（源码把占位包名占用时需改名，如 scene → scene2）。
		for _, r := range repl {
			r.Gen = true
		}
		// 就地替换：找到 leaf 在 parent.Children 的下标。
		idx := -1
		for i, c := range parent.Children {
			if c == leaf {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		next := make([]*Node, 0, len(parent.Children)-1+len(repl))
		next = append(next, parent.Children[:idx]...)
		for _, r := range repl {
			r.Parent = parent
			next = append(next, r)
		}
		next = append(next, parent.Children[idx+1:]...)
		parent.Children = next
		changed = true
	}
	if changed && !collectImportPaths(root)["scene"] && !hasSceneImport(root) {
		injectSceneImport(root)
	}
}

// parseStaticJSX 解析单个 JSX 根元素的文本，仅接受纯静态形态；遇到插值/事件/
// 组件/控制流等需 ctx 的形态返回 false（保留原文，记为边界）。
func parseStaticJSX(raw string) (*jsxElem, bool) {
	p := &jsxStaticParser{s: raw, ok: true}
	e := p.parseElem()
	if e == nil || p.pos != len(p.s) || !p.ok {
		return nil, false
	}
	return e, true
}

type jsxStaticParser struct {
	s   string
	pos int
	ok  bool
}

func (p *jsxStaticParser) parseElem() *jsxElem {
	if !p.eat('<') {
		return nil
	}
	name := p.readName()
	if name == "" {
		return nil
	}
	// 大写开头识别为复合组件（<Card/>），交给契约/Props 分流；小写为原生元素。
	isComp := isUpperStart(name)
	if !isComp && !isLowerElemName(name) {
		return nil
	}
	e := &jsxElem{name: name, isComp: isComp}
	p.ws()
	// 自闭合 / 普通闭合判定在循环里。
	for p.pos < len(p.s) {
		if p.peek('/') && p.pos+1 < len(p.s) && p.s[p.pos+1] == '>' {
			p.pos += 2
			return e // 自闭合：无子节点
		}
		if p.eat('>') {
			p.parseChildren(e)
			if !p.ok {
				return nil
			}
			// 校验闭合标签 </name>。
			if !p.eat('<') || !p.eat('/') || p.readName() != name || !p.eat('>') {
				return nil
			}
			return e
		}
		// 静态属性：name="value" 或 name（bool）。
		key := p.readName()
		if key == "" {
			return nil
		}
		isEvent := strings.HasPrefix(strings.ToLower(key), "on") && len(key) > 2
		p.ws()
		optional := false
		if p.peek('?') && p.pos+1 < len(p.s) && p.s[p.pos+1] == '=' {
			optional = true
			p.pos++ // 只跳过 '?'，保留 '=' 交给下面的 eat('=')
			p.ws()
		}
		if p.eat('=') {
			p.ws()
			if p.pos < len(p.s) && (p.s[p.pos] == '"' || p.s[p.pos] == '\'' || p.s[p.pos] == '`') {
				val, ok := p.readQuoted()
				if !ok {
					return nil
				}
				e.attrs = append(e.attrs, jsxElemAttr{key: key, val: val, kind: 0, optional: optional})
			} else if p.peek('{') {
				expr, ok := p.readBracedExpr()
				if !ok {
					return nil
				}
				e.attrs = append(e.attrs, jsxElemAttr{key: key, val: expr, kind: 2, optional: optional, event: isEvent})
			} else {
				return nil // 裸标识符表达式属性 归边界
			}
		} else {
			e.attrs = append(e.attrs, jsxElemAttr{key: key, kind: 1, optional: optional})
		}
		p.ws()
	}
	return nil
}

func (p *jsxStaticParser) parseChildren(e *jsxElem) {
	for p.pos < len(p.s) {
		if p.pos+1 < len(p.s) && p.s[p.pos] == '<' && p.s[p.pos+1] == '/' {
			return // 闭合标签，交回 parseElem
		}
		if p.s[p.pos] == '<' {
			child := p.parseElem()
			if child == nil {
				p.ok = false
				return
			}
			e.children = append(e.children, jsxElemChild{elem: child, kind: 1})
			continue
		}
		if p.s[p.pos] == '{' {
			expr, ok := p.readBracedExpr()
			if !ok {
				p.ok = false
				return
			}
			e.children = append(e.children, jsxElemChild{text: expr, kind: 2})
			continue
		}
		// 文本节点：读到下一个 '<' 或 '{'。
		start := p.pos
		for p.pos < len(p.s) && p.s[p.pos] != '<' && p.s[p.pos] != '{' {
			p.pos++
		}
		e.children = append(e.children, jsxElemChild{text: p.s[start:p.pos], kind: 0})
	}
}

func (p *jsxStaticParser) ws() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t' || p.s[p.pos] == '\n' || p.s[p.pos] == '\r') {
		p.pos++
	}
}
func (p *jsxStaticParser) peek(c byte) bool { return p.pos < len(p.s) && p.s[p.pos] == c }
func (p *jsxStaticParser) eat(c byte) bool {
	if p.peek(c) {
		p.pos++
		return true
	}
	return false
}
func (p *jsxStaticParser) readName() string {
	start := p.pos
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '-' || c == ':' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			p.pos++
		} else {
			break
		}
	}
	return p.s[start:p.pos]
}
func (p *jsxStaticParser) readQuoted() (string, bool) {
	q := p.s[p.pos]
	p.pos++
	start := p.pos
	for p.pos < len(p.s) && p.s[p.pos] != q {
		if p.s[p.pos] == '\\' && p.pos+1 < len(p.s) {
			p.pos++
		}
		p.pos++
	}
	if p.pos >= len(p.s) {
		return "", false
	}
	val := p.s[start:p.pos]
	p.pos++ // 闭合引号
	return val, true
}

// readBracedExpr 读 {expr}，按括号深度找匹配的 '}'，跳过字符串/字符/模板字面量内的
// 括号；返回 TrimSpace 后的 expr 原文。p.pos 指向 '{' 入口。
func (p *jsxStaticParser) readBracedExpr() (string, bool) {
	if !p.eat('{') {
		return "", false
	}
	depth := 1
	start := p.pos
	for p.pos < len(p.s) && depth > 0 {
		c := p.s[p.pos]
		if c == '"' || c == '\'' || c == '`' {
			q := c
			p.pos++
			for p.pos < len(p.s) {
				if p.s[p.pos] == '\\' && p.pos+1 < len(p.s) {
					p.pos += 2
					continue
				}
				if p.s[p.pos] == q {
					p.pos++
					break
				}
				p.pos++
			}
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				break
			}
		}
		p.pos++
	}
	if depth != 0 {
		return "", false
	}
	expr := strings.TrimSpace(p.s[start:p.pos])
	p.pos++ // '}'
	if expr == "" {
		return "", false
	}
	return expr, true
}

func isLowerElemName(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	return c >= 'a' && c <= 'z'
}

// genStaticSceneExpr 生成 scene.Render(scene.Template{...}) 字符串，字节对齐
// compiler.genSceneExpr + sceneOpTokens（含插值 getter：OpDynChild + func() any getter）。
// sigNames/sigFields 用于 getter 里的 sig 读补 `()`（对齐 rewriteJSXInterpSignals）。
func genStaticSceneExpr(e *jsxElem, ctx *jsxGenCtx) string {
	var ops []string
	var getters []string
	slot := 0
	genStaticWalk(e, &ops, &getters, &slot, ctx)
	var b strings.Builder
	b.WriteString("scene.Render(scene.Template{Ops:[]scene.Op{")
	for _, op := range ops {
		b.WriteString(op)
		b.WriteString(",")
	}
	b.WriteString("},N:")
	b.WriteString(strconv.Itoa(len(getters)))
	b.WriteString(",}")
	for _, g := range getters {
		b.WriteString(", ")
		b.WriteString(g)
	}
	b.WriteString(")")
	return b.String()
}

func genStaticWalk(e *jsxElem, ops *[]string, getters *[]string, slot *int, ctx *jsxGenCtx) {
	if e.isComp {
		genCompOp(e, ops, getters, slot, ctx)
		return
	}
	*ops = append(*ops, "scene.Op{Code:scene.OpElem,Arg:"+strconv.Quote(e.name)+",}")
	for _, a := range e.attrs {
		key := styleKeyCamelToKebabFront(a.key)
		if a.event {
			key = a.key // 事件名不做 camelToKebab（onClick 保持原样）
		}
		switch a.kind {
		case 2: // 表达式属性：OpDynAttr/OpOptAttr/OpEvent/OpRef {Key,Slot} + getter
			// ref={fn} → OpRef（命令式句柄回调），对齐 compiler.walkScene 的 ref 分支。
			if a.key == "ref" {
				s := *slot
				*slot++
				*ops = append(*ops, "scene.Op{Code:scene.OpRef,Slot:"+strconv.Itoa(s)+",}")
				val := rewriteJSXGetterSignals(a.val, ctx.sigNames, ctx.sigFields)
				*getters = append(*getters, "func() any{ return "+val+" }")
				break
			}
			// style={{...}} 对象字面量 → OpDynAttr{style} + scene.Style{...} getter，
			// 对齐 compiler.styleObjToTokens（强类型字段，数字转字符串、伪状态取址）。
			if a.key == "style" && isObjectLitTextFront(a.val) {
				expr, ok := styleObjToExprFront(a.val, ctx)
				if !ok {
					// 未知属性（如 backgroundColor，compiler 字段表无此项）：compiler 报诊断后
					// 走通用 attrExpr，插值里的对象字面量被 transformObjectLitExpr 转成匿名
					// struct 字面量。这里复刻该兜底，保证字节对拍。
					expr, ok = objectLitToAnonStructFront(a.val, ctx)
				}
				if ok {
					s := *slot
					*slot++
					*ops = append(*ops, "scene.Op{Code:scene.OpDynAttr,Key:\"style\",Slot:"+strconv.Itoa(s)+",}")
					*getters = append(*getters, "func() any{ return "+expr+" }")
					break
				}
			}
			s := *slot
			*slot++
			code := "OpDynAttr"
			if a.event {
				code = "OpEvent"
			} else if a.optional {
				code = "OpOptAttr"
			}
			*ops = append(*ops, "scene.Op{Code:scene."+code+",Key:"+strconv.Quote(key)+",Slot:"+strconv.Itoa(s)+",}")
			val := a.val
			if a.event {
				val = normalizeEventHandlerExprFront(val)
			}
			val = rewriteJSXGetterSignals(val, ctx.sigNames, ctx.sigFields)
			*getters = append(*getters, "func() any{ return "+val+" }")
		default: // static string / bool：OpAttr{Arg,Key}
			arg := strconv.Quote("true")
			if a.kind == 0 {
				arg = normalizeStringLitFront(a.val)
			}
			*ops = append(*ops, "scene.Op{Code:scene.OpAttr,Arg:"+arg+",Key:"+strconv.Quote(key)+",}")
		}
	}
	for _, c := range e.children {
		switch c.kind {
		case 1: // 嵌套元素
			if c.elem.name == "For" {
				genForOp(c.elem, ops, getters, slot, ctx)
			} else {
				genStaticWalk(c.elem, ops, getters, slot, ctx)
			}
		case 2: // 插值：OpDynChild{Slot:N} + getter 闭包
			s := *slot
			*slot++
			*ops = append(*ops, "scene.Op{Code:scene.OpDynChild,Slot:"+strconv.Itoa(s)+",}")
			val := rewriteJSXGetterSignals(c.text, ctx.sigNames, ctx.sigFields)
			// 条件块插值（{if ...}）里的 JSX 子节点递归降级，对齐 compiler.lexExprScene。
			if lowered, ok := lowerJSXInExpr(val, ctx); ok {
				val = lowered
			}
			*getters = append(*getters, "func() any{ return "+val+" }")
		default: // 文本
			txt := normalizeTextFront(c.text)
			if txt != "" {
				*ops = append(*ops, "scene.Op{Code:scene.OpChildText,Arg:"+strconv.Quote(txt)+",}")
			}
		}
	}
	*ops = append(*ops, "scene.Op{Code:scene.OpClose,}")
}

// genCompOp 为复合组件子节点生成 OpComp 插槽 + 一次组件调用 getter。
// 对齐 compiler.walkSceneChildren：OpComp{Arg:原始组件名,Slot:N}，getter 是
// compCallTokens 的产物。命中强类型契约 → Card(CardProps{...})；否则 scene.Props。
func genCompOp(e *jsxElem, ops *[]string, getters *[]string, slot *int, ctx *jsxGenCtx) {
	s := *slot
	*slot++
	*ops = append(*ops, "scene.Op{Code:scene.OpComp,Arg:"+strconv.Quote(e.name)+",Slot:"+strconv.Itoa(s)+",}")
	call := genCompCall(e, ctx)
	*getters = append(*getters, "func() any{ return "+call+" }")
}

// genForOp 为 `<For each={...} key={...}>{renderLambda}</For>` 生成 OpFor 插槽
// + ForGetterOf 工厂表达式（对齐 compiler.forTokens）。受控子集：
//   - each：表达式（标识符 / 调用），元素类型取 render 参数显式注解 > each 根
//     标识符的切片元素类型（ctx.elemTypes）> any；
//   - key：key body 为 item 本身 / 标识符 / 字面量（comparable）时用 Typed 工厂；
//   - render lambda：`(v) => <JSX>`，body JSX 递归降级，item 读 {v} → v()（sig 依赖）。
//
// 逃逸（item 进组件 props）、map/string each、嵌套 For item 字段等归边界。
func genForOp(e *jsxElem, ops *[]string, getters *[]string, slot *int, ctx *jsxGenCtx) {
	expr, ok := forGetterExprFront(e, ctx)
	if !ok {
		// 无法识别的 For：退化为普通组件调用，保留产出（边界不产坏码）。
		genCompOp(e, ops, getters, slot, ctx)
		return
	}
	s := *slot
	*slot++
	*ops = append(*ops, "scene.Op{Code:scene.OpFor,Slot:"+strconv.Itoa(s)+",}")
	*getters = append(*getters, expr)
}

// forLambdaFront 是 parseForLambda 的受控等价：从 `(v) => body` / `(v int) => body`
// 拆出参数名、显式类型与 body。
type forLambdaFront struct {
	name, typ, body string
	ok              bool
}

func parseForLambdaFront(src string) forLambdaFront {
	arrow := strings.Index(src, "=>")
	if arrow < 0 {
		return forLambdaFront{}
	}
	params := strings.TrimSpace(src[:arrow])
	body := strings.TrimSpace(src[arrow+2:])
	params = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(params, "("), ")"))
	fields := strings.Fields(params)
	f := forLambdaFront{body: body, ok: true}
	if len(fields) >= 1 {
		f.name = fields[0]
	}
	if len(fields) >= 2 {
		f.typ = strings.Join(fields[1:], " ")
	}
	return f
}

// forGetterExprFront 生成 ForGetterOf 工厂表达式（不含 func() any 包装）。
func forGetterExprFront(e *jsxElem, ctx *jsxGenCtx) (string, bool) {
	var eachExpr, keyLambda, renderLambda string
	for _, a := range e.attrs {
		if a.kind != 2 {
			continue
		}
		switch a.key {
		case "each":
			eachExpr = strings.TrimSpace(a.val)
		case "key":
			keyLambda = strings.TrimSpace(a.val)
		}
	}
	if eachExpr == "" {
		return "", false
	}
	for _, c := range e.children {
		if c.kind == 2 {
			renderLambda = strings.TrimSpace(c.text)
			break
		}
	}
	r := parseForLambdaFront(renderLambda)
	if !r.ok {
		return "", false
	}
	paramName := r.name
	if paramName == "" {
		paramName = "it"
	}
	// 元素类型：显式注解 > each 根标识符的切片元素类型 > any。
	// pub 降级：降级后的元素类型名（大写私有 → p_），与 compiler caseMap 对齐。
	elemType := r.typ
	if elemType == "" {
		elemType = ctx.elemTypes[rootIdentFront(eachExpr)]
	}
	if elemType == "" {
		elemType = "any"
	}
	elemType = ctx.goDeclName(elemType)
	// 元素类型还原到原始（未降级）名，供 struct 字段表按声明名查表。
	rawElemType := elemType
	if strings.HasPrefix(elemType, "p_") {
		rawElemType = strings.TrimPrefix(elemType, "p_")
	}
	// render body 先解析：逃逸检测需遍历组件 props。
	bodyElem, ok := parseStaticJSX(r.body)
	if !ok {
		return "", false
	}
	// 逃逸检测：item 进入组件的「非 sig 字段」props → 组件挂载时只求值一次，
	// item sig 无法驱动，回退 ForGetterOf 值快照（整项重建）。sig 字段本身是
	// getter、值实时保鲜，不算逃逸（对齐 compiler.itemEscapesIntoComponentProps）。
	escaped := itemEscapesFront(bodyElem, paramName, ctx)
	factory := "scene.ForGetterOfSignal"
	factoryTypes := "[" + elemType + "]"
	keyExpr := "nil"
	if keyLambda != "" {
		k := parseForLambdaFront(keyLambda)
		keyBody := strings.TrimSpace(k.body)
		kType := k.typ
		if kType == "" {
			kType = elemType
		} else {
			kType = ctx.goDeclName(kType)
		}
		// 逃逸回退：factory 只带元素类型参数，key 固定 func(T) any（值参数）。
		if escaped {
			keyExpr = "func(" + k.name + " " + elemType + ") any { return " + keyBody + " }"
		} else {
			// typed key：key body 是 kName.f... 字段链，沿 struct 字段表推断结果类型，
			// 且元素类型与 key 类型都满足 comparable（对齐 compiler.inferForKeyType）。
			inferred := inferKeyTypeFront(ctx.lctx, keyBody, k.name, rawElemType)
			if inferred != "" {
				inferred = ctx.goDeclName(inferred)
			}
			if inferred != "" && isComparableTypeFront(ctx.lctx, inferred) && isComparableTypeFront(ctx.lctx, elemType) {
				factory = "scene.ForGetterOfSignalTyped"
				factoryTypes = "[" + elemType + "," + inferred + "]"
				// 参数类型是元素类型（key lambda 的形参即 item），返回类型才是字段链推断结果。
				keyExpr = "func(" + k.name + " " + elemType + ") " + inferred + " { return " + keyBody + " }"
			} else if comparableKeyFront(keyBody, k.name, paramName) && isComparableTypeFront(ctx.lctx, kType) && isComparableTypeFront(ctx.lctx, elemType) {
				// 简单 key（item 本身 / 字面量）：沿用显式/元素类型作为 K。
				factory = "scene.ForGetterOfSignalTyped"
				factoryTypes = "[" + elemType + "," + kType + "]"
				keyExpr = "func(" + k.name + " " + kType + ") " + kType + " { return " + keyBody + " }"
			} else {
				keyExpr = "func(" + paramName + " " + elemType + ") any { return " + keyBody + " }"
			}
		}
	}
	if escaped {
		factory = "scene.ForGetterOf"
		factoryTypes = "[" + elemType + "]"
	}
	// render body：非逃逸时临时把 item 参数加入 sigNames，使插值 {v} → v()（item sig 依赖）；
	// 逃逸时保持值快照——item 参数不 sig 化，`u.name` 保持原样。
	prevSigs := ctx.sigNames
	tmpSigs := make(map[string]bool, len(prevSigs)+1)
	for k, v := range prevSigs {
		tmpSigs[k] = v
	}
	if !escaped {
		tmpSigs[paramName] = true
	}
	ctx.sigNames = tmpSigs
	render := genStaticSceneExpr(bodyElem, ctx)
	ctx.sigNames = prevSigs
	// each getter 里的 sig 变量读补 `()`（对齐 compiler 的 sig 集合变量语义）。
	eachGetterExpr := rewriteJSXGetterSignals(eachExpr, ctx.sigNames, ctx.sigFields)
	// 逃逸回退：render 参数是值 `func(u T)`；否则是 getter `func(u func() T)`。
	paramDecl := paramName + " func() " + elemType
	if escaped {
		paramDecl = paramName + " " + elemType
	}
	return factory + factoryTypes + "(" +
		"func() []" + elemType + " { return " + eachGetterExpr + " }," +
		keyExpr + "," +
		"func(" + paramDecl + ") *scene.Instance { return " + render + " })", true
}

// itemEscapesFront 检测 <For> render body 里 item 参数是否进入组件的「非 sig 字段」
// props（对齐 compiler.nodeHasItemInCompProps）。组件 props 是挂载时求值一次的值
// 快照，item sig 无法驱动 → 需回退 ForGetterOf；sig 字段本身是 getter、保鲜，不算逃逸。
func itemEscapesFront(e *jsxElem, param string, ctx *jsxGenCtx) bool {
	if e == nil || param == "" {
		return false
	}
	if e.isComp {
		// props 类型名（取限定名最后一段，对齐 compiler compCallTokens 取名）。
		propsType := ctx.typedPropsType(e.name)
		for _, a := range e.attrs {
			if a.kind != 2 || !exprMentionsIdentFront(a.val, param) {
				continue
			}
			// sig 字段保鲜，不逃逸。
			if propsType != "" && ctx.lctx != nil && ctx.lctx.sigFieldByType[propsType][a.key] {
				continue
			}
			// 也按原始名（去 p_）查一次，兼容未降名的 props 类型。
			rawProps := strings.TrimPrefix(propsType, "p_")
			if rawProps != "" && ctx.lctx != nil && ctx.lctx.sigFieldByType[rawProps][a.key] {
				continue
			}
			return true
		}
	}
	for _, c := range e.children {
		if c.kind == 1 && itemEscapesFront(c.elem, param, ctx) {
			return true
		}
	}
	return false
}

// exprHasItemGetterCall 判断 sig 字段 props 的值表达式是否含「item/变量 sig 读参与的
// 复合表达式」（含某个 sigName，且表达式不止该单个标识符）。纯单个 sig 读走透传，
// 复合读（u.name / n+1 / f(n)）走 Computed（对齐 compiler buildSignalFieldValue 派生档）。
func exprHasItemGetterCall(expr string, sigNames map[string]bool) bool {
	toks := compiler.New(expr).AllTokens()
	var sig []compiler.Token
	for _, t := range toks {
		if t.Kind == compiler.EOF || t.Kind == compiler.Space || t.Kind == compiler.Newline || t.Kind == compiler.Comment {
			continue
		}
		sig = append(sig, t)
	}
	for _, t := range sig {
		if t.Kind == compiler.Ident && sigNames[t.Text] {
			return len(sig) > 1 // 纯单个 sig 标识符 → 透传，不走 Computed
		}
	}
	return false
}

// exprMentionsIdentFront 判断表达式文本里是否出现标识符 name（词法判定，按 Ident token）。
func exprMentionsIdentFront(expr, name string) bool {
	for _, t := range compiler.New(expr).AllTokens() {
		if t.Kind == compiler.Ident && t.Text == name {
			return true
		}
	}
	return false
}

// rootIdentFront 返回表达式根标识符（标识符本身 / 调用 / selector 的根）。
func rootIdentFront(expr string) string {
	s := strings.TrimSpace(expr)
	if s == "" {
		return ""
	}
	i := 0
	for i < len(s) && (s[i] == '_' || (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') || (i > 0 && s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	return s[:i]
}

// comparableKeyFront 判断 key body 是否是可 comparable 的受控形态（item 本身 /
// 标识符 / 数字 / 字符串 / bool）。
func comparableKeyFront(body, keyParam, itemParam string) bool {
	if body == "" {
		return false
	}
	if body == keyParam || body == itemParam {
		return true
	}
	if isNumericLiteralFront(body) || body == "true" || body == "false" {
		return true
	}
	if len(body) >= 2 && (body[0] == '"' || body[0] == '`') {
		return true
	}
	return false
}

// isComparableTypeFront 受控 comparable 类型判定（对齐 compiler.isComparableType 的
// 保守子集）：基础类型 / 指针 / chan / 数组；具名 struct 查 lowerCtx 字段表递归；
// interface(any/error)、map、slice、func、查不到声明的具名类型一律 false。
func isComparableTypeFront(c *lowerCtx, t string) bool {
	return isComparableTypeFrontDepth(c, strings.TrimSpace(t), 0)
}

func isComparableTypeFrontDepth(c *lowerCtx, t string, depth int) bool {
	if depth > 8 || t == "" {
		return false
	}
	switch t {
	case "bool", "string", "byte", "rune",
		"int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"float32", "float64", "complex64", "complex128":
		return true
	}
	if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "chan ") ||
		strings.HasPrefix(t, "<-chan ") || strings.HasPrefix(t, "chan<- ") {
		return true
	}
	if strings.HasPrefix(t, "[") {
		close := strings.Index(t, "]")
		if close <= 0 {
			return false // slice []T 不可比较
		}
		return isComparableTypeFrontDepth(c, t[close+1:], depth+1)
	}
	if strings.HasPrefix(t, "map[") || strings.HasPrefix(t, "func(") ||
		strings.HasPrefix(t, "interface{") || strings.HasPrefix(t, "struct{") ||
		strings.HasPrefix(t, "struct {") || t == "any" || t == "error" {
		return false
	}
	// 具名类型：查 struct 字段表递归底层（降名/原名都试）。
	if c != nil {
		name := strings.TrimPrefix(t, "p_")
		if fields, ok := c.structFields[t]; ok {
			return structFieldsComparableFront(c, fields, depth+1)
		}
		if fields, ok := c.structFields[name]; ok {
			return structFieldsComparableFront(c, fields, depth+1)
		}
	}
	return false
}

func structFieldsComparableFront(c *lowerCtx, fields map[string]string, depth int) bool {
	for _, ft := range fields {
		if !isComparableTypeFrontDepth(c, strings.TrimPrefix(strings.TrimSpace(ft), "*"), depth+1) {
			return false
		}
	}
	return len(fields) > 0
}

// inferKeyTypeFront 沿 key body 的 `kName.f1.f2...` 字段链，用 lowerCtx 的 struct
// 字段表推断最终类型（对齐 compiler.inferForKeyType）。baseType 为原始（未降级）
// 元素类型名；任一环查不到字段即返回空（回退旧路径）。
func inferKeyTypeFront(c *lowerCtx, body, kName, baseType string) string {
	if c == nil {
		return ""
	}
	toks := compiler.New(body).AllTokens()
	var sig []compiler.Token
	for _, tk := range toks {
		if tk.Kind == compiler.EOF || tk.Kind == compiler.Space || tk.Kind == compiler.Newline || tk.Kind == compiler.Comment {
			continue
		}
		sig = append(sig, tk)
	}
	if len(sig) == 0 || sig[0].Text != kName {
		return ""
	}
	base := strings.TrimSpace(baseType)
	for p := 1; p < len(sig); p++ {
		if sig[p].Text != "." {
			return ""
		}
		p++
		if p >= len(sig) || sig[p].Kind != compiler.Ident {
			return ""
		}
		fields, ok := c.structFields[base]
		if !ok {
			return ""
		}
		ft, ok := fields[sig[p].Text]
		if !ok || ft == "" {
			return ""
		}
		base = strings.TrimSpace(strings.TrimPrefix(ft, "*"))
	}
	return base
}

// genCompCall 生成一次组件调用表达式（不含 func() any 包装）。
func genCompCall(e *jsxElem, ctx *jsxGenCtx) string {
	compName := ctx.goDeclName(e.name)
	propsType := ctx.typedPropsType(e.name)
	if propsType != "" {
		return genTypedCompCall(compName, propsType, e, ctx)
	}
	return genPropsCompCall(compName, e, ctx)
}

// genTypedCompCall 强类型组件调用：Card(CardProps{title:"Gox",n:42,})。
func genTypedCompCall(compName, propsType string, e *jsxElem, ctx *jsxGenCtx) string {
	goType := ctx.goDeclName(propsType)
	var b strings.Builder
	b.WriteString(compName)
	b.WriteString("(")
	b.WriteString(goType)
	b.WriteString("{")
	written := map[string]bool{}
	for _, a := range e.attrs {
		key := matchContractField(a.key, propsType, ctx)
		written[key] = true
		b.WriteString(key)
		b.WriteString(":")
		b.WriteString(genTypedAttrValue(a, propsType, ctx))
		b.WriteString(",")
	}
	if len(e.children) > 0 {
		key := matchContractField("children", propsType, ctx)
		written[key] = true
		b.WriteString(key)
		b.WriteString(":")
		// 强类型组件的 children 是直接的 scene.Render 表达式，不包 func() any getter
		// （对齐 compiler.compCallTyped：genSceneExpr(wrap) 原式传入）。
		wrap := &jsxElem{name: "#frag", children: e.children}
		b.WriteString(genStaticSceneExpr(wrap, ctx))
		b.WriteString(",")
	}
	// 补全缺失且有默认值的字段（按 struct 声明顺序），对齐第二次 objectlit 的
	// applyDefaults；sig 字段默认值包 Signal.New。
	if ctx.contracts != nil {
		if info := ctx.contracts.Structs[propsType]; info != nil {
			for _, f := range info.Order {
				if written[f] {
					continue
				}
				def, ok := ctx.contracts.Defaults[propsType][f]
				if !ok {
					continue // 无默认值的缺失字段：compiler 会报错，对拍只比成功用例
				}
				b.WriteString(f)
				b.WriteString(":")
				if def.IsSig {
					b.WriteString("Signal.New(" + def.Expr + ")")
				} else {
					b.WriteString(def.Expr)
				}
				b.WriteString(",")
			}
		}
	}
	b.WriteString("}")
	b.WriteString(")")
	return b.String()
}

// genPropsCompCall 老式组件调用：Card(scene.Props{"title": func() any{...},...})。
func genPropsCompCall(compName string, e *jsxElem, ctx *jsxGenCtx) string {
	var b strings.Builder
	b.WriteString(compName)
	b.WriteString("(scene.Props{")
	for _, a := range e.attrs {
		key := a.key
		if a.event {
			key = a.key
		} else {
			key = styleKeyCamelToKebabFront(a.key)
		}
		b.WriteString(strconv.Quote(key))
		b.WriteString(":")
		switch a.kind {
		case 1: // bool 属性：直接 true（对齐 compiler.compCallProps）
			b.WriteString("true")
		case 0: // 字符串：直接字面量
			b.WriteString(normalizeStringLitFront(a.val))
		default: // 表达式：包 getter
			val := a.val
			if a.event {
				val = normalizeEventHandlerExprFront(val)
			}
			val = rewriteJSXGetterSignals(val, ctx.sigNames, ctx.sigFields)
			b.WriteString("func() any{ return " + val + " }")
		}
		b.WriteString(",")
	}
	if len(e.children) > 0 {
		b.WriteString(strconv.Quote("children"))
		b.WriteString(":")
		b.WriteString(genChildrenGetter(e.children, ctx))
		b.WriteString(",")
	}
	b.WriteString("}")
	b.WriteString(")")
	return b.String()
}

// genTypedAttrValue 生成强类型组件属性值（非 getter，快照表达式）。
func genTypedAttrValue(a jsxElemAttr, propsType string, ctx *jsxGenCtx) string {
	// sig 字段：字面量包 Signal.New，表达式走 Computed/透传（简化：字面量 New，其余原样读）。
	if ctx.contracts != nil {
		if _, ok := ctx.contracts.SigFields[propsType][a.key]; ok {
			switch a.kind {
			case 0:
				return "Signal.New(" + normalizeStringLitFront(a.val) + ")"
			case 1:
				return "Signal.New(true)"
			default:
				if isPlainLiteralExprFront(a.val) {
					val := rewriteJSXGetterSignals(a.val, ctx.sigNames, ctx.sigFields)
					return "Signal.New(" + val + ")"
				}
				// 含 item sig 读（u().field 等）的表达式 → Computed（对齐 compiler
				// signalFieldPropTokens 的 forItemParam 特判）：item getter 不在
				// Bindings 里，统一分档认不出，强制走 Computed 登记依赖、保鲜。
				if exprHasItemGetterCall(a.val, ctx.sigNames) {
					body := rewriteJSXGetterSignalsComputed(a.val, ctx.sigNames, ctx.sigFields)
					ftype := ctx.contracts.SigFields[propsType][a.key]
					if ftype == "" {
						ftype = "any"
					}
					return "Signal.Computed(func() " + ftype + " { return " + body + " })"
				}
				return rewriteJSXGetterSignals(a.val, ctx.sigNames, ctx.sigFields)
			}
		}
	}
	switch a.kind {
	case 1:
		return "true"
	case 0:
		return normalizeStringLitFront(a.val)
	default:
		val := a.val
		if a.event {
			val = normalizeEventHandlerExprFront(val)
		}
		return rewriteJSXGetterSignals(val, ctx.sigNames, ctx.sigFields)
	}
}

// isPlainLiteralExprFront 判断表达式原文是否为纯字面量（数字/字符串/bool/nil）。
func isPlainLiteralExprFront(expr string) bool {
	e := strings.TrimSpace(expr)
	if e == "" {
		return false
	}
	toks := compiler.New(e).AllTokens()
	var sig []compiler.Token
	for _, t := range toks {
		if t.Kind != compiler.Space && t.Kind != compiler.Newline && t.Kind != compiler.EOF {
			sig = append(sig, t)
		}
	}
	if len(sig) != 1 {
		return false
	}
	k := sig[0].Kind
	return k == compiler.Number || k == compiler.String || k == compiler.Rune ||
		sig[0].Text == "true" || sig[0].Text == "false" || sig[0].Text == "nil"
}

// genChildrenGetter 把组件子节点编成 func() any{ return scene.Render(...) }。
func genChildrenGetter(children []jsxElemChild, ctx *jsxGenCtx) string {
	wrap := &jsxElem{name: "#frag", children: children}
	inner := genStaticSceneExpr(wrap, ctx)
	return "func() any{ return " + inner + " }"
}

// matchContractField 把 JSX 属性名映射到契约 struct 的 Go 侧字段名（pub 提升后）。
// 对齐 compiler.matchStructFieldName：精确匹配优先，否则忽略 -_ 与大小写后匹配。
func matchContractField(name, propsType string, ctx *jsxGenCtx) string {
	if ctx.contracts == nil {
		return name
	}
	info := ctx.contracts.Structs[propsType]
	if info == nil || len(info.Fields) == 0 {
		return name
	}
	if _, ok := info.Fields[name]; ok {
		return name
	}
	norm := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r == '-' || r == '_' {
				continue
			}
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	target := norm(name)
	best := ""
	for f := range info.Fields {
		if norm(f) == target && (best == "" || f < best) {
			best = f
		}
	}
	if best != "" {
		return best
	}
	return name
}

// --- style 对象字面量 → scene.Style 结构体字面量（对齐 compiler.styleobj.go）---

// stylePropFieldsFront 是普通样式属性 kebab key → scene.Style 字段名，
// 与 compiler.stylePropFields 一一对应（唯一真相表，字节对拍需一致）。
var stylePropFieldsFront = map[string]string{
	"color": "Color", "bg": "Bg", "background": "Background",
	"background-image": "BackgroundImage", "background-size": "BackgroundSize",
	"background-position": "BackgroundPosition", "background-repeat": "BackgroundRepeat",
	"width": "Width", "height": "Height", "font-size": "FontSize",
	"font-family": "FontFamily", "weight": "Weight", "font-weight": "Weight",
	"padding": "Padding", "padding-left": "PaddingLeft", "padding-right": "PaddingRight",
	"padding-top": "PaddingTop", "padding-bottom": "PaddingBottom",
	"padding-horizontal": "PaddingHorizontal", "padding-vertical": "PaddingVertical",
	"border-radius": "BorderRadius", "border": "Border", "border-width": "BorderWidth",
	"border-color": "BorderColor", "opacity": "Opacity",
	"border-top-left-radius": "BorderTopLeftRadius", "border-top-right-radius": "BorderTopRightRadius",
	"border-bottom-left-radius": "BorderBottomLeftRadius", "border-bottom-right-radius": "BorderBottomRightRadius",
	"border-top-width": "BorderTopWidth", "border-right-width": "BorderRightWidth",
	"border-bottom-width": "BorderBottomWidth", "border-left-width": "BorderLeftWidth",
	"border-top-color": "BorderTopColor", "border-right-color": "BorderRightColor",
	"border-bottom-color": "BorderBottomColor", "border-left-color": "BorderLeftColor",
	"flex-direction": "FlexDirection", "flex-wrap": "FlexWrap",
	"justify-content": "JustifyContent", "align-items": "AlignItems", "align-content": "AlignContent",
	"flex": "Flex", "flex-basis": "FlexBasis", "gap": "Gap", "row-gap": "RowGap", "column-gap": "ColumnGap",
	"position": "Position", "top": "Top", "right": "Right", "bottom": "Bottom", "left": "Left",
	"overflow": "Overflow", "scroll-top": "ScrollTop", "scroll-left": "ScrollLeft",
	"transform": "Transform", "transition": "Transition", "box-shadow": "BoxShadow",
	"white-space": "WhiteSpace", "text-decoration": "TextDecoration",
	"text-decoration-line": "TextDecorationLine", "flex-grow": "FlexGrow", "flex-shrink": "FlexShrink",
	"min-width": "MinWidth", "max-width": "MaxWidth", "min-height": "MinHeight", "max-height": "MaxHeight",
	"margin": "Margin", "margin-top": "MarginTop", "margin-bottom": "MarginBottom",
	"margin-left": "MarginLeft", "margin-right": "MarginRight",
	"margin-horizontal": "MarginHorizontal", "margin-vertical": "MarginVertical",
	"text-align": "TextAlign", "line-height": "LineHeight", "letter-spacing": "LetterSpacing",
	"z-index": "ZIndex", "cursor": "Cursor", "animation": "Animation", "pointer-events": "PointerEvents",
}

// stylePseudoFieldsFront 伪状态/伪元素单词 key → scene.Style 字段名。
var stylePseudoFieldsFront = map[string]string{
	"hover": "Hover", "active": "Active", "focus": "Focus", "disabled": "Disabled", "selection": "Selection",
}

// isObjectLitTextFront 判断表达式原文是否是对象字面量 `{...}`。
func isObjectLitTextFront(s string) bool {
	t := strings.TrimSpace(s)
	return len(t) >= 2 && t[0] == '{' && t[len(t)-1] == '}'
}

// styleKeyToFieldFront 把源码 style key 解析成 (字段名, 是否伪状态)。
func styleKeyToFieldFront(raw string) (string, bool, bool) {
	key := raw
	if u, err := strconv.Unquote(key); err == nil {
		key = u
	}
	key = strings.TrimSpace(key)
	if f, isP := stylePseudoFieldsFront[strings.ToLower(key)]; isP {
		return f, true, true
	}
	kebab := styleKeyCamelToKebabFront(key)
	if f, exists := stylePropFieldsFront[kebab]; exists {
		return f, false, true
	}
	return "", false, false
}

// styleObjToExprFront 把 style 对象字面量文本转成 scene.Style{...} 表达式。
// 只处理受控子集（普通 key + 数字转字符串 + 伪状态对象取址 + 一般表达式值）；
// 未知属性 / 伪状态非对象 / transition·animation 对象形式归边界（返回 ok=false，
// 由调用方保留原属性）。字段顺序、逗号与 compiler.styleObjToTokens 字节一致。
func styleObjToExprFront(raw string, ctx *jsxGenCtx) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return "", false
	}
	segs := splitTopLevelSegsFront(t[1:len(t)-1])
	var b strings.Builder
	b.WriteString("scene.Style{")
	count := 0
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		colon := topLevelColonFront(seg)
		if colon < 0 {
			return "", false
		}
		keyRaw := strings.TrimSpace(seg[:colon])
		fname, pseudo, ok := styleKeyToFieldFront(keyRaw)
		if !ok {
			return "", false
		}
		valText := strings.TrimSpace(seg[colon+1:])
		if valText == "" {
			return "", false
		}
		var val string
		if pseudo {
			if !isObjectLitTextFront(valText) {
				return "", false
			}
			sub, ok := styleObjToExprFront(valText, ctx)
			if !ok {
				return "", false
			}
			val = "&" + sub
		} else if fname == "Transition" && isObjectLitTextFront(valText) {
			// transition 对象形式 → CSS 简写字符串（对齐 compiler.transitionObjLower）。
			lowered, ok := transitionObjLowerFront(valText)
			if !ok {
				return "", false
			}
			val = strconv.Quote(lowered)
		} else if fname == "Animation" {
			// animation 对象/字符串形式 → &scene.AnimationStyle{...}。
			anim, ok := animationValueExprFront(valText, ctx)
			if !ok {
				return "", false
			}
			val = anim
		} else {
			if isNumericLiteralFront(valText) {
				val = strconv.Quote(valText)
			} else {
				val = rewriteJSXGetterSignals(valText, ctx.sigNames, ctx.sigFields)
			}
		}
		b.WriteString(fname)
		b.WriteString(":")
		b.WriteString(val)
		b.WriteString(",")
		count++
	}
	if count == 0 {
		return "", false
	}
	b.WriteString("}")
	return b.String(), true
}

// ---------------------------------------------------------------------------
// transition / animation 对象形式 lower（对齐 compiler.styleobj.go）。
// ---------------------------------------------------------------------------

// transitionEasingsFront 与后端 parse_transition 对齐的五档缓动白名单。
var transitionEasingsFront = map[string]bool{
	"linear": true, "ease": true, "ease-in": true, "ease-out": true, "ease-in-out": true,
}

// unquoteTrimFront 取标识符/字符串字面量的纯文本（对齐 compiler.unquoteIdent）。
func unquoteTrimFront(v string) string {
	v = strings.TrimSpace(v)
	if u, err := strconv.Unquote(v); err == nil {
		v = u
	}
	return strings.TrimSpace(v)
}

// transitionDurationFront 把 duration 值转成 CSS 时长字符串。
func transitionDurationFront(val string) (string, bool) {
	v := strings.TrimSpace(val)
	if isNumericLiteralFront(v) {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return "", false
		}
		return strconv.FormatFloat(f, 'g', -1, 64) + "ms", true
	}
	if u, err := strconv.Unquote(v); err == nil {
		if strings.TrimSpace(u) != "" {
			return u, true
		}
	}
	return "", false
}

// transitionEasingFront 校验 easing 为五档白名单之一。
func transitionEasingFront(val string) (string, bool) {
	v := strings.ToLower(unquoteTrimFront(val))
	if transitionEasingsFront[v] {
		return v, true
	}
	return "", false
}

// transitionSpecLowerFront 解析单个属性的 { duration, easing } 配置。
func transitionSpecLowerFront(raw, prop string) (string, string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return "", "", false
	}
	segs := splitTopLevelSegsFront(t[1 : len(t)-1])
	var dur, eas string
	for _, seg := range segs {
		colon := topLevelColonFront(seg)
		if colon < 0 {
			return "", "", false
		}
		key := strings.ToLower(unquoteTrimFront(seg[:colon]))
		val := strings.TrimSpace(seg[colon+1:])
		switch key {
		case "duration":
			if dur == "" {
				d, ok := transitionDurationFront(val)
				if !ok {
					return "", "", false
				}
				dur = d
			}
		case "easing":
			if eas == "" {
				e, ok := transitionEasingFront(val)
				if !ok {
					return "", "", false
				}
				eas = e
			}
		default:
			return "", "", false
		}
	}
	if dur == "" {
		return "", "", false
	}
	if eas == "" {
		eas = "ease"
	}
	return dur, eas, true
}

// transitionObjLowerFront 把 transition 对象 lower 成 CSS 简写字符串。
func transitionObjLowerFront(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return "", false
	}
	segs := splitTopLevelSegsFront(t[1 : len(t)-1])
	var parts []string
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		colon := topLevelColonFront(seg)
		if colon < 0 {
			return "", false
		}
		prop := styleKeyCamelToKebabFront(unquoteTrimFront(seg[:colon]))
		if prop == "" || prop == "all" {
			return "", false
		}
		dur, eas, ok := transitionSpecLowerFront(strings.TrimSpace(seg[colon+1:]), prop)
		if !ok {
			return "", false
		}
		parts = append(parts, prop+" "+dur+" "+eas)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, ", "), true
}

// animationIterationsFront 迭代次数 → 协议文本（-1/infinite → infinite，正整数 → 数字）。
func animationIterationsFront(val string) (string, bool) {
	v := strings.ToLower(unquoteTrimFront(val))
	if v == "infinite" || v == "-1" {
		return "infinite", true
	}
	if isNumericLiteralFront(v) {
		f, err := strconv.ParseFloat(v, 64)
		if err == nil && f > 0 && f == float64(int64(f)) {
			return strconv.FormatInt(int64(f), 10), true
		}
	}
	return "", false
}

// buildAnimationStyleFront 组装 &scene.AnimationStyle{...} 表达式。
func buildAnimationStyleFront(name, dur, iter, keyframes string) string {
	var b strings.Builder
	b.WriteString("&scene.AnimationStyle{")
	if name != "" {
		b.WriteString("Name:")
		b.WriteString(strconv.Quote(name))
		b.WriteString(",")
	}
	b.WriteString("Duration:")
	b.WriteString(strconv.Quote(dur))
	b.WriteString(",")
	b.WriteString("Iterations:")
	b.WriteString(strconv.Quote(iter))
	b.WriteString(",")
	if keyframes != "" {
		b.WriteString("Keyframes:")
		b.WriteString(keyframes)
		b.WriteString(",")
	}
	b.WriteString("}")
	return b.String()
}

// keyframeArrayFront 把 keyframes 数组 lower 成 []scene.Keyframe{...}。
func keyframeArrayFront(raw string, ctx *jsxGenCtx) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '[' || t[len(t)-1] != ']' {
		return "", false
	}
	segs := splitTopLevelSegsFront(t[1 : len(t)-1])
	var b strings.Builder
	b.WriteString("[]scene.Keyframe{")
	count := 0
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		obj, ok := keyframeObjFront(seg, ctx)
		if !ok {
			return "", false
		}
		b.WriteString(obj)
		b.WriteString(",")
		count++
	}
	if count == 0 {
		return "", false
	}
	b.WriteString("}")
	return b.String(), true
}

// keyframeObjFront 把单个关键帧 { offset, props } lower 成 scene.Keyframe{...}。
func keyframeObjFront(raw string, ctx *jsxGenCtx) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return "", false
	}
	segs := splitTopLevelSegsFront(t[1 : len(t)-1])
	var offset, props string
	hasProps := false
	for _, seg := range segs {
		colon := topLevelColonFront(seg)
		if colon < 0 {
			return "", false
		}
		key := strings.ToLower(unquoteTrimFront(seg[:colon]))
		valText := strings.TrimSpace(seg[colon+1:])
		switch key {
		case "offset":
			v := unquoteTrimFront(valText)
			if !isNumericLiteralFront(v) {
				return "", false
			}
			offset = v
		case "props":
			if !isObjectLitTextFront(valText) {
				return "", false
			}
			sub, ok := styleObjToExprFront(valText, ctx)
			if !ok {
				return "", false
			}
			props = sub
			hasProps = true
		default:
			return "", false
		}
	}
	if offset == "" {
		return "", false
	}
	var b strings.Builder
	b.WriteString("scene.Keyframe{Offset:")
	b.WriteString(strconv.Quote(offset))
	b.WriteString(",")
	if hasProps {
		b.WriteString("Props:")
		b.WriteString(props)
		b.WriteString(",")
	}
	b.WriteString("}")
	return b.String(), true
}

// animationObjFront 把 animation 对象 lower 成 &scene.AnimationStyle{...}。
func animationObjFront(raw string, ctx *jsxGenCtx) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return "", false
	}
	segs := splitTopLevelSegsFront(t[1 : len(t)-1])
	var name, dur, iter, keyframes string
	hasKeyframes := false
	for _, seg := range segs {
		colon := topLevelColonFront(seg)
		if colon < 0 {
			return "", false
		}
		key := strings.ToLower(unquoteTrimFront(seg[:colon]))
		val := strings.TrimSpace(seg[colon+1:])
		switch key {
		case "name":
			v := unquoteTrimFront(val)
			if v == "" {
				return "", false
			}
			name = v
		case "duration":
			d, ok := transitionDurationFront(val)
			if !ok {
				return "", false
			}
			dur = d
		case "iterations":
			i, ok := animationIterationsFront(val)
			if !ok {
				return "", false
			}
			iter = i
		case "keyframes":
			kfs, ok := keyframeArrayFront(val, ctx)
			if !ok {
				return "", false
			}
			keyframes = kfs
			hasKeyframes = true
		default:
			return "", false
		}
	}
	if name == "" && !hasKeyframes {
		return "", false
	}
	if dur == "" {
		return "", false
	}
	if iter == "" {
		iter = "infinite"
	}
	return buildAnimationStyleFront(name, dur, iter, keyframes), true
}

// animationStringFront 把字符串简写 "blink 1.06s infinite" lower 成静态结构。
func animationStringFront(raw string) (string, bool) {
	v := unquoteTrimFront(raw)
	fields := strings.Fields(strings.ToLower(v))
	if len(fields) == 0 {
		return "", false
	}
	name := fields[0]
	var dur, iter string
	var ints []string
	for _, tok := range fields[1:] {
		if tok == "infinite" {
			iter = "infinite"
			continue
		}
		if strings.HasSuffix(tok, "ms") || strings.HasSuffix(tok, "s") {
			unit := strings.TrimSuffix(strings.TrimSuffix(tok, "ms"), "s")
			if _, err := strconv.ParseFloat(unit, 64); err == nil {
				if dur == "" {
					dur = tok
				}
				continue
			}
		}
		if _, err := strconv.Atoi(tok); err == nil {
			ints = append(ints, tok)
		}
	}
	for _, it := range ints {
		if dur == "" {
			dur = it
		} else if iter == "" {
			iter = it
		}
	}
	if dur == "" {
		return "", false
	}
	return buildAnimationStyleFront(name, dur, iter, ""), true
}

// animationValueExprFront 分派 animation 对象/字符串形式到 &scene.AnimationStyle{...}。
func animationValueExprFront(raw string, ctx *jsxGenCtx) (string, bool) {
	if isObjectLitTextFront(raw) {
		return animationObjFront(raw, ctx)
	}
	return animationStringFront(raw)
}

// splitTopLevelSegsFront 按顶层逗号切分对象字面量内容（跳过括号/字符串内逗号）。
func splitTopLevelSegsFront(s string) []string {
	var segs []string
	depth := 0
	start := 0
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		switch c {
		case '{', '(', '[':
			depth++
		case '}', ')', ']':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				segs = append(segs, s[start:i])
				start = i + 1
			}
		}
	}
	segs = append(segs, s[start:])
	return segs
}

// topLevelColonFront 找顶层 ':'（跳过括号/字符串内冒号）。
func topLevelColonFront(s string) int {
	depth := 0
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		switch c {
		case '{', '(', '[':
			depth++
		case '}', ')', ']':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// isNumericLiteralFront 判断文本是否为数字字面量（含负号、小数、指数）。
func isNumericLiteralFront(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	digits := 0
	for ; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c != '.' && c != 'e' && c != 'E' && c != '+' && c != '-' {
			return false
		}
	}
	return digits > 0
}

// objectLitToAnonStructFront 复刻 compiler.transformObjectLitExpr 的对象字面量降级：
// `{ k1: v1, k2: v2 }` → `struct{ k1 T1; k2 T2 }{ k1: v1, k2: v2 }`，其中值文本
// 保持原样、类型由 inferAnonTypeFront 推断。用于 style 未知属性的兜底产物。
func objectLitToAnonStructFront(raw string, ctx *jsxGenCtx) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return "", false
	}
	segs := splitTopLevelSegsFront(t[1:len(t)-1])
	var typeParts, valParts []string
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		colon := topLevelColonFront(seg)
		if colon < 0 {
			return "", false
		}
		key := strings.TrimSpace(seg[:colon])
		val := strings.TrimSpace(seg[colon+1:])
		if key == "" || val == "" {
			return "", false
		}
		typeParts = append(typeParts, key+" "+inferAnonTypeFront(val))
		valParts = append(valParts, key+": "+val)
	}
	if len(typeParts) == 0 {
		return "", false
	}
	return "struct{ " + strings.Join(typeParts, "; ") + " }{ " + strings.Join(valParts, ", ") + " }", true
}

// inferAnonTypeFront 为匿名 struct 字段推断类型文本（inferValueType 的受控子集）。
func inferAnonTypeFront(val string) string {
	v := strings.TrimSpace(val)
	if isObjectLitTextFront(v) {
		if sub, ok := objectLitToAnonStructFront(v, nil); ok {
			return sub
		}
		return "any"
	}
	// 单引号 rune。
	if len(v) >= 3 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return "rune"
	}
	// 字符串字面量（双引号 / 反引号模板）。
	if len(v) >= 2 && (v[0] == '"' || v[0] == '`') {
		return "string"
	}
	if v == "true" || v == "false" {
		return "bool"
	}
	if isNumericLiteralFront(v) {
		if strings.ContainsAny(v, ".eEpP") {
			return "float64"
		}
		return "int"
	}
	return "any"
}

// styleKeyCamelToKebabFront 对齐 compiler.styleKeyCamelToKebab。
func styleKeyCamelToKebabFront(s string) string {
	if s == "" || strings.ContainsAny(s, "-:") {
		return s
	}
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteByte(byte(r - 'A' + 'a'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// normalizeStringLitFront 对齐 compiler.normalizeStringLit：raw 是 strip 引号后的
// 内容（可能含 `\n`/`\"` 等转义序列），先 Unquote 还原再 Quote，避免双重转义。
func normalizeStringLitFront(raw string) string {
	if v, err := strconv.Unquote("\"" + raw + "\""); err == nil {
		return strconv.Quote(v)
	}
	return strconv.Quote(raw)
}

// lowerJSXInExpr 降级一个表达式文本里内嵌的 JSX token（对齐 compiler.lexExprScene
// 末尾的 transformJSXScene 调用）。典型形态是 JSX 条件块里的子节点：
//
//	if ok { <span>yes</span> } else { <span>no</span> }
//
// compiler 把 `{if ...}` 整个当插值表达式词化，再对其中的 JSX token 递归降级、
// 其余骨架 token（if/else/{/}/条件表达式）原样保留。这里按 token 的 Pos.Offset
// 切原文片段拼接：遇到 JSX token 就用 parseStaticJSX + genStaticSceneExpr 生成
// opcode 替换，其余原样。返回是否发生过替换（无 JSX 时原样返回，零开销）。
func lowerJSXInExpr(expr string, ctx *jsxGenCtx) (string, bool) {
	toks := compiler.New(expr).AllTokens()
	var out strings.Builder
	last := 0
	changed := false
	for _, t := range toks {
		if t.Kind == compiler.EOF {
			break
		}
		if t.Kind != compiler.JSX {
			continue
		}
		elem, ok := parseStaticJSX(t.Text)
		if !ok {
			// 无法解析的 JSX（边界形态）：保留原文，不改动。
			continue
		}
		off := t.Pos.Offset
		if off < last || off > len(expr) {
			continue
		}
		out.WriteString(expr[last:off])
		out.WriteString(genStaticSceneExpr(elem, ctx))
		last = off + len(t.Text)
		changed = true
	}
	if !changed {
		return expr, false
	}
	out.WriteString(expr[last:])
	return out.String(), true
}

// rewriteJSXGetterSignals 对齐 compiler.rewriteJSXInterpSignals +
// rewriteJSXSignalFieldSelectors：getter expr 里的 sig 变量读 `count` → `count()`，
// sig 字段读 `p.count` → `p.count()`。按 token 级改写，跳过已是调用形态（后跟 `(`）、
// 赋值左值（后跟 `=` 的 sig 写归边界，这里不补读调用以免产坏码）。
func rewriteJSXGetterSignals(expr string, sigNames, sigFields map[string]bool) string {
	return rewriteJSXGetterSignalsWith(expr, sigNames, sigFields, false)
}

// rewriteJSXGetterSignalsComputed 只补变量/item sig 读的 `()`，不补 sig 字段 selector
// 的 `()`。用于 sig 字段 props 的 Computed body：其中 `u().name` 的 name 是 receiver
// 的普通字段（全局 sigFields 同名会误补），应按 receiver 类型判定而非全局字段名。
func rewriteJSXGetterSignalsComputed(expr string, sigNames, sigFields map[string]bool) string {
	return rewriteJSXGetterSignalsWith(expr, sigNames, sigFields, true)
}

func rewriteJSXGetterSignalsWith(expr string, sigNames, sigFields map[string]bool, skipFields bool) string {
	if len(sigNames) == 0 && len(sigFields) == 0 {
		return expr
	}
	toks := compiler.New(expr).AllTokens()
	// 收集显著 token 下标（跳 EOF/Space/Newline/Comment），保留原文空格。
	type sigAt struct {
		idx int
		t   compiler.Token
	}
	var sig []sigAt
	for i, t := range toks {
		if t.Kind == compiler.EOF || t.Kind == compiler.Space || t.Kind == compiler.Newline || t.Kind == compiler.Comment {
			continue
		}
		sig = append(sig, sigAt{i, t})
	}
	// 判定每个显著 token 后是否要插 `()`，插在其原文位置之后（保留后续空格）。
	insertAfter := map[int]bool{}
	for k, sa := range sig {
		t := sa.t
		addCall := false
		if t.Kind == compiler.Ident && sigNames[t.Text] {
			addCall = true
		} else if !skipFields && k >= 2 && t.Kind == compiler.Ident && sigFields[t.Text] && sig[k-1].t.Text == "." {
			addCall = true
		}
		if addCall {
			// 下一显著 token 是 '('（已是调用）或赋值符号 → 不补。
			if k+1 < len(sig) {
				next := sig[k+1].t.Text
				if next == "(" || next == "=" || next == ":=" || next == "+=" || next == "-=" {
					addCall = false
				}
			}
		}
		if addCall {
			insertAfter[sa.idx] = true
		}
	}
	// 逐 token 输出原文，在标记位置后插 `()`。注意插在标识符 token 之后、其后的
	// trivia 之前（`count()` 再接空格），与 compiler 词法改写一致。
	var b strings.Builder
	for i, t := range toks {
		if t.Kind == compiler.EOF {
			continue
		}
		b.WriteString(t.Text)
		if insertAfter[i] {
			b.WriteString("()")
		}
	}
	return b.String()
}

// normalizeEventHandlerExprFront 对齐 compiler.normalizeEventHandlerExpr：只把顶层
// 箭头 `PARAMS => BODY` 展开成 Go func 字面量，其余形态原样透传。
func normalizeEventHandlerExprFront(expr string) string {
	s := strings.TrimSpace(expr)
	if s == "" {
		return expr
	}
	if arrow := topLevelArrowFront(s); arrow >= 0 {
		params := strings.TrimSpace(s[:arrow])
		body := strings.TrimSpace(s[arrow+2:])
		return arrowToFuncLitFront(params, body)
	}
	return expr
}

// topLevelArrowFront 找顶层 `=>` 下标（跳过括号/花括号/方括号内部）。
func topLevelArrowFront(s string) int {
	depth := 0
	for i := 0; i+1 < len(s); i++ {
		switch s[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
		case '=':
			if s[i+1] == '>' && depth == 0 {
				return i
			}
		}
	}
	return -1
}

// arrowToFuncLitFront 对齐 compiler.arrowToFuncLit：()→无参；单标识符参数补
// `scene.EventContext` 类型；body 包进 `func(P) { BODY }`。
func arrowToFuncLitFront(params, body string) string {
	p := strings.TrimSpace(params)
	p = strings.TrimPrefix(p, "(")
	p = strings.TrimSuffix(p, ")")
	p = strings.TrimSpace(p)
	if p != "" && !strings.ContainsAny(p, " \t") && isGoIdentFront(p) {
		p += " scene.EventContext"
	}
	if body == "" {
		body = " _ = nil "
	}
	return "func(" + p + ") { " + body + " }"
}

func isGoIdentFront(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// normalizeTextFront 对齐 compiler.normalizeText：多行全空白→空；多行→TrimSpace；
// 单行原样保留。
func normalizeTextFront(s string) string {
	multiline := strings.ContainsAny(s, "\n\r")
	if multiline && strings.TrimSpace(s) == "" {
		return ""
	}
	if multiline {
		return strings.TrimSpace(s)
	}
	return s
}

// hasSceneImport 检查是否已有 scene import（含别名 scene 或默认包名）。
func hasSceneImport(root *Node) bool {
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind == NImport && importPackageName(n) == "scene" {
			found = true
		}
		return !found
	})
	return found
}

// injectSceneImport 在 package 后注入 `import "scene/path"\n`。
func injectSceneImport(root *Node) {
	insert := -1
	for i, c := range root.Children {
		if c.Kind == NPackage {
			insert = i + 1
			for insert < len(root.Children) && root.Children[insert].Kind == NTrivia {
				if root.Children[insert].Tok.Kind == compiler.Newline {
					insert++
					break
				}
				insert++
			}
			break
		}
	}
	if insert < 0 {
		return
	}
	// 与 compiler.injectImportSpecs 一致：先插一个空行 trivia，再插 import 行。
	blank := &Node{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1}
	blank.Parent = root
	imp := &Node{Kind: NImport, Children: []*Node{
		{Kind: NKeyword, Tok: tokIdent("import", 0), From: 0, To: 1},
		{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 0, To: 1},
		{Kind: NLit, Tok: tokString(strconv.Quote(sceneImportPath), 0), From: 0, To: 1},
		{Kind: NTrivia, Tok: tokNewline(0), From: 0, To: 1},
	}}
	imp.Parent = root
	for _, g := range imp.Children {
		g.Parent = imp
	}
	seq := []*Node{blank, imp}
	for _, c := range seq {
		markGen(c)
	}
	root.Children = append(root.Children[:insert], append(seq, root.Children[insert:]...)...)
}
