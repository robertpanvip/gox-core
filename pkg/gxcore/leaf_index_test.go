// leaf_index_test.go —— P2-C 回归：标识符二分索引与旧全树 walk 语义必须逐点等价。
package gxcore

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// leafAtOffsetOracle 是改造前的全树遍历实现，作为对拍基准（只读，语义权威）。
func leafAtOffsetOracle(q *Query, off int) *compiler.Node {
	if off < 0 || q.root == nil {
		return nil
	}
	var best *compiler.Node
	var walk func(*compiler.Node)
	walk = func(n *compiler.Node) {
		if n == nil {
			return
		}
		if n.Kind == compiler.NIdent && n.Name != "" {
			start := n.Tok.Pos.Offset
			end := start + len(n.Text())
			if off >= start && off <= end {
				if best == nil || len(n.Text()) < len(best.Text()) {
					best = n
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(q.root)
	return best
}

// nodeKey 用偏移+文本唯一标识一个标识符叶，便于比较新旧结果是否同一节点。
func nodeKey(n *compiler.Node) string {
	if n == nil {
		return "<nil>"
	}
	return itoa(n.Tok.Pos.Offset) + ":" + n.Text()
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		p--
		b[p] = '-'
	}
	return string(b[p:])
}

func TestLeafAtOffsetMatchesFullWalk(t *testing.T) {
	sources := []string{
		`package main
sig count = 0
func add(a int, b int) int { return a + b }
func main() { x := add(count, 2); println(x) }
`,
		`package main
type User struct { sig name string; age int }
func (u User) Greet(greeting string) string { return greeting + u.name }
func main() { u := User{}; _ = u.Greet("hi"); _ = u.age }
`,
		strings.Repeat("package main\nfunc f(){ x := 1; _ = x }\n", 20),
	}
	for si, src := range sources {
		q := NewQuery(src)
		// 对每个字节偏移（含边界）比较新旧结果。
		for off := -2; off <= len(src)+2; off++ {
			got := nodeKey(q.leafAtOffset(off))
			want := nodeKey(leafAtOffsetOracle(q, off))
			if got != want {
				t.Fatalf("source#%d off=%d: 索引=%s 全树walk=%s", si, off, got, want)
			}
		}
	}
}

func TestLeafAtOffsetRandomSources(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	words := []string{"alpha", "beta", "gamma", "x", "count", "name", "foo", "bar"}
	for iter := 0; iter < 50; iter++ {
		var b strings.Builder
		b.WriteString("package main\nsig s = 0\nfunc f() int { ")
		for i := 0; i < 30; i++ {
			w := words[r.Intn(len(words))]
			switch r.Intn(4) {
			case 0:
				b.WriteString(w + " := 1; ")
			case 1:
				b.WriteString("_ = " + w + "; ")
			case 2:
				b.WriteString(w + "(); ")
			case 3:
				b.WriteString("// " + w + "\n")
			}
		}
		b.WriteString("return 0 }\n")
		src := b.String()
		q := NewQuery(src)
		// 随机抽查 200 个偏移。
		for k := 0; k < 200; k++ {
			off := r.Intn(len(src)+3) - 1
			if nodeKey(q.leafAtOffset(off)) != nodeKey(leafAtOffsetOracle(q, off)) {
				t.Fatalf("iter=%d off=%d 不一致", iter, off)
			}
		}
	}
}

func BenchmarkLeafAtOffsetIndexed(b *testing.B) {
	src := strings.Repeat("func f(){ alpha := 1; beta := alpha + 2; _ = beta }\n", 500)
	q := NewQuery("package main\n" + src)
	targets := make([]int, b.N)
	for i := range targets {
		targets[i] = i % len(q.src)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q.leafAtOffset(targets[i])
	}
}

func BenchmarkLeafAtOffsetFullWalk(b *testing.B) {
	src := strings.Repeat("func f(){ alpha := 1; beta := alpha + 2; _ = beta }\n", 500)
	q := NewQuery("package main\n" + src)
	targets := make([]int, b.N)
	for i := range targets {
		targets[i] = i % len(q.src)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		leafAtOffsetOracle(q, targets[i])
	}
}
