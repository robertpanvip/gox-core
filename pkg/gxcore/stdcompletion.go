package gxcore

// stdcompletion —— 点号补全的类型层兜底（fmt. / fmt.P| / 局部变量成员）。
//
// 与 stdnav.go 同底座：go/types + GOROOT 磁盘类型图（typecheck.Importer），
// GX→Go 走 compiler.Compile 管线 + sourcemap。分工与 LSP 同源（internal/lsp
// completion_typed.go）：
//   - 用户包 receiver（变量/类型/链式/包别名）：gxcore.Workspace.Completion
//     精确语义图先行，命中即短路；
//   - Workspace.Completion 返回空（std 包限定符 / 语义图无法解析的 receiver）
//     → StdCompletion 用类型层兜底，两条路合起来对齐 goxlsp 的补全能力。
//
// 零行为回归：非点号上下文 / GOROOT 不可达 / 转译失败 / 候选为空一律返回
// nil，调用方回退符号表路径。

import (
	"sort"
	"strings"

	"github.com/robertpanvip/gox-core/internal/gxsymbol"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// StdCompletionItem 是一条类型层兜底补全候选。
type StdCompletionItem struct {
	Name      string // GX 推荐小写拼写（println / newRequest；全大写缩写保持原样）
	GoName    string // Go 原始拼写（Println / NewRequest），供仍按 Go 习惯书写的代码
	Signature string // go/types 真实签名（如 func(format string, a ...any) string）
	Kind      string // "function"|"method"|"field"|"variable"|"constant"|"type"
	Pkg       string // 归属包 import path（用户文件内符号为空）
}

// StdCompletion 在 GX 源码 off（0 基 UTF-8 字节偏移，光标位置：可在已敲前缀
// 末尾或紧贴点号之后）处于点号上下文时，枚举 receiver 的类型层成员。
//
// 场景与 internal/lsp completion_typed.go 一致：
//   - `fmt.|`（点号后无前缀）与 `fmt.P|`（点号后已敲前缀）；
//   - `strings.`、`math.` 等 std 包限定符；
//   - 语义图无法解析的 receiver（兜底价值所在）。
//
// 非 std/用户包 receiver 由 Workspace.Completion 先行命中，不会走到这里；
// 本函数不做来源过滤——类型层解析出的成员即是权威候选（与 LSP 同源）。
func StdCompletion(src string, off int) []StdCompletionItem {
	if off < 0 || off > len(src) {
		return nil
	}
	// 从光标左一字符定位点号：跳过已敲的标识符前缀，剩下的必须是点号。
	j := off - 1
	for j >= 0 && gxsymbol.IdentByte(src[j]) {
		j--
	}
	if j < 0 || src[j] != '.' || j == 0 {
		return nil
	}
	dot := j

	// 点号后插占位符使语法完整后重转译（与 LSP 同策略；悬空点号行整文件
	// 转译失败会吞掉本次补全，其它行尾悬空点号也一并补占位符再试一次）。
	fixed := make([]byte, 0, len(src)+len(syntaxapi.CompletionDummy)*2)
	fixed = append(fixed, src[:dot+1]...)
	fixed = append(fixed, syntaxapi.CompletionDummy...)
	fixed = append(fixed, src[dot+1:]...)
	res, ok := globalStdResolver.compile.get(string(fixed))
	if !ok {
		// 其它行可能有行尾悬空点号（用户在别处敲了一半 `x := color.` 就跳走），
		// 整文件语法不合法会吞掉本次补全；对悬空点号行也补占位符再试一次。
		// 目标行点号后已有占位符，不会命中 HasSuffix(".")，无需排除。
		ls := strings.Split(string(fixed), "\n")
		for i, l := range ls {
			if strings.HasSuffix(strings.TrimRight(l, " \t"), ".") {
				ls[i] = l + syntaxapi.CompletionDummy
			}
		}
		res, ok = globalStdResolver.compile.get(strings.Join(ls, "\n"))
		if !ok {
			return nil
		}
	}
	if res.InvalidGo || res.SourceMap == nil {
		return nil
	}
	imp := globalStdResolver.importer()
	if imp == nil {
		return nil
	}
	// 映射点号本身（点号是 gx 与 go 共享字符，映射最稳），光标取其右一位。
	line := strings.Count(src[:dot], "\n")
	col := dot - (strings.LastIndexByte(src[:dot], '\n') + 1) // 0 基列
	gp, ok := res.SourceMap.GxToGo(line+1, col+1)             // 1 基
	if !ok {
		return nil
	}
	goff := typecheck.ByteOffset(res.GoSource, gp.Line, gp.Column)
	// compiler AST 降级对 selector 点号的列映射偶有偏差，用产物行里的占位符
	// 反查精确点号（与 LSP completion_typed.go 同策略）。
	if goff < 0 || goff >= len(res.GoSource) || res.GoSource[goff] != '.' {
		lineStart := goff - gp.Column + 1
		if lineStart < 0 || lineStart > len(res.GoSource) {
			lineStart = 0
		}
		lineEnd := strings.IndexByte(res.GoSource[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(res.GoSource) - lineStart
		}
		seg := res.GoSource[lineStart : lineStart+lineEnd]
		if d := strings.Index(seg, syntaxapi.CompletionDummy); d > 0 && seg[d-1] == '.' {
			goff = lineStart + d - 1
		} else {
			return nil
		}
	}
	cands := imp.Complete(res.GoSource, goff+1)
	if len(cands) == 0 {
		return nil
	}
	out := make([]StdCompletionItem, 0, len(cands))
	for _, c := range cands {
		if c.Name == "" {
			continue
		}
		out = append(out, StdCompletionItem{
			Name:      stdMemberSpelling(c.Name),
			GoName:    c.Name,
			Signature: c.Signature,
			Kind:      c.Kind,
			Pkg:       c.Pkg,
		})
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Name != out[k].Name {
			return out[i].Name < out[k].Name
		}
		return out[i].GoName < out[k].GoName
	})
	return out
}

// stdMemberSpelling 把 Go 导出名转成 GX 推荐的小写写法（规范「书写约定」：
// 小写形式由编译器 upperFirst 机械还原）。全大写缩写（URL / HTTP 等）按
// 规范直接写大写，保持原样。与 internal/lsp memberSpelling 同逻辑。
func stdMemberSpelling(name string) string {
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
