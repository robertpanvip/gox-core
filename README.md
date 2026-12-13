# GoX（GX）— 编译到 Go 的薄语法层语言

`gox`（源码后缀 `.gx`）是一门**以 Go 为基底**的语言：所有标准 Go 语法原样可用，在此之上增加语法糖。转译器把 `.gx` 降级为**等价、可读、可 go build 的标准 Go 源码**，并产出双向 sourcemap。**需要 Go 1.27+**（集合方法使用泛型方法）。

> **本仓是三仓之一**：本仓（gox-core）只放编译器、LSP、运行时与预制控件库，是纯语言核心，对后端零编译依赖。
> - [gox-backend](https://github.com/gox-projects/gox-backend)：Skia / Rust / Web / GPU 渲染后端实现。
> - [gox-sample](https://github.com/robertpanvip/gox-sample)：命令行工具与依赖后端的平台示例。
>
> 三仓需相邻放置，`go.mod` / `go.work` 用相对路径 `replace` 互相引用。后端只依赖本仓的 `app.Backend` 契约；想跑真实窗口示例请到 gox-sample 仓。


> 设计原则：**零运行时魔法**。JSX 编译成 opcode 模板 + getter（常驻场景树），枚举只是具名类型 + const + String/Parse，集合只是切片类型提升 + 泛型方法。生成代码可直接提交、阅读、调试。
>
> **书写约定核心：声明用 `pub` 显式导出；标识符按 Go 真实拼写书写，全大写缩写（如 `URL`）直接写大写、原样保留。** 小写形式兼容旧写法、机械还原，无需类型推导、无需读取第三方包符号表。

## 快速开始

前置要求：**Go 1.27+**。GoX 是 Go 的转译层，产物最终由 Go 工具链编译，因此本机必须装 Go——这是 prerequisite，不是 gox 打包的内容。

**安装 gox**（Linux / macOS 一键脚本，会校验 SHA256）：

```bash
curl -fsSL https://raw.githubusercontent.com/robertpanvip/gox-core/main/scripts/install.sh | bash
```

Windows PowerShell：

```powershell
irm https://raw.githubusercontent.com/robertpanvip/gox-core/main/scripts/install.ps1 | iex
```

或用 Go 原生方式安装：

```bash
go install github.com/robertpanvip/gox-core/cmd/gox@latest
```

**三步跑起来**：

```bash
gox init myapp
cd myapp
gox run main.gx
```

`gox init` 生成 `go.mod`（自动声明自有运行时依赖 `github.com/robertpanvip/gox-core`）和最小 `main.gx`；`gox run` 转译后直接 `go run`，产物放临时目录、不污染源码树。第三方依赖照常 `go get`；升级自有运行时用 `gox mod upgrade vX.Y.Z`。

依赖策略、分发设计与 IDE 接入详见 [开发者分发设计](docs/DEVELOPER_DISTRIBUTION.md)。

## 特性速览

| 特性 | GX 写法 | 生成的 Go |
|---|---|---|
| **pub 导出** | `pub func greet(){}` | `func Greet(){}`（引用处作用域感知还原） |
| **枚举** | `pub enum Color { Red, Green }` | `type Color int` + `const(ColorRed…)` + `String()`/`ParseColor()` |
| **JSX** | `<div class="box">hi</div>` | `scene.Render(scene.Template{Ops:[…]})` opcode 模板 + getter |
| **外部符号** | `http.NewRequest`、`URL` | 原样保留；小写形式 `http.newRequest`、`newRequest` 机械还原 |
| **集合链式** | `xs.map(f).filter(g)` | `list.List[T].Map(f).Filter(g)`，切片 `[]T` 按需提升 |
| **is 类型守卫** | `if (x is float64) { … }` | `if v, ok := x.(float64); ok { x := v; … }`（块内 x 窄化为 float64） |
| **联合类型** | `func f(v int \| string)` | `func f(v any)`（擦除为 any，配合 is 守卫窄化） |
| **参数默认值** | `func f(x int = 5)` | 调用点补全：`f()` → `f(5)`（TS 语义，区分未传与零值） |
| **返回类型推断** | `func add(x, y int) { return x+y }` | `func add(x, y int) int {...}`（从 `return` 推断；递归须显式；按调用图拓扑序链式推断。详见语言规范 §8.1） |
| **错误传播** | `x := mayFail()?` | comma-ok 取错 + 提前 `return zero, err`（当前函数末返回须为 error） |
| **Lambda** | `x => x+1` | `func(x int) int { return x+1 }`（类型从上下文/表达式推断，含多行 body、一元 `!`、方法调用） |
| **模板字符串** | `` `hi ${name}` `` | `"hi " + fmt.Sprint(name)`（拼接，自动 import fmt） |
| **对象字面量** | `{ name: "x", age: 1 }` | `struct{ name string; age int }{...}`，有期望类型时用 `point{...}` |
| **对象解构** | `{ name, age } := p` / `var { name, age } = p` | `name := p.name; age := p.age`（逐字段，校验字段存在） |
| **Signal 响应式** | `sig n = 0` / `Signal.effect(() => ...)` | `Signal.New(0)` + 函数式读写 + 依赖追踪自动重跑 |
| **条件分支** | `if cond { <A/> } else { <B/> }`（JSX 内）或属性指令 `<A if={cond}/><B else/>` | `scene.OpBranch` + `BranchGetter`，切换时销毁旧 Owner、只重建该区域；`if`/`else-if`/`else` 是编译期指令，不当 Props 传递 |
| **Keyed 列表** | `<For each={xs} key={...}>{(x) => <Item/>}</For>` | `scene.OpFor` + `ForGetterOfSignal[T]`，元素类型从 `each` 自动推断（可显式注解），按 key 复用节点、每元素独立 Owner；item sig 使同 key 值变化只更新叶子、不重建 |
| **应用入口** | `app.use(backend)` + `handle.render(() => <App/>, cfg)` + `handle.run()` | `app.Use(backend)` 返回 `*Handle`；render 收建树函数（SolidJS 风格）并在内部建根 Owner + sig 自动重绘（源码小写，编译器还原大写）。**唯一推荐入口**；旧入口 `app.open(cfg)` 仅作向后兼容，不推荐使用 |

> 响应式 UI 的 Owner / Cleanup / 条件分支 / Keyed For / 结构变化重绘等机制，详见
> [响应式 UI 路线图落地说明](docs/reactive-ui-roadmap.md)。

> **语言状态与兼容性**：GX 目前是 v0，语法与 API 仍可能调整。近期一处源码级不兼容变更——
> 底层运行时 API 不再允许手写：`Signal.New` / `Signal.Computed` / `Signal.Effect` 等大写构造器
> 改为编译错误，统一走语法糖（`sig n = v` / `Signal.computed(...)` / `Signal.effect(...)`）；
> 相应地接线写法改为小写 `view.bindReactive(Signal.effect)`（`Signal.effect` 以函数值传递）。
> `Signal` 是保留标识符（占位包名语义优先），勿用作变量名。详见
> [语言规范 §11](docs/language-spec.md#11-响应式-sig) 与 §11.1。

## 1. 可见性：`pub`

Go 用首字母大小写决定导出；gx 用小写书写 + `pub` 显式声明公开。作用域感知保证：自己的 pub 符号在**声明处与引用处**都大写，局部变量与私有符号保持小写。

```gx
pub func greet() {}          // → func Greet() {}
func helper() {}             // → func helper() {}   （私有）
pub type point struct {
    x int
    y int
}
pub const max_size = 10      // → const Max_size = 10
func main() { greet() }      // → func main() { Greet() }
```

## 2. 枚举：`enum`

展开为**具名类型 + const 组 + `String()` + `Parse<T>()`**；常量采用**前缀式命名**（`Color` + `Red` → `ColorRed`），与 `http.MethodGet` 一致。导出枚举（`pub`）的类型名与成员**首字母大写**，与 Go 导出风格一致。

```gx
pub enum Color { Red, Green, Blue }        // 整数：iota 0,1,2
enum status { pending = 1, done = 3 }      // 私有枚举保持小写：大写会意外导出（见下）
pub enum Method string { Get = "GET" }     // 字符串枚举
pub enum Perm { Read = 1 << iota, Write }  // 位标志 1,2
```

> **私有枚举必须小写声明**：Go 靠首字母大小写决定可见性，`enum Status`（大写、无 `pub`）会生成导出的 `type Status` / `StatusPending`；写 `enum status` 才是真正私有的 `type status` / `statusPending`。所以只有带 `pub` 的枚举用大写，`enum`（私有）保持小写。

使用处写完整名 `ColorRed`、或首字母小写 `colorRed`（跨包）、或声明处简名 `Red`——LSP 三种拼写都能跳转到同一符号。大写声明时 `String()` 返回大写成员名（`ColorRed.String()` → `"Red"`），小写声明则返回小写。

## 3. JSX

JSX 统一编译成 **opcode 模板 + getter**：`<tag>` 变成 `scene.Template{Ops:[…]}`，静态结构编译期只解析一次并缓存成骨架；每个 `{expr}` / `attr={expr}` 是一个 `func() any` getter 插槽。运行时 [`runtime/scene/`](runtime/scene/) 提供 `Render` / `Instance` / `Update`（零 Diff，只回写变化的插槽）。

```gx
pub func render(name string) *scene.Instance {
    return <div class="card" id={name}>hello {name}<span>world</span></div>
}
```

| JSX 形态 | 生成 |
|---|---|
| `<div class="x">` | `scene.OpElem Arg:"div"` + `scene.OpAttr Key:"class" Arg:"x"` |
| `<input disabled/>` | `scene.OpAttr Key:"disabled" Arg:"true"` |
| `{name}` 表达式子节点 | `scene.OpDynChild` + getter `func() any{ return name }` |
| `<Foo/>` 组件 | `scene.OpComp` + `Foo(FooProps{…})`（强类型，推荐；getter-map 形态为 `Foo(scene.Props{…})`） |
| `<A if={c}/><B else/>` | `scene.OpBranch` + `BranchGetter`；`if`/`else-if`/`else` 由编译器识别、不进 Props |

借鉴 lit-html 的「静态模板 + 动态 part」：`scene.Render` 按 opcode 结构缓存静态骨架，clone 得到常驻场景树；数据变化后调 `Update()` 只回写变化节点（可观测指标 `Instance.Writes`）。**host 不定义绘制后端接口**——真实 GUI 后端（Skia / wgpu / GLFW）实现 `app.Window` 直接吃 `*Node` 树自行布局/绘制；host 只通过 `Node.ID`（整数稳定身份）、`Changes()`（增量变更流）提供可选能力，命中/布局/绘制全归后端（布局缓存由后端自建 `map[NodeID]any`，不放在 Node 上）。详见[后端接入契约](docs/backend-integration.md)。

#### 使用指南

一个完整例子，覆盖**组件定义 → JSX 组合 → 数据更新 → 约束**（可直接对照 `examples/jsxscene.gx`）：

```gx
// 构建：gox build demo.gxpackage main

import (
    scene "github.com/robertpanvip/gox-core/runtime/scene"
    "fmt"
)

// 【约束 1】复合组件签名二选一：func(CardProps) *scene.Instance（强类型，推荐）
//   或 func(scene.Props) *scene.Instance（getter-map）；此例用 getter-map 演示动态属性。
// 【约束 2】组件只执行一次——函数体是「建树」而非「每次渲染」，别在这里放依赖刷新的副作用。
pub func Card(props scene.Props) *scene.Instance {
    // 【约束 3】动态属性用 Get[T]()() 读：先取 getter，再在 JSX 里调用 title()。
    //   title 是 func() string，不是 string；写成 string 就变成了不会更新的快照。
    title := scene.Get[string](props, "title")
    n     := scene.Get[int](props, "n")
    return <div class="card"><h1>{title()}</h1><span>{n()}</span></div>
}

func main() {
    title := "GX"
    count := 1

    // 【约束 4】大写/带点标签 = 复合组件；其余 = 原生标签。
    // title={title} 编成 getter（捕获变量本身），不是把 "GX" 拷贝进去。
    view := <div id="app"><Card title={title} n={count}/></div>

    fmt.Println(view)   // 首次渲染：挂载常驻场景树

    // ——— 数据更新 ———
    title = "Gox"       // 改外部变量
    count = 2
    view.Update()       // 触发更新：递归进 Card，只写变化的节点（此处 2 个）
    fmt.Println(view)
}
```

##### 数据怎么更新

scene 后端**没有 Diff、没有重建**。更新 = 重新求值 getter + 只把变化的插槽写回节点。三种更新途径：

| 方式 | 用法 | 适用 |
|---|---|---|
| **闭包 getter** | `title={title}` 编成 `func() any{return title}`；改变量后调 `view.Update()` | 外部普通变量；手动驱动 |
| **sig 自动接线（推荐）** | `view.bindReactive(Signal.effect)` 一行接线；之后 `count(5)` 写 sig 即自动精确更新，无需 `Update()` | 响应式 UI；sig 沿 Props 传到叶子，叶子在插槽里读 |
| **命令式 `SetPart`** | `view.SetPart(slot, value)` 按插槽下标直接写，绕过 getter | 事件回调里精确改一个值；需知道 slot 下标，较少用 |

`Update()` 返回本次**实际写入的节点数**，值没变则写 0（`equalValue` 按类型严格比较）。观测指标：`Instance.Writes`（累计写入，各 `Instance` 独立，不跨子树累加）、`Instance.Updates`（Update 调用次数）。

##### sig 自动接线（底层 Instance 用法）

> 若走**应用入口** `app.use(backend)` + `handle.render(() => <App/>, cfg)`，下面这一步已由 `render` 内部完成，无需手写。本节仅针对直接使用 `scene.Instance`（不经 App）的场景。

scene 核心**不依赖**任何响应式库——`BindReactive(effect)` 接受一个形如 `signal.Effect` 的 effect 原语注入。它为每个插槽建一个 effect：普通插槽读 getter 后直接 `SetPart`（sig 变化只精确命中依赖它的插槽，不遍历全树）；复合组件插槽则递归进子组件接线（组件不重建）。sig 从根经 Props getter 一路传到叶子、在叶子的动态插槽里读取，写入即自动刷新。

完整可运行示例见 [`examples/jsxscene-signal.gx`](examples/jsxscene-signal.gx)：

```gx
// gox build demo.gximport (
    scene "github.com/robertpanvip/gox-core/runtime/scene"
    "github.com/robertpanvip/gox-core/runtime/signal"
)

func main() {
    sig count = 0
    let doubled = Signal.computed(() => count * 2)

    // JSX 插值 {count} / {doubled} 由编译器编成 getter 并自动补读调用：
    //   func() any { return count() } / { return doubled() }
    view := <div id="app"><span>{count}</span><b>{doubled}</b></div>

    view.bindReactive(Signal.effect)  // 一行接线

    count = 5   // 自动更新：count→"5"、doubled→"10"，无需 view.Update()
}
```

> **编译器细节**：`sig` 语法糖在管线早期消除声明并改写读写，但 JSX 插值当时是整体 token、信号改写穿透不到。scene 后端重新词法化插值时会拿到同一个 sig 变量集合，补上读调用——因此 `{count}` 正确编成 `count()` 而非把 sig 函数对象当值（且按 JSX 位置解析绑定，被局部变量遮蔽的同名 sig 不会被误改写）。

验证见 [`runtime/scene/reactive_test.go`](runtime/scene/reactive_test.go)（运行时：sig 经两层组件 Props 传到叶子、写入自动刷新、组件不重建、写同值零冗余写入）与 `pkg/compiler/jsxscene_test.go`（编译器：插值/属性/组件 Props 里的 sig 读补全）。

##### 强类型组件 Props（省略类型名 + 字段校验）

复合组件有两种契约形态，由组件函数签名自动判定：

| 形态 | 组件签名 | JSX 属性编译为 | 语义 |
|---|---|---|---|
| **强类型 struct**（推荐要类型安全时） | `func Card(props CardProps)`，`type CardProps struct{...}` | `Card(CardProps{title:"x", n:42})` | 属性是**快照值**，编译期校验字段名/类型/缺失 |
| **getter-map**（要保鲜/响应式时） | `func Card(props scene.Props)` | `Card(scene.Props{"title": func() any{...}})` | 属性是 getter，值变化随 `Update()`/`BindReactive` 刷新 |

强类型形态复用了[对象字面量](#11-对象字面量)的「省略类型名 + 期望类型补全 + 校验」机制：JSX 编译期生成裸对象字面量 `Card({title:"x", n:42})`，transpiler 从 `func Card(props CardProps)` 签名推断期望类型 `CardProps`，补全为 `Card(CardProps{...})`，并校验——**字段拼错、类型不符、缺字段都会编译报错（带 GX 坐标）**。

```gx
// gox build demo.gximport scene "github.com/robertpanvip/gox-core/runtime/scene"

type CardProps struct {
    title string
    n     int
}
func Card(props CardProps) *scene.Instance {
    return <div><h1>{props.title}</h1><span>{props.n}</span></div>  // 直接强类型字段访问
}
func main() {
    view := <Card title="Gox" n={42}/>   // → Card(CardProps{title:"Gox", n:42})
    // <Card title={123} n={42}/> → error: 字段 "title" 类型不匹配：期望 string，实际 int
    // <Card title="Gox"/>         → error: 缺少字段 "n"（类型 CardProps）
}
```

> **取舍**：强类型属性是快照值（组件只执行一次、字段是普通值），写变量后**不会**自动刷新——要响应式请用 getter-map + `BindReactive`。两种形态可在同一文件混用，按组件各自签名判定。完整示例见 [`examples/jsxscene-typed.gx`](examples/jsxscene-typed.gx)。

```go
view := scene.Render(tpl, getters...) // 返回 *Instance，常驻场景树
fmt.Println(view)                       // Instance.String() 用 TextBackend 绘制
n := view.Update()                      // 更新，返回写入节点数
// 只需渲染一次、不更新时：scene.RenderText(tpl, getters...) 直接返回 string
```

##### 约束清单

| # | 约束 | 说明 |
|---|---|---|
| 1 | 组件签名二选一 | `func(scene.Props) *scene.Instance`（getter-map，保鲜）或 `func(T) *scene.Instance`（T 为本文件具名 struct，强类型快照）；返回类型不匹配则不是合法组件 |
| 2 | 组件只执行一次 | 组件体是建树逻辑；不要把「每次刷新要做的事」放这里，放到 getter 里 |
| 3 | getter-map 形态动态数据必须是 getter | 属性传变量（`title={title}`）而非快照字面量；组件体用 `Get[T]()()` 读。`Get` 断言失败返回零值，不 panic |
| 3b | 强类型形态字段编译期校验 | 属性名必须存在于 struct、值类型须兼容、所有字段须提供；否则编译报错（带 GX 坐标）。属性是快照值，不随变量变化刷新 |
| 4 | 大写/带点 = 组件，其余 = 原生标签 | JSX 后端的统一判定 |
| 5 | children 用 `scene.Child(props)()` 读（getter-map） | 值是子 `Instance`，透明摊平，无多余标签层；强类型形态 children 作为 struct 字段传入 |
| 6 | 更新靠 `Update()` 或 `BindReactive` 驱动 | scene 不内置响应式；`BindReactive(signal.Effect)` 可把 sig 直接接到插槽，免手动 Update |
| 7 | `SetPart` / `SetGetter` 用插槽下标 | 下标由编译期分配，手写 opcode 时才需要；JSX 开发中优先用 getter |
| 8 | host 不定义绘制后端接口 | `TextBackend` 只是文本工具；GUI 后端实现 `app.Window`，可用 `Node.ID`/`Layout`/`Changes()` 做增量绘制，编译器无需改动 |

API：`CompileScene` / `CompileSceneWithModule`（对应默认的 `Compile` / `CompileWithModule`）；调试单步用 `gox jsxscene`。运行时见 [`runtime/scene/`](runtime/scene/)，完整示例见 `examples/jsxscene.gx`。

##### 应用入口：`app.use` + `handle.render` + `handle.run`（类比 `ReactDOM.createRoot(...).render(...)`）

应用的统一入口是「注入后端 → render 建树 → run 主循环」三步，web / rust / gpui 三端同一形态：`app.use(backend)` 注入后端并返回 `*Handle`；`handle.render(() => <App/>, cfg)` 收一个**建树函数**与窗口配置，把 JSX 场景树挂进窗口——类比 SolidJS / React 的 `render(() => <App/>, root)`。建树函数在内部建立的**根 Owner** 下运行，组件里的 `Signal.effect` / `onMount` / `onCleanup` 都归属它，`handle.close()` 时级联销毁。

> **源码小写、生成大写**：`app` 是外部 Go 包，遵循 GX 对 Go 来源的「标识符一律小写书写、编译器 `upperFirst` 还原」约定（本地 GX 模块则严格大小写，见 §4.1），源码写 `app.use` / `handle.render` / `handle.run`，生成的 Go 是 `app.Use` / `Handle.Render` / `Handle.Run`。配置写**裸对象字面量**且字段也小写，如 `{ title: "Demo", width: 800 }`，编译器从 `Handle.Render` 的真实 Go 方法签名推断为 `app.WindowConfig` 并把字段还原成真实拼写（通用机制，非特判；大小写混写、省略可选字段也支持）。

| 步骤 | 参数 / 返回 | 含义 |
|---|---|---|
| `app.use(backend)` | 参数：`app.Backend` 接口值（`Name()` + `NewWindow()`）；返回 `*app.Handle` | 注入后端、创建窗口外壳，不收 JSX、不绘制 |
| `handle.render(build, cfg)` | 参数：**建树函数** `() => <App/>`（编译为 `func() any`，返回 `*scene.Instance`）+ **窗口配置裸对象** `{ title, width, height, ... }` | 在根 Owner 下建树、画首帧、完成响应式接线 |
| `handle.run()` / `handle.close()` | 无参 | 启动宿主主循环 / 级联关闭窗口与后端（幂等） |

```gx
// gox build demo.gximport app "github.com/robertpanvip/gox-core/runtime/app"
import web "github.com/gox-projects/gox-backend/web"   // 换后端只换这一行 import

handle := app.use(web.NewBackend())                       // → app.Use(...)，返回 *Handle
handle.render(() => <div id="app">hello</div>, { title: "Demo", width: 800, height: 600 })
handle.run()
```

`WindowConfig` 字段：`Title` / `Width` / `Height` / `X` / `Y` / `Resizable` / `Fullscreen` / `Backend`。零值尺寸自动补 800×600，`Backend` 空值补 `"headless"`；`app.defaultConfig()` 返回一份带默认值的配置。

**窗口后端是接口**，core 只定义接口、不 import 任何具体后端；内置 `app.HeadlessBackend()` 用 `TextBackend` 绘制到 stdout（沙箱/CI 可跑通）：

| API | 作用 |
|---|---|
| `app.use(backend)` | 注入实现 `app.Backend` 接口的后端（`Name()` + `NewWindow()`），返回 `*app.Handle` |
| `app.HeadlessBackend()` | 内置 headless 后端实现，把场景树绘到 stdout，供无外部依赖的示例与测试使用 |
| `Backend` 接口 | `Name()` + `NewWindow()`；core 与具体后端解耦，依赖方向单向 |
| `Handle.Render(build, cfg)` | 收建树函数 `() => <App/>` + 配置：根 Owner 下建树 + 画首帧 + 内部响应式接线（sig 变化自动更新 + 重绘） |
| `Handle.Draw()` / `Handle.Update()` | 手动重绘一帧 / 更新场景树并重绘 |
| `Handle.Run()` / `Handle.Close()` | 进入事件循环 / 关闭（幂等，级联清理所有订阅与 Owner） |
| `app.RenderText(view)` | 不建窗口，直接把场景树绘制成字符串（测试用） |

> **入口约定**：应用统一用 `app.use(backend)` 装配（返回 `*Handle`，再 `handle.render(...)` / `handle.run()`）。旧入口 `app.open(cfg)` / `app.openWith(cfg, win)`（内置 headless 便捷封装）仅为向后兼容保留，**不推荐在新代码中使用**。

**sig 自动重绘（已封装进 render）**：`handle.render` 内部建一个聚合 effect——`Instance.Update()` 递归读所有 getter 登记依赖并裁剪写入，随后 `Draw()` 一帧；条件分支 / keyed 列表的结构变化另有独立 effect 接线，重建子树后同样自动画一帧。一次 sig 写入 = **一帧**，不会出现「部分插槽已更新」的中间态画面（这是应用入口该有的批处理语义，区别于底层 `Instance.BindReactive` 的逐插槽精确模式）。源码**无需手写 `BindReactive`**。

```gx
sig count = 0
let doubled = Signal.computed(() => count * 2)
handle := app.use(app.HeadlessBackend())
handle.render(() => <div><span>{count}</span><b>{doubled}</b></div>, { title: "Demo" })  // 根 Owner 下建树 + 接线
count = 5                          // 自动更新 + 只画一帧：count=5、doubled=10 一致
```

**有状态组件（SolidJS 风格）**：组件函数**只在建树时执行一次**，状态写在组件内部、不在 `main` 里；`sig` / `Signal.computed` / `Signal.effect` 在组件内声明，靠响应式保鲜；`Signal.onMount` 启动副作用、`Signal.onCleanup` 清理，二者归属 App 根 Owner，`handle.close()` 时级联执行。完整可运行示例见 [`examples/jsxapp-solid.gx`](examples/jsxapp-solid.gx)：

```gx
pub func Counter(props scene.Props) *scene.Instance {
    sig count = 0   // 组件局部状态；读一律裸写 count，编译器自动补 ()
    let doubled = Signal.computed(() => count * 2)
    Signal.effect(() => { fmt.println("tick", count, doubled) })
    stop := make(chan struct{})
    Signal.onMount(() => {
        go func() { /* 定时器里 count += 1 */ }()
    })
    Signal.onCleanup(() => { close(stop); fmt.println("unmounted") })  // close 时触发
    return <div>{count} / {doubled}</div>
}
handle := app.use(app.HeadlessBackend())
handle.render(() => <div><Counter/></div>, { title: "Demo" })
handle.close()   // 级联执行 Counter 的 onCleanup
```

> **接入真实 GUI**：实现 `app.Backend` 接口的 `Name()/NewWindow()`，用 `app.use(backend)` 注入即可，后端无需改动 `app` 或编译器。当前生产桌面统一走 Rust/wgpu 后端（`app.Use(rb.NewBackend())`），无硬件 GPU 时由 llvmpipe 软件模拟；Skia 仅作语义交叉校验。Headless/Offscreen 后端让整条链路在无 GUI 环境端到端可验证。最小示例见 [`examples/jsxapp.gx`](examples/jsxapp.gx)；**复合组件 + sig 响应式**见 [`examples/jsxapp-full.gx`](examples/jsxapp-full.gx)；**SolidJS 风格有状态组件**（组件内局部状态 + 定时器自增 + onMount/onCleanup 生命周期）见 [`examples/jsxapp-solid.gx`](examples/jsxapp-solid.gx)，运行时见 [`runtime/app/`](runtime/app/)。
>
> **预制控件库**：本仓的 [`widgets/`](widgets/)（`github.com/robertpanvip/gox-core/widgets`）提供 `widgets.button` / `input` / `card` /
> `badge` / `progress` / `row` / `col` 等预制组件，外观全部沉淀在控件库，业务 JSX 只写语义；
> 其中 `input` 支持真实键盘输入（sig 双向绑定 + 焦点 + 光标闪烁）。完整可运行示例见
> gox-sample 仓的 [`examples/desktop-demo`](https://github.com/robertpanvip/gox-sample/tree/main/examples/desktop-demo)（GX → Rust/wgpu 真实窗口 → 可输入看板）。

## 4. 外部 Go 符号：按真实拼写书写

**约定：按 Go 真实名字照抄即可。** 全大写缩写（`URL`、`StatusOK`）直接写大写、原样保留；小写形式（`newRequest`）也兼容，由机械的 `upperFirst` 还原。零依赖、零歧义。

| GX 书写 | 生成 Go | 说明 |
|---|---|---|
| `http.NewRequest(...)` | `http.NewRequest(...)` | 真实拼写，原样保留 |
| `r.URL` / `http.StatusOK` | `r.URL` / `http.StatusOK` | 全大写缩写，原样保留 |
| `http.newRequest(...)` | `http.NewRequest(...)` | 小写形式，机械还原（兼容旧写法） |
| `req.method` / `u.host` | `req.Method` / `u.Host` | 外部结构体字段 |
| `fmt.println(...)` | `fmt.Println(...)` | 单词 |

- **全大写不改写**：已经是大写的标识符（`URL`、`StatusOK`）在整条管线里透明通过，不会被首字母化破坏——用别人的 Go 代码时按真实拼写写即可。
- **作用域感知**：自己的私有字段/变量（小写书写）不会被误改——转译器收集本文件的私有符号加以排除。
- 裸标识符（内置 `println`/`len`/`make` 等）不碰。
- 别名导入 `import h "net/http"` 支持。
- 小写形式需按 Go 真实名字照抄驼峰（`Itoa` 写 `itoa`，不能写 `itoA`）；全大写写法无此约束。

### 4.1 大小写按 import 来源分流（本地 GX 模块严格大小写）

上面的 `upperFirst` 规则只针对**外部 Go 包**。`import` 命中项目内另一组 `.gx` 时走另一套语义：

| 来源 | 判定 | selector / 字段还原 |
|---|---|---|
| 外部 Go 包 | 路径不是本地 `.gx`（或 `-prefer go`） | 小写形式机械 `upperFirst`，兼容旧写法 |
| 本地 GX 模块 | 路径命中项目内某组 `.gx` | **严格查被导入方 `pub` 导出表**，不猜测 |

本地 GX 模块：`util.add(...)` → 查导出表 `add→Add` → `util.Add(...)`；写错大小写 `util.ADD(...)` 不改产物，GX 检查器报 `import-case: 符号 "ADD" 大小写错误：包 … 导出的是 "Add"`（带源码坐标），struct 字段写错报 `import-field-case`。诊断由 `gox check -root` / `gox build`（项目模式）与 LSP 直接报出，无需等 `go build`。用 `gox build <entry.gx> -root <项目根>` 启用项目模式（模块路径从 `<root>/go.mod` 读取，缺失回退 `-module`）；同名时默认本地 GX 优先，`-prefer go` 切到 Go 来源。可运行示例见 [`examples/crossfile/`](examples/crossfile/)，权威定义见 [`docs/language-spec.md`](docs/language-spec.md) §4.1 / §13。

## 5. 集合链式调用

`[]T` **按需提升**为 `list.List[T]`，直接获得链式方法。依赖 **Go 1.27 泛型方法**，`Map`/`Reduce` 可换型，回调是原生闭包、原样透传。

```gx
nums := []int{1, 2, 3, 4, 5, 6}
labels := nums.map(strconv.itoa).filter(func(s string) bool { return len(s) == 1 })
total := nums.filter(even).reduce(0, func(acc, x int) int { return acc + x })
```

- `List[T]` 与 `[]T` 底层相同，可双向赋值；标准库返回的 `[]T` 也能用方法。
- **不误伤**：数组 `[3]T`、索引 `a[i]`、切片表达式 `a[1:2]`、`map[K]V`、`Foo[T]` 都不是切片类型形态，不会被提升。
- 用 `-module` 指定运行时 import 路径（默认 `github.com/robertpanvip/gox-core` → `.../runtime/list`）。运行时见 [`runtime/list/`](runtime/list/)。
- **按需提升**：同一文件里出现 `.map` / `.filter` / `.reduce` 链式调用时才把 `[]T` 提升为 `list.List[T]`；没有链式调用的文件 `[]T` 原样保留（避免污染函数签名、凭空引入 runtime/list 依赖）。`gx:nocollections` 注释可整文件强制跳过集合变换。

## 6. is 类型守卫

`if (x is T) { … }` 判断接口值 `x` 的动态类型是否为 `T`，成立时**块内 `x` 自动窄化为 `T`**，可直接按 `T` 使用。转译为 Go 原生 comma-ok 断言 + 块首 shadow，零运行时魔法。

```gx
var x any = float64(3.5)
if (x is float64) {
    fmt.println(x + 1.5)   // 此处 x 是 float64，可直接运算
}
// → if __v, __ok := x.(float64); __ok { x := __v; fmt.println(x + 1.5) }
```

- `is` 不是全局关键字，仅在 if 守卫模式中识别；作普通变量名不受影响。
- 支持 `if (x is T)` 与 `if x is T` 两种写法；`T` 支持任意 Go 类型（`int`、`[]int`、`*T`、`pkg.Type`、`map[K]V` 等）。
- 支持 `else if` 链与嵌套。`else` 分支对联合类型做**排除法收窄**：`x: A|B` 经 `if x is A` 后，`else` 内 `x` 自动窄化为 `B`（注入 `x := x.(B)`）；仅当剩余为单一具体类型时注入，剩余仍是联合（如 `A|B|C` 只守卫 A）则不注入。
- **限制**：被守卫者须为简单标识符且静态类型是接口（如 `any`）——`x.(T)` 要求接口，否则生成的 Go 编译不过（转译器不做类型检查）；暂不支持 `obj.field` 作被守卫者、复合条件 `x is T && y`。

## 7. 联合类型

类型位置的 `A | B | C` 被**擦除为 `any`**，配合 is 守卫在分支内窄化为具体类型。这是一项「弱联合」语法糖——Go 侧没有原生联合类型，擦除后由 is 守卫承担运行时类型判断。

```gx
pub func describe(v int | string | bool) string {
    if (v is int)     { return fmt.sprint("int:", v+100) }
    if (v is string)  { return fmt.sprint("str:", v) }
    return "other"
}
type Num = int | float64   // → type Num = any
```

- 支持位置：`var`/`const`/`type` 声明（含分组）、函数参数/返回值/接收者、struct 字段。
- 成员可为任意 Go 类型：`int`、`pkg.Type`、`[]T`、`*T`、`map[K]V`、`Foo[T]` 等。
- 消歧：`|` 仅在类型标注位置视为联合；函数体的位运算 `a | b`、`var x = a|b`（无类型初始化）不受影响。

**参数运行时守卫**：函数参数声明为联合类型时，入口会自动插入 `switch v.(type)` 检查——动态类型不在成员列表内立即 `panic`，把弱联合的契约从「静默错误」变成「显式失败」：

```go
// 上述 describe 生成的 Go（守卫 + is 窄化）
func Describe(v any) string {
    switch v.(type) {
    case int, string, bool:
    default:
        panic("gx: describe: v expects int|string|bool, got a non-matching type")
    }
    // ... 原有 is 守卫窄化代码
}
```

- 守卫只加在**函数参数**的联合上；局部变量/类型别名/只有返回值的联合仅擦除，不插守卫（无入口可检查）。
- panic 消息含函数名、参数名与期望类型，不打印实际类型（避免引入 `fmt` 依赖）。
- **限制（务必知晓）**：
  - **参数守卫在运行时**——静态传错类型由下一节的 `gox check` 拦，绕过检查直接编译时调用时立即 panic；
  - `any` 上不能直接运算，须先 is 守卫窄化；
  - 不处理 interface/struct 内联、函数类型签名内部、以及「嵌套联合」（`[]int|string` 按 Go 优先级解析为 `([]int)|string`，整段擦除）。
- 若需要真正的编译期类型安全，后续可升级为泛型约束方案（`[T int|string]`）。

## 8. 参数默认值

函数参数可写 `= 默认值`，采用 **TS 语义**：调用点按缺失的**尾部参数**补全默认值。关键区别是「未传」用默认值、「显式传零值」用零值——Go 原生零值无法替代这一点。

```gx
func greet(name string = "world", times int = 2) string {
    out := ""
    for i := 0; i < times; i++ { out += name + " " }
    return out
}
// greet()          → greet("world", 2)
// greet("gx")      → greet("gx", 2)
// greet("gx", 1)   → 原样
// greet("", 1)     → 原样（显式空串不被默认值覆盖）
```

- 声明处默认值被剥离，生成干净的 Go 签名；调用点补全发生在类型分析之后、联合擦除之前，默认值表达式仍流经全部语法糖变换（可含外部符号调用、模板、联合等）。
- **限制**：只补全尾部连续缺失参数（中间无默认值的参数不补）；仅顶层函数调用匹配，方法调用 `obj.f()` 不补（避免同名误伤）；同名局部遮蔽/函数值间接调用不补。

## 9. Lambda 表达式

最简箭头 `params => expr` 编译为 Go 函数字面量。参数与返回类型由转译器推断：

```gx
double := x => x * 2          // func(x int) int { return x*2 }
isBig := x => x > 10          // func(x int) bool { return x>10 }
add := (a int, b int) => a+b  // 显式参数类型
answer := () => 42            // func() int { return 42 }
apply(x => x + 1, 41)         // 函数实参：从形参签名推断
xs.map(x => x * 2)            // 集合回调：从元素类型推断
```

**类型推断来源**（优先级从高到低）：参数显式标注 → 上下文函数类型（`func(int) int` 形参 / 变量类型标注）→ 集合回调元素类型 → 表达式反推（数值字面量→`int`、比较→`bool`、`len`→`int`、字符串→`string`）。

- 推断不出时降级 `any`（联合参数也擦除为 `any`），仍产出合法 Go。
- 只能写**单表达式** body（`=>` 后一个表达式）；多语句体请写原生 `func(...) T { ... }`。

## 10. 模板字符串

反引号内含 `${...}` 插值时识别为模板字符串，编译为**字符串拼接**（`fmt.Sprint`），静态段自动转义。`fmt` 由 ImportManager 统一托管：源码已导入则复用别名，否则自动注入。

```gx
name := "gx"; score := 95
msg := `hello ${name}, score=${score}`   // "hello " + fmt.Sprint(name) + ", score=" + fmt.Sprint(score)
```

- 无插值的反引号串仍是 Go 原生 raw string，原样输出。
- 插值内是完整表达式，可含外部符号调用、集合链式、嵌套字面量；花括号深度与字符串/反引号内的 `}` 会被正确跳过。
- **限制**：暂不处理 `\${` 转义。

## 11. 对象字面量

`{ name: "x", age: 1 }` 编译为 Go 匿名结构体字面量。两种情况：

**无期望类型**（如 `p := {...}`）：从字段值反推类型（`"x"`→`string`、`1`→`int`、`3.5`→`float64`、`true`→`bool`、嵌套 `{...}`→嵌套匿名 struct、推断不出→`any`），生成匿名结构体：

```gx
p := { name: "x", age: 1, ok: true }
// → p := struct{ name string; age int; ok bool }{ name: "x", age: 1, ok: true }
```

**有期望类型**（明确标注了参数/返回/变量类型的上下文）：省略结构体类型名，由期望类型补全并校验字段：

```gx
type Point struct { name string; age int }
var p Point = { name: "x", age: 1 }   // → var p Point = Point{ name: "x", age: 1 }
f({ name: "x", age: 1 })              // f(p Point) → f(Point{...})
p = { name: "x", age: 1 }             // 赋值：按 p 的声明类型补全
func make() Point { return { name: "x", age: 1 } }  // 按返回类型补全
```

- 校验：字段名未知、缺失字段、值类型不兼容均报**编译错误**（带 GX 源码坐标）。
- 无类型常量按 Go 可赋值规则放宽（整数字面量可赋给整数/浮点族）。
- **期望类型为 `any` / `interface{}` 时不补全**：这类类型不携带字段结构，`any{...}` 是非法 Go，故按匿名结构体处理（如 `func make() any { return { name: "x" } }` → `return struct{ name string }{ name: "x" }`）。
- 支持嵌套对象字面量（由内向外逐层补全）。

## 12. 对象解构

`{ name, age } := p` / `var { name, age } = p` 把结构体字段解构为同名的局部变量，逐字段生成 Go 声明：

```gx
type Student struct { name string; age int; city string }
var p Student = { name: "x", age: 1, city: "SZ" }
{ name, age } := p        // → name := p.name; age := p.age
var { name, city } = q    // → var name = q.name; var city = q.city
```

- **类型检查**：右值类型可从本文件推断时（具名 struct 或匿名 struct 字面量），每个解构字段必须真实存在，否则报**编译错误**（带 GX 坐标）。
- **构造后立刻解构**：构造侧字段集 S₁ 由对象字面量层校验，解构侧 S₂ 由本层校验，二者都是 `fields(T)` 的子集，故 `S₁ ∪ S₂ ⊆ fields(T)`。
- **右值类型未知**（如外部包函数返回）：宽松生成 `x.field`，字段存在性交给 Go 编译期检查。
- 复用 `var`/`:=` 语法，不引入新关键字；解构变量遵循 Go 的作用域与 `:=` 重声明规则。

## 13. Signal 响应式

`sig` 声明源信号，`Signal.computed` 派生只读信号，`Signal.effect` 注册副作用；依赖变化时 effect 自动重跑。底层是函数式 sig（`func(...T) T`：无参读、带参写）+ 依赖追踪运行时（`runtime/signal`）。

```gx
sig count = 0
func main() {
    let doubled = Signal.computed(() => count * 2)
    Signal.effect(() => println("count=", count))   // count 变化时自动重跑
    count = 5                                         // 写 → 触发 effect + computed 失效
    println(doubled)                                  // → 10（读自动加 ()）
}
```

降级为标准 Go：

```go
var count = Signal.New(0)
doubled := Signal.Computed(func() int { return count() * 2 })
Signal.Effect(func() { println("count=", count()) })
count(5)
println(doubled())
```

- **语法糖**：`sig n = v` → `var n = Signal.New(v)`；`let n = v` → `n := v`；sig 变量**读**自动补 `()`、**写**（`=`/`+=`/`++` 等）改写为调用式。
- **作用域安全**：selector `obj.count`、复合字段键 `{count: 1}`、struct 字段、函数参数、已显式调用 `count()` 均不误改。
- **依赖追踪**：`computed` 惰性缓存，`effect` 立即执行一次并在依赖变化时重跑，条件分支依赖会动态重建；运行时并发安全。
- `Signal` 作为运行时包名由 ImportManager 统一注入 `import Signal "<module>/runtime/signal"`，源码已用别名导入则复用。

## 14. Sourcemap / LSP / 编译检查

- 自带 `.gx ↔ .go` **双向精确位置映射**（`sourcemap` / `map-lookup`）。
- LSP：跳转 / 补全 / 悬停 / 文档符号 / **重命名**（枚举成员三种拼写派生新名）。
- 真实 `go build` 检查（`buildcheck`，可取消 + LRU），错误经 sourcemap **回投到 `.gx`**。

## 15. GX 类型检查（方案 B：AST + side table）

GX 把联合 `A|B` 擦除为 `any` 后，`go/types` 眼里只剩 `any`，**永远看不到联合契约被违反**。因此类型检查的主战场放在 desugar 之前的 GX 层——这正是 TS 对 JS 的关系：类型是本层的责任，`go build` 只兜底「降级代码是否合法」。

```
GX 源码 ─lex→ token ─Analyze→ side table（符号 / 联合 / 收窄，GX 坐标索引）
                                    │
                    desugar（擦除 A|B→any，is→comma-ok）
                                    ↓
                              Go 源码 ─go/parser→ 完整 AST
                                    ↓
              AST 节点 Go 坐标 ─sourcemap→ GX 坐标 ─查 side table→ GX 诊断
```

- **结构**用 `go/parser` 白拿（嵌套 / 作用域 / 控制流都现成），**类型语义**用我们自己的 side table，两者靠 sourcemap 坐标缝合，**不自己写 parser**。
- 诊断统一为 **GX 源码坐标**（不经回投），CLI 与 LSP 同源呈现。

运行 `gox check <file.gx>` 查看诊断；示例见 `examples/typecheck.gx`。

| 诊断码 | 规则 | 触发示例 |
|---|---|---|
| `union-assign` | 联合变量赋值的成员兼容性 | `var x int\|string = true` |
| `union-call-arg` | 函数调用实参落在联合参数内 | `f(true)` 而 `f(v int\|string)` |
| `union-return` | 返回值落在联合返回类型内 | `return true` 而函数返回 `int\|string` |
| `union-operand` | 联合参与运算前须 is 收窄 | `x+1` 而 x 仍是 `int\|string` |
| `non-exhaustive` | type switch / if-is 链的联合穷尽性 | 漏掉某成员的分支 |
| `union-member` | is 守卫目标不是联合成员 | `x is bool` 而 x 是 `int\|string` |
| `redundant-guard` | 已收窄类型上的重复守卫 | 嵌套 `if x is int { if x is int {} }` |

**类型兼容规则**（严格按 Go 可赋值语义，不是字符串比较）：
- **无类型常量**（字面量 / `const`）：`1` 可赋给 `int/int64/uint/float64` 等数值族，`3.5` 可赋给浮点族，`"x"` 可赋给 `string`；但负数（`-1`）不能赋给无符号类型；
- **具类型值**：必须精确匹配联合成员；
- **命名别名**：`type MyU = int|string` 会展开参与检查（含链式别名、循环检测）。
- **多值**：`x, y = true, false` 逐项检查；命名返回值 `func f() (v int|string)` 的赋值也检查。

**防误报原则**：右侧类型推断不出来（如未知函数调用、跨包 selector、struct 字段）一律放过；非联合变量交给 `go/types`；`any`/`unknown` 不做成员约束。跨包/方法调用按名字匹配会误判同名函数，故只检查本包直接调用。

**收窄规则**：
- **then 块**：注入 `x := __gx_v` shadow，`x` 窄化为守卫目标类型；块内未引用 `x` 时自动改用 `_` 绑定，避免未使用变量。
- **else 块**：对联合做排除法收窄——`x: A|B` 经 `if x is A` 后，`else` 内注入 `x := x.(B)`，`x` 窄化为剩余类型。仅当剩余是**单一具体类型**且块内确实引用了 `x` 时注入；剩余仍是联合（如 `A|B|C` 只守卫 A）、或块内未用到 `x` 时不注入。检查器与生成代码始终一致：能收窄则不报 `union-operand`，不能收窄而直接运算则报。
- **守卫后直线代码**：守卫链之后（非块内）的 `x` 不收窄，仍是原联合/any——要在块内使用。

**is 语法限制**：`is` 仅支持 `if x is T` 简单守卫形态。复合条件（如 `if x is int && x > 0`）不被改写，会在转译时报明确错误，而非静默产出非法 Go。

## 目录结构

```
gox-core/
├── cmd/
│   ├── gox/            CLI：build / init / run / mod / check / fmt / union / typeguard /
│   │                       jsx / pub / enum / collections / sourcemap / map-lookup / lsp-map / lsp / test
│   └── gox-lsp/        独立 LSP server 入口（stdin/stdout JSON-RPC）
├── pkg/                对外稳定 API
│   ├── compiler/       只读 AST 编译器：建树 / 语义分析 / 类型推断 / GX→Go 降级 / 诊断（文件按职责前缀分组，见下）
│   ├── syntaxapi/      中立公共契约：Pos/Token/Kind、Binding/Analyzer 接口、词法器、Format/Scan、LowerStyleObj 等
│   └── sourcemap/      双向位置映射（无业务依赖）
├── internal/           工具内部实现
│   ├── check/          GX 类型检查器：go/parser AST + side table + 7 类诊断规则
│   ├── lsp/            LSP 协议 / server / 诊断 / 符号映射 / 重命名
│   └── buildcheck/     真实 go build 检查（可取消 + LRU）
├── bindings/cabi/      C-ABI 共享库（供 IDEA 插件经 JNA 调用）
├── widgets/            预制控件库（button / input / card / icon 等，业务 JSX 只写语义）
├── text/ / cssbox/     文本排版与 CSS 盒模型相关实现
├── examples/           纯语言 .gx 示例（含 jsxscene.gx、router-app.gx、playground）与 testdata golden
├── docs/               设计与集成文档
└── runtime/            运行时组件
    ├── scene/          opcode 模板 + 常驻场景树 + 细粒度 Update（JSX 后端）
    ├── app/            窗口外壳 + Owner/Cleanup + 响应式重绘
    ├── signal/         Signal / Computed / Effect / Batch
    ├── router/         路由内核与转场动画（三端统一）
    └── list/           List[T] + 泛型 Map/Filter/Reduce 运行时
```

> 渲染后端（Skia / Rust / Web / GPU）已拆到 **gox-backend** 仓，命令行工具与平台示例在 **gox-sample** 仓，本仓不含这些目录。

分层：`pkg` 是对外稳定 API，`internal` 仅供本仓库 cmd 使用；IDEA 插件等前端通过 `bindings/cabi` 或直接 import `pkg` 接入，不碰 `internal`。

`pkg/compiler` 为单一 package（不拆子目录——AST 节点旁挂了语义/类型/JSX 旁挂类型，拆包会产生循环依赖），源码按职责用文件名前缀分组：

| 前缀 | 职责 | 代表文件 |
|---|---|---|
| `ast_*` | AST 节点定义与建树 | `ast.go`、`ast_parser_*.go`、`ast_printer.go` |
| `emit_*` | GX→Go 语义降级与编译入口 | `emit_core.go`、`emit_jsx*.go`、`emit_generate.go` |
| `analyze_*` | 语义查询层（实现 `syntaxapi.Analyzer`） | `analyze.go`、`analyze_query.go`、`analyze_type.go` |
| `infer_*` | 类型推断 | `infer.go`、`infer_lambda.go`、`infer_objlit.go` |
| `diagnose_*` | 诊断 | `diagnose.go`、`diagnose_more.go`、`diagnose_tree.go` |
| `jsx_*` | JSX 文本解析与元素模型 | `jsx_tree.go`、`jsx_elem.go` |

> **关于 emit 的"对齐"注释**：`emit_*` 中大批"对齐 syntax.transformXxx / compiler.transformXxx"注释，对齐的是 GX 语言的**语义降级规则**（信号读写、`?` 错误传播、JSX→scene opcode、默认值补全、解构、enum、类型守卫、集合链式调用、大小写还原等），是产物合法性/正确性的刚需，不是可与旧管线"字节风格对齐"而删掉的兼容代码。唯一依赖源码 token 下标的是少量临时变量名后缀（`__gx_err_<下标>` 等），其保留可让诊断映射回源码位置。

详细文档：[语言规范](docs/language-spec.md) · [架构](docs/architecture.md) · [后端架构（契约与拆分）](docs/backend-architecture.md) · [后端接入（host + 协议）](docs/backend-integration.md) · [桌面平台能力（platform 包）](docs/PLATFORM.md) · [JNA 集成](docs/CABI.md)

## 构建与使用

```bash
make build          # gox、gox-lsp、libgox.so（需 Go 1.27+）
make test           # 24 项转译自检 + go test ./...
make lsp-test       # LSP 单元测试 + 端到端脚本

gox build demo.gx                                 # 转译，默认在源码旁生成 demo.gx.go（-o 可显式覆盖）
gox build demo.gx -check -module example.com/app \
    -replace example.com/app=/path/to/runtime     # 转译 + 真实编译检查（错误回投 .gx）
gox run demo.gx                                   # 转译到临时目录并直接 go run（不污染源码树）
gox dist . -out ./dist -module example.com/app    # 源码 + 转译产物 + go.mod 整体外迁到独立目录
gox sourcemap demo.gx -o map.json                 # sourcemap
gox map-lookup -to-go map.json 5 16               # 位置正查
gox fmt demo.gx                                   # 格式化 JSX（输出到 stdout）
gox fmt -w ./examples                             # 递归格式化目录内 .gx 并写回
gox fmt -check demo.gx                            # CI 检查是否已格式化
gox lsp-map ./examples                            # 项目符号 JSON
gox lsp                                           # 启动 LSP
```

> **编译前端**：CLI（`gox`）、独立 LSP（`gox-lsp`）、C-ABI（`libgox.so`）统一走 `pkg/compiler` 的**只读 AST 编译器**（GoSource/SourceMap/Analysis 全部由 AST 生成，`compiler.AstAnalysis` 实现中立接口 `syntaxapi.Analyzer`）。阶段 D 起 `SetFrontend` 钩子与 `GOX_FRONTEND` 回退开关已彻底删除，生产调用点直接调用 `compiler.Compile*`；原 `pkg/frontast` 已更名为 `pkg/compiler`，旧 token 管线 `pkg/syntax` 已物理删除、全仓 import 清零。全仓生产代码零依赖旧包。

> **gxcore 语义引擎**：IDE/LSP 侧 `pkg/gxcore` 的语义查询已彻底重写为直接基于 compiler 树——删除自建 `ast.go`/`parse.go`、解析器结构测试与 benchmark，以 compiler 标识符叶的 `Node.Bind` 为唯一语义权威，经 `frontBindings` facade 与 `frontscan` 扫描 helper 服务声明/索引/符号表/控制流。NodeID = 标识符叶字节偏移 +1（0 留给 Null）。对外 API（`NewQuery`/`Definition`/`Hover`/`HoverByID`/`References`/`RenameTargetAt`、`Workspace` 同名方法、`Completion`/`SignatureAt`/`TypeDefinition`/`Implementations`）与 LSP 调用方保持不变；`Analyze` 退化为仅接收 `src`，位置行为测试与 goxlsp 对拍测试全绿。

> **点导入语义**：compiler `parseImport` 已把点导入 `import . "path"`（单条与分组）正确建成**单一 NImport**（含 `NIdent(".")` 别名叶 + `NLit` 路径叶），此前 `.` 作为 Operator 被兜底成散叶、路径另起节点致树破碎。gxcore 的点导入路径提取随之从源码 token 流扫描改为 `frontscan.frontDotImportPaths` 直接读 compiler 树——至此 gxcore 不再从 token 流扫声明结构，全部语义来自 AST。round-trip 字节无损，12 个点导入行为测试与 compiler 对拍全绿。

## Web Playground（单文件 / 内置 LSP）

`examples/playground` 是一个"用 GX 写 GX"的自举 playground：桌面（Rust/wgpu + winit）与网页（web+wasm）共用同一份 GX 场景树。

- **15 个可直接运行的示例**：sig 裸读、事件函数原值、For/getter、Style struct、computed+batch、条件分支、列表增删、enum、模板字符串、对象解构、联合类型、组件 props、EventContext、struct sig、集合链式。左侧切换即重新运行，预览区可点击交互。
- **单文件双击打开**：`examples/playground/web/playground.html` 内联了 wasm（gzip+base64）与全部前端代码，`file://` 直接打开，无需服务器。
- **无服务端 LSP**：GX 编译器 + 符号表编译进同一个 wasm，浏览器本地提供实时诊断、补全（`Ctrl+Space`）、悬停符号信息、定义跳转、格式化（`Shift+Alt+F`）。不启动语言服务器、不依赖 `go build`。
- **严格 TS 7 前端**：`examples/playground/web/src/main.ts` 全程零 `any`；LSP 浮层（诊断面板 / 补全列表 / hover tooltip）由前端渲染，语言逻辑全在 wasm。
- **构建前强制门禁**：`gen_samples.py` 对每个示例做 `gox fmt -check`、24 行限制、`gox build -check`（真实 Go 编译），全过才生成 `demos/*.go` 运行版包与 `app.gx` 元数据；任一失败立即中止，不写半成品。

```bash
cd examples/playground/web
bash build.sh        # 门禁 → 严格 TS → wasm → 单文件 playground.html
# 直接双击 playground.html，或：python3 -m http.server 8080
```

### JSX style 对象尾逗号（第 93 发修复）
`style={{ ... }}` 字面量对象支持本身完好（建树期 `parseJsxStyleObj` 旁挂 `StyleObj`、`compiler.LowerStyleObj` 降级为强类型 `scene.Style{...}`）。但对象**末尾多一个逗号**（`style={{ color: "red", }}`）时，`jsxSplitTopLevel` 会切出一个纯空白空段；`parseJsxStyleObj` 遇到空段 `colon<0` 直接 `return nil`，导致整段 `StyleObj` 旁挂失败，emitter 退回原文吐出 `return { ... }`（非法 Go、被语法闸门拦下）。对齐 `compiler.styleObjToTokens` 的「空段跳过（`firstSig<0` continue）」语义后修复。回归覆盖单行/多行/表达式值三种尾逗号形态，并对拍 `compiler.Compile` 产物合法性。

### 控制流块内 `return <JSX/>`（第 94 发修复）
独立 JSX 表达式本身早已支持（`return <div/>` 在函数体顶层正常降级为 `scene.Render`）。但嵌在 `if`/`for`/`switch` 块内时曾原样残留：根因是 `tryParseNamedCompositeLit` 在 if 条件解析期间把 `if true {` 的 `{`（then-block 起始）误判成具名复合字面量 `true{...}` 的开头，吞掉整个 body，使 body 内的 JSX token 作为普通叶子输出、绕过 `emitJsx`。纯 Go 语句下 token 原样输出看不出差异，直到 body 内出现 JSX 才暴露（真实触发于 `if i >= len(xs) { return <div/> }`）。修法：parser 加 `noNamedComposite` 标志，if 条件解析期间禁用具名复合字面量判定并用前值复位保证嵌套安全；条件里括号包裹的合法复合字面量 `(T{...})` 不受影响。回归覆盖 if/else/else-if/嵌套 if/for/switch 内 return JSX + 条件复合字面量，全部对拍 compiler 且产物合法。gox-core AST 编译 44→49/50。

### 函数签名作为类型不再吞掉后续声明（第 95 发修复）
`widgets/nav.gx` 曾报两条语法诊断（`expected declaration, found pub` / `illegal character '?'`），表象是 `pub func Segmented` 的 `pub` 与 `width?={...}` 原样残留。真实根因与 pub/JSX 无关：`parseFuncLit` 在解析 `func(params) results` 时把结果**逐叶吞到下一个 `{`**，于是 `builders := make([]func() *scene.Instance, len(panels))` 里的**函数类型** `func() *scene.Instance` 越过 `,`，把 `len(panels))` 及后续 `for ... {` 当成自己的函数体吞掉，导致 Tabs 函数体不闭合、吞掉整个文件后半部分，Segmented 因此没能建成 `NFunc` 节点、其 token 作为散叶子原样输出。修法：`parseFuncLit` 精确解析签名的一个结果（括号结果列表或单个类型，到类型边界即停），再按签名后是否紧跟 `{` 分派——有 body 建 `NFuncLit`，无 body 建 `NFuncType`（不消费 body）。union guard 参数仍由 `parseParenGroup` 保留，round-trip 无损。回归覆盖 `make([]func() T, n)` 的指针/标识符结果、后接块语句三类，断言后续顶层声明不被吞、产物与 compiler 对拍且为合法 Go。gox-core AST 编译 49→**50/50**。

### Fragment 直接带 if 指令（第 96 发修复）
JSX 内 `if cond { <X/> } else { <Y/> }` 控制块在 AST 前端不降级，需改成 if 指令。但「分支无元素壳」的场景（`if c { {expr} }`）此前只能用 `<div if={}>` 包裹，多一层 DOM。本发让**空名 Fragment 直接带 if/else-if/else 指令**：`< if={cond}>{expr}</>< else>{expr2}</>`。修复四处：① lexer 把 `<` + 水平空白 + 属性名识别为 JSX 起始（比较运算 `a < b` 由 `prevCanEndExpr` 挡下不误判）；② `skipElement/skipChildren` 按闭标签名匹配父元素，内层 `</>` 不再提前闭合外层元素；③ `parseChildren`（compiler + AST）把空名带属性开标签当子元素；④ emit 把空名 Fragment 当**透明容器**（不产 OpElem/OpClose），分支子树直接挂在条件 `#frag` 下，与原生控制块产物同构、零额外 DOM。新增 `fragment_if_test.go` 覆盖 if-else / else-if / 嵌套 Fragment / 比较运算消歧，compiler 与 AST 对拍一致。gox-sample 两个 app.gx 的 JSX 控制块据此改为 if 指令，产物 opcode 与改前**完全等价**。

> 遗留：`widgets/nav.gx` 与 gox-sample 两个 app.gx 均已修复，gox-core 50/50、gox-sample 正式产物全部通过 AST 编译。

## 删除 pkg/syntax 分阶段计划（✅ 已完成）

目标：生产路径已全走 `pkg/compiler` 只读 AST 前端，`pkg/syntax` 的 desugar/emit 管线成为死代码。分阶段拆除，每阶段独立提交、可回滚。顺序 A→B→C→D→E→F 不可颠倒（D 依赖 B 的语义接管、C 先于 D 否则 compiler 先崩）。**A→F 全部完成，`pkg/syntax` 已物理删除，全仓 import 清零。**

- [x] **阶段 A**：新建 `pkg/syntaxapi` 中立包，承载词法数据类型（Kind/Pos/Token）+ 纯语义数据（Type/Symbol/NarrowFact/Guard/ElseShadow/GXDiagnostic/FuncSig）+ UTF 位置编码；`syntax` 用类型别名/转发函数过渡，全仓零改动。`Token.is`/`Pos.valid` 随类型迁入改为导出 `Is`/`Valid`，syntax 包内 141 处调用点机械适配。全仓 build/test 绿。
- [x] **阶段 B**：语义层 AST 化——compiler 建 `AstAnalysis` 实现 `syntaxapi.Analyzer` 接口，语义全部来自只读 AST（`Node.Bind` / `infer` / `FuncView` / `NTypeGuard` / `Diagnose`），不再走 token 流。用阶段 0 契约快照对拍旧 `syntax.Analysis`：核心消费面（FuncSig/FuncSigAtGx/TypeAtGx/NamedType/Guard/Else/Diag）逐字严格相等，函数签名归一化旧 `params=[package]` bug 后相等，类型/符号要求 AST 只增强不减弱（如 `x:unknown`→`x:int`、`sig count:Signal[int]`）。补齐 union-member / infer-return-mismatch 两条诊断。8 个契约 case 全绿。生产切换（接口化 Result.Analysis + 删除 SetFrontend 钩子）并入阶段 D 统一处理。
- [x] **阶段 C**：词法器搬入 syntaxapi——`lexer.go` 全文（Lexer/New/AllTokens/next/multiOps）+ JSX 原文扫描方法链（scanJSX/skipElement/skipChildren/skipJSXValue/skipBalanced 等，原 jsx.go 前半段）+ `scanUnterminated`（导出为 `ScanUnterminated`）整体迁入 `pkg/syntaxapi/lexer.go`；新增 `lexer_parity_test.go` 对拍锁定两版逐 token/逐字段（Kind/Text/Pos/Skip/IsGen/NoLower/EOF）严格等价，覆盖运算符/数字/注释/字符串/模板/JSX/空名 Fragment/带指令 Fragment/CRLF/中文/未闭合形态等 19 例。compiler 与 gxcore 的 17 处生产/测试 `syntax.New()` 调用点改指 `syntaxapi.New`（`syntax.Token= syntaxapi.Token` 别名，消费方零改动）；`question_test.go` 随之移除未用 syntax import。syntax 包保留同名词法器副本至阶段 F 物理删除，期间两版对拍守门。全仓 build / test / vet / js-wasm 交叉编译绿（internal/lsp 的 `TestSpecEditorCapabilities/§1` 为既有偶发共享状态失败，基线 -count=3 同样复现，与本次改动无关）。
- [x] **阶段 D**（已完成）：全仓调用点去壳；彻底删除 `SetFrontend` 钩子与 `GOX_FRONTEND=compiler/token/legacy` 回退开关（决策：彻底删除）。
  - [x] **D-1 接口化 Analysis**：`syntax.Result.Analysis` / `compiler.CompileResult.Analysis` / `module.CompiledFile.Analysis` / `internal/check.Checker.an` 从 `*syntax.Analysis` 改为中立接口 `syntaxapi.Analyzer`；下游 4 类方法调用（Diagnostics/FuncSig/FuncSigAtGx/NamedType/TypeAtGx/GuardAt/MergeDiags）全在接口面内，`res.Analysis == nil` 判断因生产路径恒非 nil 而语义不变。全仓 build/test 绿。
  - [x] **D-2 生产语义层切 AstAnalysis**：`CompileWithProjectContracts` 的 Analysis 从 `syntax.AnalyzeSemantics(src)`（token 语义层）改为 `NewAstAnalysisFromTree(root, src)`（阶段 B 的 AST 语义层），同一棵只读树同时供语义查询/代码生成/诊断。契约对拍 + 15 个 examples 产物**逐字节一致**（基线 HEAD 对照），全量测试绿。关键前提：`AstAnalysis.collectDiagnostics` 已内建 `Diagnose(root)` 全部诊断，钩子里的 `MergeDiags(ext)` 自此冗余。
  - [x] **D-3 删钩子与回退开关**：删 `GOX_FRONTEND` 回退开关、`SetFrontend`/`FrontendInstalled`/`CompileWithoutFrontend`/`CompileFrontend` 钩子（`pkg/syntax/frontend.go` 物理删除），生产调用点去壳改指 compiler。补齐 4 类行为差：模板字符串重复 `import "fmt"`、跨文件 import-case/import-field-case 诊断、InvalidGo 源码语义闸门错误（stranded-is）与产物非法的区分、enum 补全 sourcemap 点号定位鲁棒性。全仓 build/test(34 包)/vet/wasm 交叉编译绿，15 examples 产物与 D-2 基线逐字节一致。
- [x] **阶段 E**（已完成）：把 syntax 对外能力迁入中立包 `pkg/syntaxapi`，**生产代码对 `pkg/syntax` 的 import 已清零**。
  - [x] **E-1 词法载体与纯数据载体**：`Token`/`Kind`/`Pos`/`Binding`/`BindingKind`/`Bk*`/`BindScope`/`ScopeKind`/`FuncSigRaw`/`ImportInfo`/`ContractSnapshot` 等迁入 syntaxapi，syntax 侧改类型别名/转发函数过渡；`Binding.setVisibleFrom` 改包级函数解除方法羁绊。全仓 build/test 绿。
  - [x] **E-2 Format/JSX 文本解析器**：`Format` 与独立 JSX 文本解析器（jsxParser/jsxNode/jsxCond 等）整体迁入 syntaxapi，`syntax.Format` 改转发。50 个真实 GX 文件 + 12 个 format 用例零差异。
  - [x] **E-3 Scan 系列 + 契约快照**：`ParseErrorPos`/`ScanPackageName`/`ScanImports`/`ScanExports` 迁入 syntaxapi；`ScanPackageContracts` 用 compiler AST 重写为 `compiler.ScanPackageContracts`（返回 `*syntaxapi.ContractSnapshot`），契约参数 API 快照化。50 真实 GX + 边界 case、widget/popover 跨文件产物零差异。
  - [x] **E-4 LowerStyleObj/ExternalMethodParamType + stage AST 化**：`LowerStyleObj`/`ExternalMethodParamType` 迁入 syntaxapi；cmd/gox 的 `CompileStage` 从 token 阶段 dump 改为 compiler AST dump + Go 产物。73 个 style 场景零差异，examples/widgets 产物零差异，全仓 build/test/vet/wasm 绿。
  - [x] **E-5 测试迁移 + compiler 能力补齐**：把全部功能测试从 `syntax.Compile*` 切到 `compiler.Compile*`，暴露并修复 compiler 相对 token 管线的真实能力缺口：多返回值括号 `(int, string)`、lambda 函数类型参数 `func(x int) int`、裸对象字面量字段类型反推生成匿名 struct、信号 `count++` → `count(count()+1)` 降级、错误传播返回补零值 `return "", err`、多行调用尾逗号、JSX body 级 `if/else` 条件块解析、块作用域遮蔽符号查找（符号携带真实 ScopeFrom/To）、嵌套联合别名扁平化。全部以 spec/行为测试为准绳，不改断言。全仓 build/test 绿。
- [x] **阶段 F**：物理删除 `pkg/syntax`（131 个文件），删除迁移期对拍测试脚手架（analysis/astanalysis 契约对拍 + golden、lexer parity），改指已迁入 syntaxapi/compiler 的等价入口。**全仓 import syntax 清零**，build/test(34 包)/vet/wasm 绿，examples/gox-sample 产物验证。
