package gxscene

import (
	"fmt"
	"math/rand"
	"testing"
)

// builtinDiffChildren 性能基准：聚焦单个动态插槽 children 变化时的 diff 成本。
// 场景覆盖常见增删改移，观察 ns/op、allocs/op 与实际指令数（尤其 MoveChild）。

func benchNodes(n int) []*Node {
	out := make([]*Node, n)
	for i := range out {
		out[i] = &Node{ID: NodeID(i + 1), Kind: "div"}
	}
	return out
}

func benchRunDiff(b *testing.B, old, next []*Node) {
	parent := &Node{ID: NodeID(1), Kind: "#frag", Children: old}
	sink := newChangeSink()
	sink.enable()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		diffChildren(sink, parent, old, next)
		sink.take() // 清空指令，避免无界累积
	}
}

// 完全相同：old 与 next 逐指针一致，理想情况应零指令、零分配。
func BenchmarkDiffUnchanged(b *testing.B) {
	for _, n := range []int{100, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			nodes := benchNodes(n)
			benchRunDiff(b, nodes, nodes)
		})
	}
}

// 尾部追加：next = old + 100 个新节点。
func BenchmarkDiffAppendTail(b *testing.B) {
	const base = 10000
	old := benchNodes(base)
	extra := benchNodes(100)
	for i := range extra {
		extra[i].ID = NodeID(base + i + 1)
	}
	next := append(append([]*Node(nil), old...), extra...)
	benchRunDiff(b, old, next)
}

// 头部追加：next = 100 个新节点 + old，最坏移动场景之一。
func BenchmarkDiffPrependHead(b *testing.B) {
	const base = 10000
	old := benchNodes(base)
	extra := benchNodes(100)
	for i := range extra {
		extra[i].ID = NodeID(base + i + 1)
	}
	next := append(append([]*Node(nil), extra...), old...)
	benchRunDiff(b, old, next)
}

// 纯反转：全部节点复用但顺序完全颠倒，LIS 只能保留一个。
func BenchmarkDiffReverse(b *testing.B) {
	for _, n := range []int{100, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			old := benchNodes(n)
			next := make([]*Node, n)
			for i := range old {
				next[n-1-i] = old[i]
			}
			benchRunDiff(b, old, next)
		})
	}
}

// 随机重排：打乱顺序，观察 LIS 效率与指令数。
func BenchmarkDiffShuffle(b *testing.B) {
	const n = 10000
	old := benchNodes(n)
	next := append([]*Node(nil), old...)
	r := rand.New(rand.NewSource(1))
	r.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
	benchRunDiff(b, old, next)
}

// 删除中间：从 10k 里删掉中间 1 个节点。
func BenchmarkDiffRemoveMiddle(b *testing.B) {
	const n = 10000
	old := benchNodes(n)
	next := append([]*Node(nil), old[:n/2]...)
	next = append(next, old[n/2+1:]...)
	benchRunDiff(b, old, next)
}
