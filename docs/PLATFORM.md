# 桌面平台能力统一入口（platform 包）

`gox-core/platform` 把所有「无法用纯场景树表达」的 OS 原生能力收敛到一组管理者（Manager），
业务只需 import 一个包：

```go
import "github.com/robertpanvip/gox-core/platform"

platform.Clipboard.SetText("hello")
platform.Notify.Send(platform.Notification{Title: "完成", Body: "文件已保存"})
platform.Shell.OpenURL("https://example.com")

paths, err := platform.Dialog.OpenFile(platform.OpenOptions{Title: "打开", Multiple: true})
if err != nil && errors.Is(err, platform.ErrUnsupported) {
    // 当前后端不支持，走降级路径
}
```

## 设计原则

1. **契约 + 注册（Contract + Adapter）**：与 `app.Window` / `widgets.FileDialog` 一致。
   `gox-core` 只定义接口与管理者，**零平台依赖、零 cgo**；各后端装配层实现接口并注册。
2. **noop 安全降级**：未注册时返回 `ErrUnsupported`（或零值），绝不 panic。
   headless / 测试 / Web / 移动端无需改动即可编译运行。
3. **并发安全**：管理者内部用 `RWMutex` 保护实现引用，注册与调用可并发。
4. **能力探测**：`errors.Is(err, platform.ErrUnsupported)` 判断能力是否可用。

## 能力清单（13 项）

### 第一梯队

| 管理者 | 接口 | 说明 |
|---|---|---|
| `platform.Clipboard` | `ClipboardAPI` | 文本读写 + 图片（PNG）+ HTML 富文本 |
| `platform.Dialog` | `DialogAPI` | 打开文件/目录、保存文件、消息对话框（info/warn/error/question） |
| `platform.Notify` | `NotifyAPI` | 系统通知（标题/正文/图标/声音） |
| `platform.Shell` | `ShellAPI` | 用系统默认程序打开 URL / 文件 / 目录 |
| `platform.WindowCtl` | `WindowCtlAPI` | 窗口运行时控制：标题/尺寸/位置/边界/最大化/最小化/全屏/居中 |
| `platform.Env` | `EnvAPI` | 系统信息：OS/arch/版本/语言/暗色模式/屏幕数 |

### 第二梯队

| 管理者 | 接口 | 说明 |
|---|---|---|
| `platform.Shortcut` | `ShortcutAPI` | 全局快捷键注册/注销/清空 |
| `platform.Tray` | `TrayAPI` | 系统托盘图标/标题/菜单/点击回调 |
| `platform.Menu` | `MenuAPI` | 应用菜单栏 + 右键菜单（统一 `MenuItem` 树结构） |
| `platform.Screen` | `ScreenAPI` | 多显示器枚举/主屏/最近屏/DIP↔物理像素换算 |
| `platform.Autostart` | `AutostartAPI` | 开机自启动 Enable/Disable/IsEnabled |
| `platform.State` | `StateAPI` | 窗口状态持久化 Save/Load/Remove |

### 自动更新

| 管理者 | 接口 | 说明 |
|---|---|---|
| `platform.Updater` | `UpdaterAPI` | Check/Download(带进度)/Install；清单由 `GX_UPDATE_URL` 注入 |

## 后端实现分布（Rust 桌面后端）

装配入口：`Backend.InitBackend()` → `RegisterPlatform()`，进程级一次；
`Backend.ShutdownBackend()` → `ShutdownPlatform()` 清理回调。

| 能力 | 实现方式 | 位置 |
|---|---|---|
| 窗口控制、剪贴板图片、屏幕、快捷键、托盘、菜单、消息对话框 | Rust C ABI（`gx_window_ctl_*` / `gx_clipboard_*` / `gx_screen_*` / `gx_hotkey_*` / `gx_tray_*` / `gx_menu_*` / `gx_dialog_message`） | `rust/rust/src/platform.rs` |
| 通知、Shell、自启动、状态持久化、更新器、环境信息、HTML 剪贴板、文件对话框 | Go 系统命令 + 标准库（零新增静态库依赖） | `rust/go/platform*.go` |

### 平台差异与约束

- **Linux**：托盘/菜单（muda + tray-icon）依赖 GTK3，winit 本身也依赖，非新增负担；
  cgo 通过 `#cgo linux pkg-config: gtk+-3.0` 链接。右键菜单（`ShowContextMenu`）当前在 Linux 降级为 `ErrUnsupported`。
- **macOS**：应用菜单走 `init_for_nsapp`；HTML 剪贴板暂用纯文本回退。
- **Windows**：自启动走注册表 HKCU Run；通知走 Toast；无 GTK 依赖。
- **屏幕枚举**：依赖活跃窗口（winit 0.30 的 monitor 枚举挂在 Window 上），窗口创建前返回空列表。
- **快捷键格式**：`Ctrl+Shift+N` / `Cmd+Q`，别名 `control→ctrl`、`command/meta/super→meta`、`option→alt`，大小写不敏感。

### 静态库符号

新增 C ABI 均为 `#[no_mangle] pub extern "C"`，LTO 下稳定导出（已用 `nm -g` 验证）。
回调 `gx_platform_set_event_cb` 统一转发快捷键/托盘/菜单事件为 JSON 行，
Go 侧 `goPlatformEventBridge` 就地 recover 后按 `kind` 分发。

## 注册自定义实现（其它后端）

```go
type myClipboard struct{ /* ... */ }
// 实现 platform.ClipboardAPI 全部方法...

platform.Clipboard.Set(&myClipboard{})  // 注册
platform.Clipboard.Set(nil)             // 复位为 noop
```

Web / 移动端后端可用 `navigator.clipboard` / JSBridge 实现同一契约，核心零改动。

## 验证

```bash
# 契约层单测
cd gox-core && go test ./platform/...

# 后端单测
cd gox-backend/rust/go && go test ./...

# 无头 e2e（Xvfb）
cd gox-backend/rust/go && xvfb-run -a go run ./cmd/platformverify
```
