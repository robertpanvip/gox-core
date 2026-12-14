package gxcore

// workspace.go —— 跨文件语义门面（docs/24 §10.9）。
//
// 单个 Query 绑定一份源码、一套词法作用域。真实工程里同包符号跨文件引用：
// 文件 A 声明 `func helper()`，文件 B 调用 `helper()`。要让 Definition/References/
// Rename 跨文件工作，本文件把「同包」的多份文档拼接成一份虚拟源码，
// 在其上建单个 Query，再把查询结果（全局行号）映射回各自的 (uri, 局部行号)。
//
// 为什么拼接可行：syntax.Bind 的词法作用域引擎把拼接后所有 binding 放进同一个
// 包作用域（多份 `package main` clause 不影响），ResolveAt 因此能解析到别的文件里
// 声明的包级符号；同名局部变量仍按各自函数/块作用域隔离（遮蔽正确）。这复用
// Query/Analyze 的全部精确边逻辑，不新造一套跨文件符号表，也不做按名全局扫描。
//
// 包隔离：不同 package 的文档各自建组、各自查询，绝不合并——避免把 main 与 foo
// 两个包的文件拼成一个作用域产生误解析。

import (
	"sort"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// FileLoc 是一个带文件归属的位置（0 基 line + 0 基 UTF-8 字节列）。
type FileLoc struct {
	URI   string
	Line  int // 文件内 0 基行
	Col   int // 0 基 UTF-8 字节列
	UTF16 int // 文件内 0 基 UTF-16 code unit 偏移（PSI Snapshot 消费）
}

// FileRange 是带文件归属的半开区间。
type FileRange struct {
	Start FileLoc
	End   FileLoc
}

// FileDef 是一次跨文件定义查询结果。
type FileDef struct {
	Loc  FileLoc
	End  FileLoc
	Name string
	Role SymbolRole
}

// FileRenameTarget 是一次跨文件重命名目标：声明 + 全部精确引用（均带文件归属）。
type FileRenameTarget struct {
	Name      string
	DeclRange FileRange
	RefRanges []FileRange
}

// WSDoc 是工作区中的一份文档。
type WSDoc struct {
	URI        string
	Src        string
	ImportPath string // 可选：文档所属包的完整 import 路径（IDE 提供），用于同名包精确分组/解析
}

// wsFile 记录一份文档在拼接源码中的位置。
type wsFile struct {
	uri      string
	srcLines []int // 该文件各行的首字节偏移（文件内）
	offBase  int   // 该文件第 0 字节在拼接源码中的全局字节偏移
}

// pubDecl 是一个包导出的 pub 声明锚点（供跨包 selector 解析）。
type pubDecl struct {
	pkg      string     // 声明所属 package 名
	identity string     // 声明所属 group identity（完整 import 路径或包名）
	name     string     // 导出原名（GX 侧小写）
	anchor   int        // 名字锚点在拼接源码中的字节偏移
	nameEnd  int        // 名字锚点末尾字节偏移
	fileLoc  FileLoc    // 声明位置（带 URI/UTF-16）
	endLoc   FileLoc    // 声明末尾位置
	role     SymbolRole // 声明符号类别
}

// wsGroup 是一个 package 内所有文档组成的联合查询单元。
type wsGroup struct {
	pkg         string     // 该组的 package 声明名
	identity    string     // 该组身份（完整 import 路径或 package 名）= Workspace map key
	w           *Workspace // 反向指针，供 import 路径精确解析
	q           *Query
	src         string  // 拼接源码（供 UTF-16 偏移换算）
	docs        []WSDoc // 原始单文档（按拼接顺序），供 go/types 权威层按单文档降级
	files       []wsFile
	fileIndex   map[string]int
	globalStart []int               // 全局行号 → 该行首字节偏移（= q.lineStart）
	pubDecls    map[string]*pubDecl // 导出原名 → 声明锚点（跨包 selector 解析）
	dotImports  []string            // . 导入路径列表（裸名跨包解析）
}

func (g *wsGroup) globalOffset(uri string, line, byteCol int) (int, bool) {
	fi, ok := g.fileIndex[uri]
	if !ok {
		return -1, false
	}
	f := &g.files[fi]
	if line < 0 || line >= len(f.srcLines) || byteCol < 0 {
		return -1, false
	}
	lo := f.srcLines[line] + byteCol
	if line+1 < len(f.srcLines) && lo >= f.srcLines[line+1] {
		return -1, false
	}
	return f.offBase + lo, true
}

func (g *wsGroup) fileLoc(off int) FileLoc {
	fi := -1
	for i := range g.files {
		if g.files[i].offBase <= off {
			fi = i
		} else {
			break
		}
	}
	if fi < 0 {
		return FileLoc{}
	}
	f := &g.files[fi]
	local := off - f.offBase
	li := sort.Search(len(f.srcLines), func(i int) bool { return f.srcLines[i] > local }) - 1
	if li < 0 {
		li = 0
	}
	// 文件内 UTF-16 偏移 = 全局 UTF-16 - 该文件起点的全局 UTF-16。
	utf16 := utf16At(g.src, off) - utf16At(g.src, f.offBase)
	return FileLoc{URI: f.uri, Line: li, Col: local - f.srcLines[li], UTF16: utf16}
}

// fileUnitAt 把拼接 AST 中的全局偏移 off 映射到 Project 的 FileUnit，供
// 带文件上下文的语义委托（评审第 6 轮 P1-2）使用。g.identity == Project 包路径，
// 文件的 URI 即 AddParsedFile 时的 FileUnit.Path。
func (g *wsGroup) fileUnitAt(off int) *compiler.FileUnit {
	if g == nil || g.w == nil || g.w.project == nil {
		return nil
	}
	loc := g.fileLoc(off)
	if loc.URI == "" {
		return nil
	}
	return g.w.project.FileUnit(g.identity, loc.URI)
}

func (g *wsGroup) fileLocByte(l Loc) FileLoc {
	if l.Line < 0 || l.Line >= len(g.globalStart) {
		return FileLoc{}
	}
	return g.fileLoc(g.globalStart[l.Line] + l.Col)
}

func (g *wsGroup) fileRangeByte(r Range) FileRange {
	return FileRange{Start: g.fileLocByte(r.Start), End: g.fileLocByte(r.End)}
}

func (g *wsGroup) definition(uri string, line, byteCol int) *FileDef {
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	l := g.q.lineCol(off)
	d := g.q.Definition(l.Line, l.Col)
	if d == nil {
		return nil
	}
	return &FileDef{Loc: g.fileLocByte(d.Loc), End: g.fileLocByte(d.End), Name: d.Name, Role: d.Role}
}

func (g *wsGroup) references(uri string, line, byteCol int) []FileRange {
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	l := g.q.lineCol(off)
	refs := g.q.References(l.Line, l.Col)
	if refs == nil {
		return nil // 未解析符号（std/外部）：透传 nil 让调用方回退类型图
	}
	out := make([]FileRange, 0, len(refs))
	for _, r := range refs {
		out = append(out, g.fileRangeByte(r))
	}
	return out
}

func (g *wsGroup) renameTarget(uri string, line, byteCol int) *FileRenameTarget {
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	l := g.q.lineCol(off)
	rt := g.q.RenameTargetAt(l.Line, l.Col)
	if rt == nil {
		return nil
	}
	out := &FileRenameTarget{Name: rt.Name, DeclRange: g.fileRangeByte(rt.DeclRange)}
	for _, r := range rt.RefRanges {
		out.RefRanges = append(out.RefRanges, g.fileRangeByte(r))
	}
	return out
}

// Workspace 是按 package 分组的多文档跨文件查询门面。非并发安全。
type Workspace struct {
	groups       map[string]*wsGroup     // identity → group
	byURI        map[string]string       // uri → identity
	types        map[string]*wsTypeIndex // identity → 类型/方法索引
	byImportPath map[string]*wsGroup     // 完整 import 路径 → group（同名包精确解析）

	// authority 是 go/types 类型权威层（懒加载、并发安全、可选）。
	// 仅 implements 等需要真实类型身份的场景消费；不可用/失败时安全回退轻量图。
	authority *typeAuthority

	// project 是项目级语义事实的权威（P1-1）。由同一批文档的单文件 FE 构建，
	// 与编辑器索引（pubDecls/wsTypeIndex）共享解析产物。跨包符号的"是否导出"
	// 等语义判定以 Project 为准；编辑器锚点/坐标映射仍由 Workspace 持有。
	project *compiler.Project

	// docs 保存当前工作区的文档集合（同 URI 以最后一份为准，保持插入顺序）。
	// UpdateDocument 就地更新某文档源码后同步派生状态，保证 Project 语义权威
	// 与编辑器索引严格同源、无旧锚点/旧类型缓存残留。
	docs []WSDoc

	// 以下三项是 rebuild 的解析产物缓存，供单文档增量（UpdateDocument）复用：
	// 未改动文档的单文件 FE 不重复 Parse，仅重新解析改动文档、重建改动包。
	// 轮廓不变（身份/import/导出集合）时走增量，否则全量 rebuild（见 tryIncrementalUpdate）。
	metaByURI map[string]singleFileMeta // uri → 单文件解析元数据（含 FE）
	pkgOrder  []string                  // identity 构建顺序
	pkgDocs   map[string][]WSDoc        // identity → 文档（拼接顺序）
}

// Project 返回本工作区的项目级语义权威（跨文件/跨包符号、导入、类型成员）。
// 供 LSP/WASM/CLI 消费统一的语义事实，无需另建一套项目模型。
func (w *Workspace) Project() *compiler.Project {
	if w == nil {
		return nil
	}
	return w.project
}

// NewWorkspace 按 package 声明分组、组内按给定顺序拼接文档建工作区。
// 同 URI 以最后一份为准；空输入返回非 nil（查询全 miss）。
func NewWorkspace(docs []WSDoc) *Workspace {
	w := &Workspace{}
	w.rebuild(docs)
	return w
}

// rebuild 从 docs 重新构建工作区的全部派生状态：Project 语义权威、按包分组的
// Query、pubDecls 锚点、wsTypeIndex 镜像与 authority 类型图。NewWorkspace 与
// UpdateDocument 共用此单一构建路径，确保初始化与增量更新结果逐字段同源，
// 不会出现两套语义解释。调用方持有的旧 *wsGroup / *typeDeclInfo / *pubDecl
// 指针在 rebuild 后应视为失效（原地新建，旧对象随 GC 释放，无残留缓存）。
func (w *Workspace) rebuild(docs []WSDoc) {
	byURI := map[string]int{}
	ordered := make([]WSDoc, 0, len(docs))
	for _, d := range docs {
		if i, ok := byURI[d.URI]; ok {
			ordered[i] = d
		} else {
			byURI[d.URI] = len(ordered)
			ordered = append(ordered, d)
		}
	}
	w.docs = ordered
	// P2-D：每份源码只 Parse 一次，一次提取 package 名与 dot imports。
	// 解析产物缓存到 w.metaByURI/pkgOrder/pkgDocs，供单文档增量复用。
	w.metaByURI = make(map[string]singleFileMeta, len(ordered))
	w.pkgOrder = []string{}
	w.pkgDocs = map[string][]WSDoc{}
	w.byURI = map[string]string{}
	for _, d := range ordered {
		meta := scanSingleFileMeta(d.Src)
		w.metaByURI[d.URI] = meta
		id := d.ImportPath
		if id == "" {
			id = meta.pkg
		}
		if _, ok := w.pkgDocs[id]; !ok {
			w.pkgOrder = append(w.pkgOrder, id)
		}
		w.pkgDocs[id] = append(w.pkgDocs[id], d)
		w.byURI[d.URI] = id
	}
	// 从缓存的解析产物重建全部语义权威与编辑器索引（Project 全量重链，零额外 Parse）。
	w.buildDerived()
}

// buildDerived 从 w.metaByURI/w.pkgOrder/w.pkgDocs/w.byURI 重建全部派生状态：
// Project 语义权威、按包 Query、pubDecls 锚点、wsTypeIndex 与 authority。
// NewWorkspace 全量 rebuild 与单文档增量都走此函数，确保语义权威与编辑器索引
// 始终逐字段同源。所有 FE 来自缓存，本函数自身不触发任何 Parse。
func (w *Workspace) buildDerived() {
	w.groups = map[string]*wsGroup{}
	w.types = map[string]*wsTypeIndex{}
	w.byImportPath = map[string]*wsGroup{}
	// authority 是绑定 w 的 go/types 类型图缓存；重建时换新，避免 implements /
	// MethodSignature 命中更新前的陈旧结果。
	w.authority = newTypeAuthority(w)
	w.project = compiler.NewProject()
	for _, d := range w.docs {
		id := w.byURI[d.URI]
		// 复用同一棵解析树加入 Project（零额外 Parse）。
		w.project.AddParsedFile(id, d.URI, w.metaByURI[d.URI].FE)
	}
	// Project 建跨包/跨文件语义关联（包级 scope、导出表、import、类型成员）。
	w.project.Link()
	for _, id := range w.pkgOrder {
		g := buildGroupWithMeta(w.metaByURI, w.pkgDocs[id])
		g.identity = id
		g.w = w
		// 导出锚点依赖 identity + 已 Link 的 Project 权威，故在 identity 之后构建。
		g.buildPubDecls(w.project)
		for _, d := range g.pubDecls {
			d.identity = id
		}
		w.groups[id] = g
		w.types[id] = buildTypeIndex(g)
		// 完整 import 路径登记（同名包声明下仍可精确区分）。
		if ip := w.pkgDocs[id][0].ImportPath; ip != "" {
			w.byImportPath[ip] = g
		}
	}
}

// UpdateDocument 就地更新 uri 对应文档的源码，并同步重建 Project 语义权威与
// Workspace 编辑器索引。这是编辑器运行期的文档更新入口（对应 LSP didChange），
// 与"构造一个新 Workspace"的区别在于：workspace 实例身份不变，外部持有的
// *Workspace 引用继续有效，而内部派生状态全部刷新。
//
// 【性能路径：包级增量 + 全量回退】当改动文档的身份轮廓（package 名、import
// 集合、顶层导出集合）与 identity 均不变时，走增量：只重解析该文档（1 次 FE）、
// 只重建该包的 Query/pubDecls/typeIndex，其余包的锚点全部复用；Project 始终
// 全量重链（复用缓存 FE，零额外 Parse），保证语义权威唯一。轮廓或身份变化
// （新增导出、改 import、改 package 名等）则回退全量 rebuild。增量结果与全量
// 逐字段等价由 workspace_incremental_test.go 的对拍测试锁定。
//
// 语义一致性保证：无论增量还是回退，四查（Definition/Hover/References/Rename）
// 都读取同一份 Project 类型身份与同一批锚点；pub 变化、import 目标变化、类型
// 删除、同名类型歧义均即时反映，旧锚点/旧类型图随重建一起释放，零陈旧缓存。
//
// 【阶段 1 无变化短路】源码字节相同时直接返回，不触发 rebuild。Doc 未变则
// Project 语义与全部编辑器索引（Query/pubDecls/wsTypeIndex/authority）必然等价，
// 重算纯属浪费。编辑器常在光标移动/自动保存时重发同文本 didChange，短路可
// 消除这类无效的全量重建。语义安全的依据：rebuild 的全部派生状态都只依赖 docs，
// docs 未变则派生状态逐字段不变；旧的 *wsGroup 等指针仍然有效，无需失效。
//
// 返回值：uri 不存在返回 false；存在（含源相同短路）返回 true。
func (w *Workspace) UpdateDocument(uri, src string) bool {
	if w == nil {
		return false
	}
	idx, found := -1, false
	for i := range w.docs {
		if w.docs[i].URI == uri {
			idx, found = i, true
			break
		}
	}
	if !found {
		return false
	}
	// 无变化短路：源码相同则语义与位置索引全部等价，无需重建。
	if w.docs[idx].Src == src {
		return true
	}
	// 【阶段 2 包级增量】身份轮廓（package 名 / import 集合 / 顶层导出集合）
	// 不变时只重解析改动文档、只重建改动包；前提不满足则回退全量 rebuild。
	if w.tryIncrementalUpdate(idx, uri, src) {
		return true
	}
	w.docs[idx].Src = src
	w.rebuild(w.docs)
	return true
}

// groupForImportPath 把 import 路径解析到 group。
//
// 【评审第 13 轮 P1-③】解析规则不再由 Workspace 自行实现（旧实现直接用
// w.groups[路径末段] 猜包，既不判歧义也不确认 package 声明名），改为消费
// compiler.Project.ResolveImportTarget 的权威结果：完整路径精确 + 末段按
// package 声明名唯一匹配 + 多包同名判歧义。Workspace 只负责把返回的 *Package
// 按 Path 映射回 wsGroup（纯位置索引），不再解释 import 语义。
//
// 对未建模到 Project 的路径（如 std/外部包）返回 nil——它们本就没有对应 group。
func (w *Workspace) groupForImportPath(path string) *wsGroup {
	if w == nil || w.project == nil || path == "" {
		return nil
	}
	pkg, ambiguous := w.project.ResolveImportTarget(path)
	if ambiguous || pkg == nil {
		return nil
	}
	return w.groups[pkg.Path]
}

// singleFileMeta 是单份源码一次 Parse 提取的元数据（P2-D）。
// FE 保留完整前端上下文，供 Project 复用同一棵树（P1-1：Workspace 与 Project
// 共享解析产物，不再各解析一次）。
type singleFileMeta struct {
	pkg        string                    // package 声明名；取不到为空
	dotImports []string                  // . 导入路径列表
	FE         *compiler.FrontendContext // 唯一解析上下文（Root + Resolver + Source）
}

// scanSingleFileMeta 对单份源码 Parse 一次，一次提取 package 名与 dot imports，
// 并保留完整 FE 供 Project 复用。旧实现 packageNameOf 与 buildGroup 各 Parse 一次，
// 这里合并为一次（2N → N）；P1-1 起 Project 直接复用此 FE，不产生第 N+1 次 Parse。
func scanSingleFileMeta(src string) singleFileMeta {
	fe := compiler.ParseContext(src)
	root := fe.Root
	m := singleFileMeta{FE: fe}
	frontWalk(root, func(n *compiler.Node) bool {
		if n.Kind == compiler.NPackage && m.pkg == "" {
			frontWalk(n, func(c *compiler.Node) bool {
				if c.Kind == compiler.NIdent && c.Name != "" {
					m.pkg = c.Name
					return false
				}
				return true
			})
			return false
		}
		return true
	})
	m.dotImports = frontDotImportPaths(root)
	return m
}

// packageNameOf 从源码提取 package 声明名；取不到返回空串（归为同组）。
// 保留为独立工具（其它包/测试可能调用）；NewWorkspace 已改用 scanSingleFileMeta 一次提取。
func packageNameOf(src string) string {
	return scanSingleFileMeta(src).pkg
}

// buildGroupWithMeta 把同包文档拼接成一个联合 Query，并建立偏移映射。
// metaByURI 含每份文档预先一次 Parse 得到的元数据，避免重复 Parse。
func buildGroupWithMeta(metaByURI map[string]singleFileMeta, docs []WSDoc) *wsGroup {
	pkg := ""
	if len(docs) > 0 {
		pkg = metaByURI[docs[0].URI].pkg
	}
	g := &wsGroup{pkg: pkg, docs: docs, files: make([]wsFile, 0, len(docs)), fileIndex: map[string]int{}, pubDecls: map[string]*pubDecl{}}
	var joined []byte
	line := 0
	for _, d := range docs {
		g.dotImports = append(g.dotImports, metaByURI[d.URI].dotImports...)
		fl := wsFile{uri: d.URI, srcLines: []int{0}}
		for i := 0; i < len(d.Src); i++ {
			if d.Src[i] == '\n' {
				fl.srcLines = append(fl.srcLines, i+1)
			}
		}
		if len(joined) > 0 {
			joined = append(joined, '\n')
			line++
		}
		fl.offBase = len(joined)
		g.fileIndex[d.URI] = len(g.files)
		g.files = append(g.files, fl)
		joined = append(joined, d.Src...)
		line += len(fl.srcLines)
	}
	g.src = string(joined)
	g.q = NewQuery(g.src)
	g.globalStart = g.q.lineStart
	return g
}

// buildPubDecls 扫描联合 AST，收集导出声明，建立"导出原名 → 声明锚点"索引。
// 这是跨包 selector（pkg.Sym）解析的目标表：被导入方的导出声明才对导入方可见。
// 名字锚点取声明节点的 NIdentExpr 子节点（安放跳转/rename 区间）。
//
// 【评审第 13 轮 P1-①② / 第 14 轮 P1】导出语义以 compiler.Project 为唯一权威，
// 且只从【AST 结构】界定"包级声明"，不靠名字猜测节点身份：
//   - 导出判定统一走 compiler.IsExportedName（大写 OR pub），与 Project 同口径，
//     修复"大写导出（无 pub）无法跨包导航"；
//   - 同名声明 kept-first（与 Project.Link 一致），不再用后者覆盖前者，保证
//     Definition/References/Rename 与 Project.Export 指向同一声明；
//   - 【第 14 轮 P1 核心】只扫描 root 的直接子层声明节点（顶层 funcs/types/vars/
//     enums/consts），不再 frontWalk 递归整棵树。函数体内的局部大写变量、类型
//     内部的字段/方法是子节点，不会被混入包级 pubDecls。这修复了"局部变量恰好
//     与顶层导出同名，靠 Lookup/Export 名字校验仍会通过并抢占锚点"的漏洞——
//     节点是不是包级声明，必须由 AST 层级决定，不能由名字在导出表中存在推断。
//   - Project 已建模该包时仍用 Export 做权威导出校验（结构限定 + 语义权威双保险）；
//     无 Project 的手工树回退到统一规则。
//
// 【评审第 15 轮】pubDecls 只存【包级导出符号】。方法（具名 receiver 的 NFunc、
// 接口内 NMethod）是类型成员语义，归属 TypeSemantics/typeIndex，不属于包级符号：
// 两个不同类型可有同名方法（User.Ping / Admin.Ping），用方法名做 pubDecls 的 key
// 无法区分、kept-first 只会保留一个，且包别名补全 m. 会错误列出方法名。方法身份
// 由 AST 结构判定——NFunc 的 FuncView.Recv != nil 即具名 receiver 方法；NMethod
// 已被 isTopLevelDeclKind 白名单排除。方法的四查继续走 resolveMethodCall 的类型图。
func (g *wsGroup) buildPubDecls(project *compiler.Project) {
	if g.q == nil || g.q.root == nil {
		return
	}
	// 只遍历顶层声明节点，绝不递归进函数体 / 类型内部。
	for _, n := range g.q.root.Children {
		if !isTopLevelDeclKind(n.Kind) {
			continue
		}
		// 方法不是包级符号：具名 receiver 的 NFunc 由 FuncView.Recv 从结构上排除。
		// 不靠名字判断——同名方法属于不同接收者类型，名字无法区分身份。
		// 【评审第 16 轮 P1·fail-closed】View 约定：ParseContext→parseOnly→annotate
		// 无条件投影整棵树，projectFunc 对 NFunc 总返回非 nil *FuncView，故正常路径
		// ok 必为 true。但这里刻意失败关闭：View 缺失/投影异常（!ok）时也不把它当
		// 普通函数收进包级表，避免未来解析器变更导致方法悄悄混入 pubDecls。
		if n.Kind == compiler.NFunc {
			fv, ok := n.View.(*compiler.FuncView)
			if !ok || fv.Recv != nil {
				continue
			}
		}
		leaf := frontNameLeaf(n)
		if leaf == nil || leaf.Name == "" {
			continue
		}
		name := leaf.Name
		// 权威导出判定：统一规则（大写 OR pub）。
		if !compiler.IsExportedName(name, frontIsPub(n)) {
			continue
		}
		// 若 Project 已建模该包，导出语义以 Project 权威导出表为准。
		if project != nil && g.identity != "" {
			if project.Export(g.identity, name) == nil {
				continue
			}
		}
		// kept-first：同名声明保留第一个，与 Project.Link 的 duplicate kept first 一致。
		if _, exists := g.pubDecls[name]; exists {
			continue
		}
		start, end, ok := frontNameRange(n)
		if !ok {
			continue
		}
		g.pubDecls[name] = &pubDecl{
			pkg:     g.pkg,
			name:    name,
			anchor:  start,
			nameEnd: end,
			fileLoc: g.fileLoc(start),
			endLoc:  g.fileLoc(end),
			role:    frontDeclRole(n.Kind),
		}
	}
}

// isTopLevelDeclKind 判断节点是否为可出现在包顶层的声明。只用于 buildPubDecls
// 的结构限定，确保函数体局部变量、类型内部字段/方法不会被当成包级导出声明。
func isTopLevelDeclKind(k compiler.NodeKind) bool {
	switch k {
	case compiler.NFunc, compiler.NVar, compiler.NType, compiler.NEnum, compiler.NConst:
		return true
	}
	return false
}

func (w *Workspace) groupFor(uri string) *wsGroup {
	pkg, ok := w.byURI[uri]
	if !ok {
		return nil
	}
	return w.groups[pkg]
}

// Definition 定义查询：先同包精确边，未命中再试跨包 selector（pkg.Sym）。
func (w *Workspace) Definition(uri string, line, byteCol int) *FileDef {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	// 方法调用优先走类型图：本地符号表可能按方法名误解析到同名的其他函数。
	if d := w.methodDefinition(uri, line, byteCol); d != nil {
		return d
	}
	if d := g.definition(uri, line, byteCol); d != nil {
		// 防御：查询命中外层声明但光标标识符并非该声明名时（未解析节点），
		// 优先尝试点导入裸名，避免误跳到外层函数/变量。
		if off, ok := g.globalOffset(uri, line, byteCol); ok {
			if name, _, _, isIdent := bareIdentAt(g.src, off); isIdent && name != d.Name {
				if dd := w.dotDefinition(uri, line, byteCol); dd != nil {
					return dd
				}
			}
		}
		return d
	}
	if d := w.crossDefinition(uri, line, byteCol); d != nil {
		return d
	}
	if d := w.dotDefinition(uri, line, byteCol); d != nil {
		return d
	}
	return w.methodDefinition(uri, line, byteCol)
}

// References 引用查询：同包精确边 + （光标在 pub 声明上时）跨包 selector 引用。
// 光标未解析（nil）时再试 selector 侧跨包解析。
func (w *Workspace) References(uri string, line, byteCol int) []FileRange {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	// 方法调用点：直接返回类型图的精确调用点集合（本地符号表可能按名误匹配）。
	if mrefs := w.methodReferences(uri, line, byteCol); len(mrefs) > 0 {
		return mrefs
	}
	refs := g.references(uri, line, byteCol)
	if len(refs) == 0 {
		refs = w.crossReferences(uri, line, byteCol)
	}
	if len(refs) == 0 {
		refs = w.dotReferences(uri, line, byteCol)
	}
	// 从 pub 声明发起：补上所有导入方对该 selector / 点导入裸名 / 方法的引用。
	if off, ok := g.globalOffset(uri, line, byteCol); ok {
		if d := g.pubDeclAt(off); d != nil {
			for _, dg := range w.groups {
				refs = append(refs, dg.selectorRefsTo(d)...)
				refs = append(refs, dg.dotImportRefsTo(d)...)
			}
		}
		if mi := w.methodInfoAt(g, off); mi != nil {
			refs = append(refs, w.methodCallRefsTo(mi)...)
		}
	}
	return refs
}

// RenameTargetAt 重命名目标：同包精确边 + 跨包；光标在 pub 声明上时合并导入方 selector。
func (w *Workspace) RenameTargetAt(uri string, line, byteCol int) *FileRenameTarget {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	if mrt := w.methodRenameTarget(uri, line, byteCol); mrt != nil {
		return mrt
	}
	rt := g.renameTarget(uri, line, byteCol)
	if rt != nil {
		// 同 Definition 的防御：命中外层声明而光标标识符不同名时，点导入优先。
		if off, ok := g.globalOffset(uri, line, byteCol); ok {
			if name, _, _, isIdent := bareIdentAt(g.src, off); isIdent && name != rt.Name {
				if dotRT := w.dotRenameTarget(uri, line, byteCol); dotRT != nil {
					rt = dotRT
				}
			}
		}
	}
	if rt == nil {
		rt = w.crossRenameTarget(uri, line, byteCol)
	}
	if rt == nil {
		rt = w.dotRenameTarget(uri, line, byteCol)
	}
	if rt == nil {
		rt = w.methodRenameTarget(uri, line, byteCol)
	}
	if rt == nil {
		return nil
	}
	if off, ok := g.globalOffset(uri, line, byteCol); ok {
		if d := g.pubDeclAt(off); d != nil {
			for _, dg := range w.groups {
				rt.RefRanges = append(rt.RefRanges, dg.selectorRefsTo(d)...)
				rt.RefRanges = append(rt.RefRanges, dg.dotImportRefsTo(d)...)
			}
		}
		if mi := w.methodInfoAt(g, off); mi != nil {
			rt.RefRanges = append(rt.RefRanges, w.methodCallRefsTo(mi)...)
		}
	}
	return rt
}

// pubDeclAt 返回字节偏移 off 命中的 pub 声明锚点（供从声明侧查跨包引用）。
func (g *wsGroup) pubDeclAt(off int) *pubDecl {
	for _, d := range g.pubDecls {
		if d.anchor <= off && off < d.nameEnd {
			return d
		}
	}
	return nil
}

// Hover 跨文件悬停查询。
func (w *Workspace) Hover(uri string, line, byteCol int) *HoverResult {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	// 方法调用的类型信息走类型图：本地符号表可能按方法名误解析到同名函数。
	if ct := w.resolveMethodCall(g, off); ct != nil {
		mi := ct.info
		// 展示前缀用包名末段（samepkg 语义），签名主体由 go/types 底座给出真实
		// 参数/返回；底座失败（decided=false）回退空壳签名，零行为回归。
		prefix := "func (" + pkgFromImportPath(mi.recv.pkg) + "." + mi.recv.name + ") " + mi.name
		typeText := prefix + "()"
		if sig, decided := w.AuthorityMethodSignature(mi.recv, mi.name); decided && sig != "" {
			typeText = prefix + sig
		}
		return &HoverResult{
			Name:     mi.name,
			TypeText: typeText,
			Doc:      "方法 " + mi.name,
			Role:     mi.role,
		}
	}
	l := g.q.lineCol(off)
	return g.q.Hover(l.Line, l.Col)
}

// ---- 跨包 selector 解析（docs/24 §10.11，P6）--------------------------------
//
// 光标落在 selector 右侧（`imp.Sym`）时，本包作用域无该符号的声明：左侧别名
// 在 syntax.Bindings 中是 BkImport 绑定，带 ImportPath。经 importPath 末段
// 找到被导入 package 的 group，在其 pubDecls 表定位导出声明。这样跨包跳转/
// 查引用/重命名都复用同一套 import → 包 → pub 声明映射，不按名全局扫描。
//
// 边界：
//   - 只认真正的 selector（左侧是标识符 + `.`），且左侧能解析到 BkImport；
//     局部变量字段选择（`obj.field`）左侧非 import，不误判为跨包。
//   - 目标符号必须是被导入包的 pub 声明（pubDecls 表），私有符号对导入方不可见。
//   - 别名与默认包名都支持（ResolveAt 对二者都返回 BkImport）。

// crossTarget 是一次跨包 selector 解析的结果。
type crossTarget struct {
	group    *wsGroup // 声明所在的包 group
	decl     *pubDecl // 目标 pub 声明
	selStart int      // 光标侧 selector 名字在"消费方"拼接源码中的字节偏移
	selEnd   int
}

// selectorAt 从拼接源码字节偏移 off 处取 selector 名字与左侧别名。
// off 必须落在 selector 右侧标识符内；返回 (sel, alias, selStart, selEnd, ok)。
func selectorAt(src string, off int) (sel, alias string, selStart, selEnd int, ok bool) {
	if off < 0 || off >= len(src) || !isIdentByte(src[off]) {
		return "", "", 0, 0, false
	}
	s := off
	for s > 0 && isIdentByte(src[s-1]) {
		s--
	}
	e := off
	for e < len(src) && isIdentByte(src[e]) {
		e++
	}
	sel = src[s:e]
	// 向左跳过空格/空白找 '.'。
	j := s - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	if j < 0 || src[j] != '.' {
		return "", "", 0, 0, false
	}
	j--
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	ae := j + 1
	for j >= 0 && isIdentByte(src[j]) {
		j--
	}
	alias = src[j+1 : ae]
	return sel, alias, s, e, alias != ""
}

// pkgFromImportPath 取 import 路径末段为包名，去掉语义化版本后缀（/v2 等）。
func pkgFromImportPath(path string) string {
	base := path
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if len(base) >= 2 && base[0] == 'v' {
		all := true
		for i := 1; i < len(base); i++ {
			if base[i] < '0' || base[i] > '9' {
				all = false
				break
			}
		}
		if all {
			// /v2 这类版本段通常不是包名；退回到上一段。
			if i := strings.LastIndex(path[:len(path)-len(base)], "/"); i >= 0 {
				prev := path[i+1 : len(path)-len(base)-1]
				if prev != "" {
					return prev
				}
			}
		}
	}
	return base
}

// ---- 点导入（import . "path"）裸名解析 -------------------------------------
//
// syntax.Bindings 有意不为 `.` / `_` 导入建绑定（scope.go collectImportSpecs），
// 所以裸名 `doFoo()` 在 gxcore.Query 中无本地边。这里按源码 import 声明建立
// `. 导入路径 → 被导入包 group → pubDecls` 的映射：只认 pub 声明，多个点导入
// 暴露同名符号视为歧义不跳转；局部绑定（含短变量/参数/同包声明）优先，避免遮蔽。
// 这不是按名字全局扫描——候选表来自被导入包的导出声明，且必须存在显式点导入。

// bareIdentAt 取 off 所在标识符的原文与精确字节区间。
func bareIdentAt(src string, off int) (name string, start, end int, ok bool) {
	if off < 0 || off >= len(src) || !isIdentByte(src[off]) {
		return "", 0, 0, false
	}
	s := off
	for s > 0 && isIdentByte(src[s-1]) {
		s--
	}
	e := off
	for e < len(src) && isIdentByte(src[e]) {
		e++
	}
	return src[s:e], s, e, true
}

// prevNonSpaceIsDot 判断标识符左侧（跳过空白）是否为 '.'，用于排除 selector 右侧
// （`obj.doFoo` 的 doFoo 不是点导入裸名）。
func prevNonSpaceIsDot(src string, start int) bool {
	j := start - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
		j--
	}
	return j >= 0 && src[j] == '.'
}

// dotResolveAt 把当前 group 的字节偏移解析为点导入目标。
func (w *Workspace) dotResolveAt(uri string, line, byteCol int) *crossTarget {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	name, ss, se, ok := bareIdentAt(g.src, off)
	if !ok || prevNonSpaceIsDot(g.src, ss) {
		return nil
	}
	// 局部绑定优先：能解析到本地声明/参数/变量时不跨包（遮蔽语义）。
	if bd := g.q.Sema.bindings.ResolveAt(name, syntaxapi.Pos{Offset: ss}); bd != nil && bd.Kind != syntaxapi.BkImport {
		return nil
	}
	var found *pubDecl
	for _, path := range g.dotImports {
		tg := w.groupForImportPath(path)
		if tg == nil || tg == g {
			continue
		}
		d := tg.pubDecls[name]
		if d == nil {
			continue
		}
		// P1-1：导出语义以 Project 为权威（未建模包回退到 pubDecls 锚点）。
		if w.project != nil {
			if pkg := w.project.Package(tg.identity); pkg != nil && pkg.Export(name) == nil {
				continue
			}
		}
		if found != nil && found != d {
			return nil // 两个点导入导出同名：歧义，不跳转
		}
		found = d
	}
	if found == nil {
		return nil
	}
	return &crossTarget{group: g, decl: found, selStart: ss, selEnd: se}
}

func (w *Workspace) dotDefinition(uri string, line, byteCol int) *FileDef {
	ct := w.dotResolveAt(uri, line, byteCol)
	if ct == nil {
		return nil
	}
	d := ct.decl
	return &FileDef{Loc: d.fileLoc, End: d.endLoc, Name: d.name, Role: d.role}
}

func (w *Workspace) dotReferences(uri string, line, byteCol int) []FileRange {
	ct := w.dotResolveAt(uri, line, byteCol)
	if ct == nil {
		return nil
	}
	out := []FileRange{}
	for _, g := range w.groups {
		out = append(out, g.dotImportRefsTo(ct.decl)...)
	}
	return out
}

func (w *Workspace) dotRenameTarget(uri string, line, byteCol int) *FileRenameTarget {
	ct := w.dotResolveAt(uri, line, byteCol)
	if ct == nil {
		return nil
	}
	d := ct.decl
	out := &FileRenameTarget{
		Name:      d.name,
		DeclRange: FileRange{Start: d.fileLoc, End: d.endLoc},
	}
	for _, g := range w.groups {
		out.RefRanges = append(out.RefRanges, g.dotImportRefsTo(d)...)
	}
	return out
}

func (g *wsGroup) dotImportsTarget(target *pubDecl) bool {
	for _, path := range g.dotImports {
		if g.importTargets(path, target) {
			return true
		}
	}
	return false
}

// dotImportRefsTo 在一个 group 内找所有指向目标 pub 声明的点导入裸名引用。
// 局部绑定命中的位置跳过（遮蔽不算跨包引用），selector 右侧跳过。
func (g *wsGroup) dotImportRefsTo(target *pubDecl) []FileRange {
	if !g.dotImportsTarget(target) {
		return nil
	}
	out := []FileRange{}
	src := g.src
	for i := 0; i < len(src); i++ {
		if !isIdentByte(src[i]) || (i > 0 && isIdentByte(src[i-1])) {
			continue
		}
		name, ss, se, ok := bareIdentAt(src, i)
		if !ok || name != target.name || prevNonSpaceIsDot(src, ss) {
			continue
		}
		if g.identity == target.identity && ss == target.anchor {
			continue // 声明自身不是引用
		}
		if bd := g.q.Sema.bindings.ResolveAt(name, syntaxapi.Pos{Offset: ss}); bd != nil && bd.Kind != syntaxapi.BkImport {
			continue // 局部遮蔽
		}
		out = append(out, FileRange{Start: g.fileLoc(ss), End: g.fileLoc(se)})
	}
	return out
}

// crossResolve 把当前 group 的字节偏移解析为跨包 selector 目标。
func (w *Workspace) crossResolve(g *wsGroup, off int) *crossTarget {
	if g == nil || off < 0 || off >= len(g.src) {
		return nil
	}
	sel, alias, selStart, selEnd, ok := selectorAt(g.src, off)
	if !ok {
		return nil
	}
	// 左侧别名必须解析到 BkImport 绑定（局部字段名选择不满足）。
	aliasOff := strings.LastIndex(g.src[:selStart], alias)
	if aliasOff < 0 {
		return nil
	}
	bd := g.q.Sema.bindings.ResolveAt(alias, syntaxapi.Pos{Offset: aliasOff})
	if bd == nil || bd.ImportPath == "" {
		return nil
	}
	target := w.groupForImportPath(bd.ImportPath)
	if target == nil || target == g {
		return nil
	}
	decl := target.pubDecls[sel]
	if decl == nil {
		return nil
	}
	// P1-1：导出语义以 Project 为权威——若 Project 已建模目标包，则符号必须在其
	// 导出表中才算跨包可见。未建模的包（std/外部）回退到 pubDecls 锚点判定。
	if w.project != nil {
		if pkg := w.project.Package(target.identity); pkg != nil && pkg.Export(sel) == nil {
			return nil
		}
	}
	return &crossTarget{group: target, decl: decl, selStart: selStart, selEnd: selEnd}
}

// crossResolveAt 以 (uri, line, byteCol) 入口解析跨包 selector。
func (w *Workspace) crossResolveAt(uri string, line, byteCol int) *crossTarget {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	return w.crossResolve(g, off)
}

// crossDefinition 返回跨包 selector 的定义位置。
func (w *Workspace) crossDefinition(uri string, line, byteCol int) *FileDef {
	ct := w.crossResolveAt(uri, line, byteCol)
	if ct == nil {
		return nil
	}
	d := ct.decl
	return &FileDef{Loc: d.fileLoc, End: d.endLoc, Name: d.name, Role: d.role}
}

// crossRenameTarget 返回跨包 selector 的重命名目标：被导入包的 pub 声明 +
// 所有导入方对该 selector 的引用（含当前光标处的调用）。
func (w *Workspace) crossRenameTarget(uri string, line, byteCol int) *FileRenameTarget {
	ct := w.crossResolveAt(uri, line, byteCol)
	if ct == nil {
		return nil
	}
	d := ct.decl
	out := &FileRenameTarget{
		Name:      d.name,
		DeclRange: FileRange{Start: d.fileLoc, End: d.endLoc},
	}
	// 遍历所有 group，收集指向同一 pub 声明的 selector 引用。
	for _, g := range w.groups {
		refs := g.selectorRefsTo(d)
		for _, fr := range refs {
			out.RefRanges = append(out.RefRanges, fr)
		}
	}
	return out
}

// selectorRefsTo 在一个 group 内找所有指向目标 pub 声明的 selector 引用。
// 复用 syntax.Bindings 的 BkImport 解析，不按名字裸扫。
func (g *wsGroup) selectorRefsTo(target *pubDecl) []FileRange {
	out := []FileRange{}
	src := g.src
	for i := 0; i < len(src); i++ {
		if !isIdentByte(src[i]) || (i > 0 && isIdentByte(src[i-1])) {
			continue
		}
		sel, alias, ss, se, ok := selectorAt(src, i)
		if !ok || sel != target.name {
			continue
		}
		aliasOff := strings.LastIndex(src[:ss], alias)
		if aliasOff < 0 {
			continue
		}
		bd := g.q.Sema.bindings.ResolveAt(alias, syntaxapi.Pos{Offset: aliasOff})
		if bd == nil || bd.ImportPath == "" || !g.importTargets(bd.ImportPath, target) {
			continue
		}
		// 跳过声明侧自身的名字锚点（声明不是引用）。
		if g.identity == target.identity && ss == target.anchor {
			continue
		}
		out = append(out, FileRange{Start: g.fileLoc(ss), End: g.fileLoc(se)})
	}
	return out
}

// importTargets 判断当前 group 的 import 路径是否指向目标 pub 声明所属 group。
// 完整路径精确匹配优先，回退到包名（兼容未传 ImportPath 的旧调用）。
func (g *wsGroup) importTargets(importPath string, target *pubDecl) bool {
	if g.w == nil {
		return pkgFromImportPath(importPath) == target.pkg
	}
	tg := g.w.groupForImportPath(importPath)
	if tg == nil {
		return false
	}
	return tg.identity == target.identity
}

// crossReferences 返回跨包 selector 的全部引用（不含声明本身）。
func (w *Workspace) crossReferences(uri string, line, byteCol int) []FileRange {
	ct := w.crossResolveAt(uri, line, byteCol)
	if ct == nil {
		return nil
	}
	out := []FileRange{}
	for _, g := range w.groups {
		out = append(out, g.selectorRefsTo(ct.decl)...)
	}
	return out
}
