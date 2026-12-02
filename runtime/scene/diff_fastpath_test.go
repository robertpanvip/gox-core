package gxscene

import (
	"math/rand"
	"testing"
)

// 对拍测试：快速路径产出的指令流 apply 后，必须与原通用 LIS 算法等价。
// 同时验证四种常见操作都命中了快速路径（指令更精简/分配更少）。

func diffFastNodes(n int) []*Node {
	out := make([]*Node, n)
	for i := range out {
		out[i] = &Node{ID: NodeID(100 + i), Kind: "div"}
	}
	return out
}

// runDiff 用指定算法跑一次 diff，返回指令与 apply 后的节点 ID 序列。
func runDiff(useFast bool, old, next []*Node) ([]Change, []string) {
	parent := &Node{ID: NodeID(1), Kind: "#frag", Children: append([]*Node(nil), old...)}
	sink := newChangeSink()
	sink.enable()
	if useFast {
		diffChildren(sink, parent, old, next)
	} else {
		diffChildrenGeneric(sink, parent, old, next)
	}
	changes := sink.take()
	applied := applyChanges(parent, changes)
	return changes, nodeIDs(applied.Children)
}

func checkEquivalent(t *testing.T, name string, old, next []*Node) {
	t.Helper()
	fastChanges, fastIDs := runDiff(true, old, next)
	genChanges, genIDs := runDiff(false, old, next)
	if !sameIDs(fastIDs, genIDs) {
		t.Fatalf("[%s] 快速路径 apply 结果与原算法不符: fast=%v generic=%v", name, fastIDs, genIDs)
	}
	want := nodeIDs(next)
	if !sameIDs(fastIDs, want) {
		t.Fatalf("[%s] apply 结果与目标顺序不符: got=%v want=%v", name, fastIDs, want)
	}
	// 快速路径的指令数不应多于通用算法（增删场景应严格更少或相等）。
	if len(fastChanges) > len(genChanges) {
		t.Fatalf("[%s] 快速路径指令反而更多: fast=%d generic=%d", name, len(fastChanges), len(genChanges))
	}
	t.Logf("[%s] fast=%d generic=%d 条指令, 顺序一致", name, len(fastChanges), len(genChanges))
}

func TestDiffFastPathEquivalence(t *testing.T) {
	base := diffFastNodes(6)
	fresh := diffFastNodes(3)
	for i := range fresh {
		fresh[i].ID = NodeID(500 + i) // 全新节点，确保与 base 不混
	}

	// ① 完全相同
	checkEquivalent(t, "unchanged", base, append([]*Node(nil), base...))

	// ② 尾部追加
	checkEquivalent(t, "append-tail", base, append(append([]*Node(nil), base...), fresh...))

	// ③ 尾部删除
	checkEquivalent(t, "remove-tail", base, append([]*Node(nil), base[:3]...))

	// ④ 头部追加
	checkEquivalent(t, "prepend-head", base, append(append([]*Node(nil), fresh...), base...))

	// ⑤ 头部删除
	checkEquivalent(t, "remove-head", base, append([]*Node(nil), base[3:]...))

	// 空列表边界
	checkEquivalent(t, "empty-to-full", nil, base)
	checkEquivalent(t, "full-to-empty", base, nil)
}

// 随机对拍：随机做前缀/后缀/中间操作，确保快速路径在命中时与原算法等价。
func TestDiffFastPathRandomEquivalence(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	for iter := 0; iter < 200; iter++ {
		n := 1 + r.Intn(20)
		pool := diffFastNodes(n + 5)
		old := append([]*Node(nil), pool[:n]...)
		var next []*Node
		switch r.Intn(6) {
		case 0: // 不变
			next = append([]*Node(nil), old...)
		case 1: // 尾插
			k := r.Intn(4) + 1
			next = append(append([]*Node(nil), old...), pool[n:n+k]...)
		case 2: // 尾删
			k := r.Intn(n) + 1
			next = append([]*Node(nil), old[:n-k]...)
		case 3: // 头插
			k := r.Intn(3) + 1
			next = append(append([]*Node(nil), pool[n:n+k]...), old...)
		case 4: // 头删
			k := r.Intn(n) + 1
			next = append([]*Node(nil), old[k:]...)
		default: // 纯重排（不命中快速路径，走通用 LIS）
			next = append([]*Node(nil), old...)
			r.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
		}
		fastChanges, fastIDs := runDiff(true, old, next)
		genChanges, genIDs := runDiff(false, old, next)
		if !sameIDs(fastIDs, genIDs) || !sameIDs(fastIDs, nodeIDs(next)) {
			t.Fatalf("iter %d 不等价: fast=%v generic=%v want=%v (fast changes=%d, gen=%d)",
				iter, fastIDs, genIDs, nodeIDs(next), len(fastChanges), len(genChanges))
		}
	}
}
