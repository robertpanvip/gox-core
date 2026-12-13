package lsp

// 桌面 LSP 的类型感知点号补全：与 goxlsp（wasm）共用 internal/typecheck 管线，
// 数据源用本机 GOROOT 磁盘虚拟 FS（无需 embed）。任何环节不适用都返回
// ok=false 回退原 symbolmap/关键字路径——零行为回归。

import (
	"strings"

	"github.com/robertpanvip/gox-core/internal/gxsymbol"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/gxcore"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// coreCompletion 先问 gxcore 统一核心：用户包内类型方法、struct 字段、
// 跨包 pub 成员走精确语义图。返回 (items, true) 表示 gxcore 命中；
// (nil, false) 表示 std/未知 receiver，交回 typecheck + 符号表路径，零回归。
func (s *Server) coreCompletion(uri string, line, col int) ([]CompletionItem, bool) {
	cands := s.gxWorkspace().Completion(uri, line, col)
	if len(cands) == 0 {
		return nil, false
	}
	items := make([]CompletionItem, 0, len(cands)*2)
	for _, c := range cands {
		kind := coreCompletionKind(c)
		// 用户符号本就是 GX 小写写法，单条即可（无 Go 大写别名）。
		items = append(items, CompletionItem{
			Label: c.Name, Kind: kind, Detail: c.Detail,
			FilterText: c.Name, InsertText: c.Name,
		})
	}
	return items, true
}

// coreCompletionKind 结合语义角色与 Detail 细分补全图标。
func coreCompletionKind(c gxcore.CompletionItem) int {
	switch c.Kind {
	case gxcore.RoleFunction:
		if c.Detail == "method" {
			return 2 // Method
		}
		return 3 // Function
	case gxcore.RoleType:
		return 22 // Struct/Type
	case gxcore.RoleEnum:
		return 21 // Enum/Constant
	case gxcore.RoleParameter:
		return 6 // Variable
	default:
		if c.Detail == "field" || strings.HasPrefix(c.Detail, "f.") {
			return 5 // Field
		}
		return 6 // Variable
	}
}

// completeDummy 与 pkg/syntaxapi.CompletionDummy 保持一致：补全占位符。
// 编译器的 enum 引用改写靠同一字面量识别占位符（保留点号锚点），常量定义
// 在 compiler 包，这里只做别名引用。
const completeDummy = syntaxapi.CompletionDummy

// gxIdentChar 薄转发到共享标识符规则（阶段 4）。
func gxIdentChar(b byte) bool {
	return gxsymbol.IdentByte(b)
}

// typedCompletion 在点号上下文返回成员候选（LSP 坐标 0 基）。
//
// 支持两种真实编辑场景：
//  1. 光标紧贴点号（`fmt.|`）——此时成员表达式不完整，转译 InvalidGo，
//     在点号后插入占位符使语法完整后重转译；
//  2. 点号后已敲前缀（`fmt.P|`）——光标前一字符不是点号，回退越过前缀定位点号。
func (s *Server) typedCompletion(gxSrc string, line, col int) ([]CompletionItem, bool) {
	if col <= 0 {
		return nil, false
	}
	ls := strings.Split(gxSrc, "\n")
	if line < 0 || line >= len(ls) || col > len(ls[line]) {
		return nil, false
	}
	ln := ls[line]
	// 从光标左一字符定位点号：跳过已敲的标识符前缀，剩下的必须是点号。
	j := col - 1
	for j >= 0 && gxIdentChar(ln[j]) {
		j--
	}
	if j < 0 || ln[j] != '.' || j == 0 {
		return nil, false
	}
	dot := j // 点号在行内的 0 基下标

	// 统一走「点号后插占位符重编译」，不信首次编译：
	//  - enum 成员完整引用（color.red）会被改写成裸常量，点号从产物里删除，
	//    sourcemap 没有点号锚点可映射；
	//  - enum 半截引用（color.re）语法合法但 qualifier 在 go/types 层未定义，
	//    typecheck.Complete 拿不到 TypeName。
	// 占位符插在点号后，enum 改写规则识别 CompletionDummy 保留点号
	// （color.GxCompleteX_re -> Color.GxCompleteX_re），两条路都通。
	fixed := make([]string, len(ls))
	copy(fixed, ls)
	fixed[line] = ln[:dot+1] + completeDummy + ln[dot+1:]
	res, err := queryCompileCache.compile(strings.Join(fixed, "\n"))
	if err != nil || res == nil {
		return nil, false
	}
	if res.InvalidGo || res.SourceMap == nil {
		// 其它行可能有行尾悬空点号（用户在别处敲了一半 `x := color.` 就跳走），
		// 整文件语法不合法会吞掉本次补全。对所有悬空点号行也补占位符再试一次；
		// 仍失败则回退符号表路径，零回归。
		for i2, l2 := range fixed {
			if i2 == line {
				continue
			}
			if t2 := strings.TrimRight(l2, " \t"); strings.HasSuffix(t2, ".") {
				fixed[i2] = l2 + completeDummy
			}
		}
		res, err = queryCompileCache.compile(strings.Join(fixed, "\n"))
		if err != nil || res == nil || res.InvalidGo || res.SourceMap == nil {
			return nil, false
		}
	}
	// 统一走 typeImporter（阶段 2：三处初始化收敛为一处，并发安全）。
	imp := s.typeImporter()
	if imp == nil {
		return nil, false
	}
	// 映射点号本身（点号是 gx 与 go 共享字符，映射最稳），光标取其右一位。
	gp, ok := res.SourceMap.GxToGo(line+1, dot+1)
	if !ok {
		return nil, false
	}
	off := typecheck.ByteOffset(res.GoSource, gp.Line, gp.Column)
	// frontast AST 降级对 enum 成员 selector 的点号映射偶有列偏差（点号锚点
	// 落在标识符起点）。因前面已在点号后插入 completeDummy，这里用它在产物行
	// 里反查精确点号位置：dummy 前紧邻的字符即 '.'. 这比依赖 sourcemap 列更稳，
	// 且不改产物、不改测试期望。
	if off < 0 || off >= len(res.GoSource) || res.GoSource[off] != '.' {
		lineStart := off - gp.Column + 1
		if lineStart < 0 || lineStart > len(res.GoSource) {
			lineStart = 0
		}
		lineEnd := strings.IndexByte(res.GoSource[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(res.GoSource) - lineStart
		}
		seg := res.GoSource[lineStart : lineStart+lineEnd]
		if d := strings.Index(seg, completeDummy); d > 0 && seg[d-1] == '.' {
			off = lineStart + d - 1
		} else {
			return nil, false
		}
	}
	cands := imp.Complete(res.GoSource, off+1)
	if len(cands) == 0 {
		return nil, false
	}
	items := make([]CompletionItem, 0, len(cands)*2)
	for _, c := range cands {
		items = append(items, memberItems(c.Name, c.Signature, c.Kind, c.Pkg)...)
	}
	return items, true
}

// memberSpelling 把 Go 导出名转成 GX 推荐的小写写法（规范「书写约定」：
// 小写形式由编译器 upperFirst 机械还原）。全大写缩写（URL / HTTP 等）按
// 规范直接写大写，保持原样。
func memberSpelling(name string) string {
	if name == "" {
		return name
	}
	r := []rune(name)
	if r[0] < 'A' || r[0] > 'Z' {
		return name
	}
	allUpper := true
	for _, ch := range r[1:] {
		if ch < 'A' || ch > 'Z' {
			allUpper = false
			break
		}
	}
	if allUpper {
		return name
	}
	r[0] += 'a' - 'A'
	return string(r)
}

// memberItems 为一条成员候选生成两类补全项：
//   - GX 小写写法（println / newRequest / map），作为首选，filterText 与
//     insertText 都是小写。IDE 按 label 前缀做大小写敏感过滤，所以小写前缀
//     `fmt.p` 必须有一个小写 label 才能命中；
//   - Go 真实拼写（Println / NewRequest / Map），供仍按 Go 习惯书写的代码。
//
// 两者的 Data 都指向原始 Go 符号，hover 文档解析不受影响。
func memberItems(name, signature, kind, pkg string) []CompletionItem {
	k := completionKind(kind)
	data := ""
	if pkg != "" {
		data = pkg + "." + name
	}
	gx := memberSpelling(name)
	if gx == name {
		return []CompletionItem{{Label: name, Kind: k, Detail: signature, Data: data}}
	}
	return []CompletionItem{
		{
			Label: gx, Kind: k, Detail: signature, Data: data,
			FilterText: gx, InsertText: gx, SortText: "0" + gx,
		},
		{
			Label: name, Kind: k, Detail: signature, Data: data,
			FilterText: name, InsertText: name, SortText: "1" + name,
		},
	}
}

// listMethods 是规范 §5 承诺的不可变链式方法（Go 侧首字母大写）。
// gox 的 runtime/list 不在 GOROOT，类型 importer 加载不到它；这里在
// 「切片变量 + 点号」上下文按声明形态给出候选，与类型感知补全互补。
var listMethods = []string{
	"Map", "Filter", "Reduce", "ReduceRight", "ForEach",
	"Find", "FindLast", "FindIndex", "FindLastIndex",
	"Some", "Every", "Includes", "IndexOf", "LastIndexOf",
	"Slice", "At", "Concat", "Join", "FlatMap",
	"ToSorted", "ToReversed", "With", "Len",
}

// sliceChainCompletion 在 typedCompletion 无法解析 receiver 类型时兜底：
// 点号左侧是本文件用 `x := []T{...}` / `var x []T` 声明的切片，则给出
// 集合链式方法候选。其他点号上下文返回 false，交回符号表路径。
func sliceChainCompletion(gxSrc string, line, col int) ([]CompletionItem, bool) {
	ls := strings.Split(gxSrc, "\n")
	if line < 0 || line >= len(ls) || col <= 0 || col > len(ls[line]) {
		return nil, false
	}
	ln := ls[line]
	j := col - 1
	for j >= 0 && gxIdentChar(ln[j]) {
		j--
	}
	if j < 0 || ln[j] != '.' || j == 0 {
		return nil, false
	}
	end := j // 点号下标；左侧标识符在 [start, end)
	start := j - 1
	if start < 0 || !gxIdentChar(ln[start]) {
		return nil, false
	}
	for start >= 0 && gxIdentChar(ln[start]) {
		start--
	}
	recv := ln[start+1 : end]
	isSlice := false
	for _, decl := range []string{recv + " := []", "var " + recv + " []"} {
		if strings.Contains(gxSrc, decl) {
			isSlice = true
			break
		}
	}
	if !isSlice {
		return nil, false
	}
	items := make([]CompletionItem, 0, len(listMethods)*2)
	for _, name := range listMethods {
		// 规范 §5 写法是小写链式方法（nums.map / .filter），同时保留大写别名。
		for _, it := range memberItems(name, "list method", "method", "") {
			items = append(items, it)
		}
	}
	return items, true
}

// completionKind 内部 Kind → LSP CompletionItemKind。
func completionKind(k string) int {
	switch k {
	case "method":
		return 2
	case "function":
		return 3
	case "field":
		return 5
	case "package":
		return 9
	case "constant":
		return 21
	case "type":
		return 22
	}
	return 6
}
