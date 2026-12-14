package gxcore

// workspace_incremental.go —— 性能调研阶段 2：单文档包级增量。
//
// UpdateDocument 在"单文档改动且身份轮廓不变"时，只重新解析改动文档（1 次 FE）
// 与重建改动包（1 次拼接 Query），其余文档 FE 与包 group 全部复用。语义权威仍
// 由 Project 全量重链（复用缓存 FE，零额外 Parse）保证，杜绝语义双重来源。
//
// 安全边界（严格前提，任一不满足即回退全量 rebuild）：
//   - 改动文档的 identity（ImportPath 或 package 名）不变，且分组不变；
//   - import 路径集合不变（含普通/别名/dot import）；
//   - 顶层导出符号名集合不变（跨包可见性轮廓）。
//
// 这些前提保证：其它包看不到任何语义变化（被导入包的导出集合与 import 目标
// 都没变），故复用其 Query/pubDecls/typeIndex 锚点是安全的；只有改动包自身
// 的拼接偏移与锚点需要重算。对拍测试（workspace_incremental_test.go）锁定
// 增量结果与全量 NewWorkspace 逐字段一致。

import (
	"sort"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// docOutline 是单份文档的"身份轮廓"：决定它所在包及跨包可见性的最小信息集。
type docOutline struct {
	pkg     string   // package 声明名
	imports []string // import 路径集合（排序，去重）
	exports []string // 顶层导出符号名集合（排序，去重）
}

// docOutlineOf 从单文件 FE 提取身份轮廓。复用 frontWalk，不额外 Parse。
func docOutlineOf(meta singleFileMeta) docOutline {
	o := docOutline{pkg: meta.pkg}
	// import 路径：走 NImport 的 NLit 子节点（与 frontDotImportPaths 同源）。
	imp := map[string]bool{}
	if meta.FE != nil && meta.FE.Root != nil {
		frontWalk(meta.FE.Root, func(n *compiler.Node) bool {
			if n.Kind != compiler.NImport {
				return true
			}
			for _, c := range n.Children {
				if c.Kind == compiler.NLit {
					p := unquoteImportPath(c.Text())
					if p != "" {
						imp[p] = true
					}
				}
			}
			return true
		})
		// 顶层导出符号：只扫 root 直接子层的白名单声明，排除方法（与 buildPubDecls 同规则）。
		exp := map[string]bool{}
		for _, n := range meta.FE.Root.Children {
			if !isTopLevelDeclKind(n.Kind) {
				continue
			}
			if n.Kind == compiler.NFunc {
				if fv, ok := n.View.(*compiler.FuncView); !ok || fv.Recv != nil {
					continue // 方法是类型成员，不是包级导出符号
				}
			}
			leaf := frontNameLeaf(n)
			if leaf == nil || leaf.Name == "" {
				continue
			}
			if compiler.IsExportedName(leaf.Name, frontIsPub(n)) {
				exp[leaf.Name] = true
			}
		}
		for name := range exp {
			o.exports = append(o.exports, name)
		}
	}
	for p := range imp {
		o.imports = append(o.imports, p)
	}
	sort.Strings(o.imports)
	sort.Strings(o.exports)
	return o
}

// DocChange 是一次文档更新：目标 URI 与新源码。用于批量入口 UpdateDocuments。
type DocChange struct {
	URI string
	Src string
}

// pendingChange 是批量更新内部归一化后的一项（含文档索引与新解析元数据）。
type pendingChange struct {
	idx     int
	uri     string
	src     string
	newMeta singleFileMeta
	newID   string
}

// UpdateDocuments 批量就地更新多份文档，同步刷新 Project 语义权威与编辑器索引。
//
// 与逐个调用 UpdateDocument 的关键区别（评审 P2）：一次缓存失效内多份文档变化时，
// Project 只 NewProject + Link 一次，所有受影响包各重建一次，authority 只换一次。
// 逐个调用会对每份文档各做一次全项目 Link（纯内存但随工作区规模增长），属浪费。
//
// 语义与逐个更新等价：每份文档独立判定轮廓（package/import/导出集合）与 identity；
// 只有全部文档都满足增量前提时才走批量增量，任一不满足则整批回退全量 rebuild。
// 无论哪条路径，四查都读取同一份 Project 与同一批锚点（对拍测试锁定）。
//
// 返回值：changes 为空或全部 URI 均不存在/源码均未变返回 false；否则 true。
func (w *Workspace) UpdateDocuments(changes []DocChange) bool {
	if w == nil || len(changes) == 0 {
		return false
	}
	// 1) 归一化变更：先按 URI 去重，同一 URI 以【最后一次】变更为准。
	//    关键顺序：必须先确定最后一次源码，再与当前文档比较是否真的变化。
	//    否则 A→B→A 会因第二次 A 等于原始源码被提前跳过，错留 B（评审 P1）。
	//    用 last 记录 URI 在 pend 中的稳定位置（首次出现序），只更新其 src，
	//    避免 map 遍历顺序抖动影响受影响包的处理顺序。
	last := map[string]int{}
	pend := make([]pendingChange, 0, len(changes))
	for _, c := range changes {
		if p, ok := last[c.URI]; ok {
			pend[p].src = c.Src // 同 URI 覆盖为最后一次源码，保持首次出现位置
			continue
		}
		idx, found := -1, false
		for i := range w.docs {
			if w.docs[i].URI == c.URI {
				idx, found = i, true
				break
			}
		}
		if !found {
			continue // 未知 URI 不进入 pend（与旧行为一致）
		}
		last[c.URI] = len(pend)
		pend = append(pend, pendingChange{idx: idx, uri: c.URI, src: c.Src})
	}
	// 2) 去重后统一过滤"最终源码与当前相同"的项——此时才做相等判断，
	//    保证 A→B→A 这类回归到原值的序列不会触发任何更新。
	kept := pend[:0]
	for _, p := range pend {
		if w.docs[p.idx].Src != p.src {
			kept = append(kept, p)
		}
	}
	pend = kept
	if len(pend) == 0 {
		return false
	}

	// 2) 逐文档重新解析并判定轮廓/身份；任一不满足则整批回退全量。
	affected := map[string]bool{}
	for i := range pend {
		p := &pend[i]
		p.newMeta = scanSingleFileMeta(p.src) // 每份变化文档各 1 次 Parse（不可避免）
		oldMeta, ok := w.metaByURI[p.uri]
		if !ok || oldMeta.FE == nil {
			w.rebuildDocuments(pend)
			return true
		}
		oldID := w.byURI[p.uri]
		if oldID == "" || !sameOutline(docOutlineOf(oldMeta), docOutlineOf(p.newMeta)) {
			w.rebuildDocuments(pend)
			return true
		}
		p.newID = w.docs[p.idx].ImportPath
		if p.newID == "" {
			p.newID = p.newMeta.pkg
		}
		if p.newID != oldID {
			w.rebuildDocuments(pend)
			return true
		}
		affected[oldID] = true
	}

	// 3) 全部满足增量前提：一次性提交 FE / 源码 / 分组文档。
	for _, p := range pend {
		w.metaByURI[p.uri] = p.newMeta
		w.docs[p.idx].Src = p.src
		for i := range w.pkgDocs[p.newID] {
			if w.pkgDocs[p.newID][i].URI == p.uri {
				w.pkgDocs[p.newID][i].Src = p.src
				break
			}
		}
	}

	// 4) Project 只建一次、Link 一次（语义权威唯一来源，复用缓存 FE 零额外 Parse）。
	w.project = compiler.NewProject()
	for _, d := range w.docs {
		w.project.AddParsedFile(w.byURI[d.URI], d.URI, w.metaByURI[d.URI].FE)
	}
	w.project.Link()

	// 5) 只重建受影响包（去重），其余 group 连同锚点全部复用。
	for id := range affected {
		g := buildGroupWithMeta(w.metaByURI, w.pkgDocs[id])
		g.identity = id
		g.w = w
		g.buildPubDecls(w.project)
		for _, d := range g.pubDecls {
			d.identity = id
		}
		w.groups[id] = g
		w.types[id] = buildTypeIndex(g)
		if ip := w.pkgDocs[id][0].ImportPath; ip != "" {
			w.byImportPath[ip] = g
		}
	}
	// 6) authority 换新一次，避免 implements / MethodSignature 命中旧类型图。
	w.authority = newTypeAuthority(w)
	return true
}

// rebuildDocuments 把 pend 中的新源码写回 w.docs 后走全量 rebuild。
// 供 UpdateDocuments 在增量前提不满足时回退；rebuild 会重新解析全部文档，
// 保证身份/分组/导出轮廓变化后的派生状态与 NewWorkspace 逐字段同源。
func (w *Workspace) rebuildDocuments(pend []pendingChange) {
	for _, p := range pend {
		w.docs[p.idx].Src = p.src
	}
	w.rebuild(w.docs)
}

// unquoteImportPath 去掉 import 路径字面量的引号。
func unquoteImportPath(text string) string {
	if len(text) >= 2 && (text[0] == '"' || text[0] == '`') {
		return text[1 : len(text)-1]
	}
	return text
}

// sameOutline 比较两个身份轮廓是否一致。
func sameOutline(a, b docOutline) bool {
	if a.pkg != b.pkg || len(a.imports) != len(b.imports) || len(a.exports) != len(b.exports) {
		return false
	}
	for i := range a.imports {
		if a.imports[i] != b.imports[i] {
			return false
		}
	}
	for i := range a.exports {
		if a.exports[i] != b.exports[i] {
			return false
		}
	}
	return true
}

// tryIncrementalUpdate 尝试单文档包级增量。返回是否走了增量路径。
// 调用方已确认 uri 存在且源码确实变化。返回 false 时调用方回退全量 rebuild。
func (w *Workspace) tryIncrementalUpdate(idx int, uri, src string) bool {
	oldMeta, ok := w.metaByURI[uri]
	if !ok || oldMeta.FE == nil {
		return false
	}
	oldID, ok := w.byURI[uri]
	if !ok || oldID == "" {
		return false
	}
	// 重新解析改动文档（1 次 Parse）——这是增量不可避免的成本。
	newMeta := scanSingleFileMeta(src)
	// 身份轮廓必须不变：package 名、import 集合、顶层导出集合。
	if !sameOutline(docOutlineOf(oldMeta), docOutlineOf(newMeta)) {
		return false
	}
	// identity 不能因 package 声明变化而漂移（无 ImportPath 时 identity = pkg 名）。
	newID := w.docs[idx].ImportPath
	if newID == "" {
		newID = newMeta.pkg
	}
	if newID != oldID {
		return false
	}

	// 通过严格前提：更新缓存的 FE 与文档源码。
	w.metaByURI[uri] = newMeta
	w.docs[idx].Src = src
	for i := range w.pkgDocs[oldID] {
		if w.pkgDocs[oldID][i].URI == uri {
			w.pkgDocs[oldID][i].Src = src
			break
		}
	}

	// Project 全量重链（复用缓存 FE，零额外 Parse）——语义权威唯一来源。
	w.project = compiler.NewProject()
	for _, d := range w.docs {
		w.project.AddParsedFile(w.byURI[d.URI], d.URI, w.metaByURI[d.URI].FE)
	}
	w.project.Link()

	// 只重建改动包的 group + typeIndex；其余包连同锚点全部复用。
	g := buildGroupWithMeta(w.metaByURI, w.pkgDocs[oldID])
	g.identity = oldID
	g.w = w
	g.buildPubDecls(w.project)
	for _, d := range g.pubDecls {
		d.identity = oldID
	}
	w.groups[oldID] = g
	w.types[oldID] = buildTypeIndex(g)
	if ip := w.pkgDocs[oldID][0].ImportPath; ip != "" {
		w.byImportPath[ip] = g
	}
	// authority 绑定 w 的 go/types 类型图：语义变更后必须换新，避免 implements /
	// MethodSignature 命中更新前的陈旧结果。
	w.authority = newTypeAuthority(w)
	return true
}
