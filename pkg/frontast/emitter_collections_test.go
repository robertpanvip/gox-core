package frontast

import (
	"strings"
	"testing"
)

// TestEmitterCollectionsParity 对拍 compiler（token 级忽略空白）：集合链式调用降级产物一致。
func TestEmitterCollectionsParity(t *testing.T) {
	cases := []string{
		// 主流链方法
		"package p\nfunc f(xs []int){ ys := xs.map(x => x * 2); _ = ys }\n",
		"package p\nfunc f(xs []int){ y := xs.filter(x => x > 0); _ = y }\n",
		"package p\nfunc f(xs []int){ y := xs.find(x => x > 0); _ = y }\n",
		"package p\nfunc f(xs []int){ y := xs.reduce((a,x) => a+x, 0); _ = y }\n",
		"package p\nfunc f(xs []int){ xs.forEach(x => println(x)) }\n",
		"package p\nfunc f(xs []int){ s := xs.join(\",\"); _ = s }\n",
		"package p\nfunc f(xs []string){ n := xs.len(); _ = n }\n",
		"package p\nfunc f(xs []int){ b := xs.some(x => x>0); _ = b }\n",
		"package p\nfunc f(xs []int){ b := xs.includes(1); _ = b }\n",
		// MapFilter 融合
		"package p\nfunc f(xs []int){ y := xs.map(x => x*2).filter(x => x>0); _ = y }\n",
		"package p\nfunc f(xs []int){ y := xs.map(x=>x+1).filter(x=>x>0).map(x=>x*2); _ = y }\n",
		// 接收者包 list.Of（外部函数返回 []T）
		"package p\nfunc src() []int { return nil }\nfunc f(){ y := src().map(x => x+1); _ = y }\n",
		// slice 字面量类型提升
		"package p\nfunc f(){ xs := []int{1,2,3}; ys := xs.map(x => x*2); _ = ys }\n",
		"package p\nfunc f(){ y := []int{1,2}.map(x=>x+1); _ = y }\n",
		// flatMap（lambda 复合字面量 body → any）
		"package p\nfunc f(xs []int){ y := xs.flatMap(x => []int{x}); _ = y }\n",
		// 无链调用：[]T 原样保留
		"package p\nfunc f(xs []int) []int { return xs }\n",
		// import 包名豁免（strings.Join 不当集合方法）
		"package p\nimport \"strings\"\nfunc f(){ s := strings.Join(nil, \",\"); _ = s }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterCollectionsKeyFragments 验证关键改写片段（不依赖 compiler）。
func TestEmitterCollectionsKeyFragments(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{
			"package p\nfunc f(xs []int){ ys := xs.map(x => x * 2); _ = ys }\n",
			[]string{"list.List[int]", "xs.Map(", "runtime/list"},
		},
		{
			"package p\nfunc f(xs []int){ y := xs.map(x=>x+1).filter(x=>x>0); _ = y }\n",
			[]string{"xs.MapFilter("},
		},
		{
			"package p\nfunc src() []int { return nil }\nfunc f(){ y := src().map(x=>x+1); _ = y }\n",
			[]string{"src().Map("},
		},
	}
	for _, tc := range cases {
		got := GenerateGoFromTree(Parse(tc.src))
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("缺少片段 %q\n src=%q\n got=%q", w, tc.src, got)
			}
		}
	}
}

// TestEmitterCollectionsReadOnly 验证集合降级不改树。
func TestEmitterCollectionsReadOnly(t *testing.T) {
	for _, src := range []string{
		"package p\nfunc f(xs []int){ ys := xs.map(x => x * 2); _ = ys }\n",
		"package p\nfunc f(xs []int){ y := xs.map(x=>x+1).filter(x=>x>0); _ = y }\n",
		"package p\nfunc f(){ xs := []int{1,2,3}; ys := xs.map(x => x*2); _ = ys }\n",
	} {
		root := Parse(src)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != src {
			t.Errorf("树被改动: src=%q print=%q", src, got)
		}
	}
}

// TestSliceLitTypeInfer 验证切片字面量类型推断修复（[]T{} → TSlice，不污染既有结构）。
func TestSliceLitTypeInfer(t *testing.T) {
	cases := []struct {
		src      string
		wantKind TypeKind
		wantText string
	}{
		{"package p\nfunc f(){ ys := []int{1,2}; _ = ys }\n", TSlice, "[]int"},
		{"package p\nvar ys = [][]string{{\"a\"}}\n", TSlice, "[][]string"},
		{"package p\ntype T struct{}\nvar t = T{}\n", TNamed, "T"},
	}
	for _, tc := range cases {
		root := Parse(tc.src)
		found := false
		walk(root, func(n *Node) bool {
			if n.Kind == NIdent && n.Bind != nil && n.Bind.Kind != BFunc {
				t2 := n.Bind.Type
				if (n.Name == "ys" || n.Name == "t") && t2.Kind == tc.wantKind && t2.Text == tc.wantText {
					found = true
				}
			}
			return true
		})
		if !found {
			t.Errorf("类型推断错: src=%q want kind=%v text=%q", tc.src, tc.wantKind, tc.wantText)
		}
	}
}
