# GoX 语言规范

GoX（`.gx`）= Go 语法 + 十五项语法糖（pub / enum / JSX / 外部符号还原 / 集合链式 / is 守卫 / 联合类型 / 模板字符串 / 参数默认值 / Lambda / 函数返回类型推断 / 对象字面量 / 对象解构 / Signal 响应式，含 struct sig 字段 / 错误传播 `?`）。转译产物是标准 Go 源码，交给官方工具链编译。**需要 Go 1.27+**。

## 书写约定（最重要）

> **标识符按 Go 真实拼写书写；全大写缩写（如 `URL`、`StatusOK`）直接写大写、原样保留。声明用 `pub` 显式导出，大小写不再表示导出（默认 pubonly）：无 `pub` 的声明一律不导出，写成大写会被降级为 `p_` 前缀。**

转译器对**小写形式**做机械还原（`upperFirst`），对**已大写的标识符原样保留**，全程不读取第三方包符号表、不做类型推导。因此用别人的 Go 代码时按真实拼写写即可（`http.NewRequest`、`r.URL`、`http.StatusOK`）；也兼容旧的小写写法（`newRequest`、`uRL`、`itoa`），由 `upperFirst` 还原。收益是零依赖、零歧义、行为完全可预测。

**大小写还原按 import 来源分流**（见 §4.1）：外部 Go 包维持上面的 `upperFirst` 兼容规则；本地 GX 模块则严格查被导入方的 `pub` 导出表，不做猜测——写错大小写时，GX 检查器直接报出「符号/字段大小写错误，应为 X」的语义诊断（含正确拼写与源码坐标），无需等 `go build` 的 `undefined`/`unexported`。产物始终原样保留书写形式，严格不改赌。

## 1. pub 可见性

- `pub` 作用于紧随的声明：`func` / `type` / `var` / `const` / `enum` / struct 字段 / interface 方法。
- **默认 pubonly：只有 `pub` 决定导出，大小写不再表示导出。** 加 `pub` 即导出，不加即私有。
- 名字映射（emit 阶段，`caseMap`）：`pub foo` → `Foo`（提升导出）；无 `pub` 的大写 `Foo` → `p_Foo`（加前缀，仍私有）；无 `pub` 的小写 `foo` → `foo`（原样私有）。因此无 `pub` 的声明无论书写大小写都不导出。
- 书写规范：只有组件函数名、枚举名、常量名、类型名用大写开头，其余（变量、字段含 sig、Props 字段）一律小写书写；可见性只由 `pub` 区分。组件库 `widgets/*.gx` 已全量按此迁移。
- **引用处作用域感知还原**：自己的 pub 符号引用同步大写，局部变量与私有符号保持小写。

```gx
pub func greet() {}   // func Greet() {}
func helper() {}      // func helper() {}
func CardProps() {}   // func p_CardProps() —— 无 pub 的大写会加 p_ 前缀，仍私有
func main() { greet() } // func main() { Greet() }
```

### interface 方法

interface 方法可用 `pub` 单独导出，未加 `pub` 的方法保持小写（仅包内可见）：

```gx
type reader interface {
    pub open() string   // -> Open() string（导出）
    close()             // -> close()（包内私有）
}
```

Go 接口是结构化匹配（方法名必须完全一致），所以**实现方法也要加 `pub` 或写成大写**，否则不满足接口：

```gx
type file struct{}
pub func (f file) open() string { return "x" }  // -> Open()，满足 reader
func (f file) close() {}                         // -> close()，满足 reader
var _ reader = file{}
```

`pub type` 只大写类型名，**不会**连带把方法一起导出——方法要导出就逐个加 `pub`。Binder 在原始 token 流上统一扫描 `pub` 符号与 `enum` 的三类符号（类型名 / 成员常量 / String/Parse 方法）进导出表，`ScanExports` 会把 `pub` 接口方法也收进导出表（原名→导出名）；跨 GX 模块实现/调用时按表精确还原，不靠 `upperFirst` 猜测。

## 2. enum 枚举

展开为具名类型 + const 组 + `String()` + `Parse<T>()`。

### 前缀式命名与可见性

**enum 的可见性决定它生成的全部符号的可见性**——不允许私有 enum 泄漏出公开常量
或公开解析函数这类「部分公开 API」（评审 P1）。常量 = 前缀 + `upperFirst(成员名)`：

| enum 声明 | 类型名（Go） | 常量前缀 | Parse |
|---|---|---|---|
| `pub enum Color { Red }` | `Color` | `Color` → `ColorRed` | `ParseColor` |
| `enum status { pending }` | `status`（私有） | `status` → `statusPending` | `parseStatus` |

即 `pub` 时常量/Parse 全程导出；非 `pub` 时类型、常量、Parse **全部私有**（小写）。

**大写规则**：带 `pub` 的枚举，类型名与成员首字母大写（`pub enum Color { Red }`），与 Go 导出风格一致；此时 `String()` 返回大写成员名（`"Red"`）。**私有枚举（`enum`，无 `pub`）不导出，与书写大小写无关**：默认 pubonly 下，无 `pub` 的枚举即使写成大写也会整体降级为 `p_` 前缀——`enum Status { Active, Fast }` 生成 `type p_Status` / `p_StatusActive` / `parseStatus`，均在 Go 中私有，不会意外导出。按书写规范私有枚举建议写小写（`enum status`），产物为 `type status` / `statusPending`；两种写法都私有，区别只在产物是否带 `p_`。私有 enum 的引用在 GX 源码里写全名（如 `statusActive` 或 `StatusActive`，编译器按同一映射改写）。

### 三种底层类型

```gx
pub enum Color { Red, Green, Blue }              // int，iota 0,1,2
enum code { ok = 200, fail = 500 }               // 显式值（私有，保持小写）
pub enum Method string { Get = "GET", Post = "POST" }  // 字符串枚举
pub enum Perm { Read = 1 << iota, Write, Exec }  // 位标志 1,2,4
```

- 整数枚举无值成员重复上一表达式并递增 `iota`；`String()` 返回成员简名，未知值返回数字字符串。
- 字符串枚举 `String()` 返回底层字符串；`Parse` 用显式值匹配。
- `Parse<T>()` 返回 `(T, bool)`。

### 三种拼写与使用

成员声明处写简名 `Green`；使用处写完整名 `ColorGreen`、首字母小写 `colorGreen`（跨包），LSP 三种拼写命中同一符号。重命名时声明处写新简名，使用处自动派生新全名（`Yellow` → `ColorYellow` / `colorYellow`），编辑范围按各自拼写宽度精确计算。

## 3. JSX

`<tag>` → `scene.Render(scene.Template{Ops:[…]}, getters...)`：静态结构编译期编成 opcode 模板并缓存，动态插值变成 getter 插槽；是普通 Go 表达式，不含 Diff（零整树重建）。

| JSX 形态 | 生成 |
|---|---|
| 属性 `class="x"` / `id={name}` | `scene.OpAttr Key:"class" Arg:"x"` / `scene.OpDynAttr Key:"id" Slot:n` + getter |
| 可选属性 `title?={expr}` | `scene.OpOptAttr Key:"title" Slot:n` + getter（值为空串/nil 时不写入该属性；见下） |
| 无值属性 `<input disabled/>` | `scene.OpAttr Key:"disabled" Arg:"true"` |
| 文本 / 表达式子节点 | `scene.OpChildText Arg:"…"` / `scene.OpDynChild Slot:n` + getter |
| `<br/>` 空元素 | `scene.OpElem Arg:"br"` + `scene.OpClose` |
| `<Foo/>` 组件 | `scene.OpComp` + `Foo(scene.Props{…})` |
| `<A if={c}/><B else/>` 条件指令 | `scene.OpBranch` + `BranchGetter`（见下） |

##### 可选属性 `attr?={expr}`

普通动态属性 `id={expr}` 即使值为空串也会写入该属性；可选属性在属性名后加 `?`，编成 `scene.OpOptAttr` 而非 `OpDynAttr`——值为空串 / nil 时**不写入（已存在的则删除）**该属性，语义等价于手写 `if v != "" { attr(key, v) }`：

```jsx
<div width?={w} height="40"/>   // w 为空串时不写 width，height 照常写入
```

- 只影响该属性本身，同元素其他普通属性不受影响；不带 `?` 的写法仍是普通动态属性（向后兼容）。
- 与 `style={{…}}` 里的可选 key（如 `borderRadius?={s}`）语义一致，都走 `OpOptAttr` 插槽。

#### 应用入口：`app.use` 统一装配

应用的统一入口是「注入后端 → render 建树 → run 主循环」三步，web / rust / gpui 三端同一形态：

```go
import (
    app "github.com/robertpanvip/gox-core/runtime/app"
    web "github.com/gox-projects/gox-backend/web"   // 换后端只换这一行 import
)

func main() {
    app := app.use(web.NewBackend())              // → app.Use(web.NewBackend())，返回 *Handle
    app.render(() => <App/>, {title: "GoX", width: 800, height: 600})  // 裸对象按参数期望类型补全
    app.run()                                         // → Handle.Run()，启动宿主主循环
}
```

- `app.use(backend)` 收一个 `app.Backend` 接口值（`Name()` + `NewWindow()`），返回 `*app.Handle`；core 只定义接口、不 import 任何具体后端，依赖方向单向。
- `handle.render(build, cfg)` 收「建树函数」`func() any` 而非已建好的树，在根 Owner 下建树并自动接线响应式——`sig` 变化即精确更新场景树，无需手动 `BindReactive`。
- `cfg` 写**裸对象字面量**：编译器按 `render` 的参数期望类型（从外部包 `Handle.Render` 的方法签名读取）补全为 `app.WindowConfig{...}`，字段名小写自动转大写（`title`→`Title`）。方法实参（如 `handle.render(() => <App/>, {...})`）支持；期望类型解析不出时回退匿名 struct（宽松，不报错）。
- `handle.run()` 启动宿主主循环；`handle.close()` 级联关闭窗口与后端。
- 大小写：函数/方法名写小写（`use`、`render`、`run`）由编译器按 import 来源还原真实大小写；构造函数写大写（`web.NewBackend()`、`app.HeadlessBackend()`）原样保留。
- core 内置 `app.HeadlessBackend()` 实现同一 `Backend` 接口，把场景树用 TextBackend 绘到 stdout，供无外部后端依赖的示例与测试使用。旧入口 `app.open(cfg)` / `app.openWith(cfg, win)`（内置 headless 便捷封装）仅为向后兼容保留，**不推荐在新代码中使用**，应用统一走 `use`。

#### 条件分支：块语法与属性指令

条件渲染有两种等价写法，都编译成 `scene.OpBranch` + `scene.BranchGetter`：

```jsx
// 写法一：块语法（children 内的 if 块）
<div>
    if visible { <Loading/> } else if failed { <Error/> } else { <Content/> }
</div>

// 写法二：属性指令（写在兄弟元素上）
<>
    <Loading if={visible} />
    <Error else-if={failed} />
    <Content else />
</>
```

两者生成相同的分支选择器：按 `if` → `else-if` → `else` 顺序求第一个命中的分支，无匹配且无 `else` 时返回 `-1`（渲染空）。切换分支时销毁旧 Owner、只重建该区域。

- **指令是编译期语法，不是 Props**：`if` / `else-if` / `else` 由 JSX 编译器识别并从元素属性中剔除，绝不会传给组件（无论组件是强类型契约还是 `scene.Props`）。普通属性照常保留。
- **表达式支持任意 Go 表达式**：比较、逻辑运算（`&&` / `||` / `!`）、括号、函数调用、索引、selector 链、多行续行等均可；其中 sig 读会自动补 `()`、sig 字段 selector 也会按位置改写，与 JSX 插值共用同一套改写路径。
- **链的规则**：连续兄弟元素（中间纯空白排版可省略）构成一条链，第一项带 `if`，后续为 `else-if`，`else` 兜底且必须最后；遇到非条件兄弟则链结束。孤立的 `else` / `else-if` 宽松作为起始分支处理，不产出非法 Go。
- **`gox fmt` 保留属性写法**：格式化只改排版，不会把属性指令改写成块语法。

#### `style={{…}}` 对象字面量（强类型结构体样式）

样式既可逐个写成散属性（`bg="#fff" fontSize="12"`），也可收进一个 `style` 对象字面量——key 用驼峰，值为普通 GX 表达式（静态字面量或动态 getter），`bg` 语义写作 `background`。散属性名在源码里统一写 camelCase（`fontSize` / `textAlign` / `borderRadius`），编译期转回后端约定的 kebab key（`font-size` / `text-align` / `border-radius`）。`scene.Style` 是**字段固定的强类型结构体**，不是 `map[string]any`：

```jsx
<div style={{
    background: lineGutterColor(idx),   // 动态值：随 signal 重新求值
    color: "#858585",
    width: 42,                           // 数字字面量 → StyleValue 字符串 "42"
    fontSize: 12,                        // 驼峰 → FontSize 字段
    textAlign: "right",                  // 驼峰 → TextAlign 字段
    padding: 4,
    hover: { bg: "#eee" },               // 伪状态用单词 key → Hover 字段
}}>
```

编译为单个 `scene.Style{...}` 结构体字面量、整块作为一个 `OpDynAttr Slot` 的 getter：

```go
func() any {
    return scene.Style{
        Background: lineGutterColor(idx), Color: "#858585", Width: "42",
        FontSize: "12", TextAlign: "right", Padding: "4",
        Hover: &scene.Style{Bg: "#eee"},
    }
}
```

- **强类型字段**：`scene.Style` 的字段集合固定（见 `runtime/scene/style.go`），标量统一 `StyleValue`（string 别名）。字段名拼错在 Go 编译期即报错，不再靠运行时校验；未知 key 由编译器报 `style-unknown-prop` 诊断。
- **key 映射**：驼峰 key 按 kebab→PascalCase 映射到导出字段（`fontSize`→`FontSize`、`textAlign`→`TextAlign`、`borderRadius`→`BorderRadius`）；数字字面量自动加引号成字符串。
- **动态值**：整块 getter 每次求值重建 Style，**运行时** `writeAttr` 展平为后端 props 后按 key 做细粒度 diff（只发变化的属性增量）；后端看到的仍是 kebab 属性名和 `&:hover` 伪状态串，协议不变。
- **伪状态**：用单词 key `hover` / `active` / `focus` / `disabled`（**源码不写 `&:` 符号**，避免对象 key 的特殊字符转译问题），映射到 `Hover` / `Active` / `Focus` / `Disabled *Style` 字段；值为对象字面量时递归。后端 props 里的 `&:hover` 由 `Props()` 生成，与源码写法无关。
- **JSON 写法**：带引号 key 的 JSON 对象字面量同样映射到强类型字段，但伪状态仍用单词 key（`style={{"bg":"#fff","hover":{"bg":"#eee"}}}`）；写 `&:hover` 会报 `style-unknown-prop`。`class` 仍不支持对象字面量。

**JSX 可跨行**：闭合标签后的换行若属于排版缩进（换行后紧跟宿主调用的 `)` / `]` / `,`，中间可夹行注释），编译器会吞掉这段空白，避免 Go 在参数列表换行处要求 trailing comma。因此下面两种写法等价，无需为规避语法错误而把 JSX 挤成单行：

```jsx
app.render(() =>
    <div>
        <span>hi</span>
    </div> // 尾注也会被一并吞掉
)
```

> 只有紧邻调用闭合符号的排版换行会被吞；后接标识符或 `}`（函数体/语句结束）的换行是真正的语句分隔，保留——不会把 `return` 与函数闭合挤到同一行。

#### `gox fmt`：格式化（JSX + Go 片段）

`gox fmt <file.gx>|<dir>...` 格式化 GX 源码：默认输出到 stdout，`-w` 写回文件，`-check` 只检查是否已格式化（CI 用，需要格式化时返回非零）。目录参数递归收集其中的 `.gx`。API 是 `compiler.Format(src) string`；协议无关门面是 `gxcore.Format(src) string`（GX）与 `gxcore.FormatGo(src) string`（纯 Go，走标准库 `go/format` 即 gofmt 语义，失败回退到保序规范化）。

- **范围**：JSX 区域重排 + **Go 片段缩进/空白规范化**（行首按花括号层级缩进、行内连续空白合并为单个空格；不增删换行，不改任何实质 token 文本）。JSX 格式化与编译器共用同一个 `jsxParser`，语义一致。注意这是「保序空白规范化」而非完整 gofmt——GX 含 JSX/语法糖不是合法 Go，无法解析成 Go AST；纯 `.go` 源码请用 `gxcore.FormatGo` 走完整 gofmt。
- **属性**：单行宽度（含缩进）超过 100 列时逐行排列，`>` / `/>` 独占一行；短属性列表保持单行。
- **子节点**：逐行缩进 4 空格；仅一个文本/插值子节点且宽度允许时保持单行；连续文本/插值（如 `Hello, {name}!`）合并为一行；排版用的纯空白文本丢弃（与 `normalizeText` 一致）。
- **条件分支**：`if cond { … } else if … { … } else { … }` 按 Go 风格缩进；属性指令 `<A if={c}/><B else/>` 保留源码原写法，不改写为块语法。
- **lambda**：`{(t string) => <span>…</span>}` 中 `=>` 后的 JSX 递归格式化。
- **语义保证**：属性/插值的表达式原文原样保留，文本折叠规则与编译器 `normalizeText` 相同；格式化是幂等的，前后编译产物的有效 token 序列一致。

运行时 `runtime/scene/`：`Template` / `Op` / `Render` / `Instance`。`Render` 缓存静态骨架、clone 出常驻场景树；`Instance.Update()` 只回写变化的插槽（可观测指标 `Writes`），不含调度。host 不定义绘制后端接口：GUI 后端实现 `app.Window`，可用 `Node.ID`（整数稳定身份）/ `Changes()` 做增量绘制；内置 `TextBackend` 只是文本工具。

#### 事件 handler（`onClick` 等）

`onXxx` 属性（`onClick` / `onInput` / `onMouseEnter` …，无白名单）统一编译成 `scene.OpEvent`，**传入的就是你写的函数原值，编译器不加任何包装**。运行时派发按函数签名自动分派：`func()` 无参调用，`func(scene.EventContext)` 传入事件上下文：

```jsx
sig count = 0
func inc() { count = count + 1 }

<button onClick={inc}>具名函数 —— 编译后传入的就是 inc</button>
<button onClick={() => inc()}>箭头 → func() { inc() }</button>
<button onClick={() => count = count + 1}>箭头 + 赋值 → func() { count(count()+1) }</button>
<button onClick={func() { count = count + 1 }}>func 字面量，原样传入</button>
<button onClick={func(ctx scene.EventContext) { count = count + 1 }}>带 ctx 的完整签名</button>
```

- 编译器只把箭头 `=>` 展开成 Go func 字面量（JSX 属性路径不做 lambda 转换）；具名函数、`func` 字面量、显式 `scene.Handler(...)` 全部原样透传。**编译产物不含 `scene.Handler(...)` 包装**。
- 箭头可带事件参数：`(e) => ...` 展开成 `func(e scene.EventContext) {...}`，可读 `e.Synthetic`（归一化事件对象，含 `X`/`Y`/`Key`/`Mods` 等）。
- 函数体里的 sig 读写照常按普通变量写（`count = count + 1`），编译器补 `()`；跨线程更新用 `app.dispatch(() => {...})`（单 App 兼容写法 `Signal.safe`）。
- `scene.Handler` 是 `func(EventContext)` 的类型别名，老代码里显式写的 `scene.Handler(func(ctx ...){...})` 仍然合法、原样透传，保持兼容。

### 3.1 `ref` 模板引用（命令式逃生口）

`<tag ref={fn}/>` 里的 `fn` 是 `func(*scene.Element)`（或兼容形态 `func(any)`）。编译器编成 `scene.OpRef` 插槽：建树时该节点 ID 分配完毕后回调一次 `*Element` 句柄，实例销毁（重渲染 / 关闭 / 分支切换）时回调 `nil`。ref 是一次性挂载/卸载语义，**不进响应式重新绑定**——signal 变化不会重跑 ref。

`*Element` 是命令式句柄，不暴露裸 `NodeID`。按 GX 规范用小写书写方法，编译器经 `transformExternal` 还原为首字母大写的 Go 方法；类型名 `*scene.Element` 保持大写：

| GX 写法 | Go 方法 | 语义 |
|---|---|---|
| `el.focus()` | `Focus() bool` | 请求后端把焦点移到该节点；返回「此刻是否落焦」（建树/ref 期入队时返回 false，但请求会在首帧后补执行）；未实现焦点能力时返回 false |
| `el.boundingClientRect()` | `BoundingClientRect() scene.Rect` | 同步读最近一次布局矩形；无布局返回零矩形（宽高 0） |
| `el.measure(cb)` | `Measure(func(w, h float32))` | 登记异步读布局：下一帧绘制后由宿主回填 `cb`；无布局能力以 `(0,0)` 回填，不悬挂 |
| `el.getComputedStyle(pseudo?)` | `GetComputedStyle(...string) *scene.ComputedStyle` | 读计算样式快照，用 `style.getPropertyValue("bg")` 取值；可选伪状态参数读 hover/active 覆盖值 |

```jsx
import scene "github.com/robertpanvip/gox-core/runtime/scene"

func onMount(el *scene.Element) {
    el.focus()
    el.measure(func(w, h float32) { println(w, h) })
}

func view() *scene.Instance {
    return <input ref={onMount} placeholder="自动聚焦" />
}
```

**挂载即聚焦（focus 的时序）**：`ref` 回调在建树期（`build()`）触发，早于宿主能力注入。若 `el.focus()` 在此时直接调用注入函数会拿到 `nil` 而被静默丢弃，导致游戏画布 / 搜索框 / 聊天输入框 / 命令面板都要先鼠标点一下才能收键盘。修复做法与 `requestAnimationFrame` 同源：能力未就绪时把焦点请求挂到共享 sink 的 `pendingFocus` 队列（**按节点去重**），由 `App` 在**首帧 Present/Draw 之后**（DOM 镜像与布局就绪）统一 `FlushPendingFocus` 补执行——放在能力注入末尾无效，那时 Web 后端镜像 `w.nodes[id]` 还是空的会 no-op。因此：

- 在 `ref` 里直接 `el.focus()` 即可可靠实现自动聚焦，无需 `setTimeout` / 下一帧重试；
- `Focus()` 返回值语义不变：入队不算落焦，仍返回 `false`（建树/ref 期），后端此刻接受才返回 `true`；
- 队列在实例 `Dispose` 时清空；能力始终未注入（headless / 未实现 `Focuser`）时保留队列待重试，并按 sink 去重输出一次警告，不再静默失败。

后端能力是**可选契约**：实现 `app.Focuser` 即获得 focus，实现 `app.Measurer` 即获得布局读取；两者都不实现（含 headless）时行为零改动——Focus 为 no-op、Measure 回填零值。`App.Measure(id, cb)` 是等价的 App 级 API，供只知道 NodeID 的高级调用方登记异步读取。

内置两个后端均已接 `app.Focuser`，且**不引入第二套焦点状态**，各自复用既有路径：

- **Rust 后端**：`Focus(id)` 把聚焦意图作为 `focus` 事件投进 `events → Dispatcher` 通道，与「点击输入框」走完全相同的闭环——应用在 `SetDispatcher` 里对 `"focus"` 事件调 `widgets.Focus(findNode(app, ev.NodeID))` 即可，node_id 就是 ref 句柄持有的那个 `NodeID.String()`。Focuser 本身不 import 组件库，分派权始终在应用层。
- **Skia 后端**：离屏光栅后端没有平台控件，`Focus(id)` 记录焦点目标，经 `FocusedID()` 查询或 `SetFocusHandler(fn)` 回调交给真实窗口集成层，由它把键盘焦点落到原生输入框。

> 所以 `el.focus()` 不是把焦点写进某个全局变量，而是把「让这个节点获得焦点」的意图交给后端；具体如何落到平台控件由后端决定，host 核心与组件库都不感知。

> 节点身份（`NodeID`）只在 host 与后端协议层流转，不通过 `ref` 暴露给业务代码；`Element` 是唯一对外的命令式句柄。

#### `el.getComputedStyle()`：计算样式快照

仿 Web `getComputedStyle`：`el.getComputedStyle()` 返回 `*scene.ComputedStyle`——一份 DOM 风格的只读样式快照，属性名即受限 CSS sheet 的白名单属性（`bg` / `color` / `padding` / `font-size` …），值是字符串。它不暴露 `NodeID` 或 `Props`，只用小写方法读数（编译器还原为大写）：

| GX 写法 | Go 方法 | 语义 |
|---|---|---|
| `style.getPropertyValue(name)` | `GetPropertyValue(string) string` | 取值；属性不存在返回空串，名字大小写不敏感 |
| `style.has(name)` | `Has(string) bool` | 该属性是否在快照中有值 |
| `style.length()` | `Length() int` | 快照属性个数 |
| `style.propertyNames()` | `PropertyNames() []string` | 所有属性名（小写、字典序） |

```jsx
func onMount(el *scene.Element) {
    let cs = el.getComputedStyle()
    let bg = cs.getPropertyValue("bg")          // "#3b82f6"
    let hoverBg = el.getComputedStyle("hover").getPropertyValue("bg") // 读 &:hover 覆盖值
}
```

- **快照语义**：每次调用生成一份独立快照，不随后续属性更新自动变化；要最新值再调一次。
- **伪状态参数**：`getComputedStyle("hover")` / `":hover"` / `"&:hover"` 等价，在基础属性之上叠加对应 `&:hover` / `&:active` 子表的同名覆盖（与 `Style.Flatten` 同语义），非冲突属性保留。缺省为空读基础样式。
- **两级数据源**：实现了可选契约 `app.ComputedStyler` 的后端可提供**真正计算后**的值（含默认值、继承、命中伪状态、动画插值——绘制时实际采用的值），`getComputedStyle` 优先读它；后端返回 `nil` 表示放弃该节点/状态，回退到节点 `Props` 里已展平的声明样式。当前内置 Skia / Rust 后端**未实现**该契约，走 Props 回退——拿到的是声明样式而非含默认值的最终值，headless / 纯 scene 零改动。

```go
// 后端可选实现：返回 nil 表示放弃，framework 回退到 Props
type ComputedStyler interface {
    ComputedStyle(id scene.NodeID, state string) map[string]string
}
```

#### `el.getContext()`：命令式 canvas 绘制

对 `Kind="canvas"` 的节点（`<canvas .../>`），`el.getContext()` 返回一个**有状态的 2D 绘制上下文**，可以像 Web canvas 那样命令式绘制，不必手写 `canvas.Encode`。同一节点多次调用返回同一上下文，绘制状态连续。非 canvas 节点 / 已销毁句柄返回 nil。

| GX 写法 | Go 方法 | 语义 |
|---|---|---|
| `ctx.setFillStyle(c)` / `setStrokeStyle` / `setLineWidth` | `SetFillStyle` / `SetStrokeStyle` / `SetLineWidth` | 设置后续绘制的样式状态 |
| `ctx.setGlobalAlpha(a)` | `SetGlobalAlpha` | 全局透明度 0..1 |
| `ctx.setGlobalCompositeOperation(mode)` | `SetGlobalCompositeOperation` | 像素混合模式（source-over / multiply / screen …，v2 路径） |
| `ctx.fillRect(x,y,w,h)` / `strokeRect(...)` | `FillRect` / `StrokeRect` | 填充 / 描边矩形 |
| `ctx.clearRect(x,y,w,h)` | `ClearRect` | v2 语义：局部擦除；v1 兼容路径：整幅清空 |
| `ctx.beginPath()` / `moveTo` / `lineTo` / `closePath` / `rect` / `arc` / `ellipse` / `quadraticCurveTo` / `bezierCurveTo` | 同名首字母大写 | 累积路径（`arc`/`ellipse` 用贝塞尔近似） |
| `ctx.stroke()` / `fill()` | `Stroke` / `Fill` | 用当前样式把路径提交为一条 `path` 指令 |
| `ctx.save()` / `restore()` | `Save` / `Restore` | 压栈 / 弹栈整个绘制状态（变换/样式/alpha/合成） |
| `ctx.transform(a,b,c,d,e,f)` / `setTransform(...)` / `resetTransform()` | 同名首字母大写 | 仿射变换矩阵（与 Web 同序） |
| `ctx.translate(x,y)` / `rotate(angle)` / `scale(x,y)` | 同名首字母大写 | 平移 / 旋转（弧度）/ 缩放当前变换 |

ctx 内部维护完整绘制状态机（变换矩阵栈、globalAlpha、合成模式、样式、当前 path）与两份输出：

- **v1** `Props["canvas-ops"]`：`[]canvas.Op`，把变换烘焙进坐标（现有三个后端零改动、行为不回退）；
- **v2** `Props["canvas-cmds"]`：带完整状态快照的**位图命令流**（`runtime/canvas.BitmapCmd`），支持局部擦除 / 混合 / 变换 / drawImage —— 供后端增量纹理路径消费，是与 Web Canvas 语义对齐的地基。

每次绘制后重新编码写回、记 `ChangeSetAttr` 增量、请求重绘。这是立即模式：画了就在，直到被 `clearRect` 擦除。

> **实现进度（v2 位图路径）**：Rust 后端（含 Android）已消费 v2 命令流，支持变换 / 混合 / 局部擦除 / 贝塞尔 / 椭圆的完整 Web 语义；Skia 与 Web 后端当前仍只读 v1，因此这两个后端的 `transform` 等状态尚未生效（v1 Op 未烘焙变换矩阵），属于已知限制，待后续统一补齐。Android 真机上的 canvas 动画走 Rust v2 路径，不受此限制。

```jsx
func onMount(el *scene.Element) {
    ctx := el.getContext()
    ctx.setFillStyle("#e11d48")
    ctx.fillRect(10, 10, 80, 40)
    ctx.beginPath()
    ctx.moveTo(0, 0)
    ctx.lineTo(100, 50)
    ctx.stroke()
}

func view() *scene.Instance {
    return <canvas ref={onMount} width="200" height="100" />
}
```

> 注意：`width` / `height` 决定画板布局盒尺寸，指令坐标相对盒子左上角；不写宽高画布是 0×0，画不出东西（见 `runtime/canvas` 协议说明）。

#### `el.requestAnimationFrame(fn)`：下一帧

`el.requestAnimationFrame(fn)`（App 级等价：`app.RequestAnimationFrame(fn)`）登记一个**下一帧回调**，返回 `scene.RAFHandle` 取消句柄：它在下一帧绘制之前执行，回调里画 canvas / 写 signal 的结果当帧可见；回调里再次登记即形成动画循环。

- **取消**：`el.cancelAnimationFrame(handle)`（App 级 `app.CancelAnimationFrame(handle)`）取消一个尚未开始执行的回调。语义对齐浏览器：同批里取消还没轮到的回调有效；已开始执行的回调取消为 no-op；重复取消 / 未知句柄 / 句柄 0 静默忽略。实例 `Dispose`（重渲染 / 关闭 / 分支切换）会丢弃其全部待执行回调，不会在销毁后触发。
- 句柄是全局单调正整数（0 无效），跨重渲染的陈旧句柄不会误伤新树里的回调。
- 队列挂在共享 sink 上，因此在 `build` 期的 `ref` 回调里登记也能入队，不依赖能力注入时序。
- drain 期间的写回会抑制重绘请求（本帧会画出写回结果），帧末若队列非空则异步预约下一帧——避免同步派发器下动画循环重入自锁。
- `rafPending` 去抖，高频登记不会堆积帧；单个回调 panic 不影响整帧（与浏览器 rAF 语义一致）。

```jsx
func onMount(el *scene.Element) {
    var tick func()
    var handle scene.RAFHandle
    x := 0
    tick = func() {
        x++
        ctx := el.getContext()
        ctx.fillRect(float32(x), 0, 2, 2)
        if x < 120 {
            handle = el.requestAnimationFrame(tick)
        } else {
            el.cancelAnimationFrame(handle) // 循环自然收尾时清掉最后一个句柄
        }
    }
    handle = el.requestAnimationFrame(tick)
}
```

### 3.2 `<For>` 列表

`<For each={xs} key={(item) => ...}>{(item) => ...}</For>` 是 keyed 列表控制器（对齐 SolidJS `<For>`）。`each` 在读 sig 的响应式上下文求值，列表变化时做 keyed diff：同 key 节点复用（移动不重建），删除项销毁其 Owner（级联停止内部 effect / cleanup），重排只调顺序。

| 写法 | 语义 |
|---|---|
| `key={(item) => item.id}` | 用稳定键 diff：同 key 值变化只写 item sig，精确重跑依赖它的叶子，不重建子树、ID 稳定 |
| **省略 `key`** | `key = nil` → **用元素下标作 key**（仅适合纯追加 / 尾部删除；中间插入/删除会导致后续项按新下标重建）。这是最自然的写法，运行时以 `indexKey` 模式处理，不会出现"塌成一项"或死循环 |
| render 参数 `item` | 是元素值的 getter（`func() T`）：子树动态 getter 必须经它读值以登记依赖。`item` 逃逸到组件 props 等无法信号化的场景时，编译器回退值快照模式（同 key 值变化重建该项） |

> 注意（第十轮 P1-1）：早期实现在 `key=nil` 时把 nil 包成"恒返回 nil 的闭包"，导致 `indexKey` 判定失效、所有元素 key 坍缩、列表塌成最后一项；叠加 `BindReactive` 会每帧重建而死循环。现已修复——省略 `key` 是可用的常规写法。

> 已知限制（第十三轮 P3-E）：`each` 用**具名切片类型**（`type Rows []Row`，底层被提升为 `list.List[Row]`）时，元素类型推断会退成 `any`、each getter 的 `[]T` 返回类型与具名类型不兼容。绕过方式：用匿名切片 `[]Row`，或给 render 形参加显式类型注解。这是 each getter 返回类型生成的问题，非 keyed diff 语义问题，后续随类型系统一起处理。`each` 是 `map` / `string` 等非列表时会报 `for-not-list` 诊断（函数返回形态同样覆盖）。

## 4. 外部 Go 符号

按 Go 真实拼写书写即可：全大写标识符原样保留，小写形式由 selector 右侧的机械 `upperFirst` 还原。

| GX | Go | 说明 |
|---|---|---|
| `http.NewRequest(...)` | `http.NewRequest(...)` | 真实拼写，原样保留 |
| `r.URL` / `http.StatusOK` | `r.URL` / `http.StatusOK` | 全大写缩写，原样保留 |
| `http.newRequest(...)` | `http.NewRequest(...)` | 小写形式，机械还原（兼容旧写法） |
| `uRL` | `URL` | 小写形式，机械还原 |
| `fmt.sprintf(...)` | `fmt.Sprintf(...)` | 小写形式 |
| `req.statusCode` | `req.StatusCode` | 小写形式 |

作用域防误伤：转译器在 pub 转换后收集本文件所有小写声明符号（参数、局部变量、私有字段/方法）。selector 右侧若命中自己的 pub 符号用其导出名；命中私有符号保持小写；否则（外部字段/方法）`upperFirst`。裸标识符（内置函数等）一律不碰。

### 4.1 import 来源与大小写还原

`import` 的来源决定 selector 右侧与复合字面量字段如何还原大小写：

| 来源 | 判定 | selector / 字段还原 |
|---|---|---|
| **外部 Go 包** | 路径不是本地 `.gx` 包（或 `-prefer go`） | 小写形式机械 `upperFirst`，兼容旧写法 |
| **本地 GX 模块** | 路径命中项目内某组 `.gx`（模块路径 + 目录推导） | **严格查被导入方 `pub` 导出表**，不猜测 |

GX 来源规则：

- 顶层符号：`util.add(...)` → 查被导入方导出表 `add → Add` → `util.Add(...)`。
- 已用导出名：`util.Add(...)` 命中「已用导出名」，原样保留（支持渐进迁移）。
- **写错大小写**：`util.ADD(...)` 不在表中，但对导出表做大小写不敏感匹配能**唯一**定位到 `Add` → GX 检查器报 `import-case: 符号 "ADD" 大小写错误：包 … 导出的是 "Add"`（带源码坐标）。产物仍原样保留，不改赌。若存在多个大小写候选则不猜测、不诊断。
- struct 字段：被导入方 `pub type box struct { pub value int }` 提供限定名导出 `box.value → Value`；导入方 `util.box{value: 9}` → `util.Box{Value: 9}`。字段写错大小写 `util.box{VALUE: 9}` 同样按限定名大小写不敏感唯一匹配，报 `import-field-case: 字段 "VALUE" 大小写错误：类型 box 导出的是 "Value"`。
- 私有符号 / 真拼写错误：被导入方未 `pub` 或书写与任何导出名都不近似，不进大小写诊断，保持原样由 Go 可见性规则兜底。
- **检查器可见**：大小写诊断进入 GX 语义层 `Analysis`，`gox check -root`、`gox build`（项目模式）与 LSP 都能直接报出，无需等 `go build`。
- 歧义裁决：本地 `.gx` 与 Go 包同名时默认本地 GX 优先，`-prefer go` 切到 Go 来源（逃生开关）。

## 5. 集合链式调用

切片类型 `[]T` **按需提升**为 `list.List[T]`，获得 JS Array 风格的链式方法（Go 1.27 泛型方法，Map/Reduce/FlatMap 可换型）：

```gx
nums := []int{1, 2, 3}
labels := nums.map(fn).filter(keep).reduce(0, add)
big, ok := nums.find(x => x > 5)   // 双返回：(值, 是否找到)
all := nums.every(x => x > 0)      // bool
joined := nums.join("-")           // "1-2-3"
```

### 支持的方法（JS Array 语义，全部返回新值、不改原数组）

| 方法 | 签名 | 语义 |
|---|---|---|
| `map(f)` | `func(E) R → List[R]` | 逐元素变换，可换型 |
| `filter(f)` | `func(E) bool → List[E]` | 保留满足条件的元素 |
| `reduce(init, f)` | `(R, func(R,E) R) → R` | 从左到右折叠，可换型 |
| `reduceRight(init, f)` | `(R, func(R,E) R) → R` | 从右到左折叠（JS `reduceRight`） |
| `forEach(f)` | `func(E) → void` | 逐元素调用（运行时 `Each`） |
| `find(f)` / `findLast(f)` | `func(E) bool → (E, bool)` | 首个/末个满足条件的元素；找不到返回 `(零值, false)` |
| `findIndex(f)` / `findLastIndex(f)` | `func(E) bool → int` | 首个/末个满足条件的下标；找不到返回 `-1` |
| `some(f)` / `every(f)` | `func(E) bool → bool` | 任一/全部满足；空数组分别返回 `false` / `true` |
| `includes(v)` / `indexOf(v)` / `lastIndexOf(v)` | `E → bool` / `int` / `int` | 元素存在性/首次/末次下标；找不到返回 `-1`。相等判定支持 struct/slice 等不可比较类型，且 NaN 视为相等 |
| `slice(start, end?)` | `(int, ...int) → List[E]` | `[start, end)` 新数组；`end` 省略到末尾；负数索引从尾部算、越界 clamp |
| `at(i)` | `int → (E, bool)` | 下标 `i` 的元素；负数从尾部算；越界返回 `(零值, false)` |
| `concat(other...)` | `...List[E] → List[E]` | 拼接若干数组，返回新数组 |
| `join(sep?)` | `...string → string` | 元素用 `fmt.Sprint` 转字符串后拼接，分隔符默认逗号 |
| `flatMap(f)` | `func(E) List[R] → List[R]` | 映射后展开一层；`flat` 可写作 `xs.flatMap(x => x)` |
| `toSorted(less)` | `func(E,E) bool → List[E]` | 稳定排序返回新数组（`less(a,b)` 为 true 表示 a 在前），对应 JS ES2023 `toSorted` |
| `toReversed()` | `→ List[E]` | 反转返回新数组，对应 JS ES2023 `toReversed` |
| `with(i, v)` | `(int, E) → List[E]` | 替换下标 `i` 元素返回新数组（负数从尾部算；越界原样返回副本），对应 JS ES2023 `with` |
| `len()` | `→ int` | 元素个数 |

> **不可变语义**：上述方法一律返回新值、不修改原数组，与 GX 的不可变链式、`sig` 响应式「整体替换」哲学一致。排序/反转/替换只提供 JS 的**不可变版本**（`toSorted` / `toReversed` / `with`），不提供原地的 `sort` / `reverse` / `splice`——原地改数组会绕过 `sig` 的依赖追踪导致 UI 不刷新。
>
> **双返回值**：`find` / `findLast` / `at` 采用 Go 惯用的 `(E, bool)` 而非 JS 的 `undefined` 单返回，以便区分「找不到」和「找到的恰好是零值元素」。回调仍可用箭头函数 `x => x > 0`。

- `List[T]` 与 `[]T` 底层相同，双向可直接赋值/传参。
- **仅匹配空方括号 `[]` 紧跟类型**（切片类型独有形态），故不误伤：数组 `[3]T`、索引 `a[i]`、切片表达式 `a[1:2]`、`map[K]V`、`Foo[T]`。
- **按需提升**：同一文件出现上表任一方法的链式调用（如 `.map` / `.find` / `.some` / `.join`）时才提升为 `list.List[T]`；无链式调用的文件 `[]T` 原样保留（避免污染函数签名/类型断言、凭空引入 runtime/list 依赖）。文件级注释 `gx:nocollections` 可强制跳过集合变换。
- 只有实际发生提升时才注入 `<module>/runtime/list` import；`-module` 指定 module 路径。

## 6. 模板字符串

反引号内含 `${...}` 时为模板字符串，编译为字符串拼接：` `hi ${name}` ` → `"hi " + fmt.Sprint(name)`。静态段用 `strconv.Quote` 转义；插值内是完整表达式，递归词法分析后流经全部 transform；`fmt` import 由 ImportManager 统一托管（已导入则复用别名）。无插值的反引号串仍是 Go raw string。

## 7. 参数默认值

`func f(x int = 5)` 采用 TS 语义：调用点在缺失的**尾部参数**处补全默认值，`f()` → `f(5)`，而 `f(0)` 保留显式的零值。声明处默认值被剥离，Analyze 前完成（避免默认值被算进参数类型），调用点在 Analyze 后补全。仅顶层函数调用匹配，方法/selector 调用不补。

## 8. Lambda 表达式

`x => x+1` → `func(x int) int { return x+1 }`。类型来源优先级：参数显式标注 → 上下文函数类型 → 集合回调元素类型 → 表达式反推（数值→int、比较→bool、一元 `!`→bool、len→int、字符串→string）→ 绑定推断（body 是**本文件函数调用**取函数返回类型、是**已知类型参数的字段访问** `p.Field` 取字段声明类型、是**方法调用** `p.Get()` 按 receiver 方法签名取返回类型）；推断不出降级 `any`。支持**多行表达式 body**（如跨行续行的运算/调用链），多语句仍用原生 func 字面量。

跨包函数调用（如 `strconv.Itoa(x)`）签名不在本文件 token 流中、无法确认接收者类型的方法调用仍保守降级 `any`——不猜类型，避免猜错生成非法 Go（与对象字面量"右侧推断不出一律放过"原则一致）。这类场景若需要精确返回类型，直接用原生 func 字面量 `func(x int) string { return strconv.Itoa(x) }`，或把 lambda 放进有显式签名的上下文（函数实参 / `var f func(int) string = ...`）。

### 8.1 函数返回类型推断

Go 不允许省略函数返回类型，但 GX 允许——编译器在转译时从 `return` 语句推断并补上：

```gx
func add(x int, y int) { return x + y }   // → func add(x int, y int) int { return x + y }
func greet(name string) { return "hi " + name } // → func greet(name string) string { ... }
func pair() { return 1, "a" }             // → func pair() (int, string) { ... }
```

推断能力与 Lambda 的表达式推断共用一套（字面量 / 算术 / 比较 / `len` / 字符串 / 本文件函数调用 / 已知类型字段链 / 方法调用）。多个 `return` 类型必须一致，多返回值按顶层逗号切分后逐项推断。无 `return` 或全部裸 `return` 视为 `void`，不补全。

**返回 lambda / func 字面量时推断的是函数类型**，不是 body 的结果类型——因为 `return` 出去的是一个函数值：

```gx
func makeGetter() { sig n = 5; return () => n }  // → func makeGetter() func() int { ... }
func makeInc() { return (x int) => x + 1 }       // → func makeInc() func(x int) int { ... }
func wrap() { return func(x int) int { return x+1 } } // → func wrap() func(x int) int { ... }
```

注意与「直接返回 sig 值」区分：`return n` 推断为值类型 `int`（`n` 读时自动补 `()` 为 `n()`），`return () => n` 推断为函数类型 `func() int`。

**必须显式写返回类型的情况**（否则给带坐标的编译诊断，而非静默降级 `any`）：

- **递归 / 互递归**（函数直接或间接调用自身）：与 TS 一致，无法静态推断，须写 `func fib(n int) int {...}`。
- **类型不一致**：多个 `return` 推断出不同类型（如一支 `int` 一支 `string`）。
- **裸 `return` 与带值 `return` 混用**。
- **推断不出**：如 `return nil`、`return f()`（f 返回类型未知）等——须显式标注。

**跨函数链式推断按调用图的拓扑序进行，与源码定义顺序无关**：被调函数即便省略返回类型、定义在调用者之后，调用者仍能拿到推断出的签名。支持前向引用、多层链（如 `c→b→a` 逆源码序）、菱形依赖、多返回值链，以及调用结果参与运算 / 字符串拼接：

```gx
func outer() { return inner() }        // 被调函数在后面定义也没关系
func inner() { return 1, "x" }         // → outer() (int, string)
```

补全后签名同步进符号表，`?` 错误传播等下游特性可立即看到补全的签名。若被调函数自身推断失败（如 `return nil`、递归且未显式标注），调用者也会收到 `infer-return-failed` 诊断，**不会静默降级 `any`** 把错误推迟到 Go 编译期。

**性能与终止性**：编译器先对省略返回类型的函数构建调用图，用三色标记 DFS 检测环（递归/互递归）并同时产出拓扑序，再**按拓扑序单轮推断**——每个函数推断时被依赖者的签名已回填，复杂度 O(N+E)，不会因长链反复重试退化成 O(N²)，也不会陷入死循环。含数字的标识符（如 `f1`、`foo2`）同样纳入调用图。

## 9. 对象字面量

`{ name: "x", age: 1 }` → Go 匿名结构体字面量。无期望类型时从值反推字段类型（`"x"`→string、`1`→int、`3.5`→float64、`true`→bool、嵌套 `{...}`→嵌套 struct、否则 any），生成 `struct{ name string; age int }{...}`。有期望类型时（函数实参 / 变量声明 / 赋值 / return——即明确标注参数或返回类型的上下文）省略结构体类型名，用期望类型补全为 `Point{...}` 并校验字段：未知字段 / 缺失字段 / 类型不兼容均报带 GX 坐标的编译错误。无类型常量按 Go 可赋值规则放宽。支持嵌套（由内向外逐层补全）。期望类型为 `any` / `interface{}` 时视为无有效期望类型（不携带字段结构，`any{...}` 非法），按匿名结构体处理。

## 10. 对象解构

`{ name, age } := p` / `var { name, age } = p` → 逐字段生成 `name := p.name; age := p.age` / `var name = p.name; var age = p.age`。复用 `var`/`:=` 语法，不引入新关键字。

- 解构模式是**纯标识符列表**（逗号分隔、无冒号）；与对象字面量（`key: value`）在词法上严格区分，互不干扰。
- **类型检查**：右值类型可从本文件推断时（具名 struct 或匿名 struct 字面量），每个解构字段必须属于 `fields(T)`，否则报带 GX 坐标的编译错误。
- **构造后立刻解构**：构造字段集 S₁ 由对象字面量层校验 ⊆ `fields(T)`，解构字段集 S₂ 由本层校验 ⊆ `fields(T)`，故 `S₁ ∪ S₂ ⊆ fields(T)`。
- 右值类型未知（如外部包函数返回）→ 宽松生成 `x.field`，字段存在性交由 Go 编译器检查。
- 解构变量遵循 Go 的作用域与 `:=` 重声明规则（同作用域重复声明由 Go 判错）。

## 10.1 联合类型与 `is` 守卫（擦除语义边界）

联合类型 `int | string` 与类型守卫 `x is T` 是**语法便利层**，复用 Go 的 `any`
与类型断言，**不是一套独立的静态联合类型系统**。这一点需要明确边界，避免误当成
TypeScript 式的联合类型。

```gx
type Value = int | string          // → type Value = any（擦除为 any）
func show(v int | string) string { // → func show(v any) string
    if v is string { return v }    // → 类型断言，块内 v 收窄为 string
    return str(v)
}
```

- **守卫形态**：支持前置 `&&` 串联（`if x != nil && x is T`）、`!` 取反（`if !(x is T)`），
  以及 selector 链守卫（`if b.val is int`）。守卫目标必须是单个类型——联合目标
  （`x is int|string`）暂不支持、会给编译诊断；不在联合成员内的守卫报 `union-member`。
  收窄在守卫块内生效，块外恢复原联合类型。

- **擦除规则**：所有出现联合类型的位置（变量声明、函数参数/返回值、类型别名、
  struct 字段）都擦除为 `any`；`x is T` 改写为 Go 类型断言 / type switch。类型别名
  `type V = int|string` 生成 `type V = any`。`is` 守卫链由编译器的语义层（Analysis）
  做合法性检查：不在联合成员内的守卫报 `union-member`、冗余守卫报 `redundant-guard`、
  覆盖不全报 `non-exhaustive`、类型不匹配报 `type-mismatch`。
- **定位**：当前路线刻意保留 `any` 擦除、不自建 Union Runtime，实现成本低、复用 Go
  运行时。它是**语法便利层**，尚未演进为真正的静态类型系统。
- **静态检查边界（需知晓）**：联合成员、收窄、穷尽性等 GX 特有规则由 AST 侧检查器
  在降级后的 Go 上做，诊断经 sourcemap 回投 GX 坐标——包括 `union-assign`（联合赋值
  类型不兼容，覆盖复合字面量）、`union-call-arg` / `union-return` / `union-operand`、
  `non-exhaustive`（守卫覆盖不全）等。但以下约束仍被削弱：① 不同联合别名之间
  （`type A=int|string` 与 `type B=int|bool` 擦除后都是 `any`）的兼容性弱于原生静态联合；
  ② 不经过 `is` 守卫时编译器不知道当前具体类型；③ 守卫的控制流分析只覆盖本文件
  可直接判定的形态。需要更强静态约束的场景请用 Go 原生类型与 `interface`。

## 11. Signal 响应式

`sig` 声明源信号，`Signal.computed` 派生只读信号，`Signal.effect` 注册副作用；依赖变化时 effect 自动重跑。底层为函数式 sig（`Signal[T] = func(...T) T`，无参读、带参写）+ 依赖追踪运行时 `runtime/signal`。

```gx
sig count = 0
let doubled = Signal.computed(() => count * 2)   // → Signal[int] 派生信号
Signal.effect(() => println(count))               // → func(){ println(count()) }，count 变化时重跑
count = 5                                          // → count(5)，触发依赖失效
println(doubled)                                   // → println(doubled())，惰性重算得 10
```

- **声明**：`sig n = v` → `var n = Signal.New(v)`；`let n = v` → `n := v`（let 即短声明，无新语义）。
- **读写改写**：sig 变量的读（裸标识符）自动补 `()`；写改写 `n = v` → `n(v)`、`n += v` → `n(n() + v)`、`n++` → `n(n() + 1)`。

#### 线程模型：单线程响应式 + `Signal.safe`

GoX 的核心线程规则：**响应式系统是单线程的，业务任务可以是多线程的。** Go 负责并发执行网络请求、IO、计算；UI Runtime 负责单线程响应式更新（Signal 读写、Computed 重算、Effect 执行、场景树变更、帧提交）。因此 Signal 读热路径只有一次切片判空 + 一次 map 写入——没有 goroutine id、没有 `runtime.Stack()` 抓栈、没有全局锁、没有原子装箱。

`runtime/signal` 的 benchmark（`go test ./runtime/signal -run '^$' -bench . -benchmem`）前后对比：

| 基准 | 重构前（多 goroutine 锁模型） | 重构后（单线程） | 变化 |
|---|---|---|---|
| Signal 读（无观察者） | 2.0 ns/op | 1.6 ns/op | 接近裸变量读（1.2 ns） |
| Computed 读（缓存干净） | 13.8 ns/op | 2.8 ns/op | **约 5× 快**（去掉 goid 抓栈 + 锁快路径判定） |
| Signal 写（无订阅者） | 72 ns / 47 B / 5 alloc | 44 ns / 24 B / 2 alloc | 分配减半（去掉 boxedValue 原子装箱；余下是函数式 sig 的可变参数 slice） |

依赖追踪热路径（Effect 内读，含依赖登记）约 12 ns/op、0 分配。写信号成本随订阅者数量线性增长（这是依赖图传播本身，1 / 10 / 100 / 1000 订阅者约 0.2 / 1.2 / 11.7 / 115 µs）。

- **后台 goroutine**：不得直接读写响应式 Signal，必须把更新闭包投递给 UI Runtime。推荐入口是每个 App 独有的 `app.Dispatch(func(){ ... })`（GX: `app.dispatch(() => {...})`）——它绑定到该 App 的 `signal.Runtime`，多 App 互不覆盖、互不影响。`app.SetUIExecutor` 注入投递器；`app.Close` 只关闭本 App 的 Runtime，关闭后投递返回 `ErrUIRuntimeClosed` 且闭包不执行。
- **`Signal.safe` 兼容层**：编译器把 `Signal.safe` 映射为 `signal.Safe`（通用首字母大写规则）。它是「全局默认 Runtime」的语法糖，供单 App 场景兼容；多 App 请一律用 `app.Dispatch`。`Safe` / `Dispatch` 都是**异步投递**——调用后立即返回，不等待执行。
- **禁止静默降级（评审 P0）**：未注入 UI Runtime 时，`Safe` / `Dispatch` 返回 `ErrUIRuntimeNotInitialized`，闭包**不会**在调用方（可能是后台）goroutine 同步执行。需要同步语义的 headless / 测试必须显式 `signal.NewSyncRuntime()` 或 `signal.SetUIPost(signal.SyncPoster)`。第一版不提供同步等待的 `SafeSync`。
- **UI Runtime 内**（事件回调、effect、`Signal.effect` 等）：直接读写，或用 `Signal.batch(() => {...})` 合并一批写入——`Batch` 只负责合并、不做线程切换，一批写完统一调度 effect 并只提交一帧。去重按批次 epoch 打标，每个 Effect 同批最多入队一次（O(1) 去重）；`Batch` 内 panic 时已写入的值保留、已收集的 Effect 仍冲刷，随后 panic 原样向上传播。
- **职责分离**：`Dispatch`/`Safe` 只管线程切换（后台 → UI Runtime），`Batch` 只管合并更新。Owner 的创建 / Dispose / Cleanup / Mount 全部属于响应式生命周期，必须在 UI Runtime 线程执行；后台请用 `app.Dispatch` 包装 `Dispose`。`withObserver` 先注册 defer 再执行用户 Cleanup，保证 Cleanup panic 时观察者栈与 Owner 栈必定复位；Computed 内 panic 原样传播（不吞用户异常），内部状态复位后下次读取可正常重算。

```gx
// 网络回包后更新 UI：推荐用 UIFetch（基于 UIPromise），无需手写 go + Dispatch。
// UIFetch 内部在后台 goroutine 发请求，结果经 Executor 投回 UI 上下文，
// 下面的 loop.then 回调保证在 UI Runtime 执行，可直接读写 Signal。
loop.then(
    fetch.uiFetch(rt, fetch.request{url: "https://api.example.com/items"}),
    func(r *fetch.response) ([]item, error) {
        if !r.ok() { return nil, fmt.errorf("HTTP %d", r.status()) }
        var items []item
        return items, r.json(&items)
    },
)
// 需要自己起后台任务时（非网络），仍用 go func + Signal.safe 投递，不等待：
go func() {
    let data = compute()
    Signal.safe(() => { items = data })
}()

// UI Runtime 内：批量更新，合并为一帧
Signal.batch(() => {
    count = count + 1
    name = "Pan"
})
```

> `fetch.uiFetch` / `loop.then` 是 `runtime/fetch` 与 `runtime/loop` 的 Go 符号经外
> 部符号还原后的 GX 写法（首字母大写还原：`UIFetch`→`uiFetch` 亦兼容）。详见
> `runtime/fetch/README.md`。三端（桌面 GLFW、Web/WASM、Rust 渲染后端）业务逻辑
> 共用这一份 `runtime/fetch`，差异仅在宿主的 Executor 构造。
- **作用域排除**：selector `obj.n`、复合字段键 `{n: ...}`、struct 字段、函数参数、已显式调用 `n()` 均不改写（注：struct 里显式声明的 `sig name T` 字段是另一项特性，见 §11.1）。
- **computed**：惰性求值 + 缓存，仅依赖变化时失效；链式派生正确传播。
- **effect**：立即执行一次，依赖变化时重跑；每次重跑动态重建依赖集合（条件分支依赖可增删）。
- **底层 API 禁止手写**：`Signal.New` / `Signal.Computed` / `Signal.Effect` / `Signal.NewWithEquals` 等首字母大写的运行时构造器是编译器内部实现细节，用户源码里直接调用（任何前缀大小写）会被 no-raw-signal-api 拦下。GX 只暴露语法糖：`sig n = v` 声明源信号、`signal.computed(() => expr)` 派生、`signal.effect(() => {...})` 副作用；迟早需要的自定义相等策略等仍由运行时保留，但不从语言层暴露。这样用户无需感知 sig 与普通变量的区别，也杜绝了手写值与编译器 binding 不一致引发的快照冻结 / 别名冲突 / 二次包装等一系列问题。语法糖成员名（含作为函数值传递的 `signal.effect`）由编译器在末尾还原成对应大写符号，是唯一合法入口；**前缀大小写无关**——大写 `Signal.` 与小写 `signal.` 均为合法语法糖前缀（编译器统一还原/注入 import，见下条）。
- **`Signal` 是保留标识符**：作为占位包名的语义优先，勿用作变量名/类型名/字段名。`Signal.New` 形式的底层 API 调用会被拦截；若确需同名局部变量（如 `Signal := Holder{...}`），对其字段的访问（`Signal.New`）会按绑定表放行——判据是「`Signal` 是否解析为包名绑定」，不是纯词法匹配。
- **并发安全**：响应式核心（观察者栈、依赖图、Owner 栈、批处理）严格单线程，无锁、无 goroutine id。跨线程只经 `app.Dispatch` / `signal.Safe` 投递；`sync.Once`（句柄 Dispose）、任务队列、App Close 等并发控制点仍使用必要的同步原语。「响应式单线程」不等于「整个程序无需锁」。
- **读取性能**：依赖追踪只在 effect/computed 重算期间需要，而这类场景是少数；读热路径走**无锁快路径**——只做一次 `len(observers)` 切片判空：为空（无 observer 重算）就直接返回值，非空才登记依赖。没有 goroutine id 解析、没有锁、没有原子操作，实测读 ~1.6 ns（接近普通变量的 1.2 ns）；computed 缓存命中读 ~2.8 ns。响应式核心不跨线程，因此值不需要原子指针防撕裂——跨线程更新统一走 `app.Dispatch` / `Signal.safe` 投递到 UI Runtime 后再读写。
- **import**：`Signal`/`signal` 语法糖占位前缀由编译器统一解析为 `import Signal "<module>/runtime/signal"`（未导入时注入）；源码已用别名导入则复用别名 rename。小写 `signal` 前缀有一个防误伤口径：若它同时是本文件其它包的 import 包名（非 runtime/signal），则按普通外部包处理，不当占位符 rename。

**已知边界与绕法**（能跑但需按规则写，编译器不改写也不会自动报警的三处）：

- **sig 作实参传的是当前值**：裸标识符读一律补 `()`，所以 `show(n)` → `show(n())`，传进去的是当前值而非 getter，`show` 内部拿不到响应式。这是函数式 sig 的既定语义（读即解包），不是 bug。想传 getter 保鲜，用 `func() T { return n }` 包一层、或改用 §11.1 的 struct `sig` 字段 / 组件 `Props`（getter-map）传递。
- **props getter 只读**：`Get[T](props, "k")` 返回 `func() T`，只能读；`rows(append(rows(), x))` 带参写会编译错（`want ()`）。这是单向数据流的设计选择——组件内要改父状态，由父级额外传一个 `func(...)` 回调，而不是写 prop getter 本身。
- **sig 持复合值的「深写」不刷新、且已诊断化**：`sig s = S{n:1}; s.n = 2` 与 `sig rows = []Row{...}; rows[0].name = "b"` 会改写为 `s().n = 2` / `rows()[0].name = "b"`——值确实变了，但没有调用 sig 写函数、依赖它的 slot 不刷新。编译器对这两种形态报 `signal-deep-write` 诊断并给出修法：整体替换后重新赋值（`s(S{n:2})` / `rows(新切片)`）；只读（如插值里的 `rows()[0].name`）与普通非 sig 变量的字段赋值不受影响。

### 11.1 struct sig 字段（响应式 props）

struct 的字段可以声明为 `sig`，编译器生成一个 getter 字段（`Signal.Signal[T]`），并自动改写读写。这样持有该 struct 的地方（含组件/持有者函数）读到的是**实时值**而非构造时的一次性快照——值可由外部 sig 驱动保鲜。

> **sig 字段的核心语义规则（三条）**
>
> 1. **谁被修饰谁响应式**：`sig` 修饰哪个字段，就只有那个字段具备响应式读（`p.f` → `p.f()`）与响应式写（`p.f = v` → `p.f(v)`、`+=`/`++/--` 同理）语义。未修饰的普通字段没有任何响应式行为。
> 2. **语义沿嵌套访问链保留**：响应式语义沿 struct 嵌套访问链 `a.b.c` 逐段保留——链上每一个 `sig` 字段段都在读取处补 `()`（含中间段，如 `o.mid.b().d()` 中 `b`、`d` 各自解包；写入目标段只写不读，省略 `()`）。因此中间任意 `sig` 段值变化时，链尾读到的是最新值。
> 3. **不自动传染给其他字段**：响应式语义不沿链扩散到普通字段。链上的普通字段段、以及「同名但未被 `sig` 修饰」的字段都不补 `()`，按普通 Go 字段读取。判据始终是「该字段在其 receiver 类型上是否被声明为 `sig`」，不是按字段名猜测，也不是从某个 `sig` 祖先传播而来。
>
> 这三条共同保证：显式标注即响应、嵌套链上处处保鲜、未标注字段零副作用。
>
> **零值与复制语义（评审 P1，必须明确）**
>
> 4. **零值不可用，必须初始化**：`sig` 字段是函数类型（`Signal.Signal[T]`），Go 零值为
>    `nil`，直接读取会触发 nil function panic。因此 `sig` 字段**必须初始化**，不能依赖零值。
>    经编译器补全的构造路径会自动包装并覆盖全部 sig 字段：对象字面量 `CardProps{name: v}`、
>    JSX props（档位表，见下文），以及**缺失的 sig 字段**——有默认值用默认值（包 `Signal.New`），
>    无默认值补该类型的零值信号（`Signal.New("")` / `Signal.New(0)` / `Signal.New(false)` /
>    `Signal.New(nil)`）。因此 `.gx` 源码里的构造与 JSX 调用不会有 nil sig 字段。
>    **已知边界（手工 Go 构造）**：在手写 `.go`（测试、showcase 等外部 Go 调用点）里直接
>    构造 `widgets.TextProps{Value: signal.New("x")}` 时，编译器补全不覆盖手写代码——
>    未提供且无默认值的 sig 字段仍是 nil，读时 panic。**手工构造必须补全全部 sig 字段**
>    （可用零值信号 `signal.New(zero)` 占位），或先构造完整实例再覆盖需要的字段。
> 5. **struct 复制 = 字段值复制，sig 字段共享底层 Signal**：`a := CardProps{name: "A"};
>    b := a` 之后 `a.name` 与 `b.name` **共享同一个 Signal**——这与 Go 复制一个含指针的
>    struct 的直觉一致（函数闭包是多字段值，复制的是同一份引用）。改 `b.name` 会反映到
>    `a.name`。如需独立副本，用 `sig` 源语法糖重新构造字段。
> 6. **嵌套指针按普通 Go nil 语义**：`sig child *ChildProps` 为 nil 时访问 `props.child.name`
>    按普通 Go 指针规则处理（nil 解引用），Signal 只负责字段本身的依赖追踪，不隐藏 nil、
>    不在 `child` 换成另一个指针时自动重绑旧对象的依赖——这些交给普通 Go 代码显式管理。

```gx
type CardProps struct {
    sig name string    // 响应式字段
    age int               // 普通字段
}
func show(p CardProps) string { return p.name }

func main() {
    sig src = "x"
    p := CardProps{name: src, age: 3}  // → name: src（传 getter 本身，保鲜）
    println(show(p))                   // x
    src("changed")
    println(show(p))                   // changed —— 不是快照
    p.name = "direct"                  // → p.name("direct")
}
```

- **声明**：`sig name T` → `name Signal.Signal[T]`（函数字段，无参读/带参写）。
- **读**：`p.name` → `p.name()`；**写**：`p.name = v` → `p.name(v)`；复合写 `+=` 与 `++/--` 同样展开。
- **构造（三档，手写与 JSX 一致）**：sig 字段的值按来源分档处理。**档位表的单一事实来源是 `pkg/compiler/signalfields.go` 顶部注释**，此处仅摘要，改动以实现为准——

  | 档 | 形态 | 产物 |
  |---|---|---|
  | 1 透传（已有 sig） | `v` 本身是 sig（sig 变量/字段/链读） | 直通 getter 本身，保留响应式引用、零开销；链中间含 sig 段时走读写合一 lambda 保鲜 |
  | 2 派生（含 sig 依赖） | 含 sig 读的表达式（如 `p.a + p.b`） | `Signal.Computed(func() T { return expr })`，根据响应式依赖更新、只读（带参写入显式 panic，不再静默丢弃） |
  | 3 独立值（不含 sig 依赖） | 字面量、复合字面量（如 `Leaf{v:"a"}`）、单个普通变量/字段（如 `v`、`q.title`）、其它普通表达式 | `Signal.New(v)`，创建独立值快照、可写；复合构造一次完成 |

  **硬判据**：凡是生成出的 `func(...T) T` 忽略参数、不登记依赖的，都不是合法 sig。派生档（档2）由 `exprHasSignalRead` 判定，走 `Signal.Computed` 登记依赖；不含 sig 依赖的字面量、复合构造与普通变量统一归入档3 `Signal.New`（复合构造一次完成，不能包成每次读重建的裸闭包——否则写入静默丢失、依赖链断裂、UI 不刷新）。曾经的「档5 跟随 getter」（`LockedGetterShared`：读跟随外部普通变量、写落回、按变量共享锁）已按三档规则移除：普通变量不含 sig 依赖，改为 `Signal.New` 独立值；需要跟随请用 `sig` 源走档1 透传。相应的共享锁注册表、诊断别名与并发/响应式/性能边界一并删除，响应式系统回归单线程无锁模型。

  > 上述表格中的 `Signal.New` / `Signal.Computed` 等是实现内部产物，用户不应在 `.gx` 里手写底层大写 API（会被 `checkNoRawSignalAPI` 拦下）；源信号一律用 `sig n = v` 语法糖。

  手写 `CardProps{name: v}` 与 JSX `<Card name={v}/>` 共用 `buildSignalFieldValue`，走同一套三档语义。派生档（档2）是惰性求值的（首次读字段时才计算）。
- **类型安全**：只有 receiver 类型已知、且该字段确为某 struct 的 sig 字段时才解包；普通字段、同名但非 sig 的字段、外部包符号都不受影响。JSX 插值里的 selector 补 `()` 也按 receiver 断言类型判定，不会因同文件别处有同名字段而误伤普通字段读取。
- **与局部 sig 共存**：两者独立，互不干扰；降级在绑定表构建之前完成，避免 `sig` 关键字被局部逻辑误判。

### 11.2 组件 props：强类型 struct 与 getter-map 两种契约

组件函数有两种 props 签名，编译器按首个参数类型自动分流：

```gx
// A. 强类型 struct props（推荐）：固定属性集的组件
type ButtonProps struct {
    sig Label string            // 响应式字段
    sig Variant string
    OnClick scene.Handler     // 普通字段：一次性回调，非响应式
}
pub func Button(props ButtonProps) *scene.Instance { ... }

// B. getter-map props：动态属性集的组件
pub func Img(props scene.Props) *scene.Instance { ... }
```

**A 类（struct props）** 用于属性集合固定、编译期可知的组件。JSX 调用 `<Button label="Go" variant="primary"/>` 编译成 `Button(ButtonProps{Label: Signal.New("Go"), Variant: Signal.New("primary"), ...})`：

- 属性名按大小写/kebab 规范化映射到 Go 字段名（`menu-width` → `MenuWidth`，`label` → `Label`），调用点仍写小写/kebab。
- 字段大写导出后，外部 Go 包可直接构造 `widgets.ButtonProps{...}`；手工构造时需补全全部 sig 字段（见 11.1 边界 4）。
- 需要响应式的属性标 `sig`，一次性值（回调 Handler、子节点 `*scene.Instance`、静态配置）用普通字段。
- 字段默认值：`sig Width string = "240"` 表示缺失时补 `Signal.New("240")`；普通字段 `Padding string = "16"` 缺失时补字面量。
- **普通字段默认值的生成策略（applyDefaults + bitmask）**：sig 字段的默认值仍在调用点内联 `Signal.New(...)`（需保鲜 signal 对象）。**普通值类型字段**按默认值个数分两种：
  - **≤5 个**：直接内联到调用点的对象字面量（`Card(CardProps{Padding:"16",...})`）。字段少时集中函数的固定开销不划算，实测内联更快、产物也更小。
  - **>5 个**：集中到每个 struct 生成一次的函数里，避免"调用点数 × 默认字段数"的重复膨胀：

  ```go
  func genDCardProps(a CardProps, assigned uint64) CardProps {
      if assigned&(uint64(1)<<0) == 0 { a.Padding = "16" }
      return a
  }
  // 调用点：显式赋值的普通字段置 mask 位，函数跳过、保留显式值（含空串/零值）。
  Card(genDCardProps(CardProps{...}, mask))
  ```

  bit 按 struct 字段声明顺序分配（仅普通默认字段占），>64 个报错；函数名带 `genD` 前缀 + 类型名，撞已有声明则编译报错（不静默改名）；函数只在 struct 定义所在文件生成，跨文件调用点经包级契约只生成调用。手工 Go 构造不经编译器，仍需自行决定是否调用该函数。

**B 类（scene.Props map）** 是动态属性集的**正当用例**，不是待迁移的技术债。以下情形必须用 map，struct 无法表达：

- **动态属性名遍历**：`for _, k := range []string{"src", "width", ...} { scene.get[string](props, k) }`（`Img`/`Canvas`/`Video`），属性名来自运行时列表，无法静态映射到固定字段。
- **任意属性透传**：容器类组件把 bg/shadow/overflow/scroll-* 等一整批后端样式原样透传（`Row`/`Col`/`flexBox`），枚举成 struct 字段会固化 API、失去透传能力。
- **多形态兼容 helper**：`optionsFrom(props, key)` / `boolGet(props, key, def)` 等从一个动态 map 里按 key 取 `bool`/`func() bool`/signal/`[]Option`/`[]any` 等多种书写形态，靠 `scene.Props` 的 `any` 值承载。

**跨文件组件调用**：逐文件 `gox build a.gx` 时，编译器会预扫描同目录兄弟 `.gx` 的组件签名与 struct 契约并注入，使 `select.gx` 里 `<Popover/>` 这类跨文件调用也能命中对方的 struct props（生成 `Popover(PopoverProps{...})`），无需项目模式。项目模式（`gox build -root`）同样在包级预扫描注入。

> Go 版本说明：需要 Go 1.27+ 只为 `runtime/list` 的泛型方法（集合链式特性）。不使用集合的 `.gx` 项目在更低版本的 Go 工具链上通常也能编译；工具链要求以官方发布为准。

## 12. sourcemap / LSP / 编译检查

- `.gx ↔ .go` 双向位置映射（最近邻），可 JSON 序列化。
- LSP：initialize / didOpen / didChange / definition / hover / completion / documentSymbol / rename，诊断经 sourcemap 回投到 `.gx`。
- 编译检查：真实 `go build`（可取消 context + LRU 缓存），诊断回投到 `.gx` 行号。支持注入 go.mod `replace` 以解析本地运行时；跨文件项目模式下，多份产物一起 `go build`，诊断按产物文件回投到**对应 `.gx`（含子目录包，如 `util/math.gx`）**的正确行列。
- **产物落点**：单文件模式按 `-o <file.go>` 落盘（省略时默认 `<源文件>.go`，如 `app.gx` → `app.gx.go`）；项目模式（`-root`）把每份 `.gx` 落成**同目录同名 `.go`**（如 `util/math.gx` → `util/math.go`），不读 `-o`。两种模式的产物命名规则不同，脚本化时注意区分。

## 13. 跨文件项目（GX 导入 GX）

单文件转译是默认路径（零回归）。要导入另一份 `.gx`，用项目模式：

```bash
gox build main.gx -root <项目根> [-prefer gx|go] [-check]
```

- `-root` 指定项目根（含 `go.mod`），扫描其下所有 `.gx`，按 `package` 分组为 GX 包；包的逻辑 import 路径 = `go.mod` 的 module 路径 + 目录相对路径。
- `-prefer` 裁决本地 `.gx` 与 Go 包同名冲突（`gx` 默认本地优先 / `go` 走 Go 来源）。
- 依赖图按 import 建立，拓扑序决定转译顺序（被依赖方先转译，拿到导出表后再转译导入方）；循环依赖报出完整 `.gx` 路径链。
- 每份 `.gx` 转译为同目录的 `.go`（如 `util/math.gx` → `util/math.go`），产物是标准 Go 包，交给 Go 工具链跨包类型检查与链接。
- `-check` 对所有产物一起 `go build`，类型错误回投到正确的 `.gx` 文件与行。
- **跨文件大小写错误由检查器直接报出**：`gox check main.gx -root <项目根>` 逐文件跑 GX 语义检查，符号/字段大小写错误报 `import-case` / `import-field-case`（含正确拼写与 `.gx` 坐标）；`gox build`（项目模式，无论是否带 `-check`）也会把这些诊断与生成结果一起输出。诊断不依赖 `go build`，产物严格保持书写原样。

示例（`go.mod`: `module example.com/proj`）：

```gx
// util/math.gx
package util
pub func add(a, b int) int { return a + b }
```
```gx
// main.gx
package main
import "example.com/proj/util"
func main() { println(util.add(1, 2)) }   // → util.Add(1, 2)
```

## 14. 错误传播运算符 `?`

函数调用后跟一个 `?`，把「取错误 → 判断 → 提前返回」三步压成一个后缀运算符。它只做一件事：**从二元元组 `(T, error)` 取出数据 `T`，若有 `error` 就 `return` 当前函数的零值 + 该错误**。

```gx
func handle(s string) (string, error) {
    data := fetch(s)?       // fetch 返回 (string, error)
    return data, nil
}
```

展开成：

```go
func handle(s string) (string, error) {
    data, __gx_err_0 := fetch(s)
    if __gx_err_0 != nil {
        return "", __gx_err_0
    }
    return data, nil
}
```

### 两种形式

| 写法 | 语义 | 展开 |
|---|---|---|
| `data := f()?` | 取 `T` 赋给 `data`，有错返回 | `data, e := f(); if e != nil { return 零值…, e }` |
| `f()?`（语句形式） | 丢弃 `T`，只传播错误 | `_, e := f(); if e != nil { return e }` |

- **零值按「当前函数」的返回签名生成**，不是被调函数的：多个返回位逐个生成，末位 `error` 用传播的错误本身。基础类型用字面量（`0` / `""` / `false` / `nil`），复杂类型降级为 `var z T` 取零值。
- **单 `error` 返回的函数**（如 `func save() error`）只能用语句形式：`e := save(); if e != nil { return e }`。用于 `x := save()?` 会报「只返回 error，没有数据可取」。

### 硬约束（违反即编译诊断，带 GX 坐标）

- `?` **只能跟在函数调用 `f(args)?` 后**。对变量 `x?`、裸 `?` 报错——Go 没有一等元组类型，`(T, error)` 只在函数返回位置成对存在，落地成变量就被拆散了。
- **当前函数最后一个返回值必须是 `error`**，否则无法传播，报错。
- `?` **独占给错误传播**。GX 永久不做三元 `?:`，所以 `a ? b : c` 同样报错。`?` 是运算符不是方法调用，看到即知「这里可能提前返回」，语义单一。
- 不能直接嵌在 `return` / `if` 等控制关键字语句里（`return f()?` 报错），先拆成 `x := f()?`。
- **外部函数/方法/闭包签名查不到时**：赋值形式宽松 desugar，由 `go build` 类型检查兜底；语句形式无法判定取错方式（单 error 还是二元元组），报明确指引，请改用显式 `if err := f(); err != nil`。

### 设计定位

纯编译期 desugar，零运行时依赖，产物是标准 Go，可与任何返回 `(T, error)` 的函数（含 Go 标准库）协作。它本质是 `if err != nil { return … }` 的薄糖，不引入新类型（不做 `Result[T]` 包装）、不引入异常/panic 模型。与 Rust 的 `?` 同族，但当前仅支持语句级、不做 `f()?.g()?` 这类可嵌套的表达式链。

## 与 Go 的关系

- gx 标识符书写规则≠Go（大小写语义由 `pub` 与约定承担），但语法、类型系统、标准库、工具链完全复用。
- 生成代码是标准 `.go`，可与其他 Go 代码混编、提交、调试。
- 渐进迁移：已大写的 Go 标识符在 gx 中原样保留。
- 错误处理沿用 Go 的 `(T, error)` 惯例：`?`（§14）只是 `if err != nil { return … }` 的编译期薄糖，不引入异常/panic/Result 模型，与标准库及第三方 Go 代码无缝互操作。GX 不做三元运算符——`?` 专用于错误传播。
