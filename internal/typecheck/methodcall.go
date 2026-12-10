package typecheck

// methodcall.go —— 语义级"方法调用"判定（code review P2）。
//
// 字符串启发式只能确认"标识符左边是 .、右边是 ("，但 `cfg.Handler()` 这类
// 函数类型字段调用形态相同，却不是方法。这里用 go/types 的 Info.Selections
// 精确区分：只有 MethodVal / MethodExpr 才是方法调用，FieldVal 不是。
//
// 供 LSP hover 在补真实方法签名前做语义确认，避免把函数字段误补成方法签名。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
)

// IsMethodCallAt 判定 src 中字节偏移 off（0 基，落在目标标识符内）所在的 selector
// 是否为"可补真实签名的调用"——即排除结构体字段调用（含函数类型字段）。
//
// 判定规则（code review P2 精确化）：
//   - MethodVal / MethodExpr：真正的方法调用 → true；
//   - 不在 Selections 中的 selector（如 fmt.Println 包函数/常量）：包选择器，
//     合法调用形态 → true；
//   - FieldVal：结构体字段（cfg.Handler()，哪怕字段类型是 func）→ false。
//
// 注意：解析/类型检查失败时无法定位 selector，返回 false 保守回退。
func (in *Importer) IsMethodCallAt(src string, off int) bool {
	f, err := parserParseFile(in.fset, "input.go", src)
	if err != nil {
		return false
	}
	info := &types.Info{Selections: make(map[*ast.SelectorExpr]*types.Selection)}
	conf := types.Config{Importer: in.im, Error: func(error) {}}
	_, _ = conf.Check("input", in.fset, []*ast.File{f}, info)

	// 先找光标落在哪个 SelectorExpr.Sel 上。
	var hit *ast.SelectorExpr
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		base := in.fset.File(sel.Sel.Pos())
		if base == nil {
			return true
		}
		if off >= base.Offset(sel.Sel.Pos()) && off < base.Offset(sel.Sel.End()) {
			hit = sel
			return false
		}
		return true
	})
	if hit == nil {
		return false
	}
	// 有 Selection 记录：方法放行，字段拒绝。
	if sel, ok := info.Selections[hit]; ok {
		k := sel.Kind()
		return k == types.MethodVal || k == types.MethodExpr
	}
	// 无 Selection：包选择器（fmt.Println 等）或无法判定 → 放行，避免误伤 std hover。
	return true
}

// parserParseFile 转一层，便于未来接入 parser.ParseFile 的选项变化。
func parserParseFile(fset *token.FileSet, name, src string) (*ast.File, error) {
	return parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
}
