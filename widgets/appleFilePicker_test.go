package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"os"
	"path/filepath"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 让 AppleFilePicker 的 Branch/DynAttr 当场解析（signal.Effect 是异步调度的）。
func bindPicker(st *AppleFilePickerState, props AppleFilePickerProps) *scene.Instance {
	p := AppleFilePicker(props)
	p.BindReactive(syncEffect)
	return p
}

func TestAppleFilePickerClosedNoOverlay(t *testing.T) {
	st := NewAppleFilePickerState(t.TempDir(), FileOptions{})
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	root := fp.Root()
	// 浮层常驻淡入：关闭态 modal/scrim 仍存在但 opacity=0、不拦截点击
	assertFadeHidden(t, findByGxRole(root, "modal"), "modal")
	assertFadeHidden(t, findByGxRole(root, "scrim"), "scrim")
}

func TestAppleFilePickerOpenStructure(t *testing.T) {
	dir := t.TempDir()
	st := NewAppleFilePickerState(dir, FileOptions{})
	st.Show()
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New("打开图片"),Width:Signal.New("800"),Height:Signal.New("520"),Type:Signal.New(""),})
	root := fp.Root()

	panel := findByGxRole(root, "modal")
	if panel == nil {
		t.Fatal("打开应有 gx-role=modal 面板")
	}
	if panel.Props["width"] != "800" || panel.Props["height"] != "520" {
		t.Errorf("尺寸 = %v x %v, want 800x520", panel.Props["width"], panel.Props["height"])
	}
	if panel.Props["border-radius"] != RadiusModal {
		t.Errorf("圆角 = %v, want %v", panel.Props["border-radius"], RadiusModal)
	}
	if findByGxRole(root, "scrim") == nil {
		t.Error("缺少遮罩 scrim")
	}
	// Finder 结构部件齐全
	for _, role := range []string{"fp-nav", "fp-path", "fp-search", "fp-sidebar", "fp-fav", "fp-list", "fp-colhead", "fp-footer", "fp-cancel", "fp-confirm", "fp-close"} {
		if findByGxRole(root, role) == nil {
			t.Errorf("缺少 Finder 部件 gx-role=%s", role)
		}
	}
	txt := scene.TextBackend{}.Paint(root)
	if !containsStr(txt, "打开图片") {
		t.Errorf("标题缺失: %q", txt)
	}
	if !containsStr(txt, "名称") || !containsStr(txt, "修改日期") || !containsStr(txt, "大小") {
		t.Errorf("列头缺失: %q", txt)
	}
}

func TestAppleFilePickerRealDirScan(t *testing.T) {
	dir := t.TempDir()
	// 构造真实磁盘目录：目录优先、隐藏文件过滤、扩展名过滤
	if err := os.MkdirAll(filepath.Join(dir, "alpha"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".hidden"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.png", "b.jpg", "note.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	st := NewAppleFilePickerState(dir, FileOptions{Filters: []string{".png", ".jpg"}})
	entries := st.Entries()
	if len(entries) == 0 {
		t.Fatal("读盘结果为空")
	}
	// 目录优先：第一项应为 alpha
	if entries[0].Name != "alpha" || !entries[0].IsDir {
		t.Errorf("目录未优先: %+v", entries[0])
	}
	// 隐藏目录被过滤
	for _, e := range entries {
		if e.Name == ".hidden" {
			t.Error("隐藏文件未被过滤")
		}
	}
	// note.txt 被扩展名过滤
	for _, e := range entries {
		if e.Name == "note.txt" {
			t.Error("扩展名过滤未生效")
		}
	}
	// a.png / b.jpg 应存在且带大小
	found := map[string]bool{}
	for _, e := range entries {
		found[e.Name] = true
		if !e.IsDir && e.Size == "" {
			t.Errorf("%s 缺少大小", e.Name)
		}
	}
	if !found["a.png"] || !found["b.jpg"] {
		t.Errorf("过滤后条目不全: %+v", entries)
	}
}

func TestAppleFilePickerRenderEntries(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "photo.png"), []byte("hello"), 0644)
	os.MkdirAll(filepath.Join(dir, "sub"), 0755)
	st := NewAppleFilePickerState(dir, FileOptions{})
	st.Show()
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	txt := scene.TextBackend{}.Paint(fp.Root())
	if !containsStr(txt, "photo.png") || !containsStr(txt, "sub") {
		t.Errorf("文件/目录行未渲染: %q", txt)
	}
}

func TestAppleFilePickerSelectConfirmCancel(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "pick.png")
	os.WriteFile(file, []byte("x"), 0644)

	st := NewAppleFilePickerState(dir, FileOptions{})
	st.Show()
	var picked []string
	cancelled := false
	fp := bindPicker(st, AppleFilePickerProps{State:st,OnPick:BindPick(func(paths []string) { picked = paths }),OnCancel:scene.Handler(func(scene.EventContext) { cancelled = true }),Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	root := fp.Root()

	// 点击 fp-confirm 未选中时不回传
	fireHandler(t, findByGxRole(root, "fp-confirm"), "onClick")
	if len(picked) != 0 {
		t.Fatal("未选中时确认不应回传")
	}

	// 选中目标行（找到名称匹配的 row）
	rows := collectByGxRole(root, "fp-row")
	if len(rows) == 0 {
		t.Fatal("无文件行")
	}
	var target *scene.Node
	for _, r := range rows {
		if containsStr(scene.TextBackend{}.Paint(r), "pick.png") {
			target = r
			break
		}
	}
	if target == nil {
		t.Fatal("未找到 pick.png 行")
	}
	fireHandler(t, target, "onClick")
	if st.Selected() != file {
		t.Errorf("选中 = %q, want %q", st.Selected(), file)
	}

	// 再确认 → 回传选中路径 + 关闭
	fireHandler(t, findByGxRole(root, "fp-confirm"), "onClick")
	if len(picked) != 1 || picked[0] != file {
		t.Errorf("回传 = %v, want [%s]", picked, file)
	}
	if st.Open() {
		t.Error("确认后应关闭")
	}

	// 取消回调
	st.Show()
	fp2 := bindPicker(st, AppleFilePickerProps{State:st,OnCancel:scene.Handler(func(scene.EventContext) { cancelled = true }),Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	fireHandler(t, findByGxRole(fp2.Root(), "fp-cancel"), "onClick")
	if !cancelled {
		t.Error("取消回调未触发")
	}
	if st.Open() {
		t.Error("取消后应关闭")
	}
}

func TestAppleFilePickerNavigation(t *testing.T) {
	base := t.TempDir()
	sub := filepath.Join(base, "sub")
	os.MkdirAll(sub, 0755)

	st := NewAppleFilePickerState(base, FileOptions{})
	if st.CanBack() {
		t.Error("初始不可后退")
	}
	st.Navigate(sub)
	if st.Dir() != sub {
		t.Errorf("导航后目录 = %q", st.Dir())
	}
	if !st.CanBack() {
		t.Error("导航后应可后退")
	}
	st.Back()
	if st.Dir() != base {
		t.Errorf("后退后目录 = %q, want %q", st.Dir(), base)
	}
	if !st.CanForward() {
		t.Error("后退后应可前进")
	}
	st.Forward()
	if st.Dir() != sub {
		t.Errorf("前进后目录 = %q", st.Dir())
	}
}

func TestAppleFilePickerSearchFilter(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "alpha.png"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(dir, "beta.png"), []byte("x"), 0644)
	st := NewAppleFilePickerState(dir, FileOptions{})
	st.SetQuery("alpha")
	entries := st.Entries()
	if len(entries) != 1 || entries[0].Name != "alpha.png" {
		t.Errorf("搜索过滤结果 = %+v, want [alpha.png]", entries)
	}
}

func TestAppleFilePickerFileIconMapping(t *testing.T) {
	cases := []struct {
		name  string
		isDir bool
		icon  string
		tone  string
	}{
		{"src", true, "file-folder", "original"},
		{"Main.java", false, "file-java", "original"},
		{"README.md", false, "file-md", "original"},
		{"main.go", false, "file-go", "original"},
		{"view.gx", false, "file-gx", "original"},
		{"app.py", false, "file-py", "original"},
		{"index.tsx", false, "file-ts", "original"},
		{"data.json", false, "file-json", "original"},
		{"style.css", false, "file-css", "original"},
		{"photo.PNG", false, "file-img", "original"},
		{"archive.tar.gz", false, "file-zip", "original"},
		{"paper.pdf", false, "file-pdf", "original"},
		{"notes.txt", false, "file-txt", "original"},
		{"App.vue", false, "file-vue", "original"},
		{"index.php", false, "file-php", "original"},
		{"main.rb", false, "file-ruby", "original"},
		{"Main.swift", false, "file-swift", "original"},
		{"Main.kt", false, "file-kt", "original"},
		{"res.docx", false, "file-doc", "original"},
		{"data.xlsx", false, "file-xls", "original"},
		{"slides.pptx", false, "file-ppt", "original"},
		{"song.mp3", false, "file-audio", "original"},
		{"clip.mp4", false, "file-video", "original"},
		{"font.ttf", false, "file-font", "original"},
		{"run.exe", false, "file-binary", "original"},
		{"conf.yaml", false, "file-yml", "original"},
		{".gitignore", false, "file-git", "original"},
		{"book.epub", false, "file-book", "original"},
		{"logo.fig", false, "file-design", "original"},
		{"unknown.xyz", false, "doc", "muted"}, // 未识别回退
	}
	for _, c := range cases {
		icon, tone := fpFileIcon(c.name, c.isDir)
		if icon != c.icon || tone != c.tone {
			t.Errorf("fpFileIcon(%q,%v) = (%q,%q), want (%q,%q)",
				c.name, c.isDir, icon, tone, c.icon, c.tone)
		}
	}
}

// fireRowClick 带修饰键触发行点击（Finder 多选交互）。
func fireRowClick(t *testing.T, n *scene.Node, mods scene.Modifier) {
	t.Helper()
	h := n.Handler("onClick")
	if h == nil {
		t.Fatal("行未绑定 onClick")
	}
	fn, ok := h.(scene.Handler)
	if !ok {
		t.Fatalf("onClick handler 类型错误: %T", h)
	}
	fn(scene.EventContext{Synthetic: &scene.SyntheticEvent{
		Type: scene.EvClick, NativeName: "onClick", Mods: mods,
	}})
}

// rowForName 在已绑定的 picker 里按显示名找 fp-row 节点。
func rowForName(t *testing.T, root *scene.Node, name string) *scene.Node {
	t.Helper()
	for _, r := range collectByGxRole(root, "fp-row") {
		if containsStr(scene.TextBackend{}.Paint(r), name) {
			return r
		}
	}
	t.Fatalf("未找到行 %q", name)
	return nil
}

func TestAppleFilePickerSingleSelectUnchanged(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.png", "b.png", "c.png"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0644)
	}
	st := NewAppleFilePickerState(dir, FileOptions{}) // 单选
	st.Show()
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	root := fp.Root()

	// 单选下点两行：只保留最后一项，SelectedPaths 恒为 1 项。
	fireRowClick(t, rowForName(t, root, "a.png"), scene.ModMeta)
	fireRowClick(t, rowForName(t, root, "b.png"), 0)
	if st.Selected() != filepath.Join(dir, "b.png") {
		t.Errorf("单选主选中 = %q", st.Selected())
	}
	if paths := st.SelectedPaths(); len(paths) != 1 || paths[0] != filepath.Join(dir, "b.png") {
		t.Errorf("单选回传 = %v, want 仅 b.png", paths)
	}
	if st.Multiple() {
		t.Error("单选模式 Multiple 应为 false")
	}
}

func TestAppleFilePickerMultiSelectToggleReplaceRange(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.png", "b.png", "c.png", "d.png"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0644)
	}
	st := NewAppleFilePickerState(dir, FileOptions{Multiple: true})
	st.Show()
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	root := fp.Root()
	rowA := rowForName(t, root, "a.png")
	rowB := rowForName(t, root, "b.png")
	rowC := rowForName(t, root, "c.png")

	// 普通单击 a → 只选 a。
	fireRowClick(t, rowA, 0)
	if paths := st.SelectedPaths(); len(paths) != 1 || paths[0] != filepath.Join(dir, "a.png") {
		t.Fatalf("普通单击后 = %v, want [a]", paths)
	}

	// ⌘ 单击 b → a、b 都选中（切换加入，不替换）。
	fireRowClick(t, rowB, scene.ModMeta)
	paths := st.SelectedPaths()
	if len(paths) != 2 {
		t.Fatalf("⌘单击后 = %v, want 2 项", paths)
	}
	if !st.IsSelected(filepath.Join(dir, "a.png")) || !st.IsSelected(filepath.Join(dir, "b.png")) {
		t.Errorf("⌘单击未保留 a 并加入 b: %v", paths)
	}

	// ⌘ 单击 b 再按一次 → 取消 b，只剩 a。
	fireRowClick(t, rowB, scene.ModCtrl)
	if paths := st.SelectedPaths(); len(paths) != 1 || paths[0] != filepath.Join(dir, "a.png") {
		t.Errorf("⌘再单击取消 = %v, want [a]", paths)
	}

	// Shift 单击 c → 从锚点 b 到 c 的区间并入（b、c）。
	fireRowClick(t, rowB, 0) // 先把锚点设为 b（普通单击替换）
	fireRowClick(t, rowC, scene.ModShift)
	paths = st.SelectedPaths()
	if len(paths) != 2 || !st.IsSelected(filepath.Join(dir, "b.png")) || !st.IsSelected(filepath.Join(dir, "c.png")) {
		t.Errorf("Shift 区间 = %v, want [b c]", paths)
	}

	// 普通单击 d → 替换，只剩 d。
	fireRowClick(t, rowForName(t, root, "d.png"), 0)
	if paths := st.SelectedPaths(); len(paths) != 1 || paths[0] != filepath.Join(dir, "d.png") {
		t.Errorf("普通单击替换 = %v, want [d]", paths)
	}
}

func TestAppleFilePickerMultiSelectConfirmPaths(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.png", "b.png"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0644)
	}
	st := NewAppleFilePickerState(dir, FileOptions{Multiple: true})
	st.Show()
	var picked []string
	fp := bindPicker(st, AppleFilePickerProps{State:st,OnPick:BindPick(func(paths []string) { picked = paths }),Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	root := fp.Root()
	fireRowClick(t, rowForName(t, root, "a.png"), 0)
	fireRowClick(t, rowForName(t, root, "b.png"), scene.ModMeta)
	fireHandler(t, findByGxRole(root, "fp-confirm"), "onClick")

	if len(picked) != 2 {
		t.Fatalf("多选回传数量 = %d, want 2: %v", len(picked), picked)
	}
	want := map[string]bool{filepath.Join(dir, "a.png"): true, filepath.Join(dir, "b.png"): true}
	for _, p := range picked {
		if !want[p] {
			t.Errorf("回传了非选中路径 %q", p)
		}
	}
	if st.Open() {
		t.Error("确认后应关闭")
	}
	// 多选导航后应清空选中集。
	st.Show()
	st.SetSelected(filepath.Join(dir, "a.png"))
	st.SetQuery("zzz-no-match") // 触发 scan；选中保留（搜索不清）
	if len(st.SelectedPaths()) != 1 {
		t.Errorf("搜索不应清空选中, got %v", st.SelectedPaths())
	}
}

func TestAppleFilePickerMultiSelectFooterHint(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.png", "b.png"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0644)
	}
	st := NewAppleFilePickerState(dir, FileOptions{Multiple: true})
	st.Show()
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	root := fp.Root()
	fireRowClick(t, rowForName(t, root, "a.png"), 0)
	fireRowClick(t, rowForName(t, root, "b.png"), scene.ModMeta)
	// 重新绑定让 footer 的 hint 动态槽位重解析。
	fp2 := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New(""),Width:Signal.New(""),Height:Signal.New(""),Type:Signal.New(""),})
	txt := scene.TextBackend{}.Paint(fp2.Root())
	if !containsStr(txt, "已选择 2 项") {
		t.Errorf("多选底部提示未显示数量: %q", txt)
	}
}

// collectByGxRole 返回所有匹配 role 的节点（findByGxRole 只返回首个）。
func collectByGxRole(n *scene.Node, role string) []*scene.Node {
	var out []*scene.Node
	var walk func(*scene.Node)
	walk = func(x *scene.Node) {
		if x == nil {
			return
		}
		if v, ok := x.Props["gx-role"].(string); ok && v == role {
			out = append(out, x)
		}
		for _, c := range x.Children {
			walk(c)
		}
	}
	walk(n)
	return out
}
