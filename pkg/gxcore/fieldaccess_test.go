package gxcore

import "testing"

// BUG(语义缺口): 字段访问与对象字面量键的精确跳转/hover。
//
// 背景：compiler.Bindings.ResolveAt 只查源码词法作用域链，struct 字段住在
// 「类型作用域」里、不在词法链上，故 p.Name / Person{Name:...} 的 Name 标识符
// 在 Semantics.Analyze 的引用绑定循环里 ResolveAt 会 miss（resolve=false，
// Definition/Hover 返回 nil）。修复在 semantics.go 的 resolveFieldBinding：
//   - selector 形态 `recv.Field` → Bindings.SelAt（receiver 类型定位字段作用域）；
//   - 字面量键形态 `Type{Field:...}` → 同父类型锚点 + Bindings.FieldOf。
// 两条路径类型都来自 AST 局部锚点，非按名全局扫描。
//
// 这里按「字段名在源码中的精确字节位置」算 line/col 查询，避免手算列导致假阴性。

// fieldPos 返回 src 中第 occurrence 次出现的 substr 的 (line, byteCol)。
func fieldPos(t *testing.T, src, substr string, occurrence int) (int, int) {
	t.Helper()
	off := -1
	for i := 0; i <= occurrence; i++ {
		idx := -1
		searchFrom := 0
		if off >= 0 {
			searchFrom = off + len(substr)
		}
		idx = indexFrom(src, substr, searchFrom)
		if idx < 0 {
			t.Fatalf("substr %q occurrence %d not found", substr, occurrence)
		}
		off = idx
	}
	line, last := 0, 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			last = i + 1
		}
	}
	return line, off - last
}

func indexFrom(s, sub string, from int) int {
	if from > len(s) || sub == "" {
		return -1
	}
	for i := from; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

const fieldAccessSrc = `package main

type Person struct {
	Name string
	Age  int
}

func (p Person) Introduce() string {
	return p.Name + p.Age
}

func main() {
	p := Person{Name: "Alice", Age: 30}
	println(p.Name)
}
`

// 字段声明在 L3:Name / L4:Age（0 基）。
func TestFieldAccessSelectorDefinition(t *testing.T) {
	q := NewQuery(fieldAccessSrc)
	// "p.Name" 在 Introduce body（第 8 行）；取 Name 的精确位置。
	line, col := fieldPos(t, fieldAccessSrc, "p.Name", 0)
	col += 2 // 跳过 "p."
	d := q.Definition(line, col)
	if d == nil {
		t.Fatalf("Definition of p.Name at L%d:%d returned nil", line, col)
	}
	if d.Name != "Name" || d.Loc.Line != 3 {
		t.Fatalf("p.Name def = %q@L%d, want Name@L3", d.Name, d.Loc.Line)
	}
	if h := q.Hover(line, col); h == nil || h.Name != "Name" {
		t.Fatalf("Hover of p.Name = %+v, want Name", h)
	}
}

func TestFieldAccessLiteralKeyDefinition(t *testing.T) {
	q := NewQuery(fieldAccessSrc)
	// "Person{Name:" 的 Name 键。
	line, col := fieldPos(t, fieldAccessSrc, "Person{Name", 0)
	col += len("Person{")
	d := q.Definition(line, col)
	if d == nil {
		t.Fatalf("Definition of Person{Name:...} key at L%d:%d returned nil", line, col)
	}
	if d.Name != "Name" || d.Loc.Line != 3 {
		t.Fatalf("literal key Name def = %q@L%d, want Name@L3", d.Name, d.Loc.Line)
	}
	if h := q.Hover(line, col); h == nil || h.Name != "Name" {
		t.Fatalf("Hover of literal key Name = %+v, want Name", h)
	}
}

// 精确边：字段声明的 References 必须包含 selector 引用与字面量键引用（双向）。
func TestFieldAccessRefEdges(t *testing.T) {
	q := NewQuery(fieldAccessSrc)
	// Name 字段声明锚点（L3）的 NodeID：经 Definition 从任一引用拿到 defID。
	line, col := fieldPos(t, fieldAccessSrc, "p.Name", 0)
	d := q.Definition(line, col+2) // 跳过 "p."
	if d == nil {
		t.Fatal("Definition(p.Name) nil")
	}
	refs := q.Sema.References(d.DefID)
	// 至少 3 处：p.Name(Introduce)、Person{Name:...}、p.Name(main)。
	if len(refs) < 3 {
		t.Fatalf("Name field refs = %d, want >=3", len(refs))
	}
	for _, rid := range refs {
		if q.Sema.Resolve(rid) != d.DefID {
			t.Fatalf("ref %v (offset %d) does not resolve back to Name field", rid, offsetOfNodeID(rid))
		}
	}
}
