// emit_ptrargs.go —— 指针实参补 &：期望 *T 而实参写裸 T{...} 时补取址符（与默认值无关，原寄居 emit_defaults.go）。
// 从 emit_defaults.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// collectPtrArgs 扫描所有调用点，对期望类型为 *T、实参为裸 T{...}（无 & 前缀、
// 非 pkg.T）的 NCompositeLit 节点，标记到 c.ptrArgs，emit 期补 '&'。
// 期望类型来源：本文件函数声明的参数类型（FuncView.ParamsList）；外部包函数/方法
// 走 queryExternalType 注入点（默认磁盘 go/types，wasm 可注入）。
func (c *EmitCtx) collectPtrArgs(root *Node) {
	if root == nil || c.resolver == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NCall {
			return true
		}
		v, _ := n.View.(*CallView)
		if v == nil || v.Paren == nil {
			return true
		}
		segs := splitTopParenSegs(v.Paren)
		for idx, seg := range segs {
			if len(seg) == 0 {
				continue
			}
			// 段首节点即实参（NCompositeLit 或 &NCompositeLit）。
			arg := seg[0]
			// 排除 &T{...}（已带取址）。
			if arg.Kind == NUnary && len(arg.Children) > 0 && arg.Children[0].Kind == NPunct && arg.Children[0].Text() == "&" {
				continue
			}
			if arg.Kind != NCompositeLit || len(arg.Children) == 0 {
				continue
			}
			// 字面量类型名（裸标识符，排除 pkg.T selector）。
			tn := arg.Children[0]
			if tn.Kind != NIdent || tn.Name == "" {
				continue
			}
			// 查期望类型。
			expect := c.callParamType(v.Callee, idx)
			if !strings.HasPrefix(expect, "*") {
				continue
			}
			elem := strings.TrimSpace(strings.TrimPrefix(expect, "*"))
			if elem != tn.Name {
				continue
			}
			c.ptrArgs[arg] = true
		}
		return true
	})
}

// callParamType 返回调用 callee 的第 idx 个参数期望类型文本（源码口径）。
func (c *EmitCtx) callParamType(callee *Node, idx int) string {
	if callee == nil {
		return ""
	}
	if callee.Kind == NIdent {
		bd := c.resolver.LookupFrom(callee, callee.Name)
		if bd != nil && bd.Kind == BFunc && bd.Decl != nil && bd.Decl.Kind == NFunc {
			fv, ok := bd.Decl.View.(*FuncView)
			if ok && idx < len(fv.ParamsList) && fv.ParamsList[idx].Type != nil {
				return TypeOf(fv.ParamsList[idx].Type).String()
			}
		}
		return ""
	}
	if callee.Kind == NSelector {
		// selector 调用：取 receiver 变量名与方法名，走外部类型查询注入点。
		recvName, method := "", ""
		walk(callee, func(n *Node) bool {
			if n.Kind == NSelector {
				if n.Children[0].Kind == NIdent {
					recvName = n.Children[0].Name
				}
				if n.Children[len(n.Children)-1].Kind == NIdent {
					method = n.Children[len(n.Children)-1].Name
				}
				return false
			}
			return true
		})
		if recvName != "" && method != "" {
			pkg, ctor := recvCtorCall(recvName, callee, c.resolver)
			if pkg != "" && ctor != "" {
				importPath := ""
				for _, sp := range importSpecs(astRoot(callee)) {
					if sp.alias == pkg {
						importPath = sp.path
						break
					}
				}
				if importPath != "" {
					if t, ok := queryExternalType(importPath, ctor, method, idx); ok && t != "" {
						return t
					}
				}
			}
		}
	}
	return ""
}
