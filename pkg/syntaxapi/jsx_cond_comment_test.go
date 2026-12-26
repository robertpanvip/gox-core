// jsx_cond_comment_test.go —— if 条件块内注释的回归测试。
//
// 背景（真 bug）：cond 模式的 parseChildren 原本不处理注释，if 块内的行注释
// 被并入文本子节点；文本非空白又使主循环的 if 关键字断点（文本全空白才 break）
// 失效，连同行文后的下一条 if 语句头一并吞进文本，语句体 `{...}` 沦为
// JSXChildExpr、裸 JSX 直灌 getter —— 生成 Go 代码语法非法（语法闸门报错）。
// 修复后 cond 模式与 element 模式同口径：注释跳过、文本遇行注释断界。
package syntaxapi

import (
	"strings"
	"testing"
)

// condBranchByTest 取第一个 test 非空的分支（回归测试只需一条链的用例）。
func firstCondBranch(t *testing.T, n *JSXNode) *JSXCondBranch {
	t.Helper()
	for _, c := range n.Children {
		if c.Kind == JSXChildCond && c.Cond != nil && len(c.Cond.Branches) > 0 {
			return &c.Cond.Branches[0]
		}
	}
	t.Fatal("顶层未找到条件块")
	return nil
}

func TestCondBlockLineCommentBetweenConds(t *testing.T) {
	// 复现形态：嵌套 if 内，两个 if 块之间夹行注释（VidPeek stage.gx 实际触发源）。
	src := `<div>if src != "" { <span>a</span>
		// 注释放在两个 if 语句之间
		if err != "" { <span>oops</span> }
	}</div>`
	root := ParseJSX(src, NoPos)
	if root == nil {
		t.Fatal("解析失败")
	}
	br := firstCondBranch(t, root)
	// 分支内应有 1 个元素 + 1 个嵌套条件块；绝不允许出现含 if 语句头的文本。
	var conds, badTexts int
	for _, c := range br.Children {
		switch c.Kind {
		case JSXChildText:
			if strings.Contains(c.Text, "if ") || strings.Contains(c.Text, "//") {
				badTexts++
			}
		case JSXChildCond:
			conds++
		}
	}
	if conds != 1 {
		t.Errorf("嵌套 if 应被识别为条件块，实际 %d 个", conds)
	}
	if badTexts != 0 {
		t.Errorf("注释行不得沦为文本子节点（%d 条含注释/if 的文本）", badTexts)
	}
}

func TestCondBlockCommentVariants(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// rootConds：div 直接子级条件块数；branchConds：首个分支内部条件块数。
		rootConds, branchConds int
	}{
		{"块注释在两个同级 if 之间", `<div>if ok { <span>a</span> }
			/* 块注释 */
			if other { <span>b</span> }</div>`, 2, 0},
		{"行尾注释不吞块内 if", `<div>if ok { <span>a</span> // 尾注
			if other { <span>b</span> }</div>`, 1, 1},
		{"URL 文本不误判为注释", `<div>if ok { <span>http://example.com</span> }</div>`, 1, 0},
		{"注释在两个同级 if 之间及收尾", `<div>if ok { <span>a</span> }
			// 注释
			if other { <span>b</span> }
			// 收尾注释</div>`, 2, 0},
		{"嵌套 if 与块注释", `<div>if ok { <span>a</span>
			/* 块注释 */
			if other { <span>b</span> }</div>`, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := ParseJSX(tc.src, NoPos)
			if root == nil {
				t.Fatal("解析失败")
			}
			// 任意层级都不允许出现含注释/if 语句头的文本子节点。
			var walk func(nodes []*JSXNode)
			badTexts := 0
			walk = func(nodes []*JSXNode) {
				for _, n := range nodes {
					if n == nil {
						continue
					}
					for _, c := range n.Children {
						if c.Kind == JSXChildText &&
							(strings.Contains(c.Text, "if ") || strings.Contains(c.Text, "// ") || strings.Contains(c.Text, "/* ")) {
							badTexts++
						}
						var subs []*JSXNode
						if c.Node != nil {
							subs = append(subs, c.Node)
						}
						if c.Cond != nil {
							for _, br := range c.Cond.Branches {
								for _, cc := range br.Children {
									if cc.Node != nil {
										subs = append(subs, cc.Node)
									}
								}
							}
						}
						walk(subs)
					}
				}
			}
			walk([]*JSXNode{root})
			if badTexts != 0 {
				t.Errorf("含注释/if 的文本子节点 %d 条（注释不得沦为文本）", badTexts)
			}
			// 根级条件块计数。
			var rootConds int
			var firstBranch *JSXCondBranch
			for i := range root.Children {
				c := &root.Children[i]
				if c.Kind != JSXChildCond || c.Cond == nil {
					continue
				}
				rootConds++
				if firstBranch == nil && len(c.Cond.Branches) > 0 {
					firstBranch = &c.Cond.Branches[0]
				}
			}
			if rootConds != tc.rootConds {
				t.Errorf("根级条件块：want %d got %d", tc.rootConds, rootConds)
			}
			if firstBranch == nil {
				if tc.rootConds > 0 {
					t.Fatal("根级条件块存在但取不到分支")
				}
				return
			}
			var branchConds int
			for _, c := range firstBranch.Children {
				if c.Kind == JSXChildCond {
					branchConds++
				}
			}
			if branchConds != tc.branchConds {
				t.Errorf("首个分支内条件块：want %d got %d", tc.branchConds, branchConds)
			}
		})
	}
}

// TestCondBlockCommentCursorParity 守护 skipChildren 与 parseChildren 的游标
// 终点逐字一致（skip* 是 parse* 的镜像实现，readBraced 依赖此契约）。
func TestCondBlockCommentCursorParity(t *testing.T) {
	srcs := []string{
		`<div>if ok { <span>a</span>
			// 注释
			if other { <span>b</span> }</div>`,
		`<div>if ok { <span>a</span> /* 块注释 */ if other { <span>b</span> } // 尾注</div>`,
		`<div>if ok { <span>a</span> http://x <b/> if other { <span>c</span> }</div>`,
	}
	for _, src := range srcs {
		root := ParseJSX(src, NoPos)
		if root == nil {
			t.Fatalf("解析失败: %s", src)
		}
		// skip 侧：独立解析器从 '<' 起点跑 skipElement，游标终点必须一致。
		p2 := newJSXParser(src, NoPos)
		p2.skipElement()
		p1 := newJSXParser(src, NoPos)
		node := p1.parseElement()
		if node == nil {
			t.Fatalf("parseElement 失败: %s", src)
		}
		if p1.i != p2.i {
			t.Errorf("游标终点分叉：parse=%d skip=%d\nsrc=%s", p1.i, p2.i, src)
		}
	}
}
