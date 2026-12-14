// rebuild_bench_test.go —— 性能基线（评审性能调研阶段 0）。
//
// 固化 NewWorkspace / UpdateDocument 的耗时与 Parse 次数基线，供后续包级增量
// （阶段 2+）对拍。二者共享 rebuild 路径，成本本质相同；本基准同时验证
// "Parse 次数 = 文档数 + 包数"这一不变量（每文档 scanSingleFileMeta 一次 +
// 每包联合 NewQuery 一次）随规模的线性增长。
package gxcore

import (
	"fmt"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// benchDocs 生成 pkgs 个包、每包 filesPerPkg 份文档的合成工作区。每份文档含
// 若干顶层声明，保证 Parse/Analyze/Link 都有真实工作量（贴近实际 IDE 场景）。
func benchDocs(pkgs, filesPerPkg int) []WSDoc {
	docs := make([]WSDoc, 0, pkgs*filesPerPkg)
	for p := 0; p < pkgs; p++ {
		ip := fmt.Sprintf("example.com/bench/p%d", p)
		for f := 0; f < filesPerPkg; f++ {
			src := fmt.Sprintf(
				"package p%d\npub type T%d_%d struct { X int }\npub func F%d_%d(a int) int { return a + 1 }\n",
				p, p, f, p, f,
			)
			docs = append(docs, WSDoc{
				URI:        fmt.Sprintf("file:///bench/p%d/f%d.gx", p, f),
				Src:        src,
				ImportPath: ip,
			})
		}
	}
	return docs
}

// TestRebuildParseCountByScale 固化 Parse 次数不变量：N 份文档 + G 个包 = N+G 次。
// 三档规模对应调研报告实测档位（6/30/90 文档 → 9/40/120 次）。
func TestRebuildParseCountByScale(t *testing.T) {
	cases := []struct {
		name                string
		pkgs, filesPerPkg   int
		wantDocs, wantParse int
	}{
		{"6docs_3pkgs", 3, 2, 6, 9},
		{"30docs_10pkgs", 10, 3, 30, 40},
		{"90docs_30pkgs", 30, 3, 90, 120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			if len(docs) != tc.wantDocs {
				t.Fatalf("文档数 = %d, want %d", len(docs), tc.wantDocs)
			}
			before := compiler.ParseCountForTest()
			_ = NewWorkspace(docs)
			got := compiler.ParseCountForTest() - before
			if got != tc.wantParse {
				t.Fatalf("Parse 次数 = %d, want %d (文档数 %d + 包数 %d)",
					got, tc.wantParse, tc.wantDocs, tc.pkgs)
			}
		})
	}
}

// BenchmarkRebuild 固化两档构建路径的耗时基线。UpdateDocument 每轮传入递增的
// 注释内容，确保测到的是完整 rebuild 成本，不被未来的"无变化短路"优化掉。
func BenchmarkRebuild(b *testing.B) {
	cases := []struct {
		name              string
		pkgs, filesPerPkg int
	}{
		{"6docs_3pkgs", 3, 2},
		{"30docs_10pkgs", 10, 3},
		{"90docs_30pkgs", 30, 3},
	}
	for _, tc := range cases {
		b.Run("NewWorkspace/"+tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = NewWorkspace(docs)
			}
		})
		b.Run("UpdateDocument/"+tc.name, func(b *testing.B) {
			docs := benchDocs(tc.pkgs, tc.filesPerPkg)
			w := NewWorkspace(docs)
			uri := docs[0].URI
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.UpdateDocument(uri, fmt.Sprintf("%s\n// rev %d\n", docs[0].Src, i))
			}
		})
	}
}
