package list

import (
	"math"
	"reflect"
	"strconv"
	"testing"
)

func TestMapTypeChange(t *testing.T) {
	nums := List[int]{1, 2, 3}
	got := nums.Map(strconv.Itoa)
	if !reflect.DeepEqual([]string(got), []string{"1", "2", "3"}) {
		t.Fatalf("Map(strconv.Itoa) = %v", []string(got))
	}
}

func TestFilter(t *testing.T) {
	nums := List[int]{1, 2, 3, 4, 5, 6}
	got := nums.Filter(func(x int) bool { return x%2 == 0 })
	if !reflect.DeepEqual([]int(got), []int{2, 4, 6}) {
		t.Fatalf("Filter(even) = %v", []int(got))
	}
}

func TestReduceTypeChange(t *testing.T) {
	nums := List[int]{1, 2, 3}
	// 累加器类型 R=string，与元素类型 E=int 不同（泛型方法换型）
	got := nums.Reduce("", func(acc string, x int) string {
		return acc + strconv.Itoa(x)
	})
	if got != "123" {
		t.Errorf("Reduce(string) = %q, want 123", got)
	}
}

func TestReduceSameType(t *testing.T) {
	nums := List[int]{1, 2, 3, 4}
	got := nums.Reduce(0, func(acc, x int) int { return acc + x })
	if got != 10 {
		t.Errorf("Reduce(sum) = %d, want 10", got)
	}
}

func TestChainMapFilter(t *testing.T) {
	// 换型链式：int → string → filter
	nums := List[int]{1, 2, 3, 4}
	got := nums.Map(strconv.Itoa).Filter(func(s string) bool { return s != "2" })
	if !reflect.DeepEqual([]string(got), []string{"1", "3", "4"}) {
		t.Fatalf("Map.Filter = %v", []string(got))
	}
}

func TestChainFilterReduce(t *testing.T) {
	nums := List[int]{1, 2, 3, 4, 5, 6}
	got := nums.Filter(func(x int) bool { return x%2 == 0 }).Reduce(0, func(a, b int) int { return a + b })
	if got != 12 {
		t.Errorf("Filter.Reduce = %d, want 12", got)
	}
}

func TestEmptyList(t *testing.T) {
	var empty List[int]
	if empty.Len() != 0 {
		t.Errorf("empty.Len() = %d", empty.Len())
	}
	if got := empty.Reduce(99, func(a, b int) int { return a + b }); got != 99 {
		t.Errorf("empty.Reduce = %d, want init 99", got)
	}
	if got := empty.Map(strconv.Itoa); len(got) != 0 {
		t.Errorf("empty.Map = %v", got)
	}
	called := false
	empty.Each(func(int) { called = true })
	if called {
		t.Error("empty.Each 不应调用回调")
	}
}

func TestOfAndSlice(t *testing.T) {
	raw := []int{1, 2, 3}
	l := Of(raw)
	if l.Len() != 3 {
		t.Fatalf("Of.Len() = %d", l.Len())
	}
	// List 与 []T 底层相同，Of/Slice 是零拷贝适配
	back := Slice(l)
	if !reflect.DeepEqual(back, raw) {
		t.Fatalf("Slice(Of(raw)) = %v", back)
	}
	// 修改通过底层数组可见（验证零拷贝语义）
	back[0] = 100
	if raw[0] != 100 {
		t.Error("Of/Slice 应为零拷贝适配")
	}
}

func TestEach(t *testing.T) {
	nums := List[int]{1, 2, 3}
	sum := 0
	nums.Each(func(x int) { sum += x })
	if sum != 6 {
		t.Errorf("Each sum = %d, want 6", sum)
	}
}

// ---- 新增 JS Array 语义方法 ----

func TestFindAndFindLast(t *testing.T) {
	nums := List[int]{1, 2, 3, 2}
	if v, ok := nums.Find(func(x int) bool { return x > 2 }); !ok || v != 3 {
		t.Errorf("Find(>2) = (%d, %v), want (3, true)", v, ok)
	}
	if v, ok := nums.Find(func(x int) bool { return x > 9 }); ok || v != 0 {
		t.Errorf("Find(>9) = (%d, %v), want (0, false)", v, ok)
	}
	if v, ok := nums.FindLast(func(x int) bool { return x == 2 }); !ok || v != 2 {
		t.Errorf("FindLast(==2) = (%d, %v), want (2, true)", v, ok)
	}
	if v, ok := nums.FindLast(func(x int) bool { return x == 9 }); ok || v != 0 {
		t.Errorf("FindLast(==9) = (%d, %v), want (0, false)", v, ok)
	}
	// 零值元素：靠 ok 区分「找到零值」与「找不到」
	zs := List[int]{0, 1}
	if v, ok := zs.Find(func(x int) bool { return x == 0 }); !ok || v != 0 {
		t.Errorf("Find(==0) = (%d, %v), want (0, true)", v, ok)
	}
}

func TestFindIndexAndFindLastIndex(t *testing.T) {
	nums := List[int]{1, 2, 3, 2}
	if got := nums.FindIndex(func(x int) bool { return x == 2 }); got != 1 {
		t.Errorf("FindIndex(==2) = %d, want 1", got)
	}
	if got := nums.FindIndex(func(x int) bool { return x == 9 }); got != -1 {
		t.Errorf("FindIndex(==9) = %d, want -1", got)
	}
	if got := nums.FindLastIndex(func(x int) bool { return x == 2 }); got != 3 {
		t.Errorf("FindLastIndex(==2) = %d, want 3", got)
	}
	if got := nums.FindLastIndex(func(x int) bool { return x == 9 }); got != -1 {
		t.Errorf("FindLastIndex(==9) = %d, want -1", got)
	}
}

func TestSomeEvery(t *testing.T) {
	nums := List[int]{1, 2, 3}
	if !nums.Some(func(x int) bool { return x == 2 }) {
		t.Error("Some(==2) = false, want true")
	}
	if nums.Some(func(x int) bool { return x == 9 }) {
		t.Error("Some(==9) = true, want false")
	}
	if !nums.Every(func(x int) bool { return x > 0 }) {
		t.Error("Every(>0) = false, want true")
	}
	if nums.Every(func(x int) bool { return x > 1 }) {
		t.Error("Every(>1) = true, want false")
	}
	// JS 边界：空列表 some=false、every=true
	var empty List[int]
	if empty.Some(func(int) bool { return true }) {
		t.Error("empty.Some = true, want false")
	}
	if !empty.Every(func(int) bool { return false }) {
		t.Error("empty.Every = false, want true")
	}
}

func TestIncludesIndexOfLastIndexOf(t *testing.T) {
	nums := List[int]{1, 2, 3, 2}
	if !nums.Includes(3) || nums.Includes(9) {
		t.Error("Includes 结果不符")
	}
	if got := nums.IndexOf(2); got != 1 {
		t.Errorf("IndexOf(2) = %d, want 1", got)
	}
	if got := nums.IndexOf(9); got != -1 {
		t.Errorf("IndexOf(9) = %d, want -1", got)
	}
	if got := nums.LastIndexOf(2); got != 3 {
		t.Errorf("LastIndexOf(2) = %d, want 3", got)
	}
	if got := nums.LastIndexOf(9); got != -1 {
		t.Errorf("LastIndexOf(9) = %d, want -1", got)
	}

	// struct（可比较）与 slice（不可比较）元素都能判定
	type pt struct{ x, y int }
	ps := List[pt]{{1, 2}, {3, 4}}
	if !ps.Includes(pt{3, 4}) || ps.IndexOf(pt{3, 4}) != 1 {
		t.Error("struct 元素 Includes/IndexOf 结果不符")
	}
	ss := List[[]int]{{1, 2}, {3, 4}}
	if !ss.Includes([]int{3, 4}) || ss.IndexOf([]int{3, 4}) != 1 {
		t.Error("slice 元素 Includes/IndexOf 结果不符")
	}

	// SameValueZero：NaN == NaN
	fs := List[float64]{1, math.NaN()}
	if !fs.Includes(math.NaN()) {
		t.Error("Includes(NaN) = false, want true")
	}
	if got := fs.IndexOf(math.NaN()); got != 1 {
		t.Errorf("IndexOf(NaN) = %d, want 1", got)
	}
}

func TestReduceRight(t *testing.T) {
	nums := List[int]{1, 2, 3}
	// 从右往左，累加串为 "321"；R=string 与 E=int 不同
	got := nums.ReduceRight("", func(acc string, x int) string {
		return acc + strconv.Itoa(x)
	})
	if got != "321" {
		t.Errorf("ReduceRight = %q, want 321", got)
	}
	if sum := nums.ReduceRight(0, func(a, b int) int { return a - b }); sum != -6 {
		// ((0-3)-2)-1 = -6（左折是 ((0-1)-2)-3=-6，这里相同的另一佐证是字符串版的 "321" 顺序）
		t.Errorf("ReduceRight(-) = %d, want -6", sum)
	}
}

func TestFlatMap(t *testing.T) {
	nums := List[int]{1, 2, 3}
	got := nums.FlatMap(func(x int) List[string] {
		return List[string]{"a", strconv.Itoa(x)}
	})
	want := []string{"a", "1", "a", "2", "a", "3"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("FlatMap = %v, want %v", []string(got), want)
	}
	// flatMap(x => x) 即为 flat：元素是 List 时展开一层
	nested := List[List[int]]{{1, 2}, {3}}
	if flat := nested.FlatMap(func(x List[int]) List[int] { return x }); !reflect.DeepEqual([]int(flat), []int{1, 2, 3}) {
		t.Fatalf("flatMap identity = %v", []int(flat))
	}
}

func TestSliceAndAt(t *testing.T) {
	xs := List[int]{0, 1, 2, 3, 4}
	cases := []struct {
		name string
		got  List[int]
		want []int
	}{
		{"[1,3)", xs.Slice(1, 3), []int{1, 2}},
		{"[-2]", xs.Slice(-2), []int{3, 4}},
		{"[-3,-1]", xs.Slice(-3, -1), []int{2, 3}},
		{"[2,99]", xs.Slice(2, 99), []int{2, 3, 4}},
		{"[99]", xs.Slice(99), []int{}},
		{"[3,1]", xs.Slice(3, 1), []int{}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual([]int(c.got), c.want) {
			t.Errorf("Slice %s = %v, want %v", c.name, []int(c.got), c.want)
		}
	}
	// Slice 不改原列表
	if !reflect.DeepEqual([]int(xs), []int{0, 1, 2, 3, 4}) {
		t.Errorf("Slice 修改了原列表: %v", []int(xs))
	}
	if v, ok := xs.At(-1); !ok || v != 4 {
		t.Errorf("At(-1) = (%d, %v), want (4, true)", v, ok)
	}
	if _, ok := xs.At(99); ok {
		t.Error("At(99) ok = true, want false")
	}
	if _, ok := xs.At(-99); ok {
		t.Error("At(-99) ok = true, want false")
	}
}

func TestConcatJoin(t *testing.T) {
	xs := List[int]{1, 2}
	out := xs.Concat(List[int]{3, 4}, List[int]{5})
	if !reflect.DeepEqual([]int(out), []int{1, 2, 3, 4, 5}) {
		t.Errorf("Concat = %v", []int(out))
	}
	if !reflect.DeepEqual([]int(xs), []int{1, 2}) {
		t.Error("Concat 修改了原列表")
	}
	if got := xs.Join(); got != "1,2" {
		t.Errorf("Join() = %q, want 1,2", got)
	}
	if got := xs.Join("-"); got != "1-2" {
		t.Errorf("Join(-) = %q, want 1-2", got)
	}
	if got := (List[string]{"a", "b"}).Join("/"); got != "a/b" {
		t.Errorf("Join(string) = %q, want a/b", got)
	}
}

func TestToSortedToReversedWith(t *testing.T) {
	type pair struct{ key, id int }
	xs := List[pair]{{2, 1}, {1, 2}, {2, 3}, {1, 4}}
	sorted := xs.ToSorted(func(a, b pair) bool { return a.key < b.key })
	want := []pair{{1, 2}, {1, 4}, {2, 1}, {2, 3}}
	if !reflect.DeepEqual([]pair(sorted), want) {
		t.Errorf("ToSorted = %v, want %v", []pair(sorted), want)
	}
	if !reflect.DeepEqual([]pair(xs), []pair{{2, 1}, {1, 2}, {2, 3}, {1, 4}}) {
		t.Error("ToSorted 修改了原列表")
	}

	nums := List[int]{0, 1, 2, 3}
	if rev := nums.ToReversed(); !reflect.DeepEqual([]int(rev), []int{3, 2, 1, 0}) {
		t.Errorf("ToReversed = %v", []int(rev))
	}
	if !reflect.DeepEqual([]int(nums), []int{0, 1, 2, 3}) {
		t.Error("ToReversed 修改了原列表")
	}
	if got := nums.With(1, 99); !reflect.DeepEqual([]int(got), []int{0, 99, 2, 3}) {
		t.Errorf("With(1,99) = %v", []int(got))
	}
	if got := nums.With(-1, 99); !reflect.DeepEqual([]int(got), []int{0, 1, 2, 99}) {
		t.Errorf("With(-1,99) = %v", []int(got))
	}
	if got := nums.With(99, 99); !reflect.DeepEqual([]int(got), []int(nums)) {
		t.Errorf("With(越界) 应原样返回副本，got %v", []int(got))
	}
	if !reflect.DeepEqual([]int(nums), []int{0, 1, 2, 3}) {
		t.Error("With 修改了原列表")
	}
}
