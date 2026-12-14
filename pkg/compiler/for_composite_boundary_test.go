package compiler

import (
	"strings"
	"testing"
)

// TestForHeaderCompositeLitBoundary 是 P1-1 的先红测试：
// for 头部扫描遇到深度 0 的 '{' 时，必须区分「复合字面量的体」与「循环体」。
// range 容器为 []int{...} / map[K]V{...} 时，字面量的 '{' 不能被误判为循环体起点，
// 否则元素（1,2,3）被塞进假 block、真正的循环体语句成了兄弟节点。
//
// 这些断言比单看 ForInit != nil 更有价值：它们验证实际语法边界。
func TestForHeaderCompositeLitBoundary(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		bodyMarker string   // 真循环体里应出现的调用/标识符
		litElems   []string // 复合字面量元素，应存在于 header 而非 body
	}{
		{
			name:       "range-slice-lit",
			src:        "package p\nfunc f() {\n for _, v := range []int{1, 2, 3} {\n println(v)\n }\n}\n",
			bodyMarker: "println",
			litElems:   []string{"1,", "2,", "3"},
		},
		{
			name:       "range-map-lit",
			src:        "package p\nfunc f() {\n for k, v := range map[string]int{\"a\": 1} {\n println(k, v)\n }\n}\n",
			bodyMarker: "println",
			litElems:   []string{"\"a\":", "1"},
		},
		{
			name:       "three-clause-make-append",
			src:        "package p\nfunc f() {\n for x := make([]int, 0); len(x) < 10; x = append(x, 1) {\n println(x)\n }\n}\n",
			bodyMarker: "println",
		},
		{
			name:       "range-nested-slice-lit",
			src:        "package p\nfunc f() {\n for _, row := range [][]int{{1, 2}, {3}} {\n println(row)\n }\n}\n",
			bodyMarker: "println",
		},
		{
			name:       "range-slice-of-struct-lit",
			src:        "package p\nfunc f() {\n for _, v := range []struct{ A int }{{1}, {2}} {\n println(v.A)\n }\n}\n",
			bodyMarker: "println",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			// 无损是底线。
			if got := Print(root); got != tc.src {
				t.Fatalf("Print 不等于源码：\ngot  %q\nwant %q", got, tc.src)
			}
			// 找到 NFor 的直接 NBlock 子节点（真正的循环体）——必须恰好一个。
			var loop *Node
			walk(root, func(n *Node) bool {
				if n.Kind == NFor {
					loop = n
					return false
				}
				return true
			})
			if loop == nil {
				t.Fatal("未找到 NFor")
			}
			var body *Node
			blockCount := 0
			for _, c := range loop.Children {
				if c.Kind == NBlock {
					blockCount++
					body = c
				}
			}
			if blockCount != 1 {
				t.Fatalf("NFor 直接子block 应为 1（循环体），got %d——复合字面量的 '{' 可能被误判为循环体", blockCount)
			}
			bodyText := nodeFlatText(body)
			if !strings.Contains(bodyText, tc.bodyMarker) {
				t.Errorf("循环体应含 %q，got %q", tc.bodyMarker, bodyText)
			}
			// 复合字面量元素不应出现在循环体里。
			for _, elem := range tc.litElems {
				if strings.Contains(bodyText, elem) {
					t.Errorf("复合字面量元素 %q 不应在循环体里，got %q", elem, bodyText)
				}
			}
		})
	}
}
