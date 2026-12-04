package lsp_test

// 按 docs/language-spec.md 逐条验收语言规范。
//
// 这里不是抽象的「某语法能编译」冒烟，而是把规范里出现的每种语法形态
// （含子形态：enum 三种底层类型 / JSX 条件两种写法 / sig 六档构造 /
// 集合链式各方法 / 联合守卫 / 错误传播两形式 …）写成独立的最小示例，
// 逐条转译、校验产物、检查 GX 语义诊断。
//
// 任何一条失败都意味着「文档承诺的写法实际不可用」，视为 bug。

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

type specExample struct {
	name string
	src  string
}

func specSrc(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

// specExamples 的每一项都是 docs/language-spec.md 中出现的写法。
// 保持完整可编译（含被调函数/类型定义），避免「示例片段本身不完整」掩盖真实问题。
var specExamples = []specExample{
	// §书写约定：全大写缩写原样保留 + 小写旧写法兼容
	{"约定: 大小写还原", specSrc(
		`package main`,
		`import ("fmt"; "net/http")`,
		`func main() {`,
		`	fmt.Println(http.StatusOK)`,
		`	req, _ := http.NewRequest("GET", "http://x", nil)`,
		`	fmt.Println(req.URL)`,
		`	fmt.sprintf("%d", 1)`,
		`}`,
	)},

	// §1 pub 可见性
	{"§1: pub func / 私有 helper", specSrc(
		`package main`,
		`pub func greet() {}`,
		`func helper() {}`,
		`func main() { greet(); helper() }`,
	)},
	{"§1: pub interface 方法 + 实现", specSrc(
		`package main`,
		`type reader interface {`,
		`	pub open() string`,
		`	close()`,
		`}`,
		`type file struct{}`,
		`pub func (f file) open() string { return "x" }`,
		`func (f file) close() {}`,
		`var _ reader = file{}`,
		`func main() { println(reader(nil)) }`,
	)},
	{"§1: pub type 只大写类型名", specSrc(
		`package main`,
		`pub type point struct { x int }`,
		`func main() { p := point{x: 1}; println(p.x) }`,
	)},

	// §2 enum：三种底层类型 + 三种拼写
	{"§2: 整数 enum", specSrc(
		`package main`,
		`pub enum color { red, green, blue }`,
		`func main() {`,
		`	var c color = ColorGreen`,
		`	println(c.String())`,
		`	v, ok := ParseColor("red")`,
		`	println(v, ok)`,
		`}`,
	)},
	{"§2: 显式值 enum", specSrc(
		`package main`,
		`enum code { ok = 200, fail = 500 }`,
		`func main() { println(codeOk, codeFail) }`,
	)},
	{"§2: 字符串 enum", specSrc(
		`package main`,
		`pub enum method string { get = "GET", post = "POST" }`,
		`func main() { println(MethodGet.String()) }`,
	)},
	{"§2: 位标志 enum", specSrc(
		`package main`,
		`pub enum perm { read = 1 << iota, write, exec }`,
		`func main() { println(PermRead | PermWrite) }`,
	)},

	// §3 JSX
	{"§3: 属性 / 文本 / 表达式子节点", specSrc(
		`package main`,
		`import "fmt"`,
		`func view() any {`,
		`	name := "gox"`,
		`	return <div class="box" id={name}>Hello, {name}! {fmt.Sprint(42)}</div>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3: 可选属性 attr?={expr}", specSrc(
		`package main`,
		`func view() any {`,
		`	w := ""`,
		`	return <div width?={w} height="40"/>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3: 无值属性 / 空元素", specSrc(
		`package main`,
		`func view() any { return <div><input disabled/><br/></div> }`,
		`func main() { _ = view() }`,
	)},
	{"§3: 组件调用 <Foo/>", specSrc(
		`package main`,
		`func Foo(props any) any { return props }`,
		`func view() any { return <div><Foo title="x"/></div> }`,
		`func main() { _ = view() }`,
	)},
	{"§3: 条件分支块语法", specSrc(
		`package main`,
		`func view() any {`,
		`	visible, failed := true, false`,
		`	return <div>`,
		`		if visible { <b>L</b> } else if failed { <b>E</b> } else { <b>C</b> }`,
		`	</div>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3: 条件分支属性指令", specSrc(
		`package main`,
		`func view() any {`,
		`	visible, failed := true, false`,
		`	return <>`,
		`		<b if={visible}>L</b>`,
		`		<b else-if={failed}>E</b>`,
		`		<b else>C</b>`,
		`	</>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3: style={{...}} 强类型对象", specSrc(
		`package main`,
		`func color(idx int) string { return "#fff" }`,
		`func view() any {`,
		`	idx := 0`,
		`	return <div style={{`,
		`		background: color(idx),`,
		`		color: "#858585",`,
		`		width: 42,`,
		`		fontSize: 12,`,
		`		textAlign: "right",`,
		`		hover: { bg: "#eee" },`,
		`	}}/>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3: 散属性 camelCase", specSrc(
		`package main`,
		`func view() any { return <div bg="#fff" fontSize="12"/> }`,
		`func main() { _ = view() }`,
	)},
	{"§3: JSX 跨行（闭合标签后换行）", specSrc(
		`package main`,
		`func render(x any) {}`,
		`func main() {`,
		`	render(() =>`,
		`		<div>`,
		`			<span>hi</span>`,
		`		</div>`,
		`	)`,
		`}`,
	)},
	{"§3: 事件 handler 五种形态", specSrc(
		`package main`,
		`import scene "github.com/robertpanvip/gox-core/runtime/scene"`,
		`sig count = 0`,
		`func inc() { count = count + 1 }`,
		`func view() any {`,
		`	return <>`,
		`		<button onClick={inc}>a</button>`,
		`		<button onClick={() => inc()}>b</button>`,
		`		<button onClick={() => count = count + 1}>c</button>`,
		`		<button onClick={func() { count = count + 1 }}>d</button>`,
		`		<button onClick={func(ctx scene.EventContext) { count = count + 1 }}>e</button>`,
		`	</>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3.1: ref + focus / measure / computedStyle", specSrc(
		`package main`,
		`import scene "github.com/robertpanvip/gox-core/runtime/scene"`,
		`func onMount(el *scene.Element) {`,
		`	el.focus()`,
		`	el.measure(func(w, h float32) { println(w, h) })`,
		`	cs := el.getComputedStyle()`,
		`	println(cs.getPropertyValue("bg"))`,
		`}`,
		`func view() any { return <input ref={onMount} placeholder="focus"/> }`,
		`func main() { _ = view() }`,
	)},
	{"§3.1: canvas getContext 绘制", specSrc(
		`package main`,
		`import scene "github.com/robertpanvip/gox-core/runtime/scene"`,
		`func onMount(el *scene.Element) {`,
		`	ctx := el.getContext()`,
		`	ctx.setFillStyle("#e11d48")`,
		`	ctx.fillRect(10, 10, 80, 40)`,
		`	ctx.beginPath()`,
		`	ctx.moveTo(0, 0)`,
		`	ctx.lineTo(100, 50)`,
		`	ctx.stroke()`,
		`}`,
		`func view() any { return <canvas ref={onMount} width="200" height="100"/> }`,
		`func main() { _ = view() }`,
	)},
	{"§3.1: requestAnimationFrame", specSrc(
		`package main`,
		`import scene "github.com/robertpanvip/gox-core/runtime/scene"`,
		`func onMount(el *scene.Element) {`,
		`	var tick func()`,
		`	var handle scene.RAFHandle`,
		`	x := 0`,
		`	tick = func() {`,
		`		x++`,
		`		ctx := el.getContext()`,
		`		ctx.fillRect(float32(x), 0, 2, 2)`,
		`		if x < 120 {`,
		`			handle = el.requestAnimationFrame(tick)`,
		`		} else {`,
		`			el.cancelAnimationFrame(handle)`,
		`		}`,
		`	}`,
		`	handle = el.requestAnimationFrame(tick)`,
		`}`,
		`func main() { _ = onMount }`,
	)},
	{"§3.2: <For> keyed 列表", specSrc(
		`package main`,
		`type Row struct { id int; name string }`,
		`func view() any {`,
		`	rows := []Row{{id: 1, name: "a"}}`,
		`	return <For each={rows} key={(item) => item.id}>{(item) => <b>{item.name}</b>}</For>`,
		`}`,
		`func main() { _ = view() }`,
	)},
	{"§3.2: <For> 省略 key", specSrc(
		`package main`,
		`func view() any {`,
		`	xs := []int{1, 2, 3}`,
		`	return <For each={xs}>{(x) => <b>{x}</b>}</For>`,
		`}`,
		`func main() { _ = view() }`,
	)},

	// §4 外部 Go 符号（大小写还原）
	{"§4: 外部符号两种拼写", specSrc(
		`package main`,
		`import ("fmt"; "net/http")`,
		`func main() {`,
		`	fmt.sprintf("%s", "x")`,
		`	r, _ := http.newRequest("GET", "http://x", nil)`,
		`	println(r.statusCode)`,
		`	u := struct{ URL string }{}`,
		`	println(u.URL)`,
		`}`,
	)},

	// §5 集合链式：文档表格里的方法逐个覆盖
	{"§5: map/filter/reduce", specSrc(
		`package main`,
		`func main() {`,
		`	nums := []int{1, 2, 3}`,
		`	labels := nums.map(func(x int) string { return "x" }).filter(func(s string) bool { return s != "" }).reduce("", func(a, b string) string { return a + b })`,
		`	println(labels)`,
		`}`,
	)},
	{"§5: find/every/join/箭头回调", specSrc(
		`package main`,
		`func main() {`,
		`	nums := []int{1, 2, 3}`,
		`	big, ok := nums.find(x => x > 5)`,
		`	all := nums.every(x => x > 0)`,
		`	joined := nums.join("-")`,
		`	println(big, ok, all, joined)`,
		`}`,
	)},
	{"§5: 其余不可变方法", specSrc(
		`package main`,
		`func main() {`,
		`	xs := []int{3, 1, 2}`,
		`	println(xs.reduceRight(0, func(a, b int) int { return a + b }))`,
		`	xs.forEach(x => println(x))`,
		`	println(xs.findLast(x => x > 1))`,
		`	println(xs.findIndex(x => x == 2), xs.findLastIndex(x => x == 1))`,
		`	println(xs.some(x => x == 1), xs.includes(2), xs.indexOf(3), xs.lastIndexOf(1))`,
		`	println(xs.slice(0, 2), xs.at(-1))`,
		`	println(xs.concat([]int{4}), xs.flatMap(x => []int{x}))`,
		`	println(xs.toSorted((a, b) => a < b), xs.toReversed(), xs.with(0, 9))`,
		`	println(xs.len())`,
		`}`,
	)},

	// §6 模板字符串
	{"§6: 模板字符串插值", specSrc(
		`package main`,
		`import "fmt"`,
		`func main() {`,
		`	name := "gox"`,
		`	s := ` + "`" + `hi ${name}, ${fmt.Sprint(42)}` + "`" + `,`,
		`	println(s)`,
		`	println(` + "`" + `raw string` + "`" + `)`,
		`}`,
	)},

	// §7 参数默认值
	{"§7: 尾部默认参数", specSrc(
		`package main`,
		`func f(x int, y int = 5) int { return x + y }`,
		`func main() { println(f(1), f(1, 0)) }`,
	)},

	// §8 Lambda / §8.1 返回类型推断
	{"§8: Lambda 各类型来源", specSrc(
		`package main`,
		`func main() {`,
		`	xs := []int{1, 2}`,
		`	f := xs.map(x => x + 1)`,
		`	g := xs.filter(x => x > 0)`,
		`	h := xs.map((x int) => x * 2)`,
		`	println(f, g, h)`,
		`}`,
	)},
	{"§8.1: 返回类型推断三例", specSrc(
		`package main`,
		`func add(x int, y int) { return x + y }`,
		`func greet(name string) { return "hi " + name }`,
		`func pair() { return 1, "a" }`,
		`func main() { println(add(1, 2), greet("x")); a, b := pair(); println(a, b) }`,
	)},
	{"§8.1: 返回 lambda 推断函数类型", specSrc(
		`package main`,
		`sig n = 5`,
		`func makeGetter() { return () => n }`,
		`func makeInc() { return (x int) => x + 1 }`,
		`func wrap() { return func(x int) int { return x + 1 } }`,
		`func main() { println(makeGetter()(), makeInc()(1), wrap()(1)) }`,
	)},
	{"§8.1: 跨函数链式逆序推断", specSrc(
		`package main`,
		`func outer() { return inner() }`,
		`func inner() { return 1, "x" }`,
		`func main() { a, b := outer(); println(a, b) }`,
	)},

	// §9 对象字面量
	{"§9: 匿名结构体反推", specSrc(
		`package main`,
		`func main() {`,
		`	p := { name: "x", age: 1, score: 3.5, ok: true, nested: { a: 1 } }`,
		`	println(p.name, p.age)`,
		`}`,
	)},
	{"§9: 期望类型补全", specSrc(
		`package main`,
		`type Point struct { X int; Y int }`,
		`func take(p Point) { println(p.X) }`,
		`func main() {`,
		`	var p Point = { X: 1, Y: 2 }`,
		`	take({ X: 3, Y: 4 })`,
		`	println(p.X)`,
		`}`,
	)},

	// §10 对象解构
	{"§10: := 解构", specSrc(
		`package main`,
		`type P struct { name string; age int }`,
		`func main() {`,
		`	p := P{name: "x", age: 1}`,
		`	{ name, age } := p`,
		`	println(name, age)`,
		`}`,
	)},
	{"§10: var 解构 + 构造后立刻解构", specSrc(
		`package main`,
		`type P struct { name string; age int }`,
		`func main() {`,
		`	var { name, age } = { name: "x", age: 1 }`,
		`	println(name, age)`,
		`	_ = P{}`,
		`}`,
	)},

	// §10.1 联合类型 + is 守卫
	{"§10.1: 擦除 + 守卫三形态", specSrc(
		`package main`,
		`import "strconv"`,
		`type Value = int | string`,
		`func show(v int | string) string {`,
		`	if v is string { return v }`,
		`	if !(v is int) { return "?" }`,
		`	return strconv.Itoa(v)`,
		`}`,
		`func main() { println(show(1), show("x")) }`,
	)},
	{"§10.1: && 串联 + selector 链守卫", specSrc(
		`package main`,
		`type Box struct { val int | string }`,
		`func show(b *Box) string {`,
		`	if b != nil && b.val is int { return "int" }`,
		`	return "other"`,
		`}`,
		`func main() { println(show(&Box{val: 1})) }`,
	)},

	// §11 Signal 响应式
	{"§11: sig / computed / effect / 赋值", specSrc(
		`package main`,
		`sig count = 0`,
		`func main() {`,
		`	let doubled = Signal.computed(() => count * 2)`,
		`	Signal.effect(() => println(count))`,
		`	count = 5`,
		`	count += 1`,
		`	count++`,
		`	println(doubled)`,
		`}`,
	)},
	{"§11: batch / dispatch / safe", specSrc(
		`package main`,
		`import app "github.com/robertpanvip/gox-core/runtime/app"`,
		`sig count = 0`,
		`func main() {`,
		`	Signal.batch(() => { count = count + 1 })`,
		`	go func() { Signal.safe(() => { count = 1 }) }()`,
		`	app.dispatch(() => { count = 2 })`,
		`}`,
	)},
	{"§11.1: struct sig 字段读写", specSrc(
		`package main`,
		`type CardProps struct {`,
		`	sig name string`,
		`	age int`,
		`}`,
		`func show(p CardProps) string { return p.name }`,
		`func main() {`,
		`	sig src = "x"`,
		`	p := CardProps{name: src, age: 3}`,
		`	p.name = "direct"`,
		`	println(show(p))`,
		`}`,
	)},
	{"§11.1: sig 字段默认值", specSrc(
		`package main`,
		`type B struct { sig Width string = "240"; Padding string = "16" }`,
		`func use(b B) { println(b.Width, b.Padding) }`,
		`func main() { use(B{}) }`,
	)},
	{"§11.2: 强类型 props / getter-map props", specSrc(
		`package main`,
		`import scene "github.com/robertpanvip/gox-core/runtime/scene"`,
		`type ButtonProps struct {`,
		`	sig Label string`,
		`	OnClick scene.Handler`,
		`}`,
		`func Button(p ButtonProps) any { return p }`,
		`func Img(p scene.Props) any { return p }`,
		`func view() any { return <><Button label="Go" onClick={() => {}}/><Img src="x"/></> }`,
		`func main() { _ = view() }`,
	)},

	// §13 跨文件导入（单文件转译层：import 路径原样保留）
	{"§13: GX 导入 GX 写法", specSrc(
		`package main`,
		`import "example.com/proj/util"`,
		`func main() { println(util.add(1, 2)) }`,
	)},

	// §14 错误传播
	{"§14: 赋值形式 ?", specSrc(
		`package main`,
		`import "strconv"`,
		`func handle(s string) (string, error) {`,
		`	n, err := strconv.Atoi(s)`,
		`	if err != nil { return "", err }`,
		`	return strconv.Itoa(n), nil`,
		`}`,
		`func use(s string) (string, error) {`,
		`	data := handle(s)?`,
		`	return data, nil`,
		`}`,
		`func main() { s, _ := use("1"); println(s) }`,
	)},
	{"§14: 语句形式 ?", specSrc(
		`package main`,
		`func save() (int, error) { return 1, nil }`,
		`func use() error {`,
		`	save()?`,
		`	return nil`,
		`}`,
		`func main() { println(use()) }`,
	)},
}

// TestSpecExamplesTranspile 逐条转译规范示例；任何一条失败都是「文档写法不可用」。
func TestSpecExamplesTranspile(t *testing.T) {
	for _, ex := range specExamples {
		ex := ex
		t.Run(ex.name, func(t *testing.T) {
			res, err := compiler.Compile("spec.gx", ex.src)
			if err != nil {
				t.Fatalf("转译失败: %v", err)
			}
			if res == nil || res.InvalidGo || res.GoSource == "" {
				var diags []string
				if res != nil && res.Analysis != nil {
					for _, d := range res.Analysis.Diagnostics() {
						diags = append(diags, d.String())
					}
				}
				var goSrc string
				if res != nil { goSrc = res.GoSource }
				t.Fatalf("产物被抑制: invalid=%v res=%v 诊断=%v\n--- Go ---\n%s", res != nil && res.InvalidGo, res != nil, diags, goSrc)
			}
			if err := res.Validate(); err != nil {
				t.Fatalf("生成 Go 语法非法: %v\n--- Go ---\n%s", err, res.GoSource)
			}
			if res.Analysis != nil {
				for _, d := range res.Analysis.Diagnostics() {
					t.Errorf("GX 语义诊断 %s: %s", d.Code, d.Message)
				}
			}
		})
	}
}

// 防止示例表被误删空：规范 15 项 + 子形态至少 35 条。
func TestSpecExamplesComplete(t *testing.T) {
	if len(specExamples) < 35 {
		t.Fatalf("规范示例表只有 %d 条，覆盖不足（应 >= 35）", len(specExamples))
	}
	seen := map[string]bool{}
	for _, ex := range specExamples {
		if seen[ex.name] {
			t.Fatalf("示例重名: %s", ex.name)
		}
		seen[ex.name] = true
	}
}
