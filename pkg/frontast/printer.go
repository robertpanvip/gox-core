package frontast

import "strings"

// Print 从语法树打印源码。纯结构遍历：按 Children 顺序输出叶节点文本，
// 保留全部 trivia；跳过 Dropped 节点。降级 passes 通过改 TextOverride/Dropped
// 与插入子树控制输出，printer 本身不含任何语法特判。
func Print(root *Node) string {
	var b strings.Builder
	printNode(&b, root)
	return b.String()
}

func printNode(b *strings.Builder, n *Node) {
	if n == nil || n.Dropped {
		return
	}
	if len(n.Children) == 0 {
		b.WriteString(n.Text())
		return
	}
	for _, c := range n.Children {
		printNode(b, c)
	}
}
