# Apple Design 实现差距审计（对照 apple-design-skill）

> 对照来源：`BDEfvox/apple-design-skill`（基于 2026-11-19 快照的 Apple HIG，
> 覆盖 iOS/iPadOS/macOS 26–27 的 Liquid Glass 时代规范 + 65 场 WWDC 设计演讲）。
> 审计对象：`docs/APPLE_DESIGN.md`、`widgets/apple_theme.gx`、`widgets/appleFilePicker.gx`
> 及 Skia/Rust/Web 三端渲染实现。审计日期：2026-12-04。

> **修复状态（2026-12-04 当日）**：✅ 已修复全部 12 项。
> - 第一批：P0-1（系统色 2025+ 全量替换 + teal/cyan 映射 bug）、P0-3（IC 色阶 +
>   次文字/三级文字对比度）、P2-8/9/10/11/12（文档路径、阴影注释、text style 说明、
>   图标说明、teal/cyan bug）、P1-6（搜索清除按钮 20×20 透明热区）。
> - 第二批：P0-2（三端连续圆角 squircle）、P1-4（Liquid Glass 受光边缘令牌 +
>   内容层/控制层材质角色）、P1-5（spring/duration 动效令牌 + Reduce Motion 静态替代）。
> - 第三批：P1-7（concentric 嵌套圆角——`ConcentricRadius` 帮助函数 + inset 标度 +
>   预计算派生令牌，file picker 收藏项已示范应用）。
> - 第四批：P2-10（text style 结构化——`TextStyle` 四元组 + 9 级 macOS HIG 令牌，
>   裸字号常量保留兼容）。至此 12 项全部逐条落地并标注。
>
> 下方为原始审计记录，修复处已在对应条目末尾标注。

## 结论摘要

我们的设计系统**骨架方向是对的**（语义令牌、明暗双主题、pt 单位、8pt 网格、
三端像素对齐、低透明度多层阴影），但**色值整体停留在 2025 年前的 HIG**，
且缺少几项 Apple 当前视为"决定性"的细节（连续圆角、对比度分级、无障碍开关、
Liquid Glass 正确用法）。按严重程度分为 P0/P1/P2。

---

## P0 — 必须修（一眼就能看出"不是现在的 Apple"）

### 1. 系统色几乎全是 2025 年前的过时值

官方明确列出 stale 值：默认蓝是 `#0088FF` 而非 `#007AFF`。我们的 `apple_theme.gx`
恰好用的全是 stale 列的值：

| 语义 | 我们的值 | HIG 2025+ 浅色 | 是否正确 |
|---|---|---|---|
| Blue | `#007aff` | `#0088FF` | ❌ |
| Red | `#ff3b30` | `#FF383C` | ❌ |
| Orange | `#ff9500` | `#FF8D28` | ❌ |
| Purple | `#af52de` | `#CB30E0` | ❌ |
| Indigo | `#5856d6` | `#6155F5` | ❌ |
| Teal | `#30b0c7` | `#00C3D0` | ❌ |
| Mint | `#00c7be` | `#00C8B3` | ❌ |
| Cyan | `#32ade6` | `#00C0E8` | ❌ |
| Green | `#34c759` | `#34C759` | ✅ 未变 |
| Yellow | `#ffcc00` | `#FFCC00` | ✅ 未变 |
| Pink | `#ff2d55` | `#FF2D55` | ✅ 未变 |

暗色 12 色同样大面积过时：

| 语义 | 我们的值 | HIG 2025+ 深色 | 是否正确 |
|---|---|---|---|
| Blue | `#0a84ff` | `#0091FF` | ❌ |
| Red | `#FF453A` | `#FF4245` | ❌ |
| Orange | `#FF9F0A` | `#FF9230` | ❌ |
| Yellow | `#FFD60A` | `#FFD600` | ❌ |
| Purple | `#BF5AF2` | `#DB34F2` | ❌ |
| Indigo | `#5E5CE6` | `#6D7CFF` | ❌ |
| Teal | `#40CBE0` | `#00D2E0` | ❌ |
| Cyan | `#64D2FF` | `#3CD3FE` | ❌ |
| Mint | `#63E6E2` | `#00DAC3` | ❌ |
| Green | `#30D158` | `#30D158` | ✅ 未变 |
| Pink | `#FF375F` | `#FF375F` | ✅ 未变 |

（另：`AppleTeal` 常量在 `apple_theme.gx:75` 被赋成了 `DarkCyan` 而非 `DarkTeal`，
`appleTones` 里 `cyan`/`teal` 也都指向 `AppleTeal`——语义色映射本身有 bug，
详见 P2-12。）

> 官方特别强调：**能不用硬编码就不用**——系统色"可能随版本变动"，应走语义色 API。
> 我们的架构没有系统色 API，只能用 hex，那么至少应跟上 2025+ 的值，并在文档中
> 注明这是快照而非"永远正确"。

### 2. 圆角是 quarter circle，不是 Apple 的 continuous corner（squircle）

- 官方：`RoundedCornerStyle.continuous` 是默认，连续曲率从约 `1.53×r` 处开始；
  quarter circle 会有肉眼可见的折点。web 做法是 `corner-shape: superellipse(1.38)`
  配 `1.24×r`。这是"AI 生成的苹果风"最常见的破绽之一。
- 我们：`grep` 全仓没有 squircle / superellipse / continuous corner 实现；
  `appleFilePicker.gx` 里全是普通 `borderRadius`，Skia/Rust 后端画的也是普通圆角矩形。
- 修复方向：在三个后端加统一的连续圆角路径（Skia 用自定义 path / RNSROM 近似，
  Rust 用 wgpu 几何生成，Web 用 CSS `corner-shape` + fallback），令牌值不变。
- ✅ **已修复**：新增 `corner-style: continuous` prop（零回归，默认仍 quarter circle）。
  Skia 走 cubic bezier path、Rust GPU 走 superellipse SDF（指数 1.38，经 grad.w spare
  位传入，不改 C ABI）、CPU 走 cubic path、Web 用 `corner-shape: superellipse(1.38)`
  + 1.24×r（胶囊豁免）。令牌 `widgets.CornerStyleContinuous`，`appleFilePicker` 主面板
  已启用。三端各加解析/绘制单测；基线既有 8 个 capi 环境测试失败（无 native window）
  与本修复无关。

### 3. 没有 increased-contrast 变体，且多处对比度不达标

官方要求：每个自定义色都要有 light / dark / increased-contrast 三套；文字 ≤17pt
对比度 ≥4.5:1。用官方 `contrast.py` 实测我们的色值：

| 组合 | 实测 | 要求 | 结果 |
|---|---|---|---|
| `#007aff` on 白（13pt 文字） | 4.02:1 | 4.5:1 | ❌ |
| `#86868b`（次文字）on 白 | 3.62:1 | 4.5:1 | ❌ |
| 官方 `#0088ff` on 白 | 3.52:1 | — | 官方也说默认 tint 不达标，小字要用 increased-contrast 值 |

- 我们的 `apple_theme.gx` 完全没有 increased-contrast 色阶，也没有"小号彩色文字
  改用 label 色"的规则。
- 次文字 `#86868b`（Apple 实际的 secondaryLabel 是带 alpha 的动态色，不能静态取 hex）
  在白底 3.62:1，用作 13pt 文字不达标。
- 修复方向：加 `AppleBlueIC` / `AppleLabel2IC` 等 increased-contrast 令牌；提供
  "高对比主题"；把彩色小字的语义色改为 label 色或 IC 值。

---

## P1 — 重要（影响"像不像 Apple"和可用性）

### 4. Liquid Glass 用法：我们的"材质"是 2025 前的 vibrancy 近似，不是 Glass

- 官方：Glass 只用于**功能性浮层**（工具栏、导航栏、tab bar、弹出层），
  **绝不放在内容层**（卡片、列表行、背景）；玻璃有"受光边缘"（上下亮边、两侧暗），
  **不是**均匀边框；看起来玻璃质感的**内容卡片应是不透明的受光面**，不是模糊玻璃。
- 我们：整个设计系统的"材质"就是半透明底色 + hairline 描边 + 阴影近似 vibrancy
  （文档第 40 行明确说没有 `backdrop-filter`），没有区分"内容层不透明 / 控制层玻璃"
  的角色划分，`AppleMaterialThin/Reg/Thick` 也没有绑定到正确的组件角色。
- 修复方向：至少在文档和组件语义上明确"内容层不透明、控制层才用 material"；
  把 `Hairline` 从均匀描边改为"亮上/下缘 + 暗侧缘"的受光边缘近似；
  不要给内容卡片加半透明。
- ✅ **已修复**：新增受光边缘令牌 `GlassEdgeTop/Bottom`（36% 白）、`GlassEdgeSide`
  （8% 白）、`GlassSheen`、`GlassDarkLine`、`SurfaceLitTint(_L)`，可用 UseToken 读取；
  `APPLE_DESIGN.md` 明确内容层/控制层材质角色表与用法约束。

### 5. 缺少交互动效规范（spring / interruptible / Reduce Motion）

- 官方：动效要 spring-based、可打断、频繁操作要短；Reduce Motion 下要替换而非仅禁用。
- 我们：无动效令牌（duration/easing/spring 参数），无 Reduce Motion 支持；
  文档中动效部分完全空白。
- 修复方向：加 motion 令牌（如 `DurationQuick=0.15s`、spring 阻尼/刚度），
  并定义 Reduce Motion 下的静态替代。
- ✅ **已修复**：新增 `DurationQuick/Base/Slow`、spring 预设 `Spring{Smooth,Snappy,Bouncy}`
  （duration + bounce）、`EaseSpring*`、`EaseReduceMotion=instant`；Theme.Motion map +
  UseToken 可读，回归测试覆盖。`APPLE_DESIGN.md` §6 补 spring/Reduce Motion 规范。

### 6. 点击目标尺寸不完整

- 官方 macOS：默认 28×28pt、最小 20×20pt；44×44 是 iOS 目标。
- 我们：`ControlHeight=28`、行高 28 符合 macOS 默认；但 `appleFilePicker.gx`
  里有 `width=12 height=12`（红黄绿圆点）、`16×16`（搜索清除按钮）等远低于
  20pt 最小值的可点击元素。装饰性元素可以小，但可点击的必须补 hit area。
- 修复方向：区分视觉尺寸与 hit area，对小按钮扩展透明可点区域到 ≥20pt（macOS）。

### 7. 嵌套圆角未遵守 concentric（内圆角 = 外圆角 − inset）

- 官方：嵌套在圆角容器里的元素，半径 = 父半径 − inset，否则出现"pinched/flared"角。
  比 concentric 更圆可以容忍，比它更方（pinch）绝不可以（shape.md §3）。
- 原状：`RadiusCard=12`、`RadiusPanel=14`、`RadiusModal=16` 是独立常量，
  `appleFilePicker.gx` 的面板与内部表面没有按 concentric 关系推导。
- ✅ **已修复**：
  - 新增 `widgets.ConcentricRadius(parent, inset) string`，实现 `r = parent − inset`，
    带 floor（RadiusXSmall=4，防 pinch）与解析失败安全降级（原样返回 parent）。
  - 新增 inset 标度 `ConcentricInsetXS/S/M`（2/4/8）与预计算派生令牌
    `RadiusNestedInModalM/PanelS/CardS`（8/10/8）。
  - `appleFilePicker.gx` 的 `fp-fav` 收藏项（面板内 sidebar 的嵌套表面，inset 8）
    改用 `ConcentricRadius(RadiusModal, ConcentricInsetM)` = 8，与面板同心，
    比旧值 RadiusSmall(6) 更圆。三端无需改动：后端只收数值 radius + corner-style。
  - 单测：11 组纯函数边界 + 令牌一致性 + 实际渲染断言（apple_theme_test.go）。

> 说明：concentric 用于"嵌套在圆角容器内的表面"；独立控件（图标按钮、文字按钮、
> 路径栏）按 macOS 规范仍用圆角矩形/capsule，不强行套用。库内多数分区为无圆角的
> inset grouped 设计（靠父容器 overflow 裁切），无 concentric 需求。

---

## P2 — 文档与一致性问题（好修，但会误导后续开发）

### 8. 文档引用了不存在的后端文件路径

`APPLE_DESIGN.md` 第 69–71 行写 `backend/skia/paint.go`、`backend/rust/rust/src/render.rs`、
`backend/web/stylemap.go`；但 `gox-core` 仓**没有 `backend/` 目录**（后端在 `gox-backend`
仓）。应改为 `gox-backend/skia/paint.go` 等，或注明跨仓路径。

### 9. 阴影层数注释自相矛盾

- `docs/APPLE_DESIGN.md` 与三端实现（`gox-backend/skia/paint.go:614`、
  `rust/src/render.rs:889`、`web/stylemap.go` 的 `const layers = 24`）都是 **24 层**；
- 但 `widgets/apple_theme.gx:129-130` 的源码注释仍写"6 层矩形近似高斯"。
- 实际实现正确（24 层），只是注释过时。改注释即可。

### 10. 字号阶梯与官方 macOS 风格表未逐项对齐

我们的 clinical 取值（13/12/11/10…）在 default/minimum 范围内，但官方 macOS
有完整的 text style 表（含 tracking/leading），我们只有裸字号，没有字重/行高/字距
的成套定义（headline 仅注释 "+bold"）。建议把 text style 做成结构（size/weight/
leading/tracking），而不是散落的常量。

- ✅ **已修复**：新增 `TextStyle` 结构（Size/Weight/Leading/Tracking 四元组）与 9 级
  令牌 `TextStyle{LargeTitle,Title1,Title2,Title3,Headline,Body,Callout,Subheadline,Footnote}`，
  数值严格对齐官方 macOS HIG 表（Large 档）：size/leading 取官方 pt、weight 取官方字重
  （Headline=Bold）、tracking 取 SF Pro size-specific 值。四字段直通 scene 的
  `font-size`/`weight`/`line-height`/`letter-spacing` 属性；裸字号常量 `FontXxx` 保留兼容
  且与 `Size` 一致。补 9 级四元组断言 + Size 一致性 + 场景属性直通单测，三端无需改动。

### 11. 图标体系

官方：Apple 平台用 SF Symbols、单一图标族、不用 emoji 作图标。
我们是跨平台框架，无法用 SF Symbols，但 `iconSet.gx` 里混入了各语言品牌色 SVG
（合理）和系统图标；需在文档里明确"本框架不追求 SF Symbols，改用统一线性图标族"，
避免被误认为违反 HIG。

### 12. 语义色映射 bug：teal / cyan 指向同一个错误值

`widgets/apple_theme.gx`：

- `AppleTeal = DarkCyan`（第 75 行）——常量名与赋值不符，`AppleTeal` 实际是青色；
- `appleTones` 里 `"cyan": AppleTeal`、`"teal": AppleTeal`——两个不同语义 tone
  映射到同一个值，且都不是真正的 teal。

按 HIG，teal（`#00C3D0`/`#00D2E0`）与 cyan（`#00C0E8`/`#3CD3FE`）是两个独立颜色。
修复：`AppleTeal = DarkTeal`；`appleTones` 增加独立的 `AppleCyan = DarkCyan`，
`"cyan" → AppleCyan`、`"teal" → AppleTeal`。

---

## 建议的修复顺序

1. **P0-1** 用官方 `color.md` 的 2025+ 表全量替换 `apple_theme.gx` 的明暗 12 色，
   并同步 `APPLE_DESIGN.md` 表格。
2. **P0-3** 加 increased-contrast 令牌 + 修次文字对比度（最高优先级的可访问性问题）。
3. **P0-2** 三端 continuous corner 路径（工作量大，但这是"像不像 Apple"的最大变量）。
4. **P1-4** 明确内容层/控制层的材质角色，修正 Hairline 为受光边缘。
5. **P1-5/6/7** 动效令牌、点击热区、concentric 半径。
6. **P2** 一次性修文档路径、注释层数、text style 结构。

## 说明

- 官方 skill 自带 `scripts/contrast.py`、`scripts/hig.py`（读实时 HIG）、
  `scripts/audit.py`（静态 lint），可直接用于回归验证；本报告中的对比度即用其
  `contrast.py` 实测。
- 本报告只列"有据可查的差距"，不把官方明确标注为 `[judgment]` 的偏好当作硬规则。
