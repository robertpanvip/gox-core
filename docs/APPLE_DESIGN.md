# Apple 风格设计系统（预制控件库视觉规范）

预制控件库 `widgets` 的视觉语言以 **Apple Human Interface Guidelines** 为参照，覆盖 macOS 桌面风格的明暗双主题。两个后端（Skia/Yoga、Rust/Taffy）共享同一套 `Node.Props` 样式协议，因此组件只描述语义与令牌，不绑定具体绘制后端。

> **色值快照**：2025-11-19 HIG（Liquid Glass 时代）。Apple 系统色在 2025-06-09 做过一次整体更新，本系统已跟进；对照与差距审计见 `docs/APPLE_DESIGN_GAP.md`。

## 1. 设计令牌（Design Tokens）

令牌定义分布在三个文件：

- `widgets/apple_theme.gx`：编译期系统色、圆角、控件高度、字号、阴影、间距标度。
- `widgets/theme.gx`：`Theme` 结构、`DarkTheme` / `LightTheme`、`SetTheme` / `UseToken` / `UseTone` / `ThemeProvider`。
- `widgets/tokens.gx`：给组件插槽使用的 `tk*` getter 快捷方式。

### 系统色（明暗双套 + 高对比）

2025-06 更新后的当前值（**勿再用 stale 的 `#007AFF`/`#FF3B30`/`#FF9500`**）：

| 语义 | 浅色 | 深色 | 浅色 IC | 深色 IC |
|---|---|---|---|---|
| 主强调 Blue | `#0088FF` | `#0091FF` | `#1E6EF4` | `#5CB8FF` |
| 成功 Green | `#34C759` | `#30D158` | `#008932` | `#4AD968` |
| 危险 Red | `#FF383C` | `#FF4245` | `#E9152D` | `#FF6165` |
| 警告 Orange | `#FF8D28` | `#FF9230` | `#C55300` | `#FFA056` |
| 紫 / 粉 / 靛 | `#CB30E0` / `#FF2D55` / `#6155F5` | `#DB34F2` / `#FF375F` / `#6D7CFF` | `#B02FC2` / `#E7124D` / `#564ADE` | `#EA8DFF` / `#FF8AC4` / `#A7AAFF` |
| Teal / Cyan | `#00C3D0` / `#00C0E8` | `#00D2E0` / `#3CD3FE` | `#008198` / `#007EAE` | `#3BDDEC` / `#6DD9FF` |
| 窗口底 | `#ffffff` | `#1e1e1e` | — | — |
| 分组底 | `#f2f2f7` | `#000000` | — | — |
| 卡片 / 抬升层 | `#ffffff` | `#2c2c2e` | — | — |
| 输入底 | `#ffffff` | `#1c1c1e` | — | — |
| 描边 | `#c6c6c8` | `#38383a` | — | — |
| 主文字 | `#1d1d1f` | `#f5f5f7` | — | — |
| 次文字 | `#6e6e73` | `#a1a1a6` | — | — |
| 三级文字 | `#75757f` | `#8e8e93` | — | — |

- **IC（Increased Contrast）**：HIG 要求每个色都有 light/dark/高对比三套。默认 tint 作小号文字在浅底对比度不足（蓝 3.52:1 < 4.5:1），≤17pt 彩色文字或高对比主题应改用 IC 值（约 4.5–4.6:1），或用 label 色。通过 `UseToken("accent-ic")` / `"success-ic"` / `"teal-ic"` 等读取；自定义 `Theme` 未配置 IC 时自动回退常规色。
- 次文字由旧 `#86868b`（白底 3.62:1，不达标）改为 `#6e6e73`（5.07:1）；三级文字同样调整为 ≥4.5:1。
- `tone` 名（primary/success/warning/danger/info/purple/pink/teal/cyan/indigo…）映射到当前主题的系统色；`teal` 与 `cyan` 是**两个独立颜色**（旧实现都错误地指向 cyan）。传 `#rrggbb` / `#rrggbbaa` 则原样使用。

### 材质角色（Liquid Glass 用法）

HIG 2025+ 的核心约束：**玻璃/材质只用于功能性浮层**（工具栏、导航栏、tab bar、popover、sheet），**内容层保持不透明**（卡片、列表行、背景）。玻璃有"受光边缘"（上下亮边、两侧暗），不是均匀描边；需要玻璃观感的内容卡片应是不透明的受光面，而非模糊玻璃。本框架没有 `backdrop-filter`，材质用半透明底色 + hairline 描边 + 柔和阴影近似，`AppleMaterialThin/Reg/Thick` 只应绑定到控制层/浮层角色，内容层用 `Panel`/`GroupedBg` 等不透明令牌。

受光边缘令牌（可用 `UseToken("glass-edge-top")` 等读取）：

| 令牌 | 值 | 用途 |
|---|---|---|
| `GlassEdgeTop` / `GlassEdgeBottom` | `#ffffff5c`（36% 白） | 顶部/底部亮缘，构成受光边缘 |
| `GlassEdgeSide` | `#ffffff14`（8% 白） | 两侧缘，近乎不可见（**不是均匀白边**） |
| `GlassSheen` | `#ffffff0a`（4% 白） | 玻璃内侧微弱反光 |
| `GlassDarkLine` | `#0000004d`（30% 黑） | 暗色玻璃外侧 hairline |
| `SurfaceLitTint` / `SurfaceLitTintL` | `#ffffff14` / `#0000000a` | 内容层不透明受光面 tint（叠在不透明底上，**无 backdrop-filter**） |

用法：控制层浮层用 `AppleMaterial*` + 上/下亮缘 + 两侧暗缘；内容层需要"玻璃观感"时用不透明 `Panel` 底 + `SurfaceLitTint` + 受光边缘，**不要**给内容卡片加半透明模糊。Reduce Transparency / Increased Contrast 下应去掉模糊和亮缘、只保留形状。

### 排版与布局

- 字号：largeTitle 26 / title1 22 / title2 17 / title3 15 / headline 13 bold / body 13 / callout 12 / subheadline 11 / footnote 10。默认 13pt、最小 10pt，符合 macOS HIG。
- **Text style 成套结构**：`widgets.TextStyle` 是 size/weight/leading/tracking 四元组，9 级令牌 `widgets.TextStyle{LargeTitle,Title1,Title2,Title3,Headline,Body,Callout,Subheadline,Footnote}` 严格对齐 Apple HIG「Text styles: macOS」表（Large 档）——size/leading 取官方 pt 行高，weight 取官方字重（Headline 为 Bold，其余 Regular），tracking 取 SF Pro size-specific 值（pt）。四个字段都是字符串，可直接作为 scene 的 `font-size`/`weight`/`line-height`/`letter-spacing` 属性（后端 `line-height ≥4` 按绝对像素解析、`letter-spacing` 纯数值即 pt，均直通）。用法：
  ```go
  s := widgets.TextStyleHeadline   // {Size:"13", Weight:"bold", Leading:"16", Tracking:"-0.08"}
  // <span fontSize={s.Size} weight={s.Weight} line-height={s.Leading} letter-spacing={s.Tracking}>
  ```
  既有裸字号常量 `widgets.FontXxx` 保留兼容，其值与对应 text style 的 `Size` 完全相同；headline 的字重现在由 `TextStyleHeadline.Weight` 提供，不再需要调用方另传 `weight="bold"`。注意：tracking 主要按拉丁字体 SF Pro 标定，中文等字形可按需要省略 `letter-spacing`。
- 圆角：xsmall 4 / small 6 / control 6 / card 12 / panel 14 / modal 16 / pill 999。默认画**四分之一圆角**；给元素加 `corner-style="continuous"` 即切换为 **Apple 连续圆角（squircle）**——三端统一实现：Skia 用 cubic bezier 近似、Rust GPU 用 superellipse SDF（指数 1.38）、Web 用 CSS `corner-shape: superellipse(1.38)` + 1.24×r（渐进增强，胶囊自动豁免）。`appleFilePicker` 主面板与面板内控件已启用。令牌常量 `widgets.CornerStyleContinuous`。

- **Concentric 嵌套圆角**：嵌套在圆角容器内的表面，内圆角 = 父圆角 − inset，避免 pinched/flared 角。用 `widgets.ConcentricRadius(parent, inset)` 推导（带 floor=4 防 pinch、解析失败安全降级）；inset 标度 `widgets.ConcentricInsetXS/S/M`（2/4/8），预计算派生令牌 `widgets.RadiusNestedInModalM/PanelS/CardS`。`appleFilePicker` 的 `fp-fav` 已示范应用。注意：独立控件（图标/文字按钮、路径栏）仍用圆角矩形/capsule，不套 concentric；比 concentric 更圆可容忍，更方不可。三端无需改动，后端只收数值 radius + corner-style。
- 控件高度：small 24 / regular 28 / large 32；列表行高 28。
- 间距：4 / 8 / 12 / 16 / 20 / 24 / 32，遵循 8pt 网格。
- 阴影：card / float / modal 为低 alpha、大扩散的多层近似，浅色主题自动减弱。

> 后端没有真正的 `backdrop-filter`，材质用带 alpha 的半透明底色 + hairline 描边 + 柔和阴影近似。Skia 支持 `#rrggbbaa`；Rust/TinySkia 对 alpha 的支持有限，可能退化为接近实色的观感。

### 单位：逻辑点（pt）与高 DPI 渲染

**设计系统里所有尺寸都是「逻辑点」(pt)，不是物理像素。** 上面列出的字号 13、控件高 28、圆角 6、间距 8……全是 pt。这与 Apple 的 point 体系一致：同样的 pt 值在任何屏幕上占据相同的视觉大小，屏幕越密、用来绘制它的物理像素越多，观感越清晰。

- **布局**在逻辑坐标系进行：可用宽高 = framebuffer 物理尺寸 ÷ DPR。因此一个 13pt 的字号在 2x / 3x 屏上仍占 13pt 的逻辑宽度，不会变小。
- **绘制**时后端先把画布缩放 DPR 倍，再用物理像素光栅化 glyph、描边与圆角（13pt → 26/39 物理像素），达到 Retina 清晰度。
- **命中测试**始终用逻辑坐标：GLFW 光标坐标（`GetCursorPos`）与布局同一坐标系，无需除以 DPR。

Skia GL 真实窗口通过 `skia.PaintToScaled(canvas, physW, physH, dpr, ...)` 接入该模型；DPR 取 `framebuffer 尺寸 / 窗口逻辑尺寸`。离屏 `PaintTo` 与 `Window`（测试/截图用途）默认 DPR=1，行为不变。Web 后端走 DOM/CSS，浏览器原生处理 devicePixelRatio，无需额外换算。

## 2. 主题切换与兼容性

```go
widgets.SetTheme(widgets.LightTheme)          // 全局切换
accent := widgets.UseToken("accent")          // 响应式 getter
inst := widgets.Button(widgets.ButtonProps{ /* ... */ })
```

- `UseToken(name)` / `UseTone(name)` 返回随主题变化的 getter，接到 `dynAttr` 插槽上可自动重绘。
- `ThemeProvider` 提供子树级主题覆盖，嵌套时内层就近生效，不影响全局主题。
- 旧版 `Theme*`（`ThemeBg` / `ThemePanel` / `ThemeAccent` …）保留同名导出符号，但已从常量改为变量；`SetTheme` 会把它们同步为当前主题令牌。这样既有业务代码与测试仍可直接比较符号，浅色主题下也不会残留深色控件。
- `ShadowCard` / `ShadowFloat` / `ShadowModal` 同样随主题同步，浅色主题使用更轻的阴影。

### 阴影：三端像素对齐

Apple HIG 的阴影是**极低不透明度的多层柔和叠加**（大 blur、近零 offset），深色背景上需约 2× alpha 才可见。三端共用同一套 token 与同一套 **24 层矩形近似高斯算法**，因此同一 token 在三端视觉一致：

> 后端实现位于独立的 **`gox-backend`** 仓（不在本仓 `backend/` 目录）。

- **Skia（桌面）** `gox-backend/skia/paint.go:paintShadow`：for i=24..1，`expand = spread + blur·(i/24)`，`a = baseA·(1−i/24)/24·1.8`，画圆角矩形。
- **Rust（原生）** `gox-backend/rust/rust/src/render.rs:build_gpu_frame`：逐行同算法。
- **Web（浏览器）** `gox-backend/web/stylemap.go:expandBoxShadow`：不再用浏览器原生高斯，而是把单层 token 展开成 24 层 CSS `box-shadow`（`ox oy 0px expand rgba(...,a/255)`），逐层复刻上面两端公式，输出顺序 i=1..24 对应 CSS 首个阴影在最上层。

> 层数需足够多才柔和：早期 6 层时层间距 `blur/6`（如 blur=56 约 9px），每层硬边叠加形成肉眼可见的同心"靶环"台阶；24 层把间距降到 ~2.3px，剖面平滑递减且贴近高斯参照。`a` 系数 1.8 保持不变，总阴影深度与旧 6 层基本一致。

token 灰度按叠加大致 `中心 alpha ≈ token alpha × 0.71` 校准，故取值略高于目标视觉值。测试 `TestExpandBoxShadowMatchesSkia` 逐层比对 expand 与 alpha，保证三端公式不漂移。

## 3. 浮层三件套

浮层角色由 `gx-role` 标记，脱离 flex 流、最后绘制、浮层优先命中。见 `docs/STYLE.md`。

- **Popover**：贴锚点定位，Dropdown / Select / Menu 的底座。
- **Modal**：居中面板 + scrim 遮罩，提供 `ModalState` 与 `ModalHandleKey`（ESC 关闭）。
- **Portal / Tooltip**：Portal 用 `left`/`top` 自主定位；Tooltip 是轻量浮层，无 scrim、hover 触发。

## 4. 可视化验证

### 4.1 组件级像素对齐（可运行，Web ↔ Rust）

Apple HIG 设计 token 的最终呈现，由 **gox-backend** 的组件级视觉对齐门禁验证：同一份场景 JSON 分别交给

- **Web 后端**（真实 wasm + Chromium，走 `stylemap` → 真实 DOM/CSS），作为 HIG 视觉基准；
- **Rust GPU 后端**（wgpu），作为待验实现；

逐场景做容差像素对比（容差 12、容差外上限 5%）。场景里用到的色值/圆角/阴影/字号全部取自本仓库 `widgets/apple_theme.go` 的 HIG token，因此这套对比同时验证了「token 值落地」和「两端渲染一致」。

```bash
# 在 gox-backend 仓库根目录运行（需 Node/playwright + Go 1.27 + GPU/llvmpipe）
bash scripts/apple-parity.sh
```

- 场景源：`gox-backend/testdata/threeway/apple-components.json`（8 个组件：系统色板、卡片、头像、徽章、按钮、文字层级、输入框、嵌套分组面板）。
- 场景生成器：`gox-backend/scripts/gen-apple-scenes.py`（token 升级时改这里再重生成，勿手改 JSON）。
- 当前状态：**8/8 通过**。
- golden PNG 由脚本每次自动生成并 gitignore，不入库。

**已知对比边界**（属于跨渲染器实现差异，非 token 错误，已在场景设计中规避，勿回退）：

- 深色满屏场景在 Rust 画布最外 1–2px 有系统性伪影，故组件基线统一用 HIG 浅色外观 + 白底；
- `border-radius: 999` 超大胶囊两端解释不一致，胶囊/头像一律用 `50%` 或标准半径；
- `corner-style: continuous`（squircle）两端曲率算法口径不同，基线场景用标准圆角；连续圆角的值对齐由 §排版与布局的单测保证；
- 多段裸 `text` 子节点两端分行口径不同，文字场景用 `div` 包裹每段（对齐真实 `Text` widget 的块级语义）。

### 4.2 组件库全景展示（历史机制，依赖已废弃的 Skia 桌面后端）

`showcase` 包仍定义完整的 Apple macOS 组件库场景树（按钮/输入/表单/导航/图表/卡片/表格等），由桌面（Skia）与 Web（wasm/DOM）两端共享。但旧的 `examples/widget-showcase/` 可执行程序与 `preview-dark.png` / `preview-light.png` 对照截图在当前仓库中**未提交**，且桌面 Skia 后端已列入废弃计划。逐组件的可运行视觉对比请以 §4.1 的 Web ↔ Rust 门禁为准。

## 5. 图标体系说明

Apple 平台原生用 **SF Symbols**（单一图标族、与相邻文字字重匹配、不用 emoji 当图标）。本框架是跨平台 UI 语言，无法使用 Apple 专有字体资源，`widgets/iconSet.gx` 改用**统一线性 SVG 图标族**（`iconNode(name, size, tone)` 按语义色渲染）。这里不追求 SF Symbols 的字形一致，但保留其设计原则：单一族、语义 tone、随文字字重匹配。业务侧若接入自有图标，建议同样保持一族线性风格，避免与系统控件观感冲突。

## 6. 无障碍与动效

当前设计系统已修对比度（见 §1 的 IC 色阶）与动效令牌，详见 `docs/APPLE_DESIGN_GAP.md`：

- **动效令牌**：`DurationQuick/Base/Slow`（0.15/0.3/0.5s）、spring 预设 `Spring{Smooth,Snappy,Bouncy}{Duration,Bounce}`（duration + bounce，符合 Apple 2023 的 spring 术语）、CSS easing `EaseSpring*`，均可用 `UseToken("duration-quick")` / `UseToken("ease-spring-smooth")` 读取。Apple 用 spring 而非固定 cubic-bezier，HIG 无统一时长——这些是工程近似；频繁操作用 quick，浮层/大位移用 base/slow，bounce 从 0 起按动量添加。
- **Reduce Motion**：`EaseReduceMotion = "instant"`——用即时切换/交叉淡入替代位移、缩放、弹跳，不只看"是否禁用动画"。用户开启 Reduce Motion 时读该令牌替换动效，不播放自动动画。
- **点击热区**：macOS 最小 20×20pt（默认 28×28）；装饰性小元素无 onClick 不受约束，可点击的小图标应扩展透明热区（搜索清除按钮已补）。
- **连续圆角 / concentric 嵌套**：见 §排版与布局的 `corner-style` 说明。
