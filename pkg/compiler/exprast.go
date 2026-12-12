package compiler

// exprast.go — GX 扩展表达式 AST（E0 地基层）。
//
// 背景：各 GX 扩展表达式（sig / lambda / 对象字面量 / 解构 / 模板）此前各自
// 在 token 流上做「扫 token 找边界 + 消歧」的模式匹配，判定逻辑重复、坐标基准
// 不一（token 下标 vs Pos）。符号表方案里反复出现的 P4/P5 障碍，根因就是没有
// 一个「节点直接持有 Binding」的语义载体，只能靠 Pos 跨流映射。
//
// 本文件引入轻量 AST 层：节点在原始流（lex 后、Bind 后）上构建一次，以
// Pos.Offset 作稳定锚点，并直接持有解析到的 *Binding——这是符号表方案里
// 「AST 节点直接持有 Binding，无需 Pos 跨流映射」的落点。
//
// 边界（与方案 B 一致）：只表达 GX 扩展语法相关节点；普通 Go 表达式仍交给
// 官方工具链，不重复造 parser。
//
// 阶段：
//   - E0（本文件）：只建层 + 单元测试对拍，不改任何 transform 行为。
//   - E1：sig 的引用判定切到本层（transformSignals 消费 SignalAST）。
//   - E2：其余 detect 逐个切到本层，删除重复的扫 token 补丁函数。
//   - E3（区间树）：节点记录原始 token 区间 [From,To) 并建立 Parent/Children 嵌套，
//     使 AST 从「扁平 side table」升级为「带结构的树」。E3 先建结构 + 对拍验证，
//     再把 transformSignals 切到树驱动改写（rewriteSignalsByTree）——字节等价由
//     TestExprTreeRewriteParity + 全量 golden 保证。现有 byOffset/Nodes API 与字段
//     语义全部保留，旧 rewriteSignals 留作对拍参照与回退路径。
//   - E4（更多 transform 迁移）：把纯 token 改写的 transform 逐个切到 AST 区间驱动。
//     首个迁移是 union（A|B → any）：ParseUnionExprs 复用 findTypeRoots+unionSpan
//     识别语义产出带区间节点，rewriteUnionsByTree 按节点区间整段回写；字节等价由
//     TestUnionTreeRewriteParity + 全量 golden 保证。选 union 因其边界清晰、纯 token
//     改写、不依赖 Analysis/Bindings，且识别逻辑本身就是「锚点→区间」与 AST 同构。
//     第二个迁移是 expandDefaults（调用点默认值补全）：ParseDefaultCalls 复用调用点
//     扫描识别产出带插入点的节点，rewriteDefaultsByTree 按节点从后往前回写补全 token；
//     对拍 TestDefaultTreeRewriteParity 保证字节等价。同样纯 token、defs 只读。

import (
	"fmt"
	"sort"
)

// ExprKind 是 GX 扩展表达式 AST 节点的语义类别。
type ExprKind uint8

const (
	ExSignalDecl     ExprKind = iota // sig name = expr（声明改写点）
	ExSignalRead                     // 裸读：name → name()
	ExSignalWrite                    // 简单写：name = expr → name(expr)
	ExSignalCompound                 // 复合写：name += expr → name(name()+expr)
	ExSignalIncDec                   // 自增自减：name++ → name(name()+1)
	ExTemplate                       // 模板字符串：`...${expr}...`
	ExUnion                          // 联合类型：A|B|C → any（类型位置，整段擦除）
	ExDefaultCall                    // 调用点默认值补全：f(a) → f(a, def...)（在 ')' 前插入）
)

func (k ExprKind) String() string {
	switch k {
	case ExSignalDecl:
		return "sig-decl"
	case ExSignalRead:
		return "sig-read"
	case ExSignalWrite:
		return "sig-write"
	case ExSignalCompound:
		return "sig-compound"
	case ExSignalIncDec:
		return "sig-incdec"
	case ExTemplate:
		return "template"
	case ExUnion:
		return "union"
	case ExDefaultCall:
		return "default-call"
	}
	return "?"
}

// GXExpr 是一个 GX 扩展表达式 AST 节点。
//   - Pos 是稳定锚点（Pos.Offset 单调，不受后续 desugar 增删 token 影响）；
//   - Binding 是解析到的声明，节点持有它即可判定 sig/computed/遮蔽，
//     无需再靠 token 下标跨流映射。
type GXExpr struct {
	Kind    ExprKind
	Name    string
	Idx     int      // 标识符/关键字在原始流的下标（调试用，不参与跨流定位）
	Pos     Pos      // 稳定锚点
	Binding *Binding // 解析到的 sig/computed 声明；声明节点为自身绑定
	RhsFrom int      // 右侧表达式起点（Decl/Write/Compound）；其余为 -1
	RhsTo   int      // 右侧表达式终点（开区间）
	TplBody string   // ExTemplate：模板原文（含反引号）

	// ---- E3 区间树（纯增量；不上线则不参与任何 transform 行为）----
	// From/To 是节点覆盖的原始 token 下标区间 [From,To)。RhsFrom/RhsTo 是其中的
	// 右值子区间；From/To 则是整个表达式（含关键字、标识符、运算符、右值）。
	// 两者都以「原始流下标」计，与 Idx 同基准——不受后续 desugar 增删漂移影响。
	From int
	To   int
	// Parent/Children 构成嵌套关系：右值表达式里的 sig 读是该写/声明节点的子节点。
	// 顶层节点 Parent==nil。树只表达「语法包含」，不替代 Binding 的遮蔽判定。
	Parent   *GXExpr
	Children []*GXExpr

	// ---- E4 defaults 专用（插入动作，非区间替换）----
	// InsertAt 是在原始流 in[InsertAt] 之前插入补全 token 的下标（即调用 ')')；
	// InsertToks 是要插入的补全实参 token（含分隔符）。仅 ExDefaultCall 使用，
	// 其余 Kind 为 InsertAt=-1 / InsertToks=nil。
	InsertAt   int
	InsertToks []Token
}

func (e *GXExpr) String() string {
	return fmt.Sprintf("%s(%s)@off=%d", e.Kind, e.Name, e.Pos.Offset)
}

// SignalAST 是一份源码里全部 sig 相关 AST 节点的集合。
// byOffset 以 Pos.Offset 为键，O(1) 查询且不受 token 下标漂移影响。
type SignalAST struct {
	byOffset    map[int]*GXExpr // 标识符/声明点 Pos.Offset → 节点
	nodes       []*GXExpr       // 稳定顺序的全体节点
	signalNames map[string]bool // 声明为 sig/computed 的名字（对齐 collectSignalVars）
	hasSignal   bool
}

// ParseSignalExprs 在原始 token 流上解析全部 sig 相关表达式节点。
//
// 判定顺序与现有 signal.go 完全对齐（E1 接入靠 golden 对拍兜底等价）：
//  1. sig 声明 → ExSignalDecl；
//  2. 标识符经 ResolveAt 解析，仅 BkSignal/BkComputed 进入引用判定（遮蔽天然排除）；
//  3. 形态排除：selector 右侧 / 复合字段键 / 声明目标 / 声明区 / 已是调用；
//  4. 按后继 token 分类为 Read/Write/Compound/IncDec。
//
// b 为 nil 时退化为不产生节点（生产路径始终非 nil；绑定表已由管线构建）。
func ParseSignalExprs(toks []Token, b *Bindings) *SignalAST {
	a := &SignalAST{
		byOffset:    map[int]*GXExpr{},
		signalNames: map[string]bool{},
	}
	add := func(n *GXExpr) {
		a.nodes = append(a.nodes, n)
		a.byOffset[n.Pos.Offset] = n
	}

	for i := 0; i < len(toks); i++ {
		t := toks[i]

		// 1) sig 声明：sig name [= expr]
		if t.is("sig") {
			if j := nextSig(toks, i+1); j >= 0 && toks[j].Kind == Ident && !isGoKeyword(toks[j].Text) {
				n := &GXExpr{
					Kind:    ExSignalDecl,
					Name:    toks[j].Text,
					Idx:     j,
					Pos:     t.Pos,
					Binding: bindingAt(b, toks[j].Text, toks[j].Pos),
					RhsFrom: -1,
					RhsTo:   -1,
					From:    i,     // 从 sig 关键字起
					To:      j + 1, // 默认到名字（无初值）
				}
				if eq := nextSig(toks, j+1); eq >= 0 && toks[eq].Text == "=" {
					n.RhsFrom, n.RhsTo = eq+1, signalExprEnd(toks, eq+1)
					n.To = n.RhsTo // 有初值时覆盖整段右值
				}
				add(n)
				a.signalNames[n.Name] = true
				a.hasSignal = true
			}
			continue
		}

		if t.Kind != Ident {
			continue
		}

		// 2) 绑定判定：仅 sig/computed 声明的引用进入；同名参数/局部变量的
		// ResolveAt 落在 BkParam/BkLocal 上，天然被排除（等价于旧 isSignalRefAt）。
		bd := bindingAt(b, t.Text, t.Pos)
		if bd == nil || (bd.Kind != BkSignal && bd.Kind != BkComputed) {
			continue
		}
		// 记录声明名（computed 派生的目标在声明区被排除，但仍是 sig 名字）。
		a.signalNames[bd.Name] = true
		a.hasSignal = true

		// 3) 形态排除
		if p := prevSig(toks, i-1); p >= 0 && toks[p].Text == "." {
			continue // selector 右侧 obj.name
		}
		if n := nextSig(toks, i+1); n >= 0 && toks[n].Text == ":" && isSigColonFieldKey(toks, i) {
			continue // 复合字段键 {name: ...}；map 键/case 值/slice 区间仍按读取补 ()
		}
		if isSignalDeclTarget(toks, i) {
			continue // var/sig/let/:= 声明目标
		}
		if inDeclZone(toks, i) {
			continue // 函数参数 / struct 字段声明
		}
		if n := nextSig(toks, i+1); n >= 0 && toks[n].Text == "(" {
			continue // 已是调用式 name(...)
		}

		// 4) 读写分类
		n := &GXExpr{Name: t.Text, Idx: i, Pos: t.Pos, Binding: bd, RhsFrom: -1, RhsTo: -1,
			From: i, To: i + 1}
		k := nextSig(toks, i+1)
		switch {
		case k >= 0 && compoundAssignOps[toks[k].Text]:
			n.Kind = ExSignalCompound
			n.RhsFrom, n.RhsTo = k+1, signalExprEnd(toks, k+1)
			n.To = n.RhsTo
		case k >= 0 && (toks[k].Text == "++" || toks[k].Text == "--"):
			n.Kind = ExSignalIncDec
			n.To = k + 1 // 含 ++/--
		case k >= 0 && toks[k].Text == "=":
			n.Kind = ExSignalWrite
			n.RhsFrom, n.RhsTo = k+1, signalExprEnd(toks, k+1)
			n.To = n.RhsTo
		default:
			n.Kind = ExSignalRead
		}
		add(n)
	}
	buildExprTree(a)
	return a
}

// buildExprTree 用原始流下标区间 [From,To) 建立父子嵌套：若节点 child 的区间
// 完全落在节点 parent 的区间内（且 parent 是满足该条件的最小区间），则 parent
// 是 child 的最近祖先。注意：区间相等的两个节点（如同一 sig 读的两个视角）不互设父子。
//
// 这是纯结构信息，E3 起供「AST 决策 + 区间回写」使用（rewriteSignalsByTree 的
// readOffsetsFromTree 依赖 Children 传递右值读节点）。
// 用最小区间匹配而非 RhsFrom/RhsTo，避免把「右值里的读」误接到声明节点之外。
func buildExprTree(a *SignalAST) {
	nodes := a.nodes
	for _, child := range nodes {
		var best *GXExpr
		for _, cand := range nodes {
			if cand == child {
				continue
			}
			// 严格包含：cand 覆盖 child，但不与 child 区间相同
			if cand.From <= child.From && cand.To >= child.To &&
				(cand.From < child.From || cand.To > child.To) {
				// 取覆盖区间最小者（最近祖先）
				if best == nil || (cand.To-cand.From) < (best.To-best.From) {
					best = cand
				}
			}
		}
		if best != nil {
			child.Parent = best
			best.Children = append(best.Children, child)
		}
	}
}

// bindingAt 是 nil 安全的 ResolveAt 包装。
func bindingAt(b *Bindings, name string, pos Pos) *Binding {
	if b == nil {
		return nil
	}
	return b.ResolveAt(name, pos)
}

// ExprAt 返回 Pos.Offset 为 off 处的节点，无则 nil。
func (a *SignalAST) ExprAt(off int) *GXExpr {
	if a == nil {
		return nil
	}
	return a.byOffset[off]
}

// HasSignal 表示源码里存在 sig/computed 声明（对齐 transformSignals 的早退条件）。
func (a *SignalAST) HasSignal() bool { return a != nil && a.hasSignal }

// Nodes 返回全体节点（稳定顺序）。
func (a *SignalAST) Nodes() []*GXExpr {
	if a == nil {
		return nil
	}
	return a.nodes
}

// SignalNames 返回声明为 sig/computed 的名字集合（对拍用）。
func (a *SignalAST) SignalNames() map[string]bool { return a.signalNames }

// ---- E3 区间树查询 API（纯增量，供后续 transform 迁移使用）----

// RootNodes 返回所有顶层节点（Parent==nil），按原始下标升序。
func (a *SignalAST) RootNodes() []*GXExpr {
	if a == nil {
		return nil
	}
	var roots []*GXExpr
	for _, n := range a.nodes {
		if n.Parent == nil {
			roots = append(roots, n)
		}
	}
	return roots
}

// Descendants 返回节点的全部后代（DFS 前序，不含自身）。
func (n *GXExpr) Descendants() []*GXExpr {
	if n == nil {
		return nil
	}
	var out []*GXExpr
	var walk func(*GXExpr)
	walk = func(cur *GXExpr) {
		for _, c := range cur.Children {
			out = append(out, c)
			walk(c)
		}
	}
	walk(n)
	return out
}

// Contains 判断节点区间是否完整覆盖 offset 下标 [from,to)。
func (n *GXExpr) Contains(from, to int) bool {
	return n != nil && n.From <= from && n.To >= to
}

// TemplateAST 是一份源码里全部顶层模板表达式节点的集合。
// 节点在原始流构建，byOffset 以模板 token 的 Pos.Offset 为键——desugar 中后段
// 的 transformTemplates 可据此把主流 token 映射回原始 AST（offset 稳定，下标不稳定）。
type TemplateAST struct {
	byOffset map[int]*GXExpr
	nodes    []*GXExpr
}

// ParseTemplateExprs 在原始 token 流上解析全部顶层模板 token。
// 只登记原始 token（IsGen=false），避免生成 token 复用同一 Pos 造成键冲突。
func ParseTemplateExprs(toks []Token) *TemplateAST {
	a := &TemplateAST{byOffset: map[int]*GXExpr{}}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind != Template || t.IsGen {
			continue
		}
		node := &GXExpr{
			Kind:    ExTemplate,
			Name:    t.Text,
			Idx:     i,
			Pos:     t.Pos,
			RhsFrom: -1,
			RhsTo:   -1,
			TplBody: t.Text,
			From:    i, // E3：模板 token 单节点区间
			To:      i + 1,
		}
		a.byOffset[t.Pos.Offset] = node
		a.nodes = append(a.nodes, node)
	}
	return a
}

// TemplateAt 返回 Pos.Offset 为 off 的模板节点，无则 nil。
func (a *TemplateAST) TemplateAt(off int) *GXExpr {
	if a == nil {
		return nil
	}
	return a.byOffset[off]
}

// Nodes 返回全体模板节点（稳定顺序）。
func (a *TemplateAST) Nodes() []*GXExpr {
	if a == nil {
		return nil
	}
	return a.nodes
}

// ---- E4：联合类型 AST（A|B → any）----
//
// 与 SignalAST/TemplateAST 在 lex 后构建不同，UnionAST 直接复用 union.go 的
// findTypeRoots + unionSpan 识别语义——它们本就是「类型锚点 → 区间」的同构判定。
// 这样迁移不重新发明识别规则，字节等价由对拍保证。

// UnionAST 是一份源码里全部「类型位置联合」节点的集合。
// 节点区间 [From,To) 覆盖整段 A|B|C（含各成员与 |），改写时整段塌缩为 any。
type UnionAST struct {
	nodes []*GXExpr // 按 From 升序、已去重并剔除重叠（与 transformUnion 的 filtered 一致）
}

// ParseUnionExprs 在 token 流上解析全部类型位置联合，产出带区间的节点。
// 识别与筛选逻辑逐行对齐 transformUnion：
//  1. findTypeRoots 收集显式类型标注起点；
//  2. unionSpan 解析每个起点含顶层联合的区间 [s,e)；
//  3. seen 去重 → 起点升序 → 重叠剔除（后一个 s < 前一个 e 则丢弃）。
//
// 因此 rewriteUnionsByTree 消费本树时，替换序列与原实现完全一致。
func ParseUnionExprs(toks []Token) *UnionAST {
	a := &UnionAST{}
	roots := findTypeRoots(toks)
	if len(roots) == 0 {
		return a
	}

	type repl struct{ s, e int }
	seen := map[int]bool{}
	var reps []repl
	for _, r := range roots {
		if r <= 0 || r >= len(toks) || seen[r] {
			continue
		}
		seen[r] = true
		s, e, ok := unionSpan(toks, r)
		if ok && e > s {
			reps = append(reps, repl{s, e})
		}
	}
	if len(reps) == 0 {
		return a
	}

	sort.Slice(reps, func(i, j int) bool { return reps[i].s < reps[j].s })
	var filtered []repl
	for _, rp := range reps {
		if len(filtered) > 0 && rp.s < filtered[len(filtered)-1].e {
			continue
		}
		filtered = append(filtered, rp)
	}

	for _, rp := range filtered {
		a.nodes = append(a.nodes, &GXExpr{
			Kind:    ExUnion,
			Name:    "any",
			Idx:     rp.s,
			Pos:     toks[rp.s].Pos, // 位置取联合起点（sourcemap 可回投，与原实现一致）
			RhsFrom: -1,
			RhsTo:   -1,
			From:    rp.s,
			To:      rp.e,
		})
	}
	return a
}

// Nodes 返回全体联合节点（按起点升序）。
func (a *UnionAST) Nodes() []*GXExpr {
	if a == nil {
		return nil
	}
	return a.nodes
}

// ---- E4：调用点默认值补全 AST ----

// DefaultCallAST 是一份源码里全部「需要补全默认实参的调用点」节点集合。
// 与 UnionAST 一致：就地扫描、就地消费；节点携带插入点（调用 ')' 下标）与补全 token。
type DefaultCallAST struct {
	nodes []*GXExpr // 按插入点升序（与 expandDefaults 的 ins 顺序一致）
}

// ParseDefaultCalls 扫描调用点，识别需要补全默认实参的位置。
// 识别逻辑逐行对齐 expandDefaults：
//   - 跳过生成 token / 非 Ident / 不在 defs 的名字；
//   - 排除 func 声明自身与 selector 调用（obj.f）；
//   - '(' 后数顶层实参，实参数 >= 形参数则不补；
//   - 从缺失位起取尾部参数位，必须全部有默认值，构造逗号分隔的补全 token。
//
// defs 只读；产出的节点 InsertAt 是插入点、InsertToks 是补全 token。
func ParseDefaultCalls(in []Token, defs map[string]*funcDefault) *DefaultCallAST {
	a := &DefaultCallAST{}
	if len(defs) == 0 {
		return a
	}
	for i := 0; i < len(in); i++ {
		t := in[i]
		if t.Kind != Ident || t.IsGen {
			continue
		}
		fd, ok := defs[t.Text]
		if !ok {
			continue
		}
		if p := prevSig(in, i-1); p >= 0 && in[p].is("func") {
			continue
		}
		if p := prevSig(in, i-1); p >= 0 && in[p].Text == "." {
			continue
		}
		paren := nextSig(in, i+1)
		if paren < 0 || in[paren].Text != "(" {
			continue
		}
		close := matchDelimSkipSpace(in, paren, "(", ")")
		if close <= paren {
			continue
		}
		argc := len(splitTopLevelSegs(in, paren+1, close))
		want := len(fd.params)
		if argc >= want {
			continue
		}
		var add []Token
		ok2 := true
		for pos := argc; pos < want; pos++ {
			pd := fd.params[pos]
			if !pd.hasDefault {
				ok2 = false
				break
			}
			if len(add) > 0 || argc > 0 {
				add = append(add, tokOp(",", in[close].Pos))
			}
			add = append(add, pd.def...)
		}
		if !ok2 || len(add) == 0 {
			continue
		}
		a.nodes = append(a.nodes, &GXExpr{
			Kind:       ExDefaultCall,
			Name:       t.Text,
			Idx:        i,
			Pos:        t.Pos,
			From:       paren,
			To:         close + 1,
			InsertAt:   close,
			InsertToks: add,
		})
	}
	return a
}

// Nodes 返回全体默认值补全节点（按插入点升序）。
func (a *DefaultCallAST) Nodes() []*GXExpr {
	if a == nil {
		return nil
	}
	return a.nodes
}
