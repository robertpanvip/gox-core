// diagnose.go —— frontast 的只读诊断通道（旁路，不改树、不碰生成产物）。
//
// 背景：旧 compiler 对「用了却没导入的组件」不报错，直接生成 Button(...) 交给
// Go 类型检查器；frontast 此前连组件调用都不生成（原样透传），更没有诊断。
// 本文件补上这个能力：大写 / 含 '.' 的标签一律按【组件库组件】识别，本文件
// 既无同名声明、也无任何 import 时给出带坐标诊断。
//
// 口径（单文件保守）：
//   - 小写原生元素（div/span/path…）走 runtime/scene 预置的强类型 Props 契约，
//     不是组件，不参与本诊断（它们已在建树期按具体节点类型强类型化）。
//   - <For> 等内置控制组件豁免——它们是语言内建 opcode，不是组件库组件。
//   - 组件名在本文件有声明（func/type/var/const）或有 import（别名/包名）→ 不报。
//   - 本文件存在任意 import → 不报（保守，避免把经 import 引入、本文件无法
//     静态判定的组件误报；宁可漏报也不误伤）。
//   - 否则报 jsx-comp-undeclared。
//
// 严格只读：Diagnose 不修改任何节点、不污染 Print(Parse(src))，也不影响
// GenerateGoFromTree 的字符串产物。组件 Props 的字段级强类型校验属于后续切片
// （需注入组件库契约），本通道只负责「组件是否已声明/可导入」这一层。
package frontast

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// Diag 是 frontast 的一条只读诊断。
type Diag struct {
	Code    string       // 稳定诊断码，如 "jsx-comp-undeclared"
	Message string       // 可读消息（含修法提示）
	Pos     compiler.Pos // GX 源码坐标（行/列/偏移）
}

// Diagnose 对 root 做单文件保守诊断，返回诊断列表（只读，不修改树）。
// 当前覆盖：未声明 / 未导入的 JSX 组件。
func Diagnose(root *Node) []Diag {
	if root == nil {
		return nil
	}
	declared, hasImport := collectFileSymbols(root)
	var out []Diag
	walk(root, func(n *Node) bool {
		if n.Kind == NJsx && n.JsxInfo != nil {
			collectCompDiags(n, n.JsxInfo, declared, hasImport, &out)
		}
		return true
	})
	return out
}

// collectFileSymbols 收集本文件所有声明名（含局部，保守起见）与 import 情况。
// 返回 (声明名集合, 是否存在任意 import)。
func collectFileSymbols(root *Node) (map[string]bool, bool) {
	declared := map[string]bool{}
	hasImport := false
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NFunc, NVar, NConst, NType:
			if n.Name != "" {
				declared[n.Name] = true
			}
		case NImport:
			hasImport = true
			// import alias 与路径末段（默认包名）都算「可能提供该名字」。
			for _, c := range n.Children {
				switch c.Kind {
				case NIdent:
					if c.Name != "" {
						declared[c.Name] = true
					}
				case NLit:
					if path, err := strconv.Unquote(c.Tok.Text); err == nil {
						if i := strings.LastIndex(path, "/"); i >= 0 {
							path = path[i+1:]
						}
						if path != "" {
							declared[path] = true
						}
					}
				}
			}
		}
		return true
	})
	return declared, hasImport
}

// jsxBuiltinControl 报告 name 是否为语言内建的控制组件（非组件库组件，豁免诊断）。
func jsxBuiltinControl(name string) bool {
	switch name {
	case "For":
		return true
	}
	return false
}

// collectCompDiags 递归遍历 JsxInfo 旁挂树，对每个组件节点按保守口径判定。
// 坐标取 NJsx 叶子 token——整个 JSX 块是单个 token，块内嵌套组件共用该坐标。
func collectCompDiags(owner *Node, info JsxNodeI, declared map[string]bool, hasImport bool, out *[]Diag) {
	if info == nil {
		return
	}
	if info.IsComponent() {
		name := info.ElemName()
		head := strings.SplitN(name, ".", 2)[0] // ui.Button → ui（import 别名/包名）
		if !jsxBuiltinControl(name) && !declared[name] && !declared[head] && !hasImport {
			*out = append(*out, Diag{
				Code: "jsx-comp-undeclared",
				Message: "组件 <" + name + "> 未声明也未导入：" +
					"大写标签按组件库组件识别，请先 import 组件库或在本文件定义该组件",
				Pos: owner.Tok.Pos,
			})
		}
	}
	for _, c := range info.ElemChildren() {
		if c.Kind == JsxChildElement && c.Node != nil {
			collectCompDiags(owner, c.Node, declared, hasImport, out)
		}
	}
}
