package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	"github.com/robertpanvip/gox-core/runtime/canvas"
	gxicon "github.com/robertpanvip/gox-core/runtime/icon"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// namedIconCases 覆盖各分区的代表性具名组件，验证 GX 源码常量 → 矢量指令链路。
var namedIconCases = []struct {
	name string
	fn   func(IconProps) *scene.Instance
}{
	{"house", IconHouse},
	{"chevron-right", IconChevronRight},
	{"plus", IconPlus},
	{"search", IconSearch},
	{"play", IconPlay},
	{"heart", IconHeart},
	{"bell", IconBell},
	{"warning", IconWarning},
	{"moon", IconMoon},
	// 新增分区代表
	{"grid", IconGrid},
	{"list", IconList},
	{"eye", IconEye},
	{"eye-off", IconEyeOff},
	{"refresh", IconRefresh},
	{"filter", IconFilter},
	{"send", IconSend},
	{"wifi", IconWifi},
	{"bolt", IconBolt},
	{"cart", IconCart},
	{"chart", IconChart},
	{"zoom-in", IconZoomIn},
	// 表单与编辑分区代表
	{"text-field", IconTextField},
	{"checkbox", IconCheckbox},
	{"toggle", IconToggle},
	{"sidebar", IconSidebar},
	{"pencil", IconPencil},
	// 文件类型分区代表（含新增类型）
	{"file-java", IconFileJava}, {"file-md", IconFileMd}, {"file-py", IconFilePy},
	{"file-json", IconFileJson}, {"file-img", IconFileImg}, {"file-pdf", IconFilePdf},
	{"file-folder", IconFileFolder}, {"file-vue", IconFileVue}, {"file-doc", IconFileDoc},
	{"file-audio", IconFileAudio}, {"file-video", IconFileVideo}, {"file-git", IconFileGit},
	{"file-gx", IconFileGx},
	{"home(alias)", IconHome},
	{"user(alias)", IconUser},
	{"settings(alias)", IconSettings},
}

func TestNamedIcon_AllProduceVectorCanvas(t *testing.T) {
	for _, tc := range namedIconCases {
		t.Run(tc.name, func(t *testing.T) {
			inst := tc.fn(IconProps{Size:24,Color:Signal.New("#ff0000"),Name:Signal.New(""),Src:Signal.New(""),Tone:Signal.New(""),StrokeWidth:nil})
			n := findKind(inst.Root(), "canvas")
			if n == nil {
				t.Fatal("应产出 Kind=canvas 节点")
			}
			if n.Props["width"] != "24" || n.Props["height"] != "24" {
				t.Fatalf("尺寸未透传: %v", n.Props)
			}
			raw, ok := n.Props[canvas.PropKey].(string)
			if !ok || raw == "" || raw == "[]" {
				t.Fatalf("应含矢量指令: %v", n.Props[canvas.PropKey])
			}
			ops := canvas.Decode(raw)
			if len(ops) == 0 {
				t.Fatal("解码后应有绘制指令")
			}
			// 具名组件固定 color=#ff0000，应注入每条指令的 stroke 或 fill。
			found := false
			for _, op := range ops {
				if op.Stroke == "#ff0000" || op.Fill == "#ff0000" {
					found = true
				}
			}
			if !found {
				t.Fatalf("color 未注入: %+v", ops)
			}
		})
	}
}

func TestNamedIcon_ToneColor(t *testing.T) {
	// 不传 color，tone=red 应取苹果红（通用 Icon 解析逻辑复用）。
	inst := IconHeart(IconProps{Tone:Signal.New("red"),Name:Signal.New(""),Src:Signal.New(""),Color:Signal.New(""),})
	n := findKind(inst.Root(), "canvas")
	ops := canvas.Decode(n.Props[canvas.PropKey].(string))
	found := false
	for _, op := range ops {
		if op.Stroke == AppleRed || op.Fill == AppleRed {
			found = true
		}
	}
	if !found {
		t.Fatalf("tone=red 未注入苹果红: %+v", ops)
	}
}

func TestNamedIcon_StrokeWidthScale(t *testing.T) {
	// stroke-width=3 随 size=20 缩放：scale=20/24 → 2.5
	inst := IconPlus(IconProps{Size:20,StrokeWidth:3,Color:Signal.New("#fff"),Name:Signal.New(""),Src:Signal.New(""),Tone:Signal.New(""),})
	n := findKind(inst.Root(), "canvas")
	ops := canvas.Decode(n.Props[canvas.PropKey].(string))
	if len(ops) == 0 {
		t.Fatal("应有指令")
	}
	if ops[0].StrokeWidth < 2.4 || ops[0].StrokeWidth > 2.6 {
		t.Fatalf("stroke-width 缩放错误: %f", ops[0].StrokeWidth)
	}
}

func TestNamedIcon_AliasEqualsCanonical(t *testing.T) {
	// IconHome 应与 IconHouse 产出完全相同的矢量指令（同一 SVG 常量）。
	a := canvas.Decode(findKind(IconHome(IconProps{Size:20,Color:Signal.New("#fff"),Name:Signal.New(""),Src:Signal.New(""),Tone:Signal.New(""),}).Root(), "canvas").Props[canvas.PropKey].(string))
	b := canvas.Decode(findKind(IconHouse(IconProps{Size:20,Color:Signal.New("#fff"),Name:Signal.New(""),Src:Signal.New(""),Tone:Signal.New(""),}).Root(), "canvas").Props[canvas.PropKey].(string))
	if len(a) != len(b) {
		t.Fatalf("别名与规范名指令数不同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("别名与规范名指令不一致 @%d: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestNamedIcon_SVGMatchBuiltin(t *testing.T) {
	// GX 源码常量应与 runtime/icon 内置表逐字节一致（防止组件库与运行时漂移）。
	cases := map[string]string{
		"house": svgHouse, "search": svgSearch, "heart": svgHeart,
		"gear": svgGear, "warning": svgWarning, "moon": svgMoon,
		"grid": svgGrid, "eye": svgEye, "eye-off": svgEyeOff,
		"refresh": svgRefresh, "send": svgSend, "wifi": svgWifi,
		"bolt": svgBolt, "cart": svgCart, "chart": svgChart,
		"zoom-in": svgZoomIn, "zoom-out": svgZoomOut, "mic": svgMic,
		"text-field": svgTextField, "checkbox": svgCheckbox, "radio": svgRadio,
		"toggle": svgToggle, "sidebar": svgSidebar, "pencil": svgPencil,
		"command": svgCommand,
		// 文件类型（源码常量须与运行时内置表逐字节一致）
		"file-java": svgFileJava,
		"file-md": svgFileMd,
		"file-go": svgFileGo,
		"file-gx": svgFileGx,
		"file-py": svgFilePy,
		"file-js": svgFileJs,
		"file-ts": svgFileTs,
		"file-json": svgFileJson,
		"file-html": svgFileHtml,
		"file-css": svgFileCss,
		"file-rust": svgFileRust,
		"file-c": svgFileC,
		"file-shell": svgFileShell,
		"file-sh": svgFileSh,
		"file-img": svgFileImg,
		"file-zip": svgFileZip,
		"file-pdf": svgFilePdf,
		"file-txt": svgFileTxt,
		"file-xml": svgFileXml,
		"file-csv": svgFileCsv,
		"file-db": svgFileDb,
		"file-folder": svgFileFolder,
		"file-vue": svgFileVue,
		"file-php": svgFilePhp,
		"file-ruby": svgFileRuby,
		"file-swift": svgFileSwift,
		"file-kt": svgFileKt,
		"file-doc": svgFileDoc,
		"file-xls": svgFileXls,
		"file-ppt": svgFilePpt,
		"file-audio": svgFileAudio,
		"file-video": svgFileVideo,
		"file-font": svgFileFont,
		"file-binary": svgFileBinary,
		"file-yml": svgFileYml,
		"file-git": svgFileGit,
		"file-book": svgFileBook,
		"file-design": svgFileDesign,
	}
	for name, svg := range cases {
		builtin, ok := gxicon.Lookup(name)
		if !ok {
			t.Fatalf("内置表缺少 %q", name)
		}
		if builtin != svg {
			t.Fatalf("内置 SVG %q 与组件库常量不一致", name)
		}
	}
}

// allNamedIcons 汇总所有具名组件（规范名 + 别名），用于穷举验证。
var allNamedIcons = map[string]func(IconProps) *scene.Instance{
	"house": IconHouse, "chevron-left": IconChevronLeft, "chevron-right": IconChevronRight,
	"chevron-up": IconChevronUp, "chevron-down": IconChevronDown,
	"expand-all": IconExpandAll, "collapse-all": IconCollapseAll, "locate": IconLocate,
	"arrow-left": IconArrowLeft, "arrow-right": IconArrowRight, "arrow-up": IconArrowUp, "arrow-down": IconArrowDown,
	"plus": IconPlus, "minus": IconMinus, "close": IconClose, "check": IconCheck, "edit": IconEdit,
	"trash": IconTrash, "search": IconSearch, "share": IconShare, "download": IconDownload,
	"upload": IconUpload, "link": IconLink,
	"play": IconPlay, "pause": IconPause, "camera": IconCamera, "photo": IconPhoto,
	"person": IconPerson, "heart": IconHeart, "star": IconStar, "bell": IconBell, "gear": IconGear,
	"folder": IconFolder, "bookmark": IconBookmark, "mail": IconMail, "lock": IconLock,
	"calendar": IconCalendar, "clock": IconClock, "location": IconLocation,
	"info": IconInfo, "warning": IconWarning, "cloud": IconCloud, "sun": IconSun, "moon": IconMoon,
	"grid": IconGrid, "list": IconList, "menu": IconMenu, "more": IconMore,
	"eye": IconEye, "eye-off": IconEyeOff,
	"refresh": IconRefresh, "filter": IconFilter, "sliders": IconSliders,
	"paperclip": IconPaperclip, "send": IconSend, "reply": IconReply, "volume": IconVolume, "mic": IconMic,
	"wifi": IconWifi, "battery": IconBattery, "bolt": IconBolt, "power": IconPower,
	"logout": IconLogout, "login": IconLogin,
	"tag": IconTag, "flag": IconFlag, "doc": IconDoc, "cart": IconCart, "card": IconCard,
	"chart": IconChart, "zoom-in": IconZoomIn, "zoom-out": IconZoomOut,
	// 表单与编辑
	"text-field": IconTextField, "textarea": IconTextarea, "checkbox": IconCheckbox,
	"check-square": IconCheckSquare, "radio": IconRadio, "select": IconSelect,
	"stepper": IconStepper, "toggle": IconToggle, "slider": IconSlider,
	"sidebar": IconSidebar, "tab": IconTab, "toolbar": IconToolbar,
	"pencil": IconPencil, "eraser": IconEraser, "cursor": IconCursor, "command": IconCommand,
	// 文件类型（37 个彩色卡片图标）
	"file-java": IconFileJava,
	"file-md": IconFileMd,
	"file-go": IconFileGo,
	"file-gx": IconFileGx,
	"file-py": IconFilePy,
	"file-js": IconFileJs,
	"file-ts": IconFileTs,
	"file-json": IconFileJson,
	"file-html": IconFileHtml,
	"file-css": IconFileCss,
	"file-rust": IconFileRust,
	"file-c": IconFileC,
	"file-shell": IconFileShell,
	"file-sh": IconFileSh,
	"file-img": IconFileImg,
	"file-zip": IconFileZip,
	"file-pdf": IconFilePdf,
	"file-txt": IconFileTxt,
	"file-xml": IconFileXml,
	"file-csv": IconFileCsv,
	"file-db": IconFileDb,
	"file-folder": IconFileFolder,
	"file-vue": IconFileVue,
	"file-php": IconFilePhp,
	"file-ruby": IconFileRuby,
	"file-swift": IconFileSwift,
	"file-kt": IconFileKt,
	"file-doc": IconFileDoc,
	"file-xls": IconFileXls,
	"file-ppt": IconFilePpt,
	"file-audio": IconFileAudio,
	"file-video": IconFileVideo,
	"file-font": IconFileFont,
	"file-binary": IconFileBinary,
	"file-yml": IconFileYml,
	"file-git": IconFileGit,
	"file-book": IconFileBook,
	"file-design": IconFileDesign,
	"home(alias)": IconHome, "user(alias)": IconUser, "settings(alias)": IconSettings,
}

// TestAllNamedIconsProduceVector 穷举所有具名组件：每个都必须产出非空矢量指令，
// 防止新增图标时漏接组件或 SVG 常量写错导致静默空白。
func TestAllNamedIconsProduceVector(t *testing.T) {
	// 规范名数量应与具名组件表一致（不含 3 个别名）。
	canonical := len(gxicon.Names())
	if len(allNamedIcons) != canonical+3 {
		t.Fatalf("具名组件数 %d ≠ 内置图标数 %d + 3 别名", len(allNamedIcons), canonical)
	}
	for name, fn := range allNamedIcons {
		t.Run(name, func(t *testing.T) {
			inst := fn(IconProps{Size:24,Color:Signal.New("#123456"),Name:Signal.New(""),Src:Signal.New(""),Tone:Signal.New(""),StrokeWidth:nil})
			n := findKind(inst.Root(), "canvas")
			if n == nil {
				t.Fatal("缺 canvas 节点")
			}
			ops := canvas.Decode(n.Props[canvas.PropKey].(string))
			if len(ops) == 0 {
				t.Fatal("矢量指令为空")
			}
			for _, op := range ops {
				if op.Kind == canvas.OpPath && op.D == "" {
					t.Fatal("存在空 path 指令")
				}
			}
		})
	}
}
