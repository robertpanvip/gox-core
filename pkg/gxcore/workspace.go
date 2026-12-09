package gxcore

// workspace.go —— 跨文件语义门面（docs/24 §10.9）。
//
// 单个 Query 绑定一份源码、一套词法作用域。真实工程里同包符号跨文件引用：
// 文件 A 声明 `func helper()`，文件 B 调用 `helper()`。要让 Definition/References/
// Rename 跨文件工作，本文件把「同包」的多份文档拼接成一份虚拟源码，
// 在其上建单个 Query，再把查询结果（全局行号）映射回各自的 (uri, 局部行号)。
//
// 为什么拼接可行：compiler.Bind 的词法作用域引擎把拼接后所有 binding 放进同一个
// 包作用域（多份 `package main` clause 不影响），ResolveAt 因此能解析到别的文件里
// 声明的包级符号；同名局部变量仍按各自函数/块作用域隔离（遮蔽正确）。这复用
// Query/Analyze 的全部精确边逻辑，不新造一套跨文件符号表，也不做按名全局扫描。
//
// 包隔离：不同 package 的文档各自建组、各自查询，绝不合并——避免把 main 与 foo
// 两个包的文件拼成一个作用域产生误解析。

import "sort"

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
	URI string
	Src string
}

// wsFile 记录一份文档在拼接源码中的位置。
type wsFile struct {
	uri      string
	srcLines []int // 该文件各行的首字节偏移（文件内）
	offBase  int   // 该文件第 0 字节在拼接源码中的全局字节偏移
}

// wsGroup 是一个 package 内所有文档组成的联合查询单元。
type wsGroup struct {
	q           *Query
	src         string // 拼接源码（供 UTF-16 偏移换算）
	files       []wsFile
	fileIndex   map[string]int
	globalStart []int // 全局行号 → 该行首字节偏移（= q.lineStart）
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
	groups map[string]*wsGroup
	byURI  map[string]string // uri → package 名
}

// NewWorkspace 按 package 声明分组、组内按给定顺序拼接文档建工作区。
// 同 URI 以最后一份为准；空输入返回非 nil（查询全 miss）。
func NewWorkspace(docs []WSDoc) *Workspace {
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
	w := &Workspace{groups: map[string]*wsGroup{}, byURI: map[string]string{}}
	// 按 package 名收集文档（保持插入顺序）。
	pkgOrder := []string{}
	pkgDocs := map[string][]WSDoc{}
	for _, d := range ordered {
		pkg := packageNameOf(d.Src)
		if _, ok := pkgDocs[pkg]; !ok {
			pkgOrder = append(pkgOrder, pkg)
		}
		pkgDocs[pkg] = append(pkgDocs[pkg], d)
		w.byURI[d.URI] = pkg
	}
	for _, pkg := range pkgOrder {
		g := buildGroup(pkgDocs[pkg])
		w.groups[pkg] = g
	}
	return w
}

// packageNameOf 从源码提取 package 声明名；取不到返回空串（归为同组）。
func packageNameOf(src string) string {
	a := Parse(src)
	for i := range a.Nodes {
		if a.Nodes[i].Kind == NPackageClause {
			return a.Nodes[i].Name
		}
	}
	return ""
}

// buildGroup 把同包文档拼接成一个联合 Query，并建立偏移映射。
func buildGroup(docs []WSDoc) *wsGroup {
	g := &wsGroup{files: make([]wsFile, 0, len(docs)), fileIndex: map[string]int{}}
	var joined []byte
	line := 0
	for _, d := range docs {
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

func (w *Workspace) groupFor(uri string) *wsGroup {
	pkg, ok := w.byURI[uri]
	if !ok {
		return nil
	}
	return w.groups[pkg]
}

// Definition 跨文件定义查询：返回声明所在文件与局部位置（仅同包内跨文件）。
func (w *Workspace) Definition(uri string, line, byteCol int) *FileDef {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	return g.definition(uri, line, byteCol)
}

// References 跨文件引用查询：返回全部引用（带文件归属），不含声明本身。
func (w *Workspace) References(uri string, line, byteCol int) []FileRange {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	return g.references(uri, line, byteCol)
}

// RenameTargetAt 跨文件重命名目标：声明锚点 + 全部精确引用（均带文件归属）。
func (w *Workspace) RenameTargetAt(uri string, line, byteCol int) *FileRenameTarget {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	return g.renameTarget(uri, line, byteCol)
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
	l := g.q.lineCol(off)
	return g.q.Hover(l.Line, l.Col)
}
