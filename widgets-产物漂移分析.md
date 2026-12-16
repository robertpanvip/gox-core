# gox-core widgets 产物漂移分析

> 问题：全量 `make gxbuild` 后约 21 个 `.go` 产物发生漂移——**只是格式问题吗？**
> 结论：**不是。** 只有 4 个是纯格式漂移，其余 17 个是**语义级**变化，且用当前编译器全量重生成会导致 widgets 包**编译失败**。根因是产物与 `.gx` 源在某个历史提交后发生分叉，已提交的 `.go` 实为手工/半自动修补产物，并非当前编译器的真实输出。

## 1. 实测复现

在干净的 HEAD（`0ec2f59`）上备份 `widgets/*.go`，执行 `make gxbuild` 全量重转译，再用 `git diff` + Go `scanner` 做 token 级比对（剔除空白/自动分号干扰）：

| 类别 | 数量 | 文件 |
| --- | --- | --- |
| **纯格式漂移**（token 完全一致） | 4 | `filepicker.go`、`form_container.go`、`timepicker.go`、`tooltip.go` |
| **语义漂移**（token 发生变化） | 17 | 见下表 |

语义漂移中差异最显著的：

| 文件 | token 差异 | 性质 |
| --- | --- | --- |
| `editor.go` | 12752 → 12730 | 字段/方法同名、大小写错配 |
| `appleFilePicker.go` | 6366 | 私有字段被误大写，字段/方法冲突 |
| `form.go` / `feedback.go` / `display.go` | 数百 | 大小写还原 + 调用括号丢失 |

## 2. 决定性证据：新产物编译失败

用**当前编译器重生成的产物**执行 `go build ./widgets/...`，报错：

```
widgets/editor.go:888:24: field and method with the same name ScrollTop
widgets/context.go:111:30: undefined: ValueCell
widgets/theme.go:217:16:  undefined: NewContext
widgets/appleFilePicker.go:125:33: field and method with the same name Dir
widgets/appleFilePicker.go:126:33: field and method with the same name Query
...
```

而 `git checkout` 恢复**已提交产物**后，`go build ./widgets/...` **干净通过**。

这说明：提交的产物是"好"的，当前编译器已经**无法复现**这些产物。

## 3. 漂移模式剖析

### 模式一：导出字段大小写还原失效（`card.go`）

`card.gx` 源（`2c3a39f` 改为全小写风格）：

```go
pub type CardProps struct {
    pub sig title string        // 小写 + pub 导出
    ...
}
```

- **已提交产物**：`props.Padding` / `props.Width()` / `props.Title()` —— 大写 + `sig` getter 带 `()` 调用。
- **当前编译器重生成**：`props.padding` / `props.width` / `props.title` —— 小写、丢调用括号。

机制：当前 `collectExternalPrivateFields`（`emit_external.go`）把**所有小写开头的 struct 字段**都收进 `privateFields`，**未排除 `pub` 导出字段**；JSX 还原判据 `!isPrivate → upperFirst` 因此失效，`pub sig title` 被当成私有字段原样小写输出。

### 模式二：私有字段被误大写（`appleFilePicker.go`）

源里 `sig dir`（私有）、方法 `pub func ... dir()`。当前编译器把字段 `dir` 大写成 `Dir`，与方法 `Dir()` 撞名 → `field and method with the same name Dir`。方向与模式一**相反**，进一步证明大小写口径已紊乱。

### 模式三：私有化前缀 `p_` 漂移（`context.go` / `theme.go`）

已提交产物用 `p_NewContext` / `valueCell`，跨文件调用点引用 `NewContext` / `ValueCell`；重生成后前后不一致 → `undefined: NewContext`、`undefined: ValueCell`。

## 4. 根因时间线

| 提交 | 动作 | 影响 |
| --- | --- | --- |
| `2c3a39f`（12-11） | "大写不再表示导出，默认 pubonly + 组件库全小写风格" | **分叉起点**。`.gx` 源改成了 `pub sig title` 全小写风格，但 `.go` 产物仅手工加了一个前导空格，字段名仍是 `Title/Width/...`——产物并未真正按新源重转译 |
| `61c6ec0`、`965a4f4`、`54a572f`、`07dcaa5` 等（12-15~16） | 多轮编译器 bug 修复（分组 pub、括号、union\|位或、模板解析…） | 持续改变 emitter 行为，产物未同步 |
| `a0a439a`（12-15） | JSX selector 大小写还原对齐 `externalFieldName` | 引入 `!isPrivate` 判据，与 `privateFields` 收集口径耦合 |

**核心结论**：源码（`.gx`）与产物（`.go`）从 `2c3a39f` 起就不再一一对应。仓库里的 `.go` 是历次"手工修补 + 旧编译器"混合的产物快照，因此：
- 平时只改 `.gx` 再手动补 `.go`，能维持可编译；
- 一旦全量 `gxbuild`，当前编译器的真实输出就暴露出来，与历史产物大面积冲突并编译失败。

## 5. 建议

1. **不要盲目全量 `gxbuild`**：当前产物可编译，是事实上的基线；全量重生成会破坏它。
2. **修编译器以对齐产物契约**（若要消除漂移）：
   - `collectExternalPrivateFields` 排除 `pub` 字段，避免 `pub sig title` 被当私有；
   - 区分"导出字段还原为大写 + getter 加 `()`"与"私有字段保持小写"，避免 `dir → Dir` 反向误判；
   - 统一私有化前缀 `p_` 的收集与调用点引用。
3. **加 CI 闸门**：`make gxbuild && git diff --exit-code -- widgets/`，防止源与产物再次静默分叉。
4. 若要彻底了结历史债，可设立一次"编译器对齐 + 全量重生成 + 全量行为测试"的基线提交，之后强制走 CI 闸门。

---
*分析基于 HEAD `0ec2f59`；验证后已 `git checkout` 恢复工作区，当前工作区干净。*
