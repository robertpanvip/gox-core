// semantics_frontctx_test.go —— P1-B / P1-C 回归护栏：
//   - 一次 NewQuery 恰好一次 Parse、树与 Binding 同源；
//   - 控制流归属按 AST 嵌套 + 函数边界（嵌套循环不串层、lambda 切断、孤立 break 安全）。
package gxcore

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// offsetOf 返回 src 中第 occurrence 次（0 基）出现 kw 的字节偏移。
func offsetOf(t *testing.T, src, kw string, occurrence int) int {
	t.Helper()
	pos := 0
	for i := 0; i <= occurrence; i++ {
		idx := strings.Index(src[pos:], kw)
		if idx < 0 {
			t.Fatalf("occurrence %d of %q not found", occurrence, kw)
		}
		pos += idx
		if i == occurrence {
			return pos
		}
		pos += len(kw)
	}
	return -1
}

// TestNewQuerySingleParse 一次 NewQuery 恰好触发一次建树（整改前为 3 次）。
func TestNewQuerySingleParse(t *testing.T) {
	src := "package p\nsig n = 0\nfunc f() int { return n }\n"
	before := compiler.ParseCountForTest()
	q := NewQuery(src)
	if q == nil || q.root == nil || q.Sema == nil {
		t.Fatal("NewQuery returned nil facade")
	}
	if after := compiler.ParseCountForTest(); after-before != 1 {
		t.Fatalf("NewQuery triggered %d parses, want 1", after-before)
	}
}

// TestNewQueryBindingIdentity q.root 与语义表 bindings 指向同一棵树（不再替换 facade）。
func TestNewQueryBindingIdentity(t *testing.T) {
	q := NewQuery("package p\nsig n = 0\nfunc f() int { return n }\n")
	if q.Sema.bindings.root != q.root {
		t.Fatal("Sema.bindings and q.root are different trees")
	}
}

// TestNestedLoopControlFlowOwnership 内层循环结束后，外层的 break 归属外层 for，
// 内层的 break 归属内层 for（旧算法会把外层 break 错归内层）。
func TestNestedLoopControlFlowOwnership(t *testing.T) {
	src := "package p\nfunc f() {\n\tfor i := 0; i < 3; i++ {\n\t\tfor j := 0; j < 3; j++ {\n\t\t\tbreak\n\t\t}\n\t\tbreak\n\t}\n}\n"
	q := NewQuery(src)
	innerFor := nodeIDAt(offsetOf(t, src, "for", 1))
	outerFor := nodeIDAt(offsetOf(t, src, "for", 0))
	innerBreak := nodeIDAt(offsetOf(t, src, "break", 0))
	outerBreak := nodeIDAt(offsetOf(t, src, "break", 1))

	innerGroup := q.Sema.ControlFlowLinks[innerBreak]
	if !containsID(innerGroup, innerFor) {
		t.Errorf("inner break group misses inner for: %v", innerGroup)
	}
	if containsID(innerGroup, outerFor) {
		t.Errorf("inner break group must not contain outer for: %v", innerGroup)
	}
	outerGroup := q.Sema.ControlFlowLinks[outerBreak]
	if !containsID(outerGroup, outerFor) {
		t.Errorf("outer break group misses outer for (wrongly owned by inner?): %v", outerGroup)
	}
	if containsID(outerGroup, innerFor) {
		t.Errorf("outer break group must not contain inner for: %v", outerGroup)
	}
}

// TestLambdaBoundaryCutsControlFlow lambda 体内的 break/continue 不归属外层循环。
func TestLambdaBoundaryCutsControlFlow(t *testing.T) {
	src := "package p\nfunc f() {\n\tfor i := 0; i < 3; i++ {\n\t\tg := (x int) => {\n\t\t\tbreak\n\t\t}\n\t\t_ = g\n\t\tbreak\n\t}\n}\n"
	q := NewQuery(src)
	lambdaBreak := nodeIDAt(offsetOf(t, src, "break", 0))
	loopBreak := nodeIDAt(offsetOf(t, src, "break", 1))
	loopFor := nodeIDAt(offsetOf(t, src, "for", 0))
	if group := q.Sema.ControlFlowLinks[lambdaBreak]; containsID(group, loopFor) {
		t.Errorf("lambda break must not be linked to the enclosing loop: %v", group)
	}
	if !containsID(q.Sema.ControlFlowLinks[loopBreak], loopFor) {
		t.Errorf("loop break must still link to its for")
	}
}

// TestOrphanBreakNoPanic 孤立 break 不归属任何循环，且不 panic。
func TestOrphanBreakNoPanic(t *testing.T) {
	src := "package p\nfunc f() {\n\tbreak\n}\n"
	q := NewQuery(src)
	id := nodeIDAt(offsetOf(t, src, "break", 0))
	if group := q.Sema.ControlFlowLinks[id]; len(group) != 0 {
		t.Errorf("orphan break should have no control-flow group, got %v", group)
	}
	// ControlFlowRange 入口同样不 panic。
	_ = q.ControlFlowRange(2, 1)
}

// TestContinueOwnershipSameRule continue 与 break 同规则归属。
func TestContinueOwnershipSameRule(t *testing.T) {
	src := "package p\nfunc f() {\n\tfor i := 0; i < 3; i++ {\n\t\tfor j := 0; j < 3; j++ {\n\t\t\tcontinue\n\t\t}\n\t\tcontinue\n\t}\n}\n"
	q := NewQuery(src)
	innerFor := nodeIDAt(offsetOf(t, src, "for", 1))
	outerFor := nodeIDAt(offsetOf(t, src, "for", 0))
	innerCont := nodeIDAt(offsetOf(t, src, "continue", 0))
	outerCont := nodeIDAt(offsetOf(t, src, "continue", 1))
	if !containsID(q.Sema.ControlFlowLinks[innerCont], innerFor) ||
		containsID(q.Sema.ControlFlowLinks[innerCont], outerFor) {
		t.Errorf("inner continue ownership wrong: %v", q.Sema.ControlFlowLinks[innerCont])
	}
	if !containsID(q.Sema.ControlFlowLinks[outerCont], outerFor) ||
		containsID(q.Sema.ControlFlowLinks[outerCont], innerFor) {
		t.Errorf("outer continue ownership wrong: %v", q.Sema.ControlFlowLinks[outerCont])
	}
}

func containsID(ids []NodeID, id NodeID) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
