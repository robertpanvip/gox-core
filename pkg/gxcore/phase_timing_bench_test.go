package gxcore

// phase_timing_bench_test.go —— 评审 P3：分阶段耗时基准。
//
// 评审要求用真实基准确认「Project.Link 是否已成为主要耗时」，以决定是否
// 值得把 Link 改造成复杂的依赖增量系统。本基准在同包内直接测各阶段：
//   Phase/Parse       —— N 份文档 scanSingleFileMeta（含 FE 建树）
//   Phase/Link        —— 构造好 FE 后 Project.AddParsedFile + Link（零 Parse）
//   Phase/GroupBuild  —— 每包 buildGroupWithMeta + buildPubDecls + buildTypeIndex
//   Full/NewWorkspace —— 全量基线（= 上述各阶段之和）
//
// 全部用已有的 benchDocs（6/30/90 文档三档）。耗时数据用 -bench 观察；
// 本文件不修改任何生产代码，也不在热路径加计时埋点。

import (
	"fmt"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// benchScales 三档规模：文档数 = pkgs*filesPerPkg，包数 = pkgs。
var benchScales = []struct {
	name              string
	pkgs, filesPerPkg int
}{
	{"6docs_3pkgs", 3, 2},
	{"30docs_10pkgs", 10, 3},
	{"90docs_30pkgs", 30, 3},
}

// prepareMetas 预解析所有文档为 singleFileMeta（Parse 阶段产物，供 Link/Group 阶段复用）。
func prepareMetas(docs []WSDoc) map[string]singleFileMeta {
	m := make(map[string]singleFileMeta, len(docs))
	for _, d := range docs {
		m[d.URI] = scanSingleFileMeta(d.Src)
	}
	return m
}

// groupDocs 按 identity 分组，返回顺序与分组（复用 NewWorkspace 的分组规则）。
func groupDocs(docs []WSDoc, metas map[string]singleFileMeta) ([]string, map[string][]WSDoc, map[string]string) {
	order := []string{}
	groups := map[string][]WSDoc{}
	byURI := map[string]string{}
	for _, d := range docs {
		id := d.ImportPath
		if id == "" {
			id = metas[d.URI].pkg
		}
		if _, ok := groups[id]; !ok {
			order = append(order, id)
		}
		groups[id] = append(groups[id], d)
		byURI[d.URI] = id
	}
	return order, groups, byURI
}

func BenchmarkPhaseParse(b *testing.B) {
	for _, tc := range benchScales {
		b.Run(tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for _, d := range docs {
					_ = scanSingleFileMeta(d.Src)
				}
			}
		})
	}
}

func BenchmarkPhaseLink(b *testing.B) {
	for _, tc := range benchScales {
		b.Run(tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			metas := prepareMetas(docs)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				p := compiler.NewProject()
				for _, d := range docs {
					id := d.ImportPath
					if id == "" {
						id = metas[d.URI].pkg
					}
					p.AddParsedFile(id, d.URI, metas[d.URI].FE)
				}
				p.Link()
			}
		})
	}
}

func BenchmarkPhaseGroupBuild(b *testing.B) {
	for _, tc := range benchScales {
		b.Run(tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			metas := prepareMetas(docs)
			order, groups, byURI := groupDocs(docs, metas)
			p := compiler.NewProject()
			for _, d := range docs {
				p.AddParsedFile(byURI[d.URI], d.URI, metas[d.URI].FE)
			}
			p.Link()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for _, id := range order {
					g := buildGroupWithMeta(metas, groups[id])
					g.identity = id
					g.w = &Workspace{project: p}
					g.buildPubDecls(p)
					_ = buildTypeIndex(g)
				}
			}
		})
	}
}

func BenchmarkFullNewWorkspace(b *testing.B) {
	for _, tc := range benchScales {
		b.Run(tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = NewWorkspace(docs)
			}
		})
	}
}

// BenchmarkBatchUpdate 固化批量更新（P2）相对逐个更新的收益：一次缓存失效内
// 三份文档同时变化，批量只 Link 一次 vs 逐个 Link 三次。按工作区规模分档——
// 小工作区 Link 成本极小、收益被噪声淹没；90 文档档每次 Link ~0.62ms，省两次
// 约 1.2ms，批量收益才清晰可量化。每轮用递增注释保证每份文档"真正变化"。
func BenchmarkBatchUpdate(b *testing.B) {
	for _, tc := range []struct {
		name        string
		pkgs, files int
	}{
		{"3docs", 3, 1},
		{"90docs", 30, 3},
	} {
		b.Run(tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.files)
			base := make([]string, len(docs))
			for i := range docs {
				base[i] = docs[i].Src
			}
			// 固定取前三份文档作为本轮变化集（跨档规模不同但变化集大小一致）。
			changed := []int{0, 1, 2}
			b.Run("Batch", func(b *testing.B) {
				w := NewWorkspace(docs)
				changes := make([]DocChange, len(changed))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					for k, j := range changed {
						changes[k] = DocChange{URI: docs[j].URI, Src: fmt.Sprintf("%s\n// r%d\n", base[j], i)}
					}
					w.UpdateDocuments(changes)
				}
			})
			b.Run("Sequential", func(b *testing.B) {
				w := NewWorkspace(docs)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					for _, j := range changed {
						w.UpdateDocument(docs[j].URI, fmt.Sprintf("%s\n// r%d\n", base[j], i))
					}
				}
			})
		})
	}
}
