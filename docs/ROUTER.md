# 路由与转场动画（gxrouter）

GoX 的三端统一路由内核，位于 `runtime/router`。纯 runtime 包，不依赖任何具体后端；
页切换用 `scene.OpDynComp`（动态组件插槽），转场用 signal 驱动的 opacity，与
`handle.render` 的响应式接线无缝对接。

完整可运行示例见 `examples/router-app.gx`。

## 设计要点

| 关注点 | 实现 |
|---|---|
| 页切换 | `OpDynComp` 按模板身份比较：同模板复用（保局部状态、参数保鲜）、异模板销毁重建 |
| 参数保鲜 | `r.Param("id")()` 返回响应式 getter，`/user/1 → /user/2` 同模板切换时叶子更新 |
| 历史栈 | `Navigate` 压栈（丢弃前进记录）、`Back`/`Forward`、`Replace`、`History` |
| 模式匹配 | `/user/:id` 命名参数 + `?q=v` 查询串；首个匹配生效，未匹配渲染 404 |
| 转场 | 稳定包装节点的 `opacity`/`transition` props，Web 用 CSS 原生插值、Skia/Rust 用 Animator 插值 |

## 快速开始

```go
import (
    app "github.com/robertpanvip/gox-core/runtime/app"
    "github.com/robertpanvip/gox-core/runtime/router"
)

func main() {
    r := router.New(router.WithTransition(router.Fade(200 * time.Millisecond)))
    r.Register("/",       Home)
    r.Register("/about",  About)
    r.Register("/user/:id", User)

    // 注入后端 → render 建树 → run 主循环；render 返回 *App
    handle := app.use(app.HeadlessBackend())
    app, err := handle.render(() => r.View(), {title: "Demo", width: 800, height: 600})
    if err != nil { panic(err) }
    defer handle.close()

    // 用平台帧时钟驱动转场（Web rAF / Rust 帧循环 / Skia 宿主重绘）
    r.SetFrameScheduler(app.RouterFrames())
    handle.run()
}

// 页面签名：func(r *router.Router) *scene.Instance
func User(r *router.Router) *scene.Instance {
    id := r.Param("id")  // 响应式 getter，必须写 id() 读值
    return /* JSX: <div>User {id()}</div> */
}
```

> 参数必须用 `r.Param(key)()` 读，不能用构造时的静态快照——`OpDynComp` 在同模板
> 切换时复用旧子树，只有经由 signal 读取的值才会更新。

## API

### 路由器

| 方法 | 作用 |
|---|---|
| `New(opts...)` | 创建；`WithInitialPath` / `WithTransition` 定制 |
| `Register(pattern, view)` | 注册路由，`pattern` 支持 `:param` 命名段 |
| `View() *scene.Instance` | 路由根实例，供 `handle.render` 的 build 返回 |
| `Navigate(path)` / `Replace(path)` | 导航压栈 / 替换当前项 |
| `Back() bool` / `Forward() bool` | 回退 / 前进，返回是否发生切换 |
| `CanBack()` / `CanForward()` / `History()` | 历史栈查询 |
| `Current()` / `Params()` / `Param(key)` | 当前路径 / 参数快照 / 响应式参数 getter |
| `SetTransition(t)` / `TransitionConfig()` | 运行时改转场配置 |
| `SetFrameScheduler(s)` | 注入帧调度器（用 `app.RouterFrames()`） |

### 转场

| 构造 | 效果 | 三端支持 |
|---|---|---|
| `NoTransition()` | 直接切页 | 全端 |
| `Fade(d)` | opacity 0→1 淡入 | Web / Skia / Rust 全端一致生效 |
| `Slide(d, dir)` | 位移 + 淡入 | Web 原生 transform 落地；Skia/Rust 的 transform 尚未接入绘制，自动降级为 fade |
| `Sample(p, easing)` | 纯采样函数（linear / ease-in / ease-out / ease-in-out），可独立测试 | — |

### 透明度作用域（Scope）

转场 opacity 写到哪一层由 `Transition.Scope` 决定，两种模式**互斥、择一使用**：

| Scope | 写入位置 | 依赖 | 适用 |
|---|---|---|---|
| `ScopeGroup`（默认） | 稳定包装节点的 `opacity` | 后端实现 CSS opacity **组语义**（祖先 opacity 作用于整棵子树） | Web（原生）/ Skia / Rust，正解 |
| `ScopeSubtree` | 切页后把 opacity 写到页面子树每个节点，包装节点保持 1 | 不依赖组透明度 | 未实现组透明度的第三方/未来后端兜底 |

```go
// 显式选择子树广播（一般无需设置，默认 group 即可）
r := router.New(router.WithTransition(
    router.Fade(300 * time.Millisecond).WithScope(router.ScopeSubtree),
))
```

> 同一个 Router 实例只有一个 Scope，不会两种写入叠加，因此不存在 opacity 相乘
> （过淡）问题。三端渲染层均已实现组透明度，常规场景用默认 `ScopeGroup` 即可。

## 转场实现原理

`r.View()` 返回的实例是一个稳定包装节点（`<div>`，带 `opacity` + `transition` 动态
属性），内部挂 `OpDynComp` 当前页。切页时：

1. `pathSig` / `paramsSig` 写入 → `OpDynComp` effect 切页（signal 变化自动触发重绘）。
2. `transitionDriver.play()` 把 `opacitySig` 置 0，下一帧推回 1。
3. 包装节点 ID 稳定（不随切页重建），后端据此插值：
   - **Web**：`transition: opacity 200ms ease-out` 由 CSS 合成器插值，不占 JS/RAF。
   - **Skia**：`Animator` 按节点 ID 记录 opacity 目标，逐帧插值（`numericProps` 含 opacity）。
   - **Rust**：`style.rs::Animator` 同构插值，动画期间 `needs_continuous_redraw` 保持重绘。

注入 `app.RouterFrames()` 后，转场走平台真实帧时钟（rAF / Choreographer / vsync），
在 UI 线程推进；未注入时用短定时器只触发一次目标切换，插值交给后端。

**关键：桌面端的组透明度（CSS opacity 语义）。** CSS `opacity` 作用于元素**及其整棵
子树**，而不只是节点自身。早期 Skia/Rust 只把 opacity 当"节点自身绘制 alpha"，
router 写在无背景包装节点上的 fade 因此完全不可见（子树拿不到透明度）。现已修正：

- **Skia**：`opacity.go::applyGroupOpacity` 在绘制前遍历场景树，把有效 alpha
  （祖先累积 × 自身）临时写进每个节点 props，绘制后恢复；背景/边框/图片/渐变
  走 `parseStyle().opacity`，文本 `paintText`/`paintRichText` 补读了 alpha。
- **Rust**：`style.rs::apply_group_opacity` 在动画/伪状态处理后的临时树上做同样的
  累积写回，下游 shape/text 的 alpha 全部按组透明度绘制。

**原生转场验证**：`gox-backend/skia/demo` 用真实 Skia 桌面渲染栈、只改包装节点
opacity（不手动逐节点写），逐帧导出淡入序列——蓝色首页 → 纯白透明态 → 红色列表页
连同文字一起平滑淡入。产物见 `desktop-transition-native.gif` /
`desktop-transition-native-sequence.png`。这组图是"产品代码原生跑出来"的证据，
验证了路由转场与渲染层组透明度两端同时正确。

> `slide` 的 transform 目前只有 Web 端落地（Skia/Rust 解析了 transform 但未接入绘制），
> 因此在 Skia/Rust 上表现为 fade。这是当前渲染栈的能力边界，不是路由的缺陷。

## 测试

| 层 | 文件 | 覆盖 |
|---|---|---|
| 内核 | `runtime/router/router_test.go` | 注册/切页、命名+查询参数、历史栈、Replace、同模板参数保鲜、404、缓动采样、转场信号 |
| Skia | `gox-backend/skia/router_test.go` | 渲染切页（DrawLog 断言）、包装节点 opacity/transition 经 Animator 插值 |
| Web | `gox-backend/web/router_test.go` | memDriver 下包装节点 style 落地、切页文本更新 |
| Rust | `gox-backend/rust/go/router_test.go` | 全量帧携带 props、切页产生增量帧 |
