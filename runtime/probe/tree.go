package probe

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 默认每节点保留的属性键（P0 节点树快照）。刻意是小集合：覆盖 AI 判断布局、
// 可见性、可访问性所需，又不把整帧 props 全量倒出。
var defaultPropKeys = []string{
	"gx-name", "id", "class", "width", "height", "bg", "color",
	"flex", "flex-direction", "align-items", "justify-content",
	"padding", "padding-left", "padding-right", "padding-top", "padding-bottom",
	"margin", "margin-left", "margin-right", "margin-top", "margin-bottom",
	"font-size", "font-weight", "text-align", "letter-spacing",
	"border-radius", "border-width", "border-color",
	"transform", "opacity", "overflow",
	// 阶段 3：真实应用的稳定交互选择器（data-action/class/data-index 等）。
	// 这些是 GX 编译器从源码属性直接透传的稳定标识，跨后端一致、不随帧变化。
	"data-action", "data-index", "data-line", "data-testid", "role",
}

// BoxProvider 由后端实现：给出节点 ID 对应的布局盒与裁剪盒。
// 三端各自从自己的布局缓存取（Skia layoutCache / Rust DebugAllBoxes / Web getBoundingClientRect）。
type BoxProvider func(id gxscene.NodeID) (box Rect, clip Rect, hasClip bool, ok bool)

// BuildTree 从场景树根节点构造结构化 TreeNode 森林。
// boxOf 可为 nil（此时不带布局信息，如 Web 未加载完成的场景）。
func BuildTree(root *gxscene.Node, boxOf BoxProvider, propsLimit int) []*TreeNode {
	if root == nil {
		return nil
	}
	if propsLimit <= 0 {
		propsLimit = len(defaultPropKeys)
	}
	one := buildTreeNode(root, "0", boxOf, propsLimit, 0)
	if one == nil {
		return nil
	}
	return []*TreeNode{one}
}

func buildTreeNode(n *gxscene.Node, parent string, boxOf BoxProvider, propsLimit int, depth int) *TreeNode {
	if n == nil || depth > 64 {
		return nil
	}
	id := n.ID.String()
	t := &TreeNode{
		ID:     id,
		Parent: parent,
		Kind:   nodeKind(n),
	}
	if n.Type == gxscene.NodeText {
		t.Text = n.Text
	} else if name := propString(n.Props, "gx-name"); name != "" {
		t.Name = name
	}
	if len(n.Props) > 0 {
		keys := pickProps(n.Props, propsLimit)
		if len(keys) > 0 {
			t.Props = make(map[string]string, len(keys))
			for _, k := range keys {
				t.Props[k] = propString(n.Props, k)
			}
		}
	}
	if boxOf != nil {
		if box, clip, hasClip, ok := boxOf(n.ID); ok {
			b := box
			t.Rect = &b
			if hasClip {
			c := clip
				t.Clip = &c
			}
		}
	}
	for _, c := range n.Children {
		if child := buildTreeNode(c, id, boxOf, propsLimit, depth+1); child != nil {
			t.Children = append(t.Children, child)
		}
	}
	return t
}

func nodeKind(n *gxscene.Node) string {
	if n.Type == gxscene.NodeText {
		return "text"
	}
	if n.Kind != "" {
		return n.Kind
	}
	switch n.Type {
	case gxscene.NodeFragment:
		return "#frag"
	default:
		return "div"
	}
}

func pickProps(props map[string]any, limit int) []string {
	out := make([]string, 0, limit)
	// 先按默认优先级键（稳定顺序）
	for _, k := range defaultPropKeys {
		if _, ok := props[k]; ok {
			out = append(out, k)
			if len(out) >= limit {
				return out
			}
		}
	}
	// 再补 gx-* 扩展属性（选择器/可访问性线索）
	rest := make([]string, 0)
	for k := range props {
		if strings.HasPrefix(k, "gx-") {
			found := false
			for _, p := range out {
				if p == k {
					found = true
					break
				}
			}
			if !found {
				rest = append(rest, k)
			}
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		out = append(out, k)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func propString(props map[string]any, key string) string {
	if props == nil {
		return ""
	}
	v, ok := props[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(v)
	}
}

// FlattenTree 把树展开成节点列表（深度优先），便于断言按 name/kind/text 检索。
func FlattenTree(roots []*TreeNode) []*TreeNode {
	var out []*TreeNode
	var walk func(*TreeNode)
	walk = func(t *TreeNode) {
		if t == nil {
			return
		}
		out = append(out, t)
		for _, c := range t.Children {
			walk(c)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}

// ParseSelector 解析属性选择器。支持 "key=value" 形式，key 为节点属性名
// （class / data-action / data-index / data-testid / role 等任意属性），
// 以及两个特例：text=xxx（节点文本精确）、id=xxx / gx-name=xxx（身份）。
// 不含 "=" 的裸串返回 ok=false，由 FindNodes 走旧的兜底优先级语义。
func ParseSelector(s string) (key, value string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", false
	}
	i := strings.IndexByte(s, '=')
	if i <= 0 {
		return "", "", false
	}
	key, value = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	if key == "" || value == "" {
		return "", "", false
	}
	return key, value, true
}

// FindNodes 按选择器在树中查找节点。
//   - 属性选择器 "key=value"：优先按属性精确匹配（阶段 3 真实应用稳定定位）；
//   - 裸串：按 gx-name > 节点 ID > text 精确 > kind 的优先级兜底。
func FindNodes(roots []*TreeNode, selector string) []*TreeNode {
	if selector == "" {
		return nil
	}
	all := FlattenTree(roots)
	if key, value, ok := ParseSelector(selector); ok {
		var out []*TreeNode
		for _, n := range all {
			switch strings.ToLower(key) {
			case "text":
				if n.Text == value {
					out = append(out, n)
				}
			case "id":
				if n.ID == value {
					out = append(out, n)
				}
			case "gx-name", "name":
				if n.Name == value {
					out = append(out, n)
				}
			case "kind":
				if n.Kind == value {
					out = append(out, n)
				}
			default:
				if got, exists := n.Props[key]; exists && got == value {
					out = append(out, n)
				}
			}
		}
		return out
	}
	var nameMatches, idMatches, textMatches, kindMatches []*TreeNode
	for _, n := range all {
		if n.Name != "" && n.Name == selector {
			nameMatches = append(nameMatches, n)
		}
		if n.ID == selector {
			idMatches = append(idMatches, n)
		}
		if n.Text != "" && n.Text == selector {
			textMatches = append(textMatches, n)
		}
		if n.Kind == selector {
			kindMatches = append(kindMatches, n)
		}
	}
	for _, group := range [][]*TreeNode{nameMatches, idMatches, textMatches, kindMatches} {
		if len(group) > 0 {
			return group
		}
	}
	return nil
}

// FullText 返回节点子树的拼接文本（用于 text 包含断言）。
func FullText(t *TreeNode) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*TreeNode)
	walk = func(n *TreeNode) {
		if n.Text != "" {
			b.WriteString(n.Text)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(t)
	return b.String()
}
