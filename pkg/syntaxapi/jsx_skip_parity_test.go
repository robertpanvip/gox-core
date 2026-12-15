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
