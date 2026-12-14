package compiler

// project_semantics.go —— Project 作为「类型语义唯一权威」的投影出口。
//
// 背景（评审第 4 轮 P1）：gxcore.Workspace 曾独立维护一套 wsTypeIndex，自己从
// compiler AST 重新推导类型 kind、字段类型、方法归属、别名目标——与 Project 持有
// 的语义事实重复，且共享 AST 并不等于共享语义结果。本文件把这些「语义事实」的
// 计算收敛到 compiler.Project：一份实现、一次计算，gxcore 只消费投影、保留锚点。
//
// 边界（与评审的最终架构一致）：
//   - Project 提供：类型身份（TypeKey）、kind、字段类型、方法归属/公开性/签名、
//     别名展开目标——都是纯语义事实，不含任何文件坐标。
//   - Workspace 保留：声明锚点、方法位置、调用点索引、引用位置、文件坐标映射。
//
// 投影结果按 (TypeKey) 语义派生，读包内已解析的 FrontendContext.Root（每份源码
// 只 Parse 一次，见 analyze_project.go），不产生新的解析。语义在 Link 阶段一次性
// 构建到 Project.typeSemantics 缓存（评审第 5 轮 P1-1），增量修改后随 Link 重建；
// TypeSemanticsOf 返回深拷贝快照，外部修改不污染缓存（评审第 6 轮 P1-1）。
// MethodSemantics.NodeOf 仅为声明锚点引用（供编辑器定位），语义判定不依赖它。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// MethodSemantics 是方法语义事实（不含坐标/锚点，锚点仍由 gxcore 持有）。
type MethodSemantics struct {
	Name   string  // 方法名
	Sig    string  // 规范化签名 "(T1,T2)->R"（唯一出口 MethodSignature）
	Pub    bool    // 跨包可见（首字母大写或显式 pub，与 IsExportedName 同口径）
	Recv   TypeKey // 接收者类型身份
	Iface  bool    // 是否为接口内声明的方法
	NodeOf *Node   // 声明节点（供上层定位锚点；语义不依赖它）
}

// TypeSemantics 是某类型身份的语义投影（类型身份 + 成员，纯语义无坐标）。
type TypeSemantics struct {
	Key     TypeKey                     // 类型身份
	Kind    string                      // struct / interface / alias / other
	Fields  map[string]string           // 字段名 → 规范化类型文本
	Methods map[string]*MethodSemantics // 方法名 → 语义（含接口方法与具名方法）
	AliasTo string                      // kind=alias 且纯别名时为目标类型文本；否则空
}

// TypeSemanticsOf 返回 key 对应类型的语义投影【只读快照】。类型不存在返回 nil。
// 语义在 Link 阶段一次性构建到 p.typeSemantics（评审第 5 轮 P1-1：消除每次查询
// 重新遍历 Package 全部 AST 的性能问题），ensureLinked 保证增量修改后读到的是
// 重建后的快照，不会残留旧投影。
//
// 【评审第 6 轮 P1-1】返回的是深拷贝快照，调用方对 Fields/Methods 的修改不会
// 污染 Project 内部缓存。若只需读单个事实，优先用 FieldType/MethodOf/KindOf 等
// 只读 query API，避免整份投影的复制开销。
func (p *Project) TypeSemanticsOf(key TypeKey) *TypeSemantics {
	if p == nil || key.Name == "" {
		return nil
	}
	p.ensureLinked()
	sem := p.typeSemantics[key]
	if sem == nil {
		return nil
	}
	return sem.clone()
}

// clone 深拷贝语义投影，隔离内部缓存不受外部修改污染。
func (s *TypeSemantics) clone() *TypeSemantics {
	if s == nil {
		return nil
	}
	out := &TypeSemantics{
		Key:     s.Key,
		Kind:    s.Kind,
		AliasTo: s.AliasTo,
		Fields:  make(map[string]string, len(s.Fields)),
		Methods: make(map[string]*MethodSemantics, len(s.Methods)),
	}
	for k, v := range s.Fields {
		out.Fields[k] = v
	}
	for k, m := range s.Methods {
		cm := *m // MethodSemantics 为值语义（NodeOf 是指针，锚点引用，语义不依赖）
		out.Methods[k] = &cm
	}
	return out
}

// ---- 只读语义 query API（评审第 6 轮 P1-1：长期公共出口，不暴露内部 map）----

// KindOf 返回类型的类别（struct/interface/alias/other）。
func (p *Project) KindOf(key TypeKey) string {
	if p == nil {
		return ""
	}
	p.ensureLinked()
	if sem := p.typeSemantics[key]; sem != nil {
		return sem.Kind
	}
	return ""
}

// FieldType 返回类型某字段的规范化类型文本；不存在返回空串。
func (p *Project) FieldType(key TypeKey, field string) string {
	if p == nil || field == "" {
		return ""
	}
	p.ensureLinked()
	if sem := p.typeSemantics[key]; sem != nil {
		return sem.Fields[field]
	}
	return ""
}

// AliasTargetOf 返回类型的别名目标文本；非别名或不存在返回空串。
func (p *Project) AliasTargetOf(key TypeKey) string {
	if p == nil {
		return ""
	}
	p.ensureLinked()
	if sem := p.typeSemantics[key]; sem != nil {
		return sem.AliasTo
	}
	return ""
}

// MethodOf 返回类型某方法的语义【值拷贝】；不存在返回 ok=false。
func (p *Project) MethodOf(key TypeKey, method string) (m MethodSemantics, ok bool) {
	if p == nil || method == "" {
		return MethodSemantics{}, false
	}
	p.ensureLinked()
	if sem := p.typeSemantics[key]; sem != nil {
		if got := sem.Methods[method]; got != nil {
			return *got, true
		}
	}
	return MethodSemantics{}, false
}

// ResolveAliasTarget 是【别名目标】专用的严格解析（评审第 7 轮 P1-①）。
//
// 别名声明里的裸类型名必须是「声明文件作用域内可见」的名字，绝不允许靠全局
// 唯一类型索引猜到别的包——例如 app 包写 `type A = User`，即使全项目只有
// other/models.User，A 也不应自动指向它（app 既未声明也未导入 User）。
//
// 规则（优先级从高到低，均不启用全局兜底）：
//   - 限定名 m.User：仅按声明文件的 import alias 解析（fu.Imports）；
//   - 裸名 User：先当前包自身声明，再按该文件 fu.DotImports 解析（评审第 7 轮
//     P1：点导入裸名在此兑现；多个点导入包导出同名类型时返回歧义）；
//   - 全局唯一索引：绝不参与。
//
// 这与 TypeKeyOfFile（普通源码表达式入口，保留全局兜底作兼容）刻意分离：别名
// 语义必须严格，普通表达式解析不受影响。ambiguous=true 表示多候选，调用方应
// 停在别名节点而非猜测。
func (p *Project) ResolveAliasTarget(fu *FileUnit, expr string) (key TypeKey, ambiguous bool) {
	if p == nil || expr == "" {
		return TypeKey{}, false
	}
	p.ensureLinked()
	if fu == nil {
		// 无声明文件无法确定作用域：交给调用方按包级视图退化，不在此猜测。
		return TypeKey{}, false
	}
	owner, bare, ambiguous := p.typeOwnerForFileStrict(fu, expr)
	if ambiguous || owner == nil || bare == "" {
		return TypeKey{}, ambiguous
	}
	return TypeKey{Package: owner.Path, Name: bare}, false
}

// ResolveAliasFinal 把类型身份沿别名链展开到最终身份（评审第 6 轮 P1-2）。
// 别名目标文本在【别名声明所在文件】的 import 作用域里【严格】解析（如 type
// A = f.B 的 f 来自声明 A 的文件）；带 seen 访问集合处理循环别名。非别名返回
// 自身。无法继续解析（目标文本不认识/循环）时返回当前可达的最终身份。
//
// 评审第 7 轮 P1-①：目标解析改用 ResolveAliasTarget，裸名不再走全局唯一兜底。
func (p *Project) ResolveAliasFinal(key TypeKey) TypeKey {
	if p == nil {
		return key
	}
	p.ensureLinked()
	seen := map[TypeKey]bool{}
	cur := key
	for {
		if seen[cur] {
			return cur // 循环别名：停在已访问节点，避免无限展开
		}
		seen[cur] = true
		sem := p.typeSemantics[cur]
		if sem == nil || sem.Kind != "alias" || sem.AliasTo == "" {
			return cur
		}
		// 用声明该别名的文件的 import 上下文【严格】解析目标文本。
		fu := p.typeDeclFile[cur]
		var next TypeKey
		var ambiguous bool
		if fu != nil {
			next, ambiguous = p.ResolveAliasTarget(fu, sem.AliasTo)
		} else {
			// 兜底：无声明文件时按当前别名所属包的包级视图严格解析。
			next, ambiguous = p.resolveAliasTargetInPackage(cur.Package, sem.AliasTo)
		}
		if ambiguous || next == (TypeKey{}) {
			return cur // 目标无法严格解析为类型身份，停在别名节点
		}
		cur = next
	}
}

// resolveAliasTargetInPackage 在指定包级视图下严格解析别名目标（无 FileUnit 时的
// 退化路径）。限定名走包 import 合并视图；裸名仅当前包自身声明；不启用全局兜底。
func (p *Project) resolveAliasTargetInPackage(pkgPath, expr string) (key TypeKey, ambiguous bool) {
	if p == nil || expr == "" {
		return TypeKey{}, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerForPkgStrict(pkgPath, expr)
	if ambiguous || owner == nil || bare == "" {
		return TypeKey{}, ambiguous
	}
	return TypeKey{Package: owner.Path, Name: bare}, false
}

// rebuildTypeSemantics 在 Link 阶段一次性重建全项目类型语义缓存。
// 遍历 typeOwners（类型名 → 全部声明包），为每个 (pkg, type) 身份构建投影。
// 只调用内部 collectTypeSemantics，不走公开 API，避免与 Link 互相重入。
func (p *Project) rebuildTypeSemantics() {
	if p == nil {
		return
	}
	p.typeSemantics = map[TypeKey]*TypeSemantics{}
	p.typeDeclFile = map[TypeKey]*FileUnit{}
	for typeName, owners := range p.typeOwners {
		for _, pkg := range owners {
			if pkg == nil {
				continue
			}
			key := TypeKey{Package: pkg.Path, Name: typeName}
			p.typeSemantics[key] = buildTypeSemantics(pkg, key)
			// 记录声明文件（同名类型被多文件声明时取首个，确定性）。
			if p.typeDeclFile[key] == nil {
				p.typeDeclFile[key] = declaringFileOf(pkg, typeName)
			}
		}
	}
}

// declaringFileOf 返回 pkg 中首个声明 typeName 的 FileUnit。
func declaringFileOf(pkg *Package, typeName string) *FileUnit {
	if pkg == nil {
		return nil
	}
	for _, fu := range pkg.Files {
		if fu == nil || fu.Root == nil {
			continue
		}
		found := false
		frontWalk(fu.Root, func(n *Node) bool {
			if n.Kind == NType {
				if tv, ok := n.View.(*TypeView); ok && tv.Name != nil && tv.Name.Name == typeName {
					found = true
					return false
				}
			}
			return true
		})
		if found {
			return fu
		}
	}
	return nil
}

// buildTypeSemantics 从 owner 包的 FrontendContext AST 构建单个类型的语义投影
// （TypeSemanticsOf 的原遍历实现，下沉为 Link 阶段的内部构建函数）。
// 调用方 rebuildTypeSemantics 已从 typeOwners 枚举 (pkg,type)，pkg 必然声明该类型。
func buildTypeSemantics(pkg *Package, key TypeKey) *TypeSemantics {
	if pkg == nil {
		return nil
	}
	sem := &TypeSemantics{
		Key:     key,
		Kind:    "other",
		Fields:  map[string]string{},
		Methods: map[string]*MethodSemantics{},
	}
	for _, fu := range pkg.Files {
		if fu == nil || fu.Root == nil {
			continue
		}
		collectTypeSemantics(fu, key.Name, sem)
	}
	return sem
}

// collectTypeSemantics 从单个 FileUnit 的 AST 抽取名为 typeName 的类型语义，
// 合并进 sem。多个文件可对同一类型贡献不同成员（接口方法/具名方法分文件声明）。
func collectTypeSemantics(fu *FileUnit, typeName string, sem *TypeSemantics) {
	src := fu.Src
	if src == "" && fu.FE != nil {
		src = fu.FE.Source
	}
	frontWalk(fu.Root, func(n *Node) bool {
		switch n.Kind {
		case NType:
			tv, ok := n.View.(*TypeView)
			if !ok || tv.Name == nil || tv.Name.Name != typeName {
				return true
			}
			kind := tv.Kind
			if kind == "" {
				kind = "alias"
			}
			if sem.Kind == "other" || kind == "struct" || kind == "interface" {
				sem.Kind = kind
			}
			// 字段类型：统一 compiler.Print（与 gxcore 结构化投影逐字节同口径）。
			// 多名字字段（A, B int）由 FieldView.Names 逐个映射到同一类型（评审
			// 第 5 轮 P1-3）；Names 为空时回退单 Name，兼容手工构造的 AST。
			for _, f := range tv.Fields {
				fv, ok := f.View.(*FieldView)
				if !ok || fv.Type == nil {
					continue
				}
				t := strings.TrimSpace(Print(fv.Type))
				if t == "" {
					continue
				}
				names := fv.Names
				if len(names) == 0 && fv.Name != nil {
					names = []*Node{fv.Name}
				}
				for _, nm := range names {
					if nm != nil && nm.Name != "" {
						sem.Fields[nm.Name] = t
					}
				}
			}
			// 别名目标：从 Underlying 子树打印；纯别名（type A = B）时非空。
			if kind == "alias" && tv.Underlying != nil {
				if t := strings.TrimSpace(Print(tv.Underlying)); t != "" && sem.AliasTo == "" {
					sem.AliasTo = t
				}
			}
			// 接口方法：NMethod 散叶，签名走 token 权威实现。
			for _, m := range tv.Methods {
				if m == nil || m.Name == "" {
					continue
				}
				s, e := nodeByteRange(m)
				sig := MethodSignature(src, s, e, m.Name)
				// 【评审第 13 轮 P1-①】跨包可见性统一走 IsExportedName（大写 OR pub），
				// 不再只看 pub 修饰符——否则大写方法在 IDE 侧无法跨包导航。
				sem.addMethod(&MethodSemantics{
					Name: m.Name, Sig: sig, Pub: IsExportedName(m.Name, nodeIsPub(m)),
					Recv: sem.Key, Iface: true, NodeOf: m,
				})
			}
		case NFunc:
			fv, ok := n.View.(*FuncView)
			if !ok || fv.Recv == nil || fv.Name == nil || fv.Name.Name == "" {
				return true
			}
			recv := receiverTypeName(fv.Recv, src)
			if recv != typeName {
				return true
			}
			// 具名方法签名：结构化投影优先，缺口回退 token 权威实现。
			sig := MethodSignatureOfFuncView(fv)
			if sig == "" {
				s, e := nodeByteRange(n)
				sig = MethodSignature(src, s, e, fv.Name.Name)
			}
			sem.addMethod(&MethodSemantics{
				Name: fv.Name.Name, Sig: sig, Pub: IsExportedName(fv.Name.Name, nodeIsPub(n)),
				Recv: sem.Key, Iface: false, NodeOf: n,
			})
		}
		return true
	})
}

// addMethod 收集方法语义。规则与 Project.Link 的重复声明处理严格一致（kept
// first，评审第 5 轮 P1-4）：同名方法只保留首次遇到的声明，后来的重复声明不
// 覆盖——杜绝「Lookup 返回首个 Binding、TypeSemanticsOf 却返回后者」的分裂。
// 接口方法与具名方法若有同名（异常形态）同样按首次遇到的保留，不因 Sig 非空
// 而悄悄覆盖。
func (sem *TypeSemantics) addMethod(m *MethodSemantics) {
	if m == nil || m.Name == "" {
		return
	}
	if _, exists := sem.Methods[m.Name]; exists {
		return
	}
	sem.Methods[m.Name] = m
}

// nodeByteRange 返回节点覆盖的 [start,end) 字节区间（下探带 Tok 的叶）。
// 与 gxcore.frontByteRange 同口径：声明节点 Tok 常为零值，必须下探。
func nodeByteRange(n *Node) (int, int) {
	start, end := -1, -1
	frontWalk(n, func(c *Node) bool {
		if c == nil {
			return true
		}
		if c.Tok.Pos.Offset >= 0 && c.Text() != "" {
			s := c.Tok.Pos.Offset
			e := s + len(c.Text())
			if start < 0 || s < start {
				start = s
			}
			if e > end {
				end = e
			}
		}
		return true
	})
	return start, end
}

// nodeIsPub 判断声明是否带 pub 修饰符：优先读 IsPub 标注，退化查子树修饰符叶。
// 与 gxcore.frontIsPub 同口径。
func nodeIsPub(n *Node) bool {
	if n == nil {
		return false
	}
	if n.IsPub {
		return true
	}
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name == "pub" {
			return true
		}
	}
	return false
}

// ReceiverTypeNameOf 从 receiver 括号的结构化子树投影接收者核心类型名
// （去变量名/指针/泛型）。这是接收者类型名提取的唯一权威出口，供 compiler
// 语义投影与 gxcore 索引共用，消除两处重复的 token 重扫逻辑。
//
// receiver 括号由 parseParenGroup 建成 NParen，内部已含类型子树
// （parseTypeSafe 产出 NIdent/NPtrType/NSelector）：
//   - 具名/blank：`(t T)` / `(_ T)` / `(t *T)` —— 首个显著节点是变量名，取其后第一个类型节点
//   - 匿名：`(T)` / `(*T)` —— 唯一显著节点即类型
//
// 取到类型节点后用 TypeOf().String() + CoreTypeText 归一，得到可查表的核心类型名。
// 结构不完整（手工构造/降级树）时返回空串，由 receiverTypeName 回退 token 路径。
func ReceiverTypeNameOf(recv *Node) string {
	if recv == nil || recv.Kind != NParen {
		return ""
	}
	var sig []*Node
	for _, c := range recv.Children {
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && (c.Tok.Text == "(" || c.Tok.Text == ")") {
			continue
		}
		sig = append(sig, c)
	}
	var typeNode *Node
	if len(sig) == 1 {
		// 匿名 receiver：(T) / (*T)，唯一显著节点即类型。
		if isTypeKind(sig[0].Kind) {
			typeNode = sig[0]
		}
	} else if len(sig) >= 2 {
		// 具名/blank receiver：(t T) / (_ T) / (t *T)，首个是变量名，
		// 取其后第一个类型节点（跳过可能的多余标点）。
		for i := 1; i < len(sig); i++ {
			if isTypeKind(sig[i].Kind) {
				typeNode = sig[i]
				break
			}
		}
	}
	if typeNode == nil {
		return ""
	}
	return CoreTypeText(TypeOf(typeNode).String())
}

// receiverTypeName 从 receiver 括号节点提取接收者类型名。
// 结构化投影优先；仅当 AST 结构不完整时回退 token 路径（兼容手工构造树）。
func receiverTypeName(recv *Node, src string) string {
	if name := ReceiverTypeNameOf(recv); name != "" {
		return name
	}
	s, e := nodeByteRange(recv)
	if s < 0 || e > len(src) || s >= e {
		return ""
	}
	toks := syntaxapi.New(src[s:e]).AllTokens()
	meaningful := make([]syntaxapi.Token, 0, len(toks))
	for _, t := range toks {
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		meaningful = append(meaningful, t)
	}
	// 形态：`(` ident(var) type-expr `)`。变量名为 '(' 后首个非 _ 的 Ident。
	varName := -1
	for i, t := range meaningful {
		if t.Kind == syntaxapi.Ident && t.Text != "_" {
			varName = i
			break
		}
	}
	if varName < 0 || varName+1 >= len(meaningful) {
		return ""
	}
	var typ strings.Builder
	for _, t := range meaningful[varName+1:] {
		if t.Text == ")" || t.Text == "{" {
			break
		}
		typ.WriteString(t.Text)
	}
	return CoreTypeText(typ.String())
}

// MethodSignatureOfFuncView 从结构化 FuncView 投影规范化签名 "(T1,T2)->R"，
// 与 token 版 MethodSignature 逐字节同口径。结构化信息不全时返回空串，由调用方
// 回退 token 路径。这是 gxcore.structuredMethodSignature 上移到 compiler 的统一出口。
func MethodSignatureOfFuncView(v *FuncView) string {
	if v == nil {
		return ""
	}
	params := make([]string, 0, len(v.ParamsList))
	for _, pv := range v.ParamsList {
		if pv.Type == nil {
			return ""
		}
		t := TypeOf(pv.Type).String()
		if t == "" {
			return ""
		}
		if pv.IsVariadic {
			t = "..." + t
		}
		params = append(params, t)
	}
	if v.Params == nil && len(v.ParamsList) == 0 {
		return ""
	}
	return FormatMethodSignature(params, ResultTextOfNode(v.Results))
}

// ResultTextOfNode 从 NResultList 投影结果类型文本（gxcore.structuredResultText
// 上移到 compiler 的统一出口）：单结果纯文本、多结果 "(a,b)"、无结果空串。
func ResultTextOfNode(results *Node) string {
	if results == nil {
		return ""
	}
	var parts []string
	for _, c := range results.Children {
		if t := TypeOf(c).String(); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return TypeOf(results).String()
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, ",") + ")"
}

// AliasTargetOf 从 `type A = B` 声明源码片段 [start,end) 提取别名目标文本 B；
// 无 '=' 返回空串（`type A int` 是定义新类型，不是别名）。
// 这是 gxcore.aliasTargetOf 上移到 compiler 的统一出口，供 Project 语义投影
// 与退化兜底共用，避免 gxcore 再维护第二套 token 提取。
func AliasTargetOf(src string, start, end int) string {
	if start < 0 || end > len(src) || start >= end {
		return ""
	}
	toks := syntaxapi.New(src[start:end]).AllTokens()
	for i, t := range toks {
		if t.Text == "=" && i+1 < len(toks) {
			var b strings.Builder
			for _, nt := range toks[i+1:] {
				if nt.Kind == syntaxapi.Newline {
					break
				}
				b.WriteString(nt.Text)
			}
			return strings.TrimSpace(b.String())
		}
	}
	return ""
}
