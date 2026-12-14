package compiler

// method_signature.go —— 方法签名的统一权威实现。
//
// 背景：gxcore 曾并存两套签名提取——structuredMethodSignature（基于 FuncView 的
// 结构化投影，仅覆盖具名方法）与 methodSignature（基于源码 token 的解析，覆盖
// 接口方法 NMethod 与具名方法回退）。二者输出必须「逐字节同口径」，因为 implements
// 跨路径比对依赖格式一致；两套并存正是重复与潜在不一致的来源。
//
// 本文件把经过白盒测试验证的 token 版逻辑收敛到 compiler 层，作为唯一权威：
// GX 方法签名统一为 "(T1,T2)->R" 形式（参数去名留类型、共享类型传播、复合类型
// 紧凑规范化）。接口方法（散叶 AST）与具名方法（结构化 AST）共用同一实现，
// 不再有两套规则。goxlsp / gxcore 通过 MethodSignature 调用，契约稳定。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// MethodSignature 从方法声明源码片段 [start,end) 提取规范化签名 "(T1,T2)->R"。
//
// 接口方法 `work(x int) bool` 与具名方法 `func (a A) work(x int) bool {` 统一从
// 方法名后的参数括号提取：参数去掉名字只留类型文本，返回类型取 ')' 之后到 '{'
// 之前的类型 token。同名但参数个数/类型或返回类型不同的方法签名不同。
//
// 这是签名规则的唯一权威实现，供 gxcore 的索引与 implements 判定共用。
func MethodSignature(src string, start, end int, name string) string {
	if start < 0 || end > len(src) || start >= end {
		return ""
	}
	all := syntaxapi.New(src[start:end]).AllTokens()
	// 去掉空白/换行/注释，保留有意义 token。
	ts := make([]syntaxapi.Token, 0, len(all))
	for _, t := range all {
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		ts = append(ts, t)
	}
	// 定位方法名 token 后的 '('（跳过 receiver 括号）。
	pi := -1
	for i, t := range ts {
		if t.Kind == syntaxapi.Ident && t.Text == name && i+1 < len(ts) && ts[i+1].Text == "(" {
			pi = i + 1
			break
		}
	}
	if pi < 0 {
		return ""
	}
	// 匹配参数右括号。
	depth, close := 0, -1
	for i := pi; i < len(ts); i++ {
		switch ts[i].Text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				close = i
			}
		}
		if close >= 0 {
			break
		}
	}
	if close < 0 {
		return ""
	}
	// 按顶层逗号切分参数段，每段保留 token 以处理共享类型 `x, y int`。
	segs := [][]syntaxapi.Token{}
	segStart, segDepth := pi+1, 0
	for i := pi + 1; i < close; i++ {
		switch ts[i].Text {
		case "(", "[", "{":
			segDepth++
		case ")", "]", "}":
			segDepth--
		case ",":
			if segDepth == 0 {
				segs = append(segs, ts[segStart:i])
				segStart = i + 1
			}
		}
	}
	if segStart < close {
		segs = append(segs, ts[segStart:close])
	}
	params := paramTypesFromSegs(segs)
	// 返回类型：')' 之后到【函数体】'{' 之前的类型 token。
	// 用深度跟踪跨越匿名 struct/interface 类型体与函数类型里的 '('/'['/'{'：
	// `struct{ A int }` / `interface{ M() }` / `map[K]V` 的括号属于返回类型本身，
	// 不能在浅层误把类型体的 '{' 当函数体起始而截断（旧实现把 `()->struct{A int}`
	// 截成 `()->struct`）。仅在 depth==0 遇到 '{' 才视作函数体并停止。
	// 接口方法（NMethod）无函数体，取到片段末尾即完整返回类型。
	resultToks := []syntaxapi.Token{}
	resultDepth := 0
	for i := close + 1; i < len(ts); i++ {
		// 浅层 '{' 通常是函数体起始；但若紧跟 struct/interface，则是匿名类型体，
		// 属于返回类型本身（make() struct{ A int }），不能截断。
		isTypeBody := i > close+1 && (ts[i-1].Text == "struct" || ts[i-1].Text == "interface")
		if resultDepth == 0 && ts[i].Text == "{" && !isTypeBody {
			break
		}
		switch ts[i].Text {
		case "(", "[", "{":
			resultDepth++
		case ")", "]", "}":
			if resultDepth > 0 {
				resultDepth--
			}
		}
		resultToks = append(resultToks, ts[i])
	}
	result := typeTokensText(resultToks)
	return FormatMethodSignature(params, result)
}

// FormatMethodSignature 是签名文本拼装的共享出口：把已提取的参数类型列表与返回
// 类型文本拼成统一的 "(T1,T2)->R"。token 路径（MethodSignature）与 AST 结构化
// 路径（gxcore.structuredMethodSignature）都经此函数，避免两条路径各自演化格式
// 规则导致 implements 跨路径比对漂移。params 应已去参数名、去空白、规范化类型文本。
func FormatMethodSignature(params []string, result string) string {
	return "(" + strings.Join(params, ",") + ")->" + result
}

// typeTokensText 把一串类型 token 规范化为可读文本：标识符之间补空格（避免
// `chanint` 粘连），`*` `[]` `map[K]V` `Box[int]` `.` 等紧凑拼接，通道方向
// `<-chan` / `chan<-` 保留箭头且元素类型前有空格。§10.21。
func typeTokensText(ts []syntaxapi.Token) string {
	var b strings.Builder
	prev := ""
	for i, t := range ts {
		if t.Text == "" || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		if i > 0 {
			cur := t.Text
			if isIdentTokenText(cur) {
				needSpace := isIdentTokenText(prev) || prev == "chan" || prev == "<-"
				if prev == "<-" && cur == "chan" { // <-chan 紧凑
					needSpace = false
				}
				if needSpace {
					b.WriteString(" ")
				}
			}
		}
		b.WriteString(t.Text)
		prev = t.Text
	}
	return b.String()
}

// isIdentTokenText 供 typeTokensText 判断 token 文本是否以标识符字符开头。
func isIdentTokenText(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// paramTypesFromSegs 把逗号分隔的参数段转为类型列表，处理共享类型 `x, y int`
// （从右往左传播：纯参数名段继承右侧最近段的显式类型）。
func paramTypesFromSegs(segs [][]syntaxapi.Token) []string {
	out := make([]string, len(segs))
	carry := ""
	for i := len(segs) - 1; i >= 0; i-- {
		seg := segs[i]
		if len(seg) == 0 {
			out[i] = ""
			continue
		}
		plainName := isPlainParamName(seg)
		if plainName && carry != "" {
			out[i] = carry
			continue
		}
		t := paramTypeText(seg)
		out[i] = t
		if t != "" && !plainName {
			carry = t
		}
	}
	return out
}

// isPlainParamName 判断参数段是否为「纯参数名」（单 Ident 且非内置类型名）。
func isPlainParamName(seg []syntaxapi.Token) bool {
	if len(seg) != 1 || seg[0].Kind != syntaxapi.Ident {
		return false
	}
	name := seg[0].Text
	switch name {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16",
		"uint32", "uint64", "uintptr", "byte", "rune", "string", "bool",
		"float32", "float64", "complex64", "complex128", "any", "error":
		return false
	}
	return true
}

// paramTypeText 从单个参数段的 token 序列提取类型文本：去掉参数名。
func paramTypeText(seg []syntaxapi.Token) string {
	if len(seg) == 0 {
		return ""
	}
	start := 0
	if seg[0].Kind == syntaxapi.Ident && len(seg) > 1 {
		if seg[1].Text != "." { // pkg.Type 的首 token 后跟 '.'，是限定名不能跳过
			start = 1
		}
	}
	return typeTokensText(seg[start:])
}
