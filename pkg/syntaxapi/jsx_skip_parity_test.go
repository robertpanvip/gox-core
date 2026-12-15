package syntaxapi

import (
	"testing"
)

// TestSkipElementCursorParity 对拍验证 skipElement 与 parseElement 从同一 '<' 起点出发的游标终点
// （i/line/col）完全一致。只有一致，readBraced 改用 skipElement 才是安全的。
// 这是行为契约守护：skipElement 与 parseElement 是两份独立的游标推进实现，
// 若未来其一改动导致分叉，readBraced 的表达式原文会错、编译产物随之改变。
// 覆盖：简单/嵌套/自闭合/Fragment/属性表达式/插值/注释/条件块/Unicode/边界残片。
func TestSkipElementCursorParity(t *testing.T) {
	cases := []string{
		`<div>hello</div>`,
		`<div><span>hi</span><b>x</b></div>`,
		`<div><br/><input disabled/></div>`,
		`<div class="a b" title='x'/>`,
		`<div width={w} title={"hi"}>x</div>`,
		`<div width?={w()}>x</div>`,
		`<button onClick={(e)=>foo(e)}>go</button>`,
		`<div style={{fontSize: 12, color: "red"}}>x</div>`,
		`<>{cond ? <a>x</a> : <b>y</b>}</>`,
		`< if={cond}><span>a</span></>`,
		`<div>/* <img> */text</div>`,
		`<div>{/* just comment */}</div>`,
		`<div>if ok { <span>y</span> } else { <b>n</b> }</div>`,
		`<div>if a { <i>A</i> } else if b { <i>B</i> } else { <i>C</i> }</div>`,
		`<div>for x := range xs { <span>{x}</span> }</div>`,
		`<div>{cond ? <a>x</a> : <b>y</b>}</div>`,
		`<div>{items.map((x)=><i>{x}</i>)}</div>`,
		`<div data={f(<A x={1}/>, <B y={g(<C/>)}/>)} >z</div>`,
		`<div>{ok && <br/>}</div>`,
		`<div>{a ? <A><B><C c={d}/></B></A> : <D/>}tail</div>`,
		`<div>{/* c */ ok ? <A>/*x*/</A> : nil}</div>`,
		`<My.Widget foo={1}>x</My.Widget>`,
		`<div><section><article><p>deep</p></article></section></div>`,
		`<预>hi</预>`,
		`<div 类="x">y</div>`,
		// readBraced 内嵌 JSX 的典型形态（value 属性 / 插值）
		`<div value={condition ? <Panel><Button /></Panel> : nil}/>`,
		`<div>{a ? <A title={t}>{x}</A> : <B/>}</div>`,
		`<div><A if={ok}><B else/></A></div>`,
		// 含换行/CRLF，验证 line/col 推进一致
		"<div>\n   <span>a</span>\n   <span>b</span>\n</div>",
		"<div>\r\n  <span>a</span>\r\n</div>",
		// 边界残片 / 不完整输入
		`<div>`,
		`<div><span>`,
		`<div class="unterminated`,
	}
	for _, s := range cases {
		p1 := newJSXParser(s, NoPos)
		p1.parseElement()
		p2 := newJSXParser(s, NoPos)
		p2.skipElement()
		if p1.i != p2.i || p1.line != p2.line || p1.col != p2.col {
			t.Errorf("游标不一致 SRC=%q\n  parseElement: i=%d line=%d col=%d\n  skipElement:  i=%d line=%d col=%d",
				s, p1.i, p1.line, p1.col, p2.i, p2.line, p2.col)
		}
	}
}

// readBracedWithParse 是 readBraced 的测试镜像：逐行复刻扫描逻辑，唯一差异是
// 内嵌 JSX 用 parseElement（构建 AST）而非 skipElement（只推进游标）。
// 注意：若生产 readBraced 的扫描逻辑变更，本镜像须同步，否则对拍失去意义。
func readBracedWithParse(p *jsxParser) string {
	start := p.i
	p.advance() // '{'
	depth := 1
	for !p.eof() && depth > 0 {
		c := p.cur()
		if c == '"' || c == '\'' || c == '`' {
			p.readQuoted()
			continue
		}
		if c == '/' && p.next() == '/' {
			for !p.eof() && p.cur() != '\n' && p.cur() != '\r' {
				p.advance()
			}
			continue
		}
		if c == '/' && p.next() == '*' {
			p.advance()
			p.advance()
			for !p.eof() {
				if p.cur() == '*' && p.next() == '/' {
					p.advance()
					p.advance()
					break
				}
				p.advance()
			}
			continue
		}
		if c == '<' && isIdentStart(p.next()) {
			p.parseElement() // 与生产 readBraced 的唯一差异
			continue
		}
		p.advance()
		if c == '{' {
			depth++
		}
		if c == '}' {
			depth--
		}
	}
	end := p.i
	if end > start+1 && p.src[end-1] == '}' {
		end--
	}
	return p.src[start+1 : end]
}

// TestReadBracedExprParity 直接守护真正依赖 skipElement 的调用点：readBraced。
// 对一批含内嵌 JSX 的表达式，断言 skip 版与 parse 版返回的表达式原文、游标终点一致。
// 覆盖：条件块内 JSX、else if、嵌套插值、未闭合字符串/标签、行块注释、模板串等边界。
func TestReadBracedExprParity(t *testing.T) {
	cases := []string{
		`{condition ? <Panel><Button /></Panel> : nil}`,
		`{a ? <A title={t}>{x}</A> : <B/>}`,
		`{items.map((x) => <i>{x}</i>)}`,
		`{f(<A x={1}/>, <B y={g(<C/>)}/>)}`,
		`{/* c */ ok ? <A>/*x*/</A> : nil}`,
		`{ if ok { <A/> } else if bad { <B/> } else { <C/> } }`,
		`{ cond ? <A if={ok}><B else/></A> : <D/> }`,
		"{ \"unterminated string <A>\" + x }",        // 引号内的 <A> 不应触发 JSX 跳过
		`{ a ? <A>unclosed`,                          // 未闭合 JSX
		"{ nested { brace } ? <A/> : <B/> }",         // 嵌套花括号
		"{ `template <A/> ${x}` }",                   // 模板串内的 JSX 样文本
		`{ <A>// line comment` + "\n" + `text</A> }`, // 元素内行注释 + 换行
		`{ <A>/* block <B/> */text</A> }`,            // 元素内块注释（含伪标签）
	}
	for _, s := range cases {
		p1 := newJSXParser(s, NoPos)
		r1 := p1.readBraced()
		p2 := newJSXParser(s, NoPos)
		r2 := readBracedWithParse(p2)
		if r1 != r2 || p1.i != p2.i || p1.line != p2.line || p1.col != p2.col {
			t.Errorf("readBraced 不一致 SRC=%q\n  skip: text=%q i=%d line=%d col=%d\n  parse:text=%q i=%d line=%d col=%d",
				s, r1, p1.i, p1.line, p1.col, r2, p2.i, p2.line, p2.col)
		}
	}
}
