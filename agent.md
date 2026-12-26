# Gox 项目规则（给 AI Agent / 贡献者）

本文件是本项目的最高约定。**任何人在写 `.gx` 源码、示例、文档、README、演示代码时，都必须参照本项目自己设计的 GX 语法，而不是照搬生成后的 Go 写法。** 违反这条规则是本项目最典型的错误。

## 0. 一句话

Gox 是一个把 `.gx` 转译成标准 Go 的编译器。`.gx` = Go 语法 + 一组语法糖。你写的是 **GX 源码**，产出的是 **Go 代码**——两者写法不同，文档和示例必须展示前者。

- 语言规范权威来源：`docs/language-spec.md`（大小写来源分流见 §4.1、跨文件项目见 §13）
- 书写约定的活例子：`examples/lowerext.gx`（Go 来源「一律写小写」）
- 跨文件导入示例：`examples/crossfile/`（本地 GX 模块严格大小写，见下）
- 需要 Go **1.27+**（泛型方法）；`go.mod` 已声明 `toolchain go1.27.4`，默认 `GOTOOLCHAIN=auto` 会自动使用，无需手动设置

## 1. 最高规则：大小写按 import 来源分流（最重要）

> **大小写规则取决于符号来自哪里，先判来源再决定写法：**
>
> - **外部 Go 包**（`fmt`、`scene`、`app`、`http` 等）：标识符一律写小写，编译器在 selector 右侧机械 `upperFirst` 还原成 Go 导出名；全大写缩写（`URL`、`StatusOK`）直接写大写、原样保留。
> - **本地 GX 模块**（import 路径命中项目内另一组 `.gx`）：严格按被导入方 `pub` 声明的导出名书写——查被导入方的导出表，不猜。写小写源名（如 `util.add`）会查表还原成导出名（`util.Add`）；写错大小写（如 `util.ADD`）不改产物，由 GX 检查器报 `import-case` 诊断。
>
> **三个硬编码例外（两类来源都适用）**：Signal 语法糖前缀（大写 `Signal.` / 小写 `signal.` 均可，编译器统一还原）、`pub` 组件/类型名、以及被引用的类型名（如 `scene.Props` / `scene.Instance`）——类型名按 Go 真实拼写写，编译器原样保留。

设计选择分两层：对**外部 Go 包**不读符号表、不做类型推导，只对小写形式做机械首字母大写还原，行为完全可预测、零歧义；对**本地 GX 模块**则项目内可见 `.gx` 源码，能从被导入方的 `pub` 精确提取导出表，因此严格查表、写错即诊断。两者以 import 路径命中本地 `.gx` 与否自动分流（`-prefer go` 可强制按 Go 来源）。权威定义见 `docs/language-spec.md` §4.1 / §13。

| 你在 GX 里写 | 生成的 Go | 规则 |
|---|---|---|
| `fmt.println(...)` | `fmt.Println(...)` | 包级函数：小写书写，还原 |
| `strconv.itoa(v)` | `strconv.Itoa(v)` | 同上 |
| `req.method` / `u.path` | `req.Method` / `u.Path` | 结构体字段：小写书写，还原 |
| `r.URL` / `http.StatusOK` | 原样 | **全大写缩写写大写，原样保留** |
| `scene.get[T](props, "x")` | `scene.Get[T](...)` | runtime 符号：小写书写，还原 |
| `props scene.Props` / `*scene.Instance` | 原样 | **类型名按真实拼写大写开头**，编译器原样保留；不要写成小写 `scene.props`（那是值/字段，不是类型） |
| `view.bindReactive(Signal.effect)` | `view.BindReactive(signal.Effect)` | 底层 scene 实例方法：小写书写；Signal API 用语法糖前缀（`Signal.`/`signal.` 均可） |
| `app.use(backend)` + `handle.render(() => <App/>, cfg)` + `handle.run()` | `app.Use(backend)` 返回 `*app.Handle` + `Handle.Render(func() any {...}, app.WindowConfig{...})` + `Handle.Run()` | **唯一推荐入口**：use 收后端接口值，render 收建树函数（SolidJS 风格）+ 配置裸对象字面量，内部建根 Owner + 接线；旧入口 `app.open` / `app.openWith` 仅为兼容保留，不推荐使用 |
| `Signal.createRoot(...)` / `Signal.onCleanup(...)` | `signal.CreateRoot` / `signal.OnCleanup` | **Signal API 用语法糖前缀 + 小写成员名（`Signal.`/`signal.` 大小写均可，编译器统一还原）** |
| `Signal.computed(() => expr)` | `signal.Computed(func() T { return expr })` | **computed/回调首选箭头函数**（SolidJS 风格）；body 是单点 sig getter 时也能推断返回类型 |
| `pub func Stat(...)` | `func Stat(...)` | **组件名 `pub func` 大写开头** |
| `util.add(1, 2)`（util 是本地 GX 模块） | `util.Add(1, 2)` | **GX 来源**：严格查被导入方 `pub` 导出表（`add→Add`），不猜测；写 `util.ADD` 报 `import-case` 诊断且产物原样保留 |
| `model.box{value: 9}`（model 是本地 GX 模块） | `model.Box{Value: 9}` | **GX 字段**：查被导入方 `pub` 字段限定名导出表；写错大小写报 `import-field-case` 诊断 |
| `web.NewBackend()` / `app.HeadlessBackend()` | 原样 | **建议：构造函数写大写开头**（见 §1「建议」小节）；普通函数/方法名仍写小写还原 |

### 命名规范：符号种类决定大小写（全项目 / 组件库强制）

> **名字首字母大小写由「符号种类」决定，与「是否导出」无关；导出一律用 `pub`。**
> 这是本项目书写 `.gx` 的硬约定，组件库 `widgets/` 尤其要遵守。

| 符号种类 | 源码书写 | 导出 | 例子 |
|---|---|---|---|
| 结构体 / 接口 | 首字母大写 | `pub type` | `pub type panel struct{ … }` → `type Panel` |
| 枚举（类型名 + 成员常量） | 首字母大写 | `pub enum` | `pub enum Color { Red }` → `ColorRed` |
| 组件（返回 `*scene.Instance` 的函数） | 首字母大写 | `pub func` | `pub func Stat(…)` → `<Stat/>` |
| 常量 `const` | **允许保持大写** | `pub const` | `pub const MaxSize = 100` |
| 函数 / 方法 / 普通变量 | 一律小写开头 | `pub` 前缀 | `pub func greet()` → `Greet()`；`pub func (c T) open()` → `Open()` |

硬约束：

1. **函数、方法、普通变量一律小写开头**书写，导出靠 `pub`，不允许用大写开头代替 `pub`。编译器对小写形式做 `upperFirst` 还原。**`pub` 的位置**：函数/方法写在 `func` 关键字前（`pub func greet()`、`pub func (c T) open()`），struct 字段/interface 方法写在标识符前（`pub name string`、`pub open()`）；❌ 不要写 `func (c T) pub open()`（方法 pub 后置，虽侥幸能编译但非规范写法）。
2. **结构体、接口、枚举、组件必须大写开头**（组件首字母大写是 JSX 硬判定，也契合 Go 导出风格）。
3. **导出常量可以保持大写，但仍必须加 `pub`**——大写本身不进 GX 导出表，跨模块引用按 `pub` 精确还原；私有常量一律小写、不加 `pub`。
4. 私有符号一律小写、不加 `pub`（私有 enum 尤其不能写大写类型名，否则意外导出）。
   - **用户补充规则（type 例外）**：`type` 名一律大驼峰，含私有 `type`。在 `pubonly` 下私有大驼峰 `type` 会降级为 `p_Xxx`，不意外导出，与硬约束 4 的导出语义兼容；只有 `type` 享有此例外，私有 enum/变量/字段仍按小写书写。
5. 此约定与上面「大小写按 import 来源分流」不冲突：来源分流管的是**引用外部/本地符号**如何书写，本规范管的是**本文件声明**如何命名。
6. **冲突豁免**：GX 编译器按书写名维护全局 `nameCase`（pub 小写提升为大写、无 pub 大写降级为 `p_`），若某个 pub 字段/函数的小写书写名与同包已有的局部变量、参数、私有字段或方法同名，会污染后者的 Go 标识符或造成 Go 方法撞名；另外小写后恰为 Go 关键字（`type`）的字段也必须保留大驼峰。此类符号允许保留大驼峰书写以规避冲突（当前 `widgets/` 豁免清单：字段 `Type`/`Open`/`Icon`/`NodeID`/`X`/`Y`/`HitNodeID`/`SelStart`/`SelEnd`，函数 `DebugLastWindow`/`LineText`/`EffectiveCaret`/`CaretLeftPx`/`WindowedText`/`WindowedCaretPx`/`WindowedSelRange`/`CaretPickGlobal`）。除这些明确冲突外，`widgets/` 的 pub 字段、pub 普通函数/方法、具名组件一律按本规范书写。

**边界与例外**（务必遵守，否则会写出无法编译的示例）：

1. **多词符号只小写首字母，其余照抄 Go 拼写**：`bindReactive` → `BindReactive`、`getOwner` → `GetOwner`（不能写 `bindreactive`，那会生成 `Bindreactive`，拼错）。
2. **只写小写语法糖，禁止手写底层大写 API**：`Signal.computed` / `Signal.effect` / `Signal.createRoot` / `Signal.onCleanup` / `Signal.onMount` / `Signal.batch` / `Signal.getOwner` / `Signal.runWithOwner` 等一律以语法糖前缀 + **小写成员名**书写，编译器末尾还原成大写符号。**前缀大小写无关**：大写 `Signal.` 与小写 `signal.` 均为语法糖占位包名（编译器统一还原/注入 `import Signal "<module>/runtime/signal"`；若源码已 import runtime/signal 则按实际别名 rename）。底层大写构造器（`Signal.New` / `Signal.Computed` / `Signal.Effect` / `Signal.NewWithEquals` 等）是编译器内部 API，源码直接调用（任何前缀大小写）会被 no-raw-signal-api 拦下。源信号用 `sig n = v`，派生用 `signal.computed(...)`，副作用用 `signal.effect(...)`——用户无需感知 sig 与普通变量的区别。不要写裸 `computed(...)`（裸标识符不会被还原）；也不要为了自定义相等策略去写 `Signal.newWithEquals`（不从此层暴露）。作为函数值传递时写小写即可（如 `view.bindReactive(signal.effect)`）。生成产物统一是 `signal.XXX`（小写包名）。
3. **导出/私有只由 `pub` 决定，与名字大小写无关（默认 pubonly）**：加 `pub` 即导出（编译器首字母大写并登记到导出表），不加即私有。**大小写不再表示导出**：无 `pub` 的声明无论写成大写还是小写都不导出——写成大写的 `Foo`（无 `pub`）会在 emit 阶段统一降级为 `p_Foo`（小写原样 `foo→foo`，`pub foo→Foo`），因此 `type CardProps`（无 `pub`）生成的是私有的 `type p_CardProps`，不会意外导出。书写规范上，**只有组件函数名、枚举名、常量名、类型名用大写，其余（变量、字段含 sig、Props 字段）一律写小写**，可见性只靠 `pub` 区分（组件库已全量按此迁移）。跨文件导出表也只收 `pub` 符号。组件调用写 `<Stat/>`（组件名必须大写开头）；JSX 里首字母大写 = 组件、小写 = 原生 HTML 标签，这是硬编码判定，不能把组件写成小写标签。
4. **裸标识符不碰**：内置函数等裸标识符一律不改，不要给它们加大小写。
5. **回调用箭头函数**：`Signal.computed` / `Signal.effect` / `batch` / `onMount` / `onCleanup` / 集合回调（`map`/`filter`）等一律写箭头——单语句 `() => expr` / `x => expr`，多语句 `() => { stmt; stmt }`（花括号 body，生成 `func(){...}`），贴近 SolidJS/JS 习惯，别写 `func() T { return ... }`。编译器从 body 反推参数与返回类型，包括 `computed(() => count)` 单点 sig getter（裸写，从 sig 声明类型反查，不降级 `any`）；带参数的 `createRoot((o *Signal.owner) => { ... })` 保留显式类型标注。只有极少数需要显式多返回值的场合才用 `func` 字面量。
6. **本地 GX 模块严格大小写，别套 Go 的裸写约定**：对本地 `.gx` 模块（import 命中项目内 `.gx`），符号/字段大小写必须与被导入方 `pub` 导出名一致，不能像外部 Go 包那样"随便写小写等还原"。写小写源名（如 `util.add`）可查表还原；写错大小写（如 `util.ADD`、`model.box{VALUE:9}`）由检查器报 `import-case` / `import-field-case`，产物原样保留不改赌。用 `gox build <entry.gx> -root <项目根>` 或 `gox check <entry.gx> -root <项目根>` 触发项目模式；详见 `examples/crossfile/`。

### 建议：构造函数写大写开头

普通函数/方法名按上面的规则**写小写**交给编译器 `upperFirst` 还原；**构造函数（创建实例的入口）建议直接写大写开头**，编译器识别后原样保留，不再还原。

```gx
// ✅ 建议：构造函数大写开头，原样保留，可读性更好、一眼能看出是构造入口
app := app.use(web.NewBackend())      // 方法 use 小写（还原为 Use）；构造函数 NewBackend 大写原样
handle := app.use(app.HeadlessBackend())  // core 内置无头后端同理
```

- 这是**建议（风格约定），不是硬规则**：构造函数照旧写小写（如 `web.newBackend()`）编译器同样能还原成 `NewBackend`，产物一致、不会报错；只是可读性差一点，因此推荐大写。
- 与 §1「外部 Go 包一律写小写」不冲突：那条约束的对象是普通函数/方法名；构造函数是它的风格例外，编译器对「已是大写开头」的标识符一律原样保留。
- 类型名（如 `app.WindowConfig`）、Signal 语法糖前缀（`Signal.`/`signal.` 均可）、`pub` 组件名仍按上面的**硬规则**书写，不属于本建议范畴。

### 反面教材（本项目真实犯过的错，禁止重演）

```gx
// ❌ 错：底层 API 手写大写构造器（任何前缀大小写都会被拦）/ 组件小写 /
//      配置写全类型名 / 用 open/openWith 旧入口 / render 收已建好的树
Signal.createRoot(func(o *Signal.owner) { Signal.onCleanup(...) })
view.bindReactive(signal.New(1))
pub func stat(props scene.Props) *scene.Instance { ... }
app, _ := app.open(view, app.windowConfig{...})
app.bindReactive(signal.effect)
app.render(view)

// ✅ 对：Signal API 用语法糖前缀（Signal./signal. 大小写均可）+ 小写成员名；
//      pub 组件大写；配置用裸对象字面量；
//      统一用 use 入口，render 收建树函数（圆括号箭头）+ 配置，自带响应式与生命周期
signal.createRoot((o *Signal.owner) => { signal.onCleanup(() => { ... }) })
view.bindReactive(signal.effect)
pub func Stat(props scene.Props) *scene.Instance { ... }
handle := app.use(app.HeadlessBackend())
app, _ := handle.render(() => <div><Stat/></div>, { title: "Gox", width: 800 })
handle.run()
```

## 1.5 生成产物：.gx 是唯一事实源（widgets 等转译产物强制）

- `.gx` 转译出的 `.go` 文件由编译器生成并落盘，**禁止手工编辑**。产物头部带
  `// Code generated by gox from xxx.gx. DO NOT EDIT.` 声明。
- 要改产物行为，只能改同名 `.gx` 源码后运行 `gox build` 重新生成。
- CI / 提交前用 `gox verify <dir|file.gx>...` 做产物一致性闸门：重新转译并
  逐字节比对，漂移（手改 `.go`）、缺失（产物被删）、编译失败都会非零退出。
- 编译器对同一 `.gx` 恒产出逐字节相同的 `.go`（声明头无时间戳），这是
  verify 与产物 diff 审查有效的前提；任何破坏确定性的改动（如在头部加
  时间戳）都会让产物一致性闸门失效。
- 例外：`*_test.go`、`editor_export.go` 等手写 Go 文件不受此约束。

## 2. 必须优先使用 GX 自身的语法糖

示例和文档要体现 GX 的设计能力，不要把 GX 当成「小写版 Go」来写。十三项语法糖见 `docs/language-spec.md`，高频项：

| 语法糖 | GX 写法 | 要点 |
|---|---|---|
| pub 可见性 | `pub func greet()` / `pub type point` / `pub enum Color` | 声明处导出的开关；组件名也要大写开头如 `pub func Stat` |
| enum 枚举 | `pub enum Color { Red, Green, Blue }`，用 `ColorRed` | 导出枚举类型名/成员首字母大写；私有 enum（无 pub）即使写成大写也会降级为 `p_Status`/`p_StatusActive`/`parseStatus`，不会意外导出（但按书写规范私有 enum 建议小写） |
| 外部符号还原 | `http.newRequest(...)`、`fmt.sprintf(...)` | 小写书写，机械还原 |
| 集合链式 | `nums.map(fn).filter(fn).reduce(0, add)` | `[]T` 全局提升为 `list.List[T]`（Go 1.27 泛型方法） |
| 模板字符串 | `` `hi ${name}` `` | 编译为字符串拼接 |
| 参数默认值 | `func f(x int = 5)` | TS 语义，补尾部缺失参数 |
| Lambda | `x => x+1` | 单表达式 body；类型可推断 |
| 对象字面量 | `{ title: "Gox", n: 1 }` | 无期望类型→匿名 struct；有期望类型→补全具名类型并校验字段。作为外部包函数/方法实参时（如 `handle.render(() => <App/>, { title: ... })`，字段也小写），编译器用 `go list` + `go/parser` 读该包真实 Go 源码 AST 取参数类型并还原字段真实拼写（通用机制，非特判；失败则回退匿名 struct） |
| 对象解构 | `{ title, n } := cfg` | 纯标识符列表，逐字段生成赋值 |
| is 守卫 | `if (v is int) { ... }` | 块内窄化为具体类型 |
| 联合类型 | `v int \| string \| bool` | 擦除为 any + 入口守卫 |
| Signal 响应式 | `sig n = 0`、`n = 5`、`signal.computed(...)`、`signal.effect(...)` | 读自动补 `()`，写改写为 `n(v)`；**API 用语法糖前缀（`Signal.`/`signal.` 大小写均可）** |

## 3. Scene / 响应式 UI（scene 后端 + 四阶段增强）

JSX 统一走 scene 后端：编译期 opcode + 常驻场景树 + getter 保鲜 + 递归细粒度更新，不是 vdom diff（vdom 后端已移除）。

四阶段响应式增强的**源码写法**（详见 `docs/reactive-ui-roadmap.md`）：

```gx
// 阶段1：Owner / Cleanup / Effect 句柄（Signal API 用语法糖前缀，Signal./signal. 均可）
Signal.createRoot((o *Signal.owner) => {
    h := Signal.effect(() => {
        fmt.println(count)
        Signal.onCleanup(() => { /* 重跑前 / 销毁时 */ })
    })
    _ = h // h.dispose() 幂等
})

// 阶段2：条件分支（selector 读 sig，切换时销毁重建局部子树 Owner）
view := <div>
    if visible {
        <span>{count}</span>
    } else {
        <b>Hidden</b>
    }
</div>

// 阶段3：Keyed For（render 参数类型可从 each 元素推断，无需显式注解）
view := <ul>
    <For each={users} key={(u) => u.id}>
        {(u) => <li>{u.name}</li>}
    </For>
</ul>

// 阶段4：应用入口 use（收后端）+ render（收建树函数 + 配置，内部建根 Owner + 接线）+ run
// 配置用裸对象字面量，编译器从 handle.render 签名推断为 app.WindowConfig
handle := app.use(app.HeadlessBackend())
app, err := handle.render(() => <div>{...}</div>, { title: "Gox", width: 800 })
if err != nil { panic(err) }
defer handle.close()
handle.run()
Signal.batch(() => { count(5); visible(false) })
```

### 有状态组件（SolidJS 风格，推荐）

组件函数**只在建树时执行一次**，状态写在组件内部（不在 main 里），靠 sig + effect 保鲜；副作用用 `onMount` 启动、`onCleanup` 清理，二者归属 App 根 Owner，`app.close()` 时级联执行。完整可运行示例见 `examples/jsxapp-solid.gx`：

```gx
pub func Counter(props scene.Props) *scene.Instance {
    sig count = 0
    let doubled = Signal.computed(() => count * 2)
    Signal.effect(() => { fmt.println("tick", count, doubled) })
    stop := make(chan struct{})
    Signal.onMount(() => {
        go func() { /* 定时器里 count += 1 */ }()
    })
    Signal.onCleanup(() => { close(stop); fmt.println("unmounted") })
    return <div>{count} / {doubled}</div>
}
func main() {
    handle := app.use(app.HeadlessBackend())
    handle.render(() => <div><Counter/></div>, { title: "Solid", width: 2, height: 2 })   // 根 Owner 在此建立
    handle.run()                               // 进入事件循环
    handle.close()                             // 级联执行 Counter 的 onCleanup
}
```

约束：组件名大写开头（`pub func Counter` + `<Counter/>`）；**sig 读一律裸写**（`count * 2`、`if count >= 3`、`{count}`），编译器自动补 `()` 并建立依赖，不要手写 `count()`；`onCleanup/onMount` 必须写在组件函数体内（建树时注册到 Owner），不要在 effect 回调外提前调用。

约束：分支 selector 必须读 sig 才有响应式；`<For>` 必须提供 `key`；组件内 sig 要经 Props getter 传到叶子插槽才能在写入时更新；app 场景的响应式接线（叶子聚合 effect + 分支/列表结构重绘）全部封装在 `handle.render` 内部，源码无需手写 bindReactive；外部包方法的配置参数（如 `handle.render(() => <App/>, { ... })`）可直接写裸对象字面量——编译器从该包真实 Go 源码 AST 读取期望参数类型并补全（通用机制，见 `pkg/compiler/gosig.go`）。

## 4. 环境与命令

```bash
# go.mod 已声明 toolchain go1.27.4；GOTOOLCHAIN=auto（默认）会自动使用该工具链。
# 仅当你显式设为 local 时，才需自行把 go 升到 ≥ 1.27。

go build ./...                      # 全量编译
go test ./...                       # 全量测试（必须全绿）
gox build examples/xxx.gx -o main.go && go run .   # 端到端验证单个示例
```

修改编译器 / runtime 后：先 `go test ./...`，再用真实 `.gx` 端到端 `go run` 验证生成代码能编译运行。写文档示例时同理——**示例必须是你验证过能真实编译运行的小写 GX 写法**，不要凭空写 Go 大写 API。

## 5. 提交约定

- 分支：`feat/scene-app`
- 提交前确保 `go test ./...` 全绿、工作树无临时调试文件（如 `zz_*_test.go`）。
- 推送 `git push origin feat/scene-app`；GitHub 偶发 502，重试即可。
