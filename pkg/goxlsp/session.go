// Package goxlsp 提供浏览器 / 单文件 HTML 场景下的无服务端 GX 语言服务门面。
//
// 与 internal/lsp 的 stdio 语言服务器共享语义（符号表规则、补全触发条件），
// 但刻意不走 buildcheck（它依赖 go build 外部进程，在 js/wasm 里不可用），
// 也不 import internal/lsp（避免把 os/exec 链拖进 wasm）。诊断只取编译器错误
// + GX 语义层规则，补全 / hover / 跳转 / 文档符号全部基于源码符号表，
// 纯 Go 实现，可直接编译进 playground 的 wasm。
package goxlsp

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/internal/gxquery"
	"github.com/robertpanvip/gox-core/internal/gxsymbol"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/internal/typecheck/embedstd"
	"github.com/robertpanvip/gox-core/pkg/frontast"
	"github.com/robertpanvip/gox-core/pkg/gxcore"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Session 持有单份源码的 LSP 状态。非并发安全，始终在 UI 线程（wasm 主线程）访问。
type Session struct {
	src  string
	syms *SymbolMap
	// gxq 是 gxcore 统一核心的位置查询门面（P3）：定义/悬停本地符号走精确语义边，
	// 不再用 SymbolMap.At() 的「按名字取首个」近似。std/外部符号仍走类型图兜底。
	gxq   *gxcore.Query
	diags []Diagnostic
	// timp 持久类型检查会话（embedstd 就绪时惰性创建，std 依赖图只建一次）
	timp *typecheck.Importer
	// 最近一次编译的 Go 产物与映射，供类型感知补全做 gx→go 坐标换算
	goSrc string
	smap  *sourcemap.SourceMap
	// localImp 是当前文档局部类型图（只含 goSrc 单文件），供 localHoverSig 复用，
	// 避免每次 hover 都 NewImporter。源码变更时由 SetSource 置 nil 失效。
	localImp *typecheck.Importer
}

// New 创建空会话。
func New() *Session { return &Session{diags: []Diagnostic{}} }

// SetSource 更新源码并失效缓存。调用后诊断立即重算，符号表惰性重建。
func (s *Session) SetSource(src string) {
	s.src = src
	s.syms = nil
	s.gxq = gxcore.NewQuery(src)
	s.localImp = nil // 局部类型图随源码失效（阶段 2）
	s.diagnostics()
}

// Source 返回当前源码。
func (s *Session) Source() string { return s.src }

func (s *Session) symbolMap() *SymbolMap {
	if s.syms == nil {
		s.syms = BuildSymbolMap(s.src)
	}
	return s.syms
}

func (s *Session) lines() []string {
	return strings.Split(strings.ReplaceAll(s.src, "\r\n", "\n"), "\n")
}

// diagnostics 跑编译器 + GX 语义检查，产出 0 基 LSP 诊断。
// 语法层：go/parser 纯 Go，可在 wasm 内运行，parse 诊断已逐条回投 .gx 坐标；
// 类型层：完整 go/types/go build 兜底需要外部 Go 工具链，js/wasm 不可用——
// 浏览器内不提供该层，桌面 gox-lsp / CLI `gox check -check` 负责。
func (s *Session) diagnostics() {
	s.diags = make([]Diagnostic, 0)
	// 无论源码是否为空都先清生成产物缓存：否则删空源码后 goSrc/smap 仍指向旧内容，
	// ParamHintsJSON 等按旧 sourcemap 回投到已不存在的代码。
	s.goSrc, s.smap = "", nil
	if strings.TrimSpace(s.src) == "" {
		return
	}
	res, err := frontast.Compile("input.gx", s.src)
	if err != nil {
		// 编译期错误自带「行:列:」前缀（1 基），解析后填 Range，
		// 避免诊断统一落在 0,0；解析失败回退 (0,0) 保持旧行为。
		line, col, ok := syntax.ParseErrorPos(err)
		l, c := 0, 0
		if ok {
			l, c = line-1, col-1 // GX 1 基 → LSP 0 基
			if l < 0 {
				l = 0
			}
			if c < 0 {
				c = 0
			}
		}
		p := Position{Line: l, Character: c}
		s.diags = append(s.diags, Diagnostic{
			Range:    Range{Start: p, End: p},
			Severity: 1, Source: "gox", Message: err.Error(),
		})
		return
	}
	if res == nil || res.Analysis == nil {
		return
	}
	c := check.New(res.SourceMap, res.Analysis)
	gxDiags, _ := c.CheckAll(res.GoSource)
	for _, d := range gxDiags {
		line, col := d.Line-1, d.Col-1
		if line < 0 {
			line = 0
		}
		if col < 0 {
			col = 0
		}
		p := Position{Line: line, Character: col}
		code := d.Code
		s.diags = append(s.diags, Diagnostic{
			Range:    Range{Start: p, End: p},
			Severity: 1, Source: "gox", Code: &code,
			Message: d.Code + ": " + d.Message,
		})
	}
	// 类型层（embedstd 就绪时）：go/types 完整检查生成代码，坐标经 sourcemap
	// 回投 .gx。未生成 embed 数据时整段跳过，行为与接入前逐字节一致。
	if res.GoSource != "" && !res.InvalidGo {
		s.goSrc, s.smap = res.GoSource, res.SourceMap
		if lk := embedstd.Lookup(); lk != nil {
			if s.timp == nil {
				s.timp = typecheck.NewImporter(lk) // std 类型图跨编辑持久，见 typecheck.Importer
			}
			tds, terr := s.timp.Check(res.GoSource)
			if terr == nil {
				tcode := "type"
				for _, d := range tds {
					line, col := d.Line-1, d.Col-1
					if res.SourceMap != nil {
						if gp, ok := res.SourceMap.GoToGx(d.Line, d.Col); ok {
							line, col = gp.Line-1, gp.Column-1
						}
					}
					if line < 0 {
						line = 0
					}
					if col < 0 {
						col = 0
					}
					tp := Position{Line: line, Character: col}
					s.diags = append(s.diags, Diagnostic{
						Range:    Range{Start: tp, End: tp},
						Severity: 1, Source: "gox", Code: &tcode,
						Message: "type: " + d.Message,
					})
				}
			}
		}
	}
}

// Diagnostics 返回当前诊断（拷贝，避免调用方改动内部状态）。
func (s *Session) Diagnostics() []Diagnostic {
	out := make([]Diagnostic, len(s.diags))
	copy(out, s.diags)
	return out
}

// HoverAt 返回光标处的符号说明；无符号返回 nil。
//
// 列编码约定：本包所有 line/col 均为 0 基 UTF-8 **字节列**（与 GX 编译器内部一致），
// 不是 LSP 默认的 UTF-16 code unit。宿主（JS/wasm）需自行保证传入的列与编辑器光标
// 编码一致：若编辑器按 UTF-16 报告列，宿主应先用 syntaxapi.Utf16ColToByteCol 换算，
// 并对返回的 Range.Character 用 syntaxapi.ByteColToUtf16Col 转回。
func (s *Session) HoverAt(line, col int) *Hover {
	// P3：本地符号先走 gxcore 精确语义（按 NodeID 解析，处理遮蔽）。
	// 命中声明后，用位置取该声明的富展示文本；取不到则用 gxcore 的类型文本。
	if d := s.gxq.Definition(line, col); d != nil {
		if sym := s.symbolMap().DeclAt(d.Loc.Line, d.Loc.Col); sym != nil {
			return hoverMarkdown(fmt.Sprintf("**%s** — %s\n\n`%s`", sym.Name, sym.Doc, sym.Detail))
		}
		if h := s.gxq.Hover(line, col); h != nil {
			detail := h.TypeText
			if detail == "" {
				// gxcore 单文档符号表不带类型文本（方法调用尤其明显，Doc 只有
				// 「函数 DoWork」）。仅对方法调用用 go/types 底座补真实签名：
				// 先试 typedHover（embedstd 就绪），再试仅本地源码的签名查询
				// （wasm 无 embedstd 时也能查本地方法）；都不行才用 Doc 兜底。
				if s.isSelectorCall(line, col) {
					if typed, ok := s.typedHover(line, col); ok {
						return typed
					}
					if sig, ok := s.localHoverSig(line, col); ok {
						return hoverMarkdown(fmt.Sprintf("**%s** — %s\n\n`%s`", h.Name, h.Doc, sig))
					}
				}
				detail = h.Doc
			}
			return hoverMarkdown(fmt.Sprintf("**%s** — %s\n\n`%s`", h.Name, h.Doc, detail))
		}
	}
	sym := s.symbolMap().At(s.lines(), line, col)
	if sym == nil {
		if hv, ok := s.typedHover(line, col); ok {
			return hv
		}
		return nil
	}
	return hoverMarkdown(fmt.Sprintf("**%s** — %s\n\n`%s`", sym.Name, sym.Doc, sym.Detail))
}

func hoverMarkdown(value string) *Hover {
	return &Hover{Contents: struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}{Kind: "markdown", Value: value}}
}

// DefinitionAt 返回光标处符号的定义位置；无符号返回 nil。
func (s *Session) DefinitionAt(line, col int) *Location {
	// P3：本地符号先走 gxcore 精确语义（词法作用域，处理遮蔽/同名）；
	// 未解析（std/外部符号）才回退符号表的按名近似。
	if d := s.gxq.Definition(line, col); d != nil {
		return &Location{
			Range: Range{
				Start: Position{Line: d.Loc.Line, Character: d.Loc.Col},
				End:   Position{Line: d.End.Line, Character: d.End.Col},
			},
		}
	}
	sym := s.symbolMap().At(s.lines(), line, col)
	if sym == nil {
		return nil
	}
	return &Location{
		Range: Range{
			Start: Position{Line: sym.Line, Character: sym.Col},
			End:   Position{Line: sym.Line, Character: sym.Col + len(sym.Name)},
		},
	}
}

// CompleteAt 返回光标处的补全候选。位于 `<` 之后时只列 JSX 组件，
// 与 internal/lsp 的补全规则一致。
func (s *Session) CompleteAt(line, col int) CompletionList {
	sm := s.symbolMap()
	items := make([]CompletionItem, 0)
	seen := map[string]bool{}
	// import 路径补全：光标在 import 字符串字面量内（源码可以还没编译通过）
	if list, ok := s.importPathCompletion(line, col); ok {
		return list
	}
	// 类型感知分支：光标紧跟点号 → 只列成员（不掺全局符号/关键字，避免噪音）
	if list, ok := s.typedCompletion(line, col); ok {
		return list
	}
	add := func(sym Symbol) {
		if seen[sym.Name] {
			return
		}
		seen[sym.Name] = true
		items = append(items, CompletionItem{
			Label: sym.Name, Kind: sym.Kind, Detail: sym.Detail,
		})
	}
	if inJSXTagOpen(s.src, line, col) {
		for _, sym := range sm.Symbols {
			if isComponentName(sym.Name) && isComponentKind(sym.Kind) {
				add(sym)
			}
		}
		return CompletionList{IsIncomplete: false, Items: items}
	}
	for _, sym := range sm.Symbols {
		add(sym)
	}
	for _, kw := range []string{"func", "pub", "type", "enum", "var", "const",
		"import", "return", "if", "else", "for", "sig", "map", "filter", "reduce"} {
		items = append(items, CompletionItem{Label: kw, Kind: 14, Detail: "keyword"})
	}
	return CompletionList{IsIncomplete: false, Items: items}
}

// typedCompletion 在 (line,col) 处于点号上下文且类型层就绪时返回成员补全。
// ok=false 表示不适用（非点号 / 无类型层 / 坐标映射失败），调用方回退符号表。
func (s *Session) typedCompletion(line, col int) (CompletionList, bool) {
	if s.timp == nil || s.goSrc == "" || s.smap == nil {
		return CompletionList{}, false
	}
	ls := s.lines()
	if line < 0 || line >= len(ls) || col <= 0 || col > len(ls[line]) || ls[line][col-1] != '.' {
		return CompletionList{}, false
	}
	gp, ok := s.smap.GxToGo(line+1, col) // 点号位置（1 基）
	if !ok {
		return CompletionList{}, false
	}
	off := goByteOffset(s.goSrc, gp.Line, gp.Column)
	if off < 0 || off >= len(s.goSrc) || s.goSrc[off] != '.' {
		return CompletionList{}, false
	}
	cands := s.timp.Complete(s.goSrc, off+1)
	list := CompletionList{IsIncomplete: false, Items: make([]CompletionItem, 0, len(cands))}
	for _, c := range cands {
		it := CompletionItem{Label: c.Name, Kind: lspKind(c.Kind), Detail: c.Signature}
		if c.Pkg != "" {
			it.Data = c.Pkg + "." + c.Name
		}
		list.Items = append(list.Items, it)
	}
	return list, true
}

// goByteOffset 把生成源码的 1 基行列换成字节偏移。
func goByteOffset(src string, line, col int) int {
	if line < 1 || col < 1 {
		return -1
	}
	off := 0
	for i := 0; i < line-1; i++ {
		j := strings.IndexByte(src[off:], '\n')
		if j < 0 {
			return -1
		}
		off += j + 1
	}
	return off + col - 1
}

// lspKind 内部 Kind → LSP CompletionItemKind。
func lspKind(k string) int {
	switch k {
	case "method":
		return 2
	case "function":
		return 3
	case "field":
		return 5
	case "variable":
		return 6
	case "package":
		return 9
	case "constant":
		return 21
	case "type":
		return 22
	}
	return 6
}

// DocumentSymbols 返回全部符号（供大纲/跳转列表使用）。
func (s *Session) DocumentSymbols() []DocumentSymbol {
	sm := s.symbolMap()
	out := make([]DocumentSymbol, 0, len(sm.Symbols))
	for _, sym := range sm.Symbols {
		r := Range{
			Start: Position{Line: sym.Line, Character: sym.Col},
			End:   Position{Line: sym.Line, Character: sym.Col + len(sym.Name)},
		}
		out = append(out, DocumentSymbol{
			Name: sym.Name, Kind: sym.Kind, Range: r, SelectionRange: r, Detail: sym.Detail,
		})
	}
	return out
}

// Format 返回 gox fmt 格式化后的源码；无变化返回原串。
func (s *Session) Format() string { return syntaxapi.Format(s.src) }

// ---- JSON 门面：syscall/js 侧只需要传字符串，避免逐字段转换 ----

func marshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// DiagnosticsJSON 返回诊断数组 JSON。坐标已换算成编辑器 rune 列。
func (s *Session) DiagnosticsJSON() string {
	diags := s.Diagnostics()
	for i := range diags {
		s.rangeToRune(&diags[i].Range)
	}
	return marshal(diags)
}

// CompleteJSON 返回补全列表 JSON。line/col 为编辑器 rune 列。
func (s *Session) CompleteJSON(line, col int) string {
	return marshal(s.CompleteAt(line, s.inByteCol(line, col)))
}

// HoverJSON 返回 hover JSON（无符号时为 "null"）。line/col 为编辑器 rune 列。
func (s *Session) HoverJSON(line, col int) string {
	return marshal(s.HoverAt(line, s.inByteCol(line, col)))
}

// DefinitionJSON 返回跳转结果 JSON：local=同文档光标移动；std=内嵌源速览；不适用 null。
// line/col 为编辑器 rune 列；local 结果的 Range 已换回 rune 列。
func (s *Session) DefinitionJSON(line, col int) string {
	res := s.DefinitionInfo(line, s.inByteCol(line, col))
	if res != nil && res.Range != nil {
		s.rangeToRune(res.Range)
	}
	return marshal(res)
}

// DocumentSymbolsJSON 返回文档符号 JSON。坐标已换算成编辑器 rune 列。
func (s *Session) DocumentSymbolsJSON() string {
	syms := s.DocumentSymbols()
	for i := range syms {
		s.rangeToRune(&syms[i].Range)
		s.rangeToRune(&syms[i].SelectionRange)
	}
	return marshal(syms)
}

// inJSXTagOpen 判断光标是否紧跟在 `<` 后且标签名未闭合。
func inJSXTagOpen(src string, line, col int) bool {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	if line < 0 || line >= len(lines) {
		return false
	}
	s := lines[line]
	if col > len(s) {
		col = len(s)
	}
	for i := col - 1; i >= 0; i-- {
		switch s[i] {
		case '<':
			return true
		case '>', ' ', '\t':
			return false
		}
	}
	return false
}

func isComponentName(name string) bool {
	return name != "" && name[0] >= 'A' && name[0] <= 'Z'
}

func isComponentKind(kind int) bool { return kind == 12 || kind == 5 || kind == 10 }

// SignatureAt 在光标最近非空白为 '(' 或 ',' 且类型层就绪时，解析所在调用的
// 签名帮助；其余情形返回 nil（客户端隐藏提示，行为零变化）。坐标 LSP 约定 0 基。
func (s *Session) SignatureAt(line, col int) *SignatureHelp {
	if s.timp == nil || s.goSrc == "" || s.smap == nil {
		return nil
	}
	ls := s.lines()
	if line < 0 || line >= len(ls) || col <= 0 || col > len(ls[line]) {
		return nil
	}
	k := col
	for k > 0 && (ls[line][k-1] == ' ' || ls[line][k-1] == '\t') {
		k--
	}
	if k == 0 {
		return nil
	}
	if ch := ls[line][k-1]; ch != '(' && ch != ',' {
		return nil
	}
	gp, ok := s.smap.GxToGo(line+1, k)
	if !ok {
		return nil
	}
	off := goByteOffset(s.goSrc, gp.Line, gp.Column)
	if off < 0 || off >= len(s.goSrc) {
		return nil
	}
	if ch := s.goSrc[off]; ch != '(' && ch != ',' {
		return nil
	}
	cs, ok := s.timp.Signature(s.goSrc, off+1)
	if !ok {
		return nil
	}
	si := SignatureInformation{Label: cs.Label}
	for _, rg := range cs.Params {
		si.Parameters = append(si.Parameters, ParameterInformation{Label: rg})
	}
	return &SignatureHelp{Signatures: []SignatureInformation{si}, ActiveParameter: cs.Active}
}

// SignatureJSON 返回签名帮助 JSON；不适用时为 null（客户端按空处理）。
// line/col 为编辑器 rune 列。
func (s *Session) SignatureJSON(line, col int) string {
	return marshal(s.SignatureAt(line, s.inByteCol(line, col)))
}

// isSelectorCall 判断光标字节列（1 基）所在标识符是否为方法调用形态
// `recv.Method(`。与桌面 lsp 同语义：只给方法调用补真实签名，字段访问
// （`user.Name`）、包常量（`http.StatusOK`）、普通函数/变量保持 gxcore 符号表
// 原文，避免回归（code review P1）。列按 UTF-8 字节计（本包约定）。
//
// 左右两向都要满足：左侧跳空白为 '.'，右侧跳空白为 '('。
func (s *Session) isSelectorCall(line int, col int) bool {
	ls := s.lines()
	if line < 0 || line >= len(ls) || col <= 0 || col > len(ls[line]) {
		return false
	}
	text := ls[line]
	i := col - 1
	for i > 0 && identByteOK(text[i-1]) {
		i--
	}
	start := i
	end := i
	for end < len(text) && identByteOK(text[end]) {
		end++
	}
	j := start - 1
	for j >= 0 && (text[j] == ' ' || text[j] == '\t') {
		j--
	}
	if j < 0 || text[j] != '.' {
		return false
	}
	k := end
	for k < len(text) && (text[k] == ' ' || text[k] == '\t') {
		k++
	}
	return k < len(text) && text[k] == '('
}

// identByteOK 薄转发到共享标识符规则（阶段 4）。
func identByteOK(b byte) bool {
	return gxsymbol.IdentByte(b)
}

// typedCursorPos 把 .gx (line, col-1 指向光标前一字符) 映射到生成 Go 的字节偏移。
// 要求光标前一字符是标识符成员（跳转/悬停语义：正在指着某个符号）。
func (s *Session) typedCursorPos(line, col int) (int, bool) {
	if s.timp == nil {
		return 0, false
	}
	return s.typedCursorPosRaw(line, col)
}

// typedCursorPosRaw 只做坐标换算（gx → 生成 Go 字节偏移），不依赖 timp。
// 供 hover 的本地签名兜底使用——即便 embedstd 未就绪（wasm 常见），
// 本地类型的方法签名仍可从 goSrc 直接查。
func (s *Session) typedCursorPosRaw(line, col int) (int, bool) {
	if s.goSrc == "" || s.smap == nil {
		return 0, false
	}
	ls := s.lines()
	if line < 0 || line >= len(ls) || col <= 0 || col > len(ls[line]) || !identByteOK(ls[line][col-1]) {
		return 0, false
	}
	// GX→Go 光标映射走共享实现（阶段 3），与桌面 navCompile 同一算法。
	off, ok := gxquery.GoOffset(s.smap, s.goSrc, line, col, identByteOK)
	if !ok {
		return 0, false
	}
	return off, true
}

// typedDefinition 类型层跳转：std 符号给内嵌源速览；本地符号回投 .gx 位置。
func (s *Session) typedDefinition(line, col int) (*DefinitionResult, bool) {
	off, ok := s.typedCursorPos(line, col)
	if !ok {
		return nil, false
	}
	d, ok := s.timp.Definition(s.goSrc, off+1)
	if !ok {
		return nil, false
	}
	if d.Pkg != "" {
		return &DefinitionResult{Kind: "std", Pkg: d.Pkg, File: d.File, Line: d.Line, Snippet: d.Snippet, Doc: d.Doc}, true
	}
	gpos, ok := s.smap.GoToGx(d.Line, d.Col)
	if !ok {
		return nil, false
	}
	r := Range{
		Start: Position{Line: gpos.Line - 1, Character: gpos.Column - 1},
		End:   Position{Line: gpos.Line - 1, Character: gpos.Column - 1},
	}
	return &DefinitionResult{Kind: "local", Range: &r}, true
}

// DefinitionInfo 组合入口：类型层优先，符号表兜底（行为与旧 DefinitionAt 一致）。
func (s *Session) DefinitionInfo(line, col int) *DefinitionResult {
	if r, ok := s.typedDefinition(line, col); ok {
		return r
	}
	if loc := s.DefinitionAt(line, col); loc != nil {
		return &DefinitionResult{Kind: "local", Range: &loc.Range}
	}
	return nil
}

// localHoverSig 在 embedstd 未就绪时，用当前降级 Go 源码直接查光标处符号的真实签名。
// 本地类型/方法签名不需要 std 依赖图，临时建一个仅含当前包的 importer 即可；
// 查不到返回 false，由调用方用 Doc 兜底。这样浏览器 wasm 无 embedstd 时，
// 方法调用的 hover 也能显示 go/types 参数/返回类型，而不是空壳 "函数 X"。
func (s *Session) localHoverSig(line, col int) (string, bool) {
	off, ok := s.typedCursorPosRaw(line, col)
	if !ok {
		return "", false
	}
	// 复用当前文档的局部类型图（阶段 2：不再每次 hover 新建 Importer）；
	// SetSource 会置 nil 失效，确保 goSrc 变更后不读到旧类型图。
	if s.localImp == nil {
		localSrc := s.goSrc
		localLookup := func(path string) ([]typecheck.File, bool) {
			return []typecheck.File{{Name: "input.go", Src: localSrc}}, true
		}
		s.localImp = typecheck.NewImporter(localLookup)
	}
	in := s.localImp
	// 语义确认：排除函数类型字段调用等非方法 selector（P2）。
	if !in.IsMethodCallAt(s.goSrc, off+1) {
		return "", false
	}
	sig, _, ok := in.TypeInfo(s.goSrc, off+1)
	if !ok || sig == "" {
		return "", false
	}
	return sig, true
}

// typedHover 类型层 hover：真实签名 + 声明位置提示；缺席则不动作。
func (s *Session) typedHover(line, col int) (*Hover, bool) {
	off, ok := s.typedCursorPos(line, col)
	if !ok {
		return nil, false
	}
	// 语义确认：只用 go/types Selections 放行真正的方法调用（MethodVal/MethodExpr），
	// 排除 cfg.Handler() 这类函数类型字段（FieldVal）被字符串守卫误判。
	if !s.timp.IsMethodCallAt(s.goSrc, off+1) {
		return nil, false
	}
	sig, where, ok := s.timp.TypeInfo(s.goSrc, off+1)
	if !ok || sig == "" {
		return nil, false
	}
	// 完整标识符边界 + markdown 组装走共享实现（阶段 3）；此前 WASM 只向左扩，
	// 光标落名字中间会显示半截符号，与桌面端行为分叉，此处一并对齐。
	start, end := gxquery.IdentBounds(s.goSrc, off, identByteOK)
	value := gxquery.MethodHoverValue(s.goSrc[start:end], sig, where)
	return &Hover{Contents: struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}{Kind: "markdown", Value: value}}, true
}

// importPathCompletion import 路径前缀补全：数据源是 embedstd 的清单；
// 未生成（清单为空）则返回 false 回退原路径，零行为变化。
func (s *Session) importPathCompletion(line, col int) (CompletionList, bool) {
	prefix, ok := typecheck.ImportContext(s.src, line, col)
	if !ok {
		return CompletionList{}, false
	}
	pkgs := embedstd.Packages()
	if len(pkgs) == 0 {
		return CompletionList{}, false
	}
	items := make([]CompletionItem, 0, 16)
	for _, p := range pkgs {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		detail := "std"
		if strings.HasPrefix(p, "github.com/robertpanvip/gox-core/") {
			detail = "gox"
		}
		items = append(items, CompletionItem{Label: p, Kind: 9, Detail: detail})
		if len(items) >= 60 {
			break
		}
	}
	return CompletionList{IsIncomplete: false, Items: items}, true
}

// StdSourceJSON 内嵌 std 源文件全文（只读视图）。不可达返回 "null"。
func (s *Session) StdSourceJSON(pkg, file string) string {
	if s.timp == nil {
		return "null"
	}
	src, ok := s.timp.StdSource(pkg, file)
	if !ok {
		return "null"
	}
	return marshal(map[string]string{"text": src})
}

// SemanticTokensJSON 返回当前 .gx 文本的语义 token（LSP 编码数组，语法级分类）。
func (s *Session) SemanticTokensJSON() string {
	toks, ok := typecheck.Tokens(s.src)
	if !ok {
		return "{\"data\":[]}"
	}
	return marshal(map[string][]int{"data": typecheck.EncodeTokens(toks)})
}

// ParamHintsRow 参数提示行（.gx 0 基坐标）。
type ParamHintsRow struct {
	Line  int    `json:"line"`
	Col   int    `json:"col"`
	Label string `json:"label"`
}

// ParamHintsJSON 类型化参数提示：仅对具名形参的字符串字面量实参给标签。
func (s *Session) ParamHintsJSON() string {
	if s.timp == nil || s.goSrc == "" || s.smap == nil {
		return "[]"
	}
	hs, ok := s.timp.ParamHints(s.goSrc)
	if !ok {
		return "[]"
	}
	out := make([]ParamHintsRow, 0, len(hs))
	for _, h := range hs {
		gx, ok := s.smap.GoToGx(h.Line, h.Col)
		if !ok {
			continue
		}
		out = append(out, ParamHintsRow{
			Line:  gx.Line - 1,
			Col:   s.outRuneCol(gx.Line-1, gx.Column-1), // 字节列 → 编辑器 rune 列
			Label: h.Label,
		})
	}
	return marshal(out)
}

// ResolveDocJSON 补全项惰性文档：按包路径+符号名取内嵌源 doc 首段。
func (s *Session) ResolveDocJSON(pkg, name string) string {
	lk := embedstd.Lookup()
	if lk == nil {
		return "null"
	}
	doc, file, line, ok := typecheck.DocOf(pkg, name, lk)
	if !ok {
		return "null"
	}
	if doc == "" {
		doc = file + ":" + strconv.Itoa(line)
	}
	return marshal(map[string]string{"doc": doc})
}
