// infer_lambda.go —— lambda 参数/返回类型推断（从 infer.go 拆出，保持单文件聚焦）。
//
// GX 箭头函数 `x => x+1` 省略了参数与返回类型，降级成 Go func 字面量时必须补全：
//
//	x => x+1          → func(x int) int { return x+1 }
//	(x int) => x+1    → func(x int) int { return x+1 }
//	() => 42          → func() int { return 42 }
//	x => { return x } → func(x any) { return x }   （花括号体无返回类型）
//
// 事实来源：
//   - 参数：显式 TypeText > 从结构化 bodyExpr 反推 > any；
//   - 返回：block→void；body 顶层是 void 调用（print/println/panic/delete/close、
//     本文件无返回值函数、effect 回调）→void；否则 exprType(bodyExpr) 的 literal 兜底。
//
// 严格只读：只回填 LambdaParams.TypeText / LambdaResult 与旁挂 bodyExpr 上的 Bind，
// 不改 Children/Tok，Print(Parse(src))==src 不变。
package compiler

import "strings"

// lambdaVoidBuiltins 调用后无返回值，作为 lambda body 时必须生成 func(){...}。
var lambdaVoidBuiltins = map[string]bool{
	"print": true, "println": true, "panic": true,
	"delete": true, "close": true,
}

// lambdaVoidCallbacks 期望无返回值回调的上下文调用名。
var lambdaVoidCallbacks = map[string]bool{
	"effect": true, "Effect": true,
}

// inferLambdaSemantics 推断并回填单个 NLambda 的参数类型与返回类型。
// e.funcsByName 必须在调用前建好（InferTypes pass1 之后）。
func inferLambdaSemantics(n *Node, e *inferEngine) {
	if n == nil || n.Kind != NLambda {
		return
	}

	// 1) 参数类型：显式 > body 反推 > any；同时把类型挂到 bodyExpr 的参数引用叶上，
	//    使后续 exprType(bodyExpr) 能沿 BParam 绑定取到参数类型。
	types := make([]TypeInfo, len(n.LambdaParams))
	n.LambdaParamTypes = make([]string, len(n.LambdaParams))
	n.LambdaParamTypeInfos = make([]TypeInfo, len(n.LambdaParams))
	for i, lp := range n.LambdaParams {
		var t TypeInfo
		if strings.TrimSpace(lp.TypeText) != "" {
			t = TypeOfText(lp.TypeText)
		} else {
			t = lambdaParamFromBody(n.LambdaBodyExpr, lp.Name)
		}
		if !known(t) {
			t = namedType("any")
		}
		types[i] = t
		// 原始 TypeText 保持不变；推断结果单独记录（区分源码事实与推断结论）。
		n.LambdaParamTypes[i] = t.String()
		// 同一推断结论的结构化形态旁挂，供下游免去 String()→TypeOfText 往返。
		n.LambdaParamTypeInfos[i] = t
	}
	bindLambdaParamRefs(n.LambdaBodyExpr, n.LambdaParams, types)

	// 2) 返回类型。字符串字段与结构化字段同一次回填，避免下游再 TypeOfText 解析。
	setLambdaResult := func(t TypeInfo) {
		n.LambdaResult = t.String()
		n.LambdaResultType = t
	}
	if n.LambdaBlock {
		setLambdaResult(namedType("void"))
		return
	}
	if lambdaBodyVoid(n, e) {
		setLambdaResult(namedType("void"))
		return
	}
	be := n.LambdaBodyExpr
	// 复合字面量 body（x => T{...} / []T{...}）：compiler.inferExprType 不识别，
	// 一律降级 any。此处对齐（否则 exprType 会推出精确类型，与 compiler 产物不符）。
	if be != nil && be.Kind == NCompositeLit {
		setLambdaResult(namedType("any"))
		return
	}
	result := e.exprType(be)
	if !known(result) {
		result = lambdaResultLiteralFallback(be)
	}
	if !known(result) {
		result = namedType("any")
	}
	// sig getter 作为 lambda 返回值时读的是信号值：Signal.computed(() => count)
	// 推断 func() int 而非 func() Signal[int]（对齐 compiler）。剥掉一层 Signal 包装。
	if result.Signal && len(result.Elem) > 0 {
		result = result.Elem[0]
	}
	setLambdaResult(result)
}

// bindLambdaParamRefs 给 bodyExpr 中与参数同名的标识符叶挂 BParam 绑定。
// 写入的是旁挂 Bind 字段（非树结构），不影响无损打印；bodyExpr 已在 Children，
// 这些叶与主树共享 token，故按名字匹配即可绑定，无需按位置拷贝。
func bindLambdaParamRefs(body *Node, params []LambdaParamInfo, types []TypeInfo) {
	if body == nil {
		return
	}
	byName := map[string]TypeInfo{}
	for i, lp := range params {
		if lp.Name != "" && i < len(types) {
			byName[lp.Name] = types[i]
		}
	}
	walk(body, func(n *Node) bool {
		if n.Kind == NIdent && n.Name != "" {
			if t, ok := byName[n.Name]; ok {
				n.Bind = &Binding{Name: n.Name, Kind: BParam, Type: t, Decl: body}
			}
		}
		return true
	})
}

// lambdaParamFromBody 从结构化 body 反推参数类型：参数参与二元运算时取另一操作数的类型。
// 对齐 compiler.inferParamTypeFromBody 的「x + <literal> / <literal> + x、len(x)」规则。
func lambdaParamFromBody(body *Node, name string) TypeInfo {
	if body == nil || name == "" {
		return unknownType()
	}
	var found TypeInfo
	walk(body, func(n *Node) bool {
		if known(found) {
			return false
		}
		switch n.Kind {
		case NBinary:
			bv, _ := n.View.(*BinaryView)
			if bv == nil || bv.Op == nil {
				return true
			}
			op := bv.Op.Text()
			switch op {
			case "+", "-", "*", "/", "%", "<", ">", "<=", ">=", "==", "!=":
				if isParamIdent(bv.Left, name) {
					if t := lambdaOperandType(bv.Right); known(t) {
						found = t
						return false
					}
				}
				if isParamIdent(bv.Right, name) {
					if t := lambdaOperandType(bv.Left); known(t) {
						found = t
						return false
					}
				}
			}
		case NCall:
			cv, _ := n.View.(*CallView)
			if cv != nil && cv.Callee != nil && cv.Callee.Kind == NIdent && cv.Callee.Name == "len" {
				if len(cv.Args) == 1 && isParamIdent(cv.Args[0], name) {
					found = namedType("string") // 与 compiler 一致：string 还是 slice 不定，默认 string
					return false
				}
			}
		}
		return true
	})
	return found
}

// isParamIdent 判断节点是否为名为 name 的标识符叶（跳过 trivia 由调用方保证结构）。
func isParamIdent(n *Node, name string) bool {
	if n == nil {
		return false
	}
	if n.Kind == NIdent && n.Name == name {
		return true
	}
	// 带括号的单标识符 (x)
	if n.Kind == NParen {
		return isParamIdent(firstExprNode(n), name)
	}
	return false
}

// lambdaOperandType 取二元运算另一操作数的类型：字面量直接推，标识符按已知绑定推。
func lambdaOperandType(n *Node) TypeInfo {
	if n == nil {
		return unknownType()
	}
	if n.Kind == NLit {
		return inferTypeFromValue(n)
	}
	if n.Kind == NIdent {
		if n.Name == "true" || n.Name == "false" {
			return namedType("bool")
		}
		if n.Bind != nil {
			return n.Bind.Type
		}
	}
	return unknownType()
}

// lambdaBodyVoid 判断 lambda body 是否无返回值（生成 func(){...} 而非 return ...）。
func lambdaBodyVoid(n *Node, e *inferEngine) bool {
	be := n.LambdaBodyExpr
	if be == nil {
		return false
	}
	// body 顶层是调用：callee 是 void builtin 或本文件无返回值函数。
	if be.Kind == NCall {
		cv, _ := be.View.(*CallView)
		if cv != nil && cv.Callee != nil {
			callee := lambdaCalleeName(cv.Callee)
			if lambdaVoidBuiltins[callee] {
				return true
			}
			if e != nil {
				for _, fn := range e.funcsByName[callee] {
					t := e.funcReturn(fn)
					if !known(t) { // 无返回值函数
						return true
					}
				}
			}
		}
	}
	// 处于 effect/Effect 回调参数位置。
	p := n.Parent
	if p != nil && p.Kind == NCall {
		cv, _ := p.View.(*CallView)
		if cv != nil && cv.Callee != nil && lambdaVoidCallbacks[lambdaCalleeName(cv.Callee)] {
			return true
		}
	}
	return false
}

// lambdaCalleeName 取被调用表达式的名字（标识符或选择器尾字段）。
func lambdaCalleeName(n *Node) string {
	if n == nil {
		return ""
	}
	if n.Kind == NIdent {
		return n.Name
	}
	if n.Kind == NSelector {
		sv, _ := n.View.(*SelectorView)
		if sv != nil && sv.Field != nil {
			return sv.Field.Name
		}
		for _, c := range n.Children {
			if c.Kind == NIdent && c != firstExprNode(n) {
				return c.Name
			}
		}
	}
	return ""
}

// lambdaResultLiteralFallback 在 exprType 判不出时，用顶层字面量兜底返回类型。
// （exprType 已覆盖大部分形态，这里处理 token 级比较/算术在 AST 里被规范化后的边角。）
func lambdaResultLiteralFallback(be *Node) TypeInfo {
	if be == nil {
		return unknownType()
	}
	// len(...) → int（bodyExpr 旁挂未经 Resolve，len 无 BFunc 绑定，exprType 判不出）。
	if be.Kind == NCall {
		cv, _ := be.View.(*CallView)
		if cv != nil && cv.Callee != nil && cv.Callee.Kind == NIdent && cv.Callee.Name == "len" {
			return namedType("int")
		}
	}
	if be.Kind == NLit {
		return inferTypeFromValue(be)
	}
	if be.Kind == NIdent {
		if be.Name == "true" || be.Name == "false" {
			return namedType("bool")
		}
		if be.Name == "len" {
			return namedType("int")
		}
	}
	// 找顶层第一个显著字面量（跳过嵌套括号内）。
	var found TypeInfo
	walk(be, func(n *Node) bool {
		if known(found) {
			return false
		}
		if n.Kind == NLit {
			found = inferTypeFromValue(n)
			return false
		}
		return true
	})
	return found
}
