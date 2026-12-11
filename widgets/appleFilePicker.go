package widgets

// AppleFilePicker —— 苹果 Finder 风格的"原生"文件选择器，纯 GX 场景树实现。
//
// 与 filepicker.gx 的区别（两者并存，语义互补）：
//   - filepicker.gx 是 Contract/Adapter：委托 OS 原生对话框（rfd / zenity / osascript），
//     组件本体只有一个触发按钮，界面与交互完全由操作系统提供。
//   - AppleFilePicker 是自绘组件：目录浏览、列表、选中、导航、过滤、确认全部用
//     场景树表达，走 os.ReadDir 读真实磁盘，Web / GPUI 桌面 / Skia 三端共用同一份
//     代码，外观遵循 Apple HIG（交通灯、侧边栏、hairline、系统色、圆角、阴影）。
//     不调用任何平台对话框 API，因此 headless / 测试环境同样可用。
//
// 响应式状态用 AppleFilePickerState（sig 字段）：目录、搜索词、选中项、滚动位置、
// 版本号；读盘结果缓存在普通字段 entries，靠 sig rev 触发 getter 重算。导航、
// 搜索、选中都走 Signal.batch，与 app 帧边界对齐。
//
// 用法（业务持有 state，调用 Show 打开）：
//
//	st := widgets.NewAppleFilePickerState("", widgets.FileOptions{
//	    Multiple: true, Filters: []string{".png", ".jpg"},
//	})
//	widgets.AppleFilePicker(scene.Props{
//	    "state": st, "title": "打开图片",
//	    "onPick": widgets.BindPick(func(paths []string) { /* ... */ }),
//	    "onCancel": scene.Handler(func(scene.EventContext) {}),
//	})
//	st.Show()
//
// Props:
//
//	state        *AppleFilePickerState  必需；不传则内部新建一个（默认主目录）
//	title        string                 标题（默认 "打开"）
//	width        string                 面板宽（默认 "760"）
//	height       string                 面板高（默认 "480"）
//	onPick       Handler                确认回传，用 BindPick 包装；Data["paths"]=选中路径
//	onCancel     Handler                取消回传
//	maskClosable bool                   点遮罩关闭（默认 false，贴近 Apple 模态）
//	type         string                 "modal" 窗内遮罩（默认）/ "window" 独立新窗口内容根
//
// type=window 与 Modal 组件同语义：面板铺满整扇窗口、无 scrim/无圆角阴影/无固定宽，
// 由宿主层 app.OpenFilePickerWindow 用 handle.Render 渲染成新窗口。自绘形态下也
// 可直接铺满任意容器。
import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// pickerEntry 是文件列表的一行（读盘投影，非响应式）。
type pickerEntry struct {
	Name  string
	Path  string
	IsDir bool
	Size  string
	Mod   string
}

// pickerFavorite 是侧边栏收藏项。
type pickerFavorite struct {
	Icon  string
	Label string
	Path  string
}

// AppleFilePickerState 持有文件选择器的响应式状态与导航历史。
// sig 字段读时建依赖、写时经 Signal.batch 触发重绘；entries/history 是普通缓存。
 type AppleFilePickerState struct {
	isOpen Signal.Signal[bool]
	dir Signal.Signal[string]
	query Signal.Signal[string]
	selected Signal.Signal[string]   // 主选中项（单选结果 / 多选锚点，Shift 范围起点）
	selectedPaths Signal.Signal[[]string] // 多选集合；单选模式下恒为 0 或 1 项
	scrollTop Signal.Signal[float64]
	rev Signal.Signal[float64] // 数据版本号：scan 后 +1，驱动 Entries/Dir/Selected getter 重算

	entries  []pickerEntry
	history  []string
	histPos  int
	opts     FileOptions
}

// Multiple 报告当前是否多选模式（对齐 FileOptions.Multiple）。
 func (s *AppleFilePickerState) Multiple() bool { return s.opts.Multiple }

// NewAppleFilePickerState 创建状态。root 为空时用当前用户主目录。
 func NewAppleFilePickerState(root string, opts FileOptions) *AppleFilePickerState {
	start := root
	if start == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			start = home
		} else {
			start = "."
		}
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		abs = start
	}
	// sig 字段必须在字面量里初始化（GX 编译器包装成 Signal.New）；
	// 后置赋值会变成对 nil Signal 的调用而 panic。
	s := &AppleFilePickerState{
		isOpen:       Signal.New(false),
		dir:          Signal.LockedGetterShared("sf:abs:4043",func() string { return abs },
func(__v string) { abs = __v },
),
		query:        Signal.New(""),
		selected:     Signal.New(""),
		selectedPaths: Signal.New([]string{}),
		scrollTop:    Signal.New(0.0),
		rev:          Signal.New(0.0),
		opts:         opts,
		history:      []string{abs},
		histPos:      0,
	}
	s.scan()
	return s
}

// ---- 响应式 getter（在 getter 中读 sig 字段建立依赖）----

 func (s *AppleFilePickerState) Open() bool            { return s.isOpen() }
 func (s *AppleFilePickerState) Dir() string           { return s.dir() }
 func (s *AppleFilePickerState) Query() string         { return s.query() }
 func (s *AppleFilePickerState) Selected() string      { return s.selected() }
 func (s *AppleFilePickerState) ScrollTop() float64    { return s.scrollTop() }

// SelectedPaths 返回确认时应回传的路径列表（对齐 FilePicker 的 []string 契约）。
// 单选模式返回 0 或 1 项；多选模式返回完整选中集。
 func (s *AppleFilePickerState) SelectedPaths() []string {
	if !s.opts.Multiple {
		if s.selected() == "" {
			return []string{}
		}
		return []string{s.selected()}
	}
	return s.selectedPaths()
}

// IsSelected 报告路径是否被选中（行高亮用；单选看 selected，多选看集合）。
 func (s *AppleFilePickerState) IsSelected(path string) bool {
	if !s.opts.Multiple {
		return s.selected() == path
	}
	for i := 0; i < len(s.selectedPaths()); i = i + 1 {
		if s.selectedPaths()[i] == path {
			return true
		}
	}
	return false
}
 func (s *AppleFilePickerState) Entries() []pickerEntry {
	_ = s.rev()
	return s.entries
}
 func (s *AppleFilePickerState) CanBack() bool    { return s.histPos > 0 }
 func (s *AppleFilePickerState) CanForward() bool { return s.histPos < len(s.history)-1 }

// ---- 写操作（事件回调中调用）----

 func (s *AppleFilePickerState) Show() { Signal.Batch(func() { s.isOpen( true )}) }
 func (s *AppleFilePickerState) Close() { Signal.Batch(func() { s.isOpen( false )}) }

 func (s *AppleFilePickerState) SetQuery(q string) {
	s.query( q)
	s.scan()
	Signal.Batch(func() { s.rev( s.rev() + 1); s.scrollTop( 0 )})
}

// SetSelected 设置主选中项。单选模式即唯一结果；多选模式为"普通单击替换选择"，
// 同时把集合收缩为仅此项，并把它设为 Shift 范围锚点。
 func (s *AppleFilePickerState) SetSelected(path string) {
	if !s.opts.Multiple {
		Signal.Batch(func() { s.selected( path )})
		return
	}
	next := []string{}
	if path != "" {
		next = append(next, path)
	}
	Signal.Batch(func() {
		s.selected( path)
		s.selectedPaths( next)
	})
}

// ToggleSelected 在多选模式下切换某项（⌘/Ctrl 单击）；单选模式退化为 SetSelected。
 func (s *AppleFilePickerState) ToggleSelected(path string) {
	if !s.opts.Multiple {
		s.SetSelected(path)
		return
	}
	next := []string{}
	found := false
	for i := 0; i < len(s.selectedPaths()); i = i + 1 {
		p := s.selectedPaths()[i]
		if p == path {
			found = true
		} else {
			next = append(next, p)
		}
	}
	if !found {
		next = append(next, path)
	}
	Signal.Batch(func() {
		s.selectedPaths( next)
		s.selected( path)
	})
}

// SelectRange 在多选模式下选择从锚点（selected）到 path 的连续区间（Shift 单击）；
// 区间按当前entries顺序，合并进已有集合。单选模式退化为 SetSelected。
 func (s *AppleFilePickerState) SelectRange(path string) {
	if !s.opts.Multiple {
		s.SetSelected(path)
		return
	}
	anchor := s.selected()
	a, b := -1, -1
	for i := 0; i < len(s.entries); i = i + 1 {
		if s.entries[i].Path == anchor {
			a = i
		}
		if s.entries[i].Path == path {
			b = i
		}
	}
	if a < 0 {
		a = b
	}
	if b < 0 {
		b = a
	}
	// 先保留已有选择，再并入区间（去重）。
	next := []string{}
	inNext := func(p string) bool {
		for i := 0; i < len(next); i = i + 1 {
			if next[i] == p {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(s.selectedPaths()); i = i + 1 {
		if !inNext(s.selectedPaths()[i]) {
			next = append(next, s.selectedPaths()[i])
		}
	}
	if a >= 0 && b >= 0 {
		lo, hi := a, b
		if lo > hi {
			lo, hi = hi, lo
		}
		for i := lo; i <= hi; i = i + 1 {
			p := s.entries[i].Path
			if !inNext(p) {
				next = append(next, p)
			}
		}
	}
	Signal.Batch(func() { s.selectedPaths( next )})
}

 func (s *AppleFilePickerState) SetScrollTop(v float64) {
	Signal.Batch(func() { s.scrollTop( v )})
}

// Navigate 进入目录并记入历史（截断前进分支）。
 func (s *AppleFilePickerState) Navigate(path string) {
	abs, err := filepath.Abs(path)
	if err != nil || abs == "" {
		return
	}
	if len(s.history) > s.histPos+1 {
		next := []string{}
		for i := 0; i <= s.histPos; i = i + 1 {
			next = append(next, s.history[i])
		}
		s.history = next
	}
	if len(s.history) == 0 || s.history[len(s.history)-1] != abs {
		s.history = append(s.history, abs)
		s.histPos = len(s.history) - 1
	}
	s.dir( abs)
	s.scan()
	Signal.Batch(func() { s.rev( s.rev() + 1); s.selected( ""); s.selectedPaths( []string{}); s.scrollTop( 0 )})
}

 func (s *AppleFilePickerState) Back() {
	if s.histPos <= 0 {
		return
	}
	s.histPos = s.histPos - 1
	s.applyHist()
}

 func (s *AppleFilePickerState) Forward() {
	if s.histPos >= len(s.history)-1 {
		return
	}
	s.histPos = s.histPos + 1
	s.applyHist()
}

func (s *AppleFilePickerState) applyHist() {
	if s.histPos < 0 || s.histPos >= len(s.history) {
		return
	}
	s.dir( s.history[s.histPos])
	s.scan()
	Signal.Batch(func() { s.rev( s.rev() + 1); s.selected( ""); s.selectedPaths( []string{}); s.scrollTop( 0 )})
}

// scan 真实读盘：目录优先、按名排序（os.ReadDir 已排序，两遍扫描分目录/文件），
// 跳过隐藏文件，应用 Directory 模式、扩展名过滤与搜索词过滤。
func (s *AppleFilePickerState) scan() {
	out := []pickerEntry{}
	entries, err := os.ReadDir(s.dir())
	if err != nil {
		s.entries = out
		return
	}
	q := strings.ToLower(s.query())
	for pass := 0; pass < 2; pass = pass + 1 {
		for i := 0; i < len(entries); i = i + 1 {
			e := entries[i]
			name := e.Name()
			if len(name) > 0 && name[0] == '.' {
				continue
			}
			if (pass == 0) != e.IsDir() {
				continue
			}
			if s.opts.Directory && !e.IsDir() {
				continue
			}
			if !e.IsDir() && !s.matchFilter(name) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(name), q) {
				continue
			}
			full := filepath.Join(s.dir(), name)
			size, mod := "", ""
			info, ierr := e.Info()
			if ierr == nil && info != nil {
				if !e.IsDir() {
					size = fpFormatSize(info.Size())
				}
				mod = info.ModTime().Format("2006-01-02")
			}
			out = append(out, pickerEntry{Name: name, Path: full, IsDir: e.IsDir(), Size: size, Mod: mod})
		}
	}
	s.entries = out
}

func (s *AppleFilePickerState) matchFilter(name string) bool {
	if len(s.opts.Filters) == 0 {
		return true
	}
	lower := strings.ToLower(name)
	for i := 0; i < len(s.opts.Filters); i = i + 1 {
		f := strings.ToLower(s.opts.Filters[i])
		if f != "" && strings.HasSuffix(lower, f) {
			return true
		}
	}
	return false
}

// fpFileIcon 按文件名（扩展名）返回 (内置图标名, 语义 tone)。
// 目录单独处理；文件按扩展名映射到彩色卡片图标，未识别的回退通用 doc。
// tone 统一 "original"：渲染器不注入覆盖色，SVG 自带品牌色 + 白色符号完整保留。
func fpFileIcon(name string, isDir bool) (string, string) {
	if isDir {
		return "file-folder", "original"
	}
	lower := strings.ToLower(name)
	dot := strings.LastIndex(lower, ".")
	ext := ""
	if dot >= 0 {
		ext = lower[dot:]
	}
	switch ext {
	case ".java":
		return "file-java", "original"
	case ".md", ".markdown":
		return "file-md", "original"
	case ".go":
		return "file-go", "original"
	case ".gx":
		return "file-gx", "original"
	case ".py":
		return "file-py", "original"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "file-js", "original"
	case ".ts", ".tsx":
		return "file-ts", "original"
	case ".json", ".jsonc":
		return "file-json", "original"
	case ".html", ".htm":
		return "file-html", "original"
	case ".css", ".scss", ".less":
		return "file-css", "original"
	case ".rs":
		return "file-rust", "original"
	case ".c", ".h", ".cpp", ".cc", ".hpp":
		return "file-c", "original"
	case ".sh", ".bash", ".zsh":
		return "file-shell", "original"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".svg":
		return "file-img", "original"
	case ".zip", ".tar", ".gz", ".7z", ".rar":
		return "file-zip", "original"
	case ".pdf":
		return "file-pdf", "original"
	case ".txt", ".log", ".rtf":
		return "file-txt", "original"
	case ".xml":
		return "file-xml", "original"
	case ".csv":
		return "file-csv", "original"
	case ".db", ".sqlite", ".sql":
		return "file-db", "original"
	case ".vue":
		return "file-vue", "original"
	case ".php", ".phtml":
		return "file-php", "original"
	case ".rb":
		return "file-ruby", "original"
	case ".swift":
		return "file-swift", "original"
	case ".kt", ".kts":
		return "file-kt", "original"
	case ".doc", ".docx":
		return "file-doc", "original"
	case ".xls", ".xlsx":
		return "file-xls", "original"
	case ".ppt", ".pptx":
		return "file-ppt", "original"
	case ".mp3", ".wav", ".flac", ".m4a", ".aac", ".ogg":
		return "file-audio", "original"
	case ".mp4", ".mov", ".avi", ".mkv", ".webm", ".wmv":
		return "file-video", "original"
	case ".ttf", ".otf", ".woff", ".woff2":
		return "file-font", "original"
	case ".exe", ".dll", ".so", ".dylib", ".bin", ".apk":
		return "file-binary", "original"
	case ".yaml", ".yml", ".toml":
		return "file-yml", "original"
	case ".gitignore", ".gitattributes", ".gitmodules":
		return "file-git", "original"
	case ".epub", ".mobi", ".azw3":
		return "file-book", "original"
	case ".psd", ".ai", ".sketch", ".fig", ".xd":
		return "file-design", "original"
	}
	return "doc", "muted"
}
func fpFormatSize(n int64) string {
	if n < 1024 {
		return strconv.Itoa(int(n)) + " B"
	}
	if n < 1024*1024 {
		return strconv.FormatFloat(float64(n)/1024, 'f', 1, 64) + " KB"
	}
	if n < 1024*1024*1024 {
		return strconv.FormatFloat(float64(n)/(1024*1024), 'f', 1, 64) + " MB"
	}
	return strconv.FormatFloat(float64(n)/(1024*1024*1024), 'f', 1, 64) + " GB"
}

func fpFavorites() []pickerFavorite {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return []pickerFavorite{}
	}
	return []pickerFavorite{
		pickerFavorite{Icon: "house", Label: "主目录", Path: home},
		pickerFavorite{Icon: "folder", Label: "桌面", Path: filepath.Join(home, "Desktop")},
		pickerFavorite{Icon: "folder", Label: "文稿", Path: filepath.Join(home, "Documents")},
		pickerFavorite{Icon: "download", Label: "下载", Path: filepath.Join(home, "Downloads")},
	}
}

// ---- 子组件 ----

func fpTrafficLights() *scene.Instance {
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"70",Key:"width",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"999",Key:"border-radius",},scene.Op{Code:scene.OpAttr,Arg:"#ff5f57",Key:"bg",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"999",Key:"border-radius",},scene.Op{Code:scene.OpAttr,Arg:"#febc2e",Key:"bg",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"999",Key:"border-radius",},scene.Op{Code:scene.OpAttr,Arg:"#28c840",Key:"bg",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:0,})
}

func fpNavButton(icon string, enabled bool, onClick func(scene.EventContext)) *scene.Instance {
	opacity := "1"
	if !enabled {
		opacity = "0.35"
	}
	NavIcon := func(scene.Props) *scene.Instance { return iconNode(icon, 15, "text") }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-nav",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:4,},scene.Op{Code:scene.OpComp,Arg:"NavIcon",Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,}, func() any{ return RadiusSmall }, func() any{ return CornerStyleContinuous }, func() any{ return ThemeFill }, func() any{ return opacity }, func() any{ return onClick }, func() any{ return NavIcon(scene.Props{}) })
}

// fpSearchBox —— macOS Finder 风格搜索框：胶囊圆角 + 左侧放大镜 + 聚焦蓝框 +
// 有内容时右侧清除按钮。占位符用 muted、已输入文字用 normal 色。保留 gx-role
// ="fp-search" 与 gx-input-id（供焦点管理与键盘派发）。
func fpSearchBox(st *AppleFilePickerState) *scene.Instance {
	textOf := tkText()
	mutedOf := tkMuted()
	faintOf := tkFaint()
	inputOf := tkInput()
	pillOf := tkRadiusPill()
	accentOf := tkTone("primary")
	borderOfToken := tkBorder()
	// 聚焦时蓝色描边（Finder 搜索框聚焦的强调环），平时用细描边。
	focused := func() bool { return focusToken() == "fp-search" }
	borderOf := func() string {
		if focused() {
			return accentOf()
		}
		return borderOfToken()
	}
	borderWidthOf := func() string {
		if focused() {
			return "2"
		}
		return HairlineWidth
	}
	textColorOf := func() string {
		if st.Query() != "" {
			return textOf()
		}
		return mutedOf()
	}
	onClear := func(scene.EventContext) { st.SetQuery("") }
	SearchIcon := func(scene.Props) *scene.Instance { return iconNode("search", 13, "muted") }
	ClearIcon := func(scene.Props) *scene.Instance { return iconNode("xmark", 10, "onaccent") }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"input",},scene.Op{Code:scene.OpAttr,Arg:"fp-search",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"fp-search",Key:"gx-input-id",},scene.Op{Code:scene.OpDynAttr,Key:"value",Slot:0,},scene.Op{Code:scene.OpEvent,Key:"onInput",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"200",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:6,},scene.Op{Code:scene.OpComp,Arg:"SearchIcon",Slot:7,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:9,},scene.Op{Code:scene.OpDynChild,Slot:10,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpBranch,Slot:11,},scene.Op{Code:scene.OpClose,},},N:12,}, func() any{ return st.Query() }, func() any{ return BindInput(func(s string) { st.SetQuery(s) }) }, func() any{ return ControlHeight }, func() any{ return pillOf() }, func() any{ return inputOf() }, func() any{ return borderOf() }, func() any{ return borderWidthOf() }, func() any{ return SearchIcon(scene.Props{}) }, func() any{ return FontCallout }, func() any{ return textColorOf() }, func() any{ return queryText(st) }, scene.BranchGetter(func() int{if st.Query() != "" { return 0 }
return -1 }, func() *scene.Instance { return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpChildText,Arg:"// HIG macOS 最小点击目标 20×20pt：外层透明热区承载 onClick，\n\t\t\t// 内层 16×16 保持视觉尺寸，避免放大圆点破坏观感。",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"fp-search-clear-hit",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"20",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"20",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:0,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"fp-search-clear",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"999",Key:"border-radius",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpComp,Arg:"ClearIcon",Slot:2,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:3,}, func() any{ return onClear }, func() any{ return faintOf() }, func() any{ return ClearIcon(scene.Props{}) }) }))
}

func queryText(st *AppleFilePickerState) string {
	if st.Query() == "" {
		return "搜索"
	}
	return st.Query()
}

func fpTitleBar(st *AppleFilePickerState, title string, closeFn func(scene.EventContext)) *scene.Instance {
	textOf := tkText()
	subtleOf := tkMuted()
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"44",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynChild,Slot:1,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"flex-grow",},scene.Op{Code:scene.OpDynChild,Slot:4,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-close",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:7,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:8,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:9,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:10,},scene.Op{Code:scene.OpChildText,Arg:"×",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:11,}, func() any{ return ThemePanel }, func() any{ return fpTrafficLights() }, func() any{ return FontHeadline }, func() any{ return textOf() }, func() any{ return title }, func() any{ return RadiusSmall }, func() any{ return CornerStyleContinuous }, func() any{ return ThemeFill }, func() any{ return closeFn }, func() any{ return FontBody }, func() any{ return subtleOf() })
}

func fpToolbar(st *AppleFilePickerState) *scene.Instance {
	onBack := func(scene.EventContext) { st.Back() }
	onForward := func(scene.EventContext) { st.Forward() }
	pathText := func() string {
		d := st.Dir()
		if d == "" {
			return ""
		}
		base := filepath.Base(d)
		if base == "." || base == "/" || base == string(filepath.Separator) {
			return d
		}
		return base
	}
	textOf := tkText()
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"48",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynChild,Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-path",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"flex-grow",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:7,},scene.Op{Code:scene.OpDynChild,Slot:8,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpDynChild,Slot:9,},scene.Op{Code:scene.OpClose,},},N:10,}, func() any{ return ThemeBg }, func() any{ return fpNavButton("chevron-left", st.CanBack(), onBack) }, func() any{ return fpNavButton("chevron-right", st.CanForward(), onForward) }, func() any{ return RadiusSmall }, func() any{ return CornerStyleContinuous }, func() any{ return ThemeInputBg }, func() any{ return FontCallout }, func() any{ return textOf() }, func() any{ return pathText() }, func() any{ return fpSearchBox(st) })
}

func fpSidebar(st *AppleFilePickerState) *scene.Instance {
	favs := fpFavorites()
	subtleOf := tkMuted()
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-sidebar",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"180",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border-right",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-right-width",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"2",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"scroll",Key:"overflow",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpChildText,Arg:"收藏",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpFor,Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,}, func() any{ return ThemePanel }, func() any{ return ThemeBorder }, func() any{ return HairlineWidth }, func() any{ return FontFootnote }, func() any{ return subtleOf() }, scene.ForGetterOfSignalTyped[pickerFavorite,string](func() []pickerFavorite { return favs },func(f pickerFavorite) string { return f.Path },func(f func() pickerFavorite) *scene.Instance { return fpFavoriteRow(f(), st) }))
}

func fpFavoriteRow(f pickerFavorite, st *AppleFilePickerState) *scene.Instance {
	textOf := tkText()
	subtleOf := tkMuted()
	active := func() bool { return st.Dir() == f.Path }
	bg := func() string {
		if active() {
			return ThemeFill
		}
		return ""
	}
	fg := func() string {
		if active() {
			return textOf()
		}
		return subtleOf()
	}
	onClick := func(scene.EventContext) { st.Navigate(f.Path) }
	FavIcon := func(scene.Props) *scene.Instance {
		tone := "muted"
		if active() {
			tone = "text"
		}
		return iconNode(f.Icon, 16, tone)
	}
	// concentric：收藏项是面板内 sidebar(padding 8) 的嵌套表面，圆角按 r_parent − inset 推导，
	// 与外层面板同心，避免 pinched 角；比旧值 RadiusSmall(6) 更圆，符合 HIG。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-fav",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"30",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:2,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:3,},scene.Op{Code:scene.OpComp,Arg:"FavIcon",Slot:4,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:6,},scene.Op{Code:scene.OpDynChild,Slot:7,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:8,}, func() any{ return ConcentricRadius(RadiusModal, ConcentricInsetM) }, func() any{ return CornerStyleContinuous }, func() any{ return bg() }, func() any{ return onClick }, func() any{ return FavIcon(scene.Props{}) }, func() any{ return FontCallout }, func() any{ return fg() }, func() any{ return f.Label })
}

func fpColumnHeader() *scene.Instance {
	headOf := tkMuted()
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-colhead",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border-bottom",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-bottom-width",Slot:2,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"width",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"240",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:4,},scene.Op{Code:scene.OpChildText,Arg:"名称",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"120",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:6,},scene.Op{Code:scene.OpChildText,Arg:"修改日期",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:8,},scene.Op{Code:scene.OpChildText,Arg:"大小",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:9,}, func() any{ return ThemeBg }, func() any{ return ThemeBorder }, func() any{ return HairlineWidth }, func() any{ return FontFootnote }, func() any{ return headOf() }, func() any{ return FontFootnote }, func() any{ return headOf() }, func() any{ return FontFootnote }, func() any{ return headOf() })
}

func fpRow(e pickerEntry, st *AppleFilePickerState, confirm func(scene.EventContext)) *scene.Instance {
	textOf := tkText()
	selected := func() bool { return st.IsSelected(e.Path) }
	bg := func() string {
		if selected() {
			return ThemeAccent
		}
		return ""
	}
	fg := func() string {
		if selected() {
			return ThemeOnAccent
		}
		return textOf()
	}
	// Finder 交互：普通单击替换选择；⌘/Ctrl 单击切换；Shift 单击选连续区间。
	// 单选模式忽略修饰键，退化为 SetSelected。
	onClick := func(ctx scene.EventContext) {
		if !st.Multiple() {
			st.SetSelected(e.Path)
			return
		}
		mods := scene.Modifier(0)
		if ctx.Synthetic != nil {
			mods = ctx.Synthetic.Mods
		}
		if mods.Has(scene.ModShift) {
			st.SelectRange(e.Path)
		} else if mods.Has(scene.ModCtrl) || mods.Has(scene.ModMeta) {
			st.ToggleSelected(e.Path)
		} else {
			st.SetSelected(e.Path)
		}
	}
	onDblClick := func(ctx scene.EventContext) {
		if e.IsDir {
			st.Navigate(e.Path)
			return
		}
		if !st.Multiple() {
			st.SetSelected(e.Path)
			confirm(ctx)
			return
		}
		// 多选：双击文件把该项并入选中集后确认整组；带修饰键时不确认（交给 onClick）。
		mods := scene.Modifier(0)
		if ctx.Synthetic != nil {
			mods = ctx.Synthetic.Mods
		}
		if mods.Has(scene.ModCtrl) || mods.Has(scene.ModMeta) || mods.Has(scene.ModShift) {
			return
		}
		if !st.IsSelected(e.Path) {
			st.SetSelected(e.Path)
		}
		confirm(ctx)
	}
	icon, tone := fpFileIcon(e.Name, e.IsDir)
	// 彩色卡片图标自带不透明底色，选中行（强调色背景）上依然清晰，
	// 故不覆盖成 onaccent；仅文字用 onaccent。tone 保持 fpFileIcon 的 "original"。
	RowIcon := func(scene.Props) *scene.Instance { return iconNode(icon, 16, tone) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-row",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"34",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:1,},scene.Op{Code:scene.OpEvent,Key:"onDblClick",Slot:2,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"16",Key:"width",},scene.Op{Code:scene.OpComp,Arg:"RowIcon",Slot:3,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"240",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:5,},scene.Op{Code:scene.OpDynChild,Slot:6,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"120",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:8,},scene.Op{Code:scene.OpDynChild,Slot:9,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:10,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:11,},scene.Op{Code:scene.OpDynChild,Slot:12,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:13,}, func() any{ return bg() }, func() any{ return onClick }, func() any{ return onDblClick }, func() any{ return RowIcon(scene.Props{}) }, func() any{ return FontBody }, func() any{ return fg() }, func() any{ return e.Name }, func() any{ return FontCallout }, func() any{ return fg() }, func() any{ return e.Mod }, func() any{ return FontCallout }, func() any{ return fg() }, func() any{ return e.Size })
}

func fpFileList(st *AppleFilePickerState, confirm func(scene.EventContext)) *scene.Instance {
	scrollTop := func() string { return strconv.FormatFloat(st.ScrollTop(), 'f', 0, 64) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-list",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"flex-grow",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"scroll",Key:"overflow",},scene.Op{Code:scene.OpDynAttr,Key:"scroll-top",Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpFor,Slot:3,},scene.Op{Code:scene.OpClose,},},N:4,}, func() any{ return ThemeBg }, func() any{ return scrollTop() }, func() any{ return fpColumnHeader() }, scene.ForGetterOfSignalTyped[pickerEntry,string](func() []pickerEntry { return st.Entries() },func(e pickerEntry) string { return e.Path },func(e func() pickerEntry) *scene.Instance { return fpRow(e(), st, confirm) }))
}

func fpFooter(st *AppleFilePickerState, confirm, cancel func(scene.EventContext)) *scene.Instance {
	hintOf := tkText()
	hint := func() string {
		paths := st.SelectedPaths()
		if len(paths) == 0 {
			return "未选择"
		}
		if len(paths) == 1 {
			return "已选择 " + filepath.Base(paths[0])
		}
		return "已选择 " + strconv.Itoa(len(paths)) + " 项"
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-footer",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"space-between",Key:"justify-content",},scene.Op{Code:scene.OpAttr,Arg:"56",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border-top",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-top-width",Slot:2,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:4,},scene.Op{Code:scene.OpDynChild,Slot:5,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-cancel",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:9,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:10,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:11,},scene.Op{Code:scene.OpChildText,Arg:"取消",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"fp-confirm",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:12,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:13,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:14,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:15,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:16,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:17,},scene.Op{Code:scene.OpChildText,Arg:"打开",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:18,}, func() any{ return ThemePanel }, func() any{ return ThemeBorder }, func() any{ return HairlineWidth }, func() any{ return FontCallout }, func() any{ return hintOf() }, func() any{ return hint() }, func() any{ return RadiusSmall }, func() any{ return CornerStyleContinuous }, func() any{ return ThemeFill }, func() any{ return ThemeText }, func() any{ return FontBody }, func() any{ return cancel }, func() any{ return RadiusSmall }, func() any{ return CornerStyleContinuous }, func() any{ return ThemeAccent }, func() any{ return ThemeOnAccent }, func() any{ return FontBody }, func() any{ return confirm })
}

// AppleFilePicker 构造苹果 Finder 风格文件选择器。
 func AppleFilePicker(props scene.Props) *scene.Instance {
	stateGet := scene.Get[*AppleFilePickerState](props, "state")
	title := scene.Get[string](props, "title")
	width := scene.Get[string](props, "width")
	height := scene.Get[string](props, "height")
	onPick := scene.Get[scene.Handler](props, "onPick")
	onCancel := scene.Get[scene.Handler](props, "onCancel")
	maskClose := boolGet(props, "maskClosable", false)
	typeGet := scene.Get[string](props, "type")
	isWindow := func() bool { return typeGet() == "window" }

	st := stateGet()
	if st == nil {
		st = NewAppleFilePickerState("", FileOptions{})
	}
	t := title()
	if t == "" {
		t = "打开"
	}
	w := width()
	if w == "" {
		w = "760"
	}
	heightRaw := height() // 调用方是否显式指定高度：指定则固定，未指定则随内容自适应
	h := heightRaw
	if h == "" {
		h = "480"
	}

	cancel := func(ctx scene.EventContext) {
		st.Close()
		if cb := onCancel(); cb != nil {
			cb(ctx)
		}
	}
	confirm := func(ctx scene.EventContext) {
		paths := st.SelectedPaths()
		if len(paths) == 0 {
			return
		}
		st.Close()
		if cb := onPick(); cb != nil {
			cb(withPaths(ctx, paths))
		}
	}
	onScrim := func(scene.EventContext) {
		if maskClose() {
			cancel(scene.EventContext{})
		}
	}

	// 根容器 flexGrow 铺满视口（GPUI 根挂在 size_full 容器里）。
	//
	// 两种形态的「面板样式必须完全一致」（标题栏/标题位置/边框/圆角/阴影/
	// 内边距/配色都用同一套 token），唯一区别只是面板放在哪里：
	//   - modal：flex 居中 + scrim 脱流铺满，面板浮在遮罩之上（760×480 固定尺寸）。
	//   - window：面板撑满整扇新窗口（无 scrim），尺寸即窗口尺寸；外观与 modal 面板一致，
	//             看起来就是「一扇长得跟模态面板一样的窗口」。
	// 因此圆角/边框/阴影不再按 isWindow 剥离——两种形态共享同样的样式 token。
	panelWidth := func() string {
		if isWindow() {
			return "" // 宽度撑满窗口；modal 用固定 760
		}
		return w
	}
	panelHeight := func() string {
		// window 形态由 helper 传入窗口高度，面板撑满窗口。
		// modal 且调用方显式传了 height：尊重固定值（兼容既有契约）。
		if isWindow() || heightRaw != "" {
			return h
		}
		// modal 且未传 height：面板高度随内容自适应（确定性布局，给 overflow=scroll
		// 一个明确边界）。固定高度会强制列表填满、内容少时留下大片空白，故按文件数
		// 算高度：固定部分（标题栏44 + 工具栏48 + 列头28 + 底栏56 = 176）+ 行数×34，
		// clamp 到 [minH, 480]，超出时列表滚动。（GPUI 后端现已支持 flex-grow，
		// 此处按内容定高仍是 modal 的既定设计，不依赖 flex 求解。）
		maxH := 480
		minH := 176 + 34 // 至少 1 行，空目录也不至于过矮
		px := 176 + len(st.Entries())*34
		if px < minH {
			px = minH
		}
		if px > maxH {
			px = maxH
		}
		return strconv.FormatFloat(float64(px), 'f', 0, 64)
	}
	// 面板装饰与 modal 完全一致：同样的圆角/边框/阴影 token。
	panelRadius := func() string { return RadiusModal }
	panelShadow := func() string { return ShadowModal }
	panelBorder := func() string { return ThemeHairline }
	panelBorderWidth := func() string { return HairlineWidth }
	panelGrow := func() string {
		if isWindow() {
			if h != "" {
				return "" // 有明确高度时不必靠 flexGrow 撑高
			}
			return "1"
		}
		return ""
	}
	rootAlign := func() string {
		if isWindow() {
			return ""
		}
		return "center"
	}
	rootJustify := func() string {
		if isWindow() {
			return ""
		}
		return "center"
	}
	// window 形态常开（窗口打开即可见），不受 isOpen 门控；modal 形态沿用开关。
	panelVisible := func() bool { return isWindow() || st.Open() }
	// 淡入淡出：modal 形态从条件卸载改为常驻 + opacity/pointer-events 切换
	// （后端 Animator 只对已存在节点做 transition，新挂载节点无 from 值可插值）。
	// window 形态 panelVisible 恒 true，opacity 恒 1、不受影响。
	panelOpacity := func() string {
		if panelVisible() {
			return "1"
		}
		return "0"
	}
	panelPointer := func() string {
		if panelVisible() {
			return "auto"
		}
		return "none"
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"apple-filepicker",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"flex-grow",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpOptAttr,Key:"align-items",Slot:0,},scene.Op{Code:scene.OpOptAttr,Key:"justify-content",Slot:1,},scene.Op{Code:scene.OpBranch,Slot:2,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"modal",Key:"gx-role",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:3,},scene.Op{Code:scene.OpOptAttr,Key:"height",Slot:4,},scene.Op{Code:scene.OpOptAttr,Key:"flex-grow",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:6,},scene.Op{Code:scene.OpOptAttr,Key:"border-radius",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:8,},scene.Op{Code:scene.OpOptAttr,Key:"border",Slot:9,},scene.Op{Code:scene.OpOptAttr,Key:"border-width",Slot:10,},scene.Op{Code:scene.OpOptAttr,Key:"box-shadow",Slot:11,},scene.Op{Code:scene.OpAttr,Arg:"hidden",Key:"overflow",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:12,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:13,},scene.Op{Code:scene.OpAttr,Arg:"opacity 180ms ease",Key:"transition",},scene.Op{Code:scene.OpDynChild,Slot:14,},scene.Op{Code:scene.OpDynChild,Slot:15,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"flex-grow",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"hidden",Key:"overflow",},scene.Op{Code:scene.OpDynChild,Slot:16,},scene.Op{Code:scene.OpDynChild,Slot:17,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpDynChild,Slot:18,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:19,}, func() any{ return rootAlign() }, func() any{ return rootJustify() }, scene.BranchGetter(func() int{if !isWindow() { return 0 }
return -1 }, func() *scene.Instance { return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"scrim",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"opacity 180ms ease",Key:"transition",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:4,}, func() any{ return ThemeScrim }, func() any{ return onScrim }, func() any{ return panelOpacity() }, func() any{ return panelPointer() }) }), func() any{ return panelWidth() }, func() any{ return panelHeight() }, func() any{ return panelGrow() }, func() any{ return ThemeBg }, func() any{ return panelRadius() }, func() any{ return CornerStyleContinuous }, func() any{ return panelBorder() }, func() any{ return panelBorderWidth() }, func() any{ return panelShadow() }, func() any{ return panelOpacity() }, func() any{ return panelPointer() }, func() any{ return fpTitleBar(st, t, cancel) }, func() any{ return fpToolbar(st) }, func() any{ return fpSidebar(st) }, func() any{ return fpFileList(st, confirm) }, func() any{ return fpFooter(st, confirm, cancel) })
}
