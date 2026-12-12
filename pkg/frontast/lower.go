package frontast

// 降级 passes：在语法树上完成 GX → Go 的语义改写。每个 pass 只遍历树、读节点语义、
// 改节点，不触碰 token 下标、不做全局 side-table 反查——这是前端 AST 相对 token-transform
// 的核心改进。
//
// 本垂直切片已实现的 pass：
//   - pubonly：无 pub 大写声明 → p_ 前缀；pub 声明 → 大写导出、消除 pub 关键字
//
// 后续阶段（不在本切片）：sig 的 Signal.New 包裹+import 注入、union 的 switch 守卫
// 注入——它们是「代码生成」型降级，产物包含新语句，属于 tree-to-tree 变换。
//
// 每个 pass 用对拍测试（Lower vs compiler.Compile）保证字节等价。

import "strings"

// Lower 依次执行所有已实现的降级 pass。
func Lower(root *Node) *Node {
	lowerPub(root)
	return root
}

// lowerPub 实现 pubonly 语义，一次遍历收集 + 一次遍历改写：
//   - 有 pub 的声明：名字提升为大写，pub 关键字叶标记 Dropped（其后空格保留）
//   - 无 pub 的大写声明：名字 + 引用加 p_ 前缀
//   - 小写声明：原样
//
// 相对 compiler 的 buildCaseMap：这里从树的声明节点直接读 IsPub/Name，无需 Bindings
// side table；引用改写也在同一棵树遍历中完成，不靠 emit 阶段按文本查 caseMap（那会因
// pub 提升与无 pub 大写同名而冲突，需 NoLower 补丁——树上按节点判定天然无此问题）。
func lowerPub(root *Node) {
	privateNames := map[string]bool{}
	pubNames := map[string]bool{}

	// 第一遍：从声明节点收集私有名 / pub 名
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc && n.Kind != NVar {
			return true
		}
		d := declNameNode(n)
		if d == nil {
			return true
		}
		if n.IsPub {
			pubNames[d.Name] = true
		} else if isUpperStart(d.Name) {
			privateNames[d.Name] = true
		}
		return true
	})

	// 第二遍：改写声明名、消除 pub 关键字、改写引用
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NFunc, NVar:
			d := declNameNode(n)
			if d == nil {
				return true
			}
			if n.IsPub {
				setText(d, upperFirst(n.Name))
			} else if privateNames[d.Name] {
				setText(d, "p_"+d.Name)
			}
			if n.IsPub {
				// pub 关键字 Dropped，其后 trivia（空格）保留 → 产物前导空格，
				// 与 compiler 里 pub 被 Skip、space token 仍在的字节表现一致。
				for _, c := range n.Children {
					if c.Kind == NKeyword && c.Tok.Text == "pub" {
						c.Dropped = true
					}
				}
			}
		case NIdent:
			if isDeclName(n) {
				return true // 声明名已在上面处理
			}
			if pubNames[n.Name] {
				setText(n, upperFirst(n.Name))
			} else if privateNames[n.Name] {
				setText(n, "p_"+n.Name)
			}
		}
		return true
	})
}

// declNameNode 返回声明节点的标识符子节点（名字）。
func declNameNode(n *Node) *Node {
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" {
			return c
		}
	}
	return nil
}

// isDeclName 判断标识符节点是否是其父声明的名字节点。
func isDeclName(n *Node) bool {
	if n.Parent == nil || (n.Parent.Kind != NFunc && n.Parent.Kind != NVar) {
		return false
	}
	return declNameNode(n.Parent) == n
}

func setText(n *Node, text string) {
	if n == nil {
		return
	}
	n.TextOverride = &text
}

func isUpperStart(s string) bool {
	if s == "" {
		return false
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) == string(r[:1]) && strings.ToLower(string(r[:1])) != string(r[:1])
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}
