package gxcore

// frontscan.go —— 基于 compiler 树的声明/锚点扫描 helper。
//
// workspace/typelink 的索引构建原先用 gxcore 自建 AST 的 Node.Kind/Name/
// IsDeclaration/Children 遍历。本文件提供等价的 compiler 版 helper：
//   - frontWalk：遍历整棵树
//   - frontNameLeaf：取声明节点的名字叶（提供权威字节锚点）
//   - frontByteRange：取节点覆盖的字节区间
//   - frontDeclRole：compiler NodeKind → SymbolRole
// 字节偏移与 gxcore AST 同源（都取 Tok.Pos.Offset），保证索引锚点不变。

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// frontWalk 深度优先遍历 compiler 树。fn 返回 false 停止该子树。
func frontWalk(n *compiler.Node, fn func(*compiler.Node) bool) {
	if n == nil || !fn(n) {
		return
	}
	for _, c := range n.Children {
		frontWalk(c, fn)
	}
}

// frontNameLeaf 返回声明节点的名字标识符叶（供名字锚点）。
// 覆盖 func/type/field/var/enum/method，优先用 View 的名字指针，
// 退化时在子树里找第一个"非关键字"的同名或首个标识符叶。
func frontNameLeaf(n *compiler.Node) *compiler.Node {
	if n == nil {
		return nil
	}
	switch v := n.View.(type) {
	case *compiler.FuncView:
		if v.Name != nil {
			return v.Name
		}
	case *compiler.TypeView:
		if v.Name != nil {
			return v.Name
		}
	case *compiler.FieldView:
		if v.Name != nil {
			return v.Name
		}
	case *compiler.VarView:
		if len(v.Names) > 0 {
			return v.Names[0]
		}
	}
	// 退化：子树首个合法标识符叶（跳过 pub/sig 等修饰符关键字）。
	var found *compiler.Node
	frontWalk(n, func(c *compiler.Node) bool {
		if found != nil || c == nil {
			return false
		}
		if c.Kind == compiler.NIdent && c.Name != "" && !isFrontModifier(c.Name) {
			found = c
			return false
		}
		return true
	})
	return found
}

// frontModifiers 返回声明节点上的修饰符名集合（pub/sig 等）。
func frontModifiers(n *compiler.Node) map[string]bool {
	out := map[string]bool{}
	if n == nil {
		return out
	}
	for _, c := range n.Children {
		if c.Kind == compiler.NIdent && isFrontModifier(c.Name) {
			out[c.Name] = true
		}
	}
	return out
}

func isFrontModifier(s string) bool {
	switch s {
	case "pub", "sig", "let", "const", "static":
		return true
	}
	return false
}

// frontIsPub 判断声明是否带 pub 修饰符：优先读节点 IsPub 标注，退化查子树修饰符叶。
func frontIsPub(n *compiler.Node) bool {
	if n == nil {
		return false
	}
	if n.IsPub {
		return true
	}
	return frontModifiers(n)["pub"]
}

// frontByteRange 返回节点覆盖的 [start,end) 字节区间：取子树所有带 Tok 叶的最小
// Offset 与最大 Offset+len(Text)。声明节点的 Tok 常为零值，故必须下探叶。
func frontByteRange(n *compiler.Node) (int, int) {
	start, end := -1, -1
	frontWalk(n, func(c *compiler.Node) bool {
		if c == nil {
			return true
		}
		if c.Tok.Pos.Offset >= 0 && c.Text() != "" {
			s := c.Tok.Pos.Offset
			e := s + len(c.Text())
			if start < 0 || s < start {
				start = s
			}
			if e > end {
				end = e
			}
		}
		return true
	})
	return start, end
}

// frontNameRange 返回声明名叶的 [start,end) 字节区间（权威编辑锚点）。
func frontNameRange(n *compiler.Node) (int, int, bool) {
	leaf := frontNameLeaf(n)
	if leaf == nil {
		return 0, 0, false
	}
	start := leaf.Tok.Pos.Offset
	return start, start + len(leaf.Text()), true
}

// frontDotImportPaths 从 compiler 树提取所有点导入 `import . "path"` 的路径。
// parseImport 修复后，单条与分组形态都建成单一 NImport（含 NIdent(".") 别名 +
// NLit 路径），因此可从树直接读取，无需再回退到源码 token 流扫描。
// `_` 导入别名不是 "."，天然被排除；具名/默认导入同样不匹配。
func frontDotImportPaths(root *compiler.Node) []string {
	out := []string{}
	if root == nil {
		return out
	}
	frontWalk(root, func(n *compiler.Node) bool {
		if n.Kind != compiler.NImport {
			return true
		}
		hasDot := false
		path := ""
		for _, c := range n.Children {
			if c.Kind == compiler.NIdent && c.Name == "." {
				hasDot = true
			}
			if c.Kind == compiler.NLit {
				t := strings.Trim(c.Text(), "\"`")
				if p, err := strconv.Unquote("\"" + t + "\""); err == nil {
					path = p
				} else {
					path = t
				}
			}
		}
		if hasDot && path != "" {
			out = append(out, path)
		}
		return true
	})
	return out
}

// frontDeclRole 按 compiler NodeKind 映射对外 SymbolRole。
func frontDeclRole(k compiler.NodeKind) SymbolRole {
	switch k {
	case compiler.NFunc, compiler.NMethod:
		return RoleFunction
	case compiler.NType:
		return RoleType
	case compiler.NEnum, compiler.NEnumMember:
		return RoleEnum
	default:
		return RoleVariable
	}
}
