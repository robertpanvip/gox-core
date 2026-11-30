package probe

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// AssertOne 对一条断言在一个 Snapshot 上求值（backend-agnostic，纯树/矩形计算）。
func AssertOne(snap *Snapshot, a Assertion) AssertResult {
	r := AssertResult{Kind: a.Kind}
	tol := a.Tol
	if tol <= 0 {
		tol = 1
	}
	if snap == nil {
		r.Detail = "snapshot 为空"
		return r
	}

	switch a.Kind {
	case "text":
		// 文本包含断言：全树拼接文本包含 a.Text。
		all := fullTreeText(snap.Tree)
		ok := strings.Contains(all, a.Text)
		if a.Value != "" { // Value 可作反向断言 "!=" 前缀
			if strings.HasPrefix(a.Value, "!") {
				ok = !strings.Contains(all, a.Text)
			}
		}
		r.OK = ok
		r.Detail = fmt.Sprintf("text %q in UI = %v", a.Text, ok)
		return r

	case "exists":
		nodes := FindNodes(snap.Tree, a.Node)
		r.OK = len(nodes) > 0
		r.Detail = fmt.Sprintf("node %q count=%d", a.Node, len(nodes))
		return r

	case "count":
		nodes := FindNodes(snap.Tree, a.Node)
		if a.Count == nil {
			r.Detail = "count 断言缺少 count 字段"
			return r
		}
		r.OK = len(nodes) == *a.Count
		r.Detail = fmt.Sprintf("node %q count=%d want=%d", a.Node, len(nodes), *a.Count)
		return r

	case "tree":
		// tree 断言：gx-name 节点的子树文本精确/包含匹配（Value 为期望）。
		nodes := FindNodes(snap.Tree, a.Node)
		if len(nodes) == 0 {
			r.Detail = fmt.Sprintf("node %q 未找到", a.Node)
			return r
		}
		got := FullText(nodes[0])
		want := a.Value
		if want == "" {
			want = a.Text
		}
		r.OK = strings.Contains(got, want)
		r.Detail = fmt.Sprintf("node %q text=%q want contains %q", a.Node, got, want)
		return r

	case "attrs":
		nodes := FindNodes(snap.Tree, a.Node)
		if len(nodes) == 0 {
			r.Detail = fmt.Sprintf("node %q 未找到", a.Node)
			return r
		}
		got, exists := nodes[0].Props[a.Attr]
		want := a.Value
		if strings.HasPrefix(want, "!") { // 反向
			r.OK = got != strings.TrimPrefix(want, "!")
			r.Detail = fmt.Sprintf("node %q attr[%s]=%q != %q", a.Node, a.Attr, got, strings.TrimPrefix(want, "!"))
			return r
		}
		if !exists {
			// 允许数值属性通过 rect 之外的宽松匹配：视为空字符串再比对
			got = ""
		}
		r.OK = strings.TrimSpace(got) == strings.TrimSpace(want)
		r.Detail = fmt.Sprintf("node %q attr[%s]=%q want %q (exists=%v)", a.Node, a.Attr, got, want, exists)
		return r

	case "rect":
		nodes := FindNodes(snap.Tree, a.Node)
		if len(nodes) == 0 {
			r.Detail = fmt.Sprintf("node %q 未找到", a.Node)
			return r
		}
		box := nodes[0].Rect
		if box == nil {
			r.Detail = fmt.Sprintf("node %q 无布局信息", a.Node)
			return r
		}
		var parts []string
		ok := true
		checks := []struct {
			name string
			want *float64
			got  float64
		}{
			{"x", a.X, box.X}, {"y", a.Y, box.Y},
			{"w", a.W, box.W}, {"h", a.H, box.H},
		}
		for _, c := range checks {
			if c.want == nil {
				continue
			}
			if math.Abs(c.got-*c.want) > tol {
				ok = false
			}
			parts = append(parts, fmt.Sprintf("%s=%.1f(want %.1f)", c.name, c.got, *c.want))
		}
		if len(parts) == 0 {
			r.Detail = "rect 断言缺少 x/y/w/h"
			return r
		}
		r.OK = ok
		r.Detail = fmt.Sprintf("node %q rect %s tol=%.1f", a.Node, strings.Join(parts, " "), tol)
		return r

	case "node":
		// node 断言：gx-name 节点存在且有非空布局（AI 观察闭环的最小校验）。
		nodes := FindNodes(snap.Tree, a.Node)
		if len(nodes) == 0 {
			r.Detail = fmt.Sprintf("node %q 未找到", a.Node)
			return r
		}
		r.OK = nodes[0].Rect != nil || nodes[0].Text != "" || len(nodes[0].Children) > 0
		r.Detail = fmt.Sprintf("node %q found id=%s rect=%v", a.Node, nodes[0].ID, nodes[0].Rect != nil)
		return r

	default:
		r.Detail = fmt.Sprintf("未知断言类型 %q", a.Kind)
		return r
	}
}

// AssertAll 顺序执行多条断言，全部通过才返回 OK。
func AssertAll(snap *Snapshot, assertions []Assertion) []AssertResult {
	out := make([]AssertResult, 0, len(assertions))
	for _, a := range assertions {
		out = append(out, AssertOne(snap, a))
	}
	return out
}

// AssertAllPass 返回是否全部通过 + 失败详情汇总。
func AssertAllPass(results []AssertResult) (bool, string) {
	var fails []string
	for _, r := range results {
		if !r.OK {
			fails = append(fails, r.Detail)
		}
	}
	if len(fails) == 0 {
		return true, fmt.Sprintf("%d assertions passed", len(results))
	}
	return false, strings.Join(fails, "; ")
}

func fullTreeText(roots []*TreeNode) string {
	var b strings.Builder
	for _, r := range roots {
		b.WriteString(FullText(r))
	}
	return b.String()
}

// ParseNumber 断言表从字符串解析数值的辅助（CLI/JSON 场景用）。
func ParseNumber(s string) (float64, error) {
	s = strings.TrimSpace(s)
	return strconv.ParseFloat(s, 64)
}
