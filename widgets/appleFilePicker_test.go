package widgets

import (
	"os"
	"path/filepath"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 让 AppleFilePicker 的 Branch/DynAttr 当场解析（signal.Effect 是异步调度的）。
func bindPicker(st *AppleFilePickerState, props scene.Props) *scene.Instance {
	p := AppleFilePicker(props)
	p.BindReactive(syncEffect)
	return p
}

func TestAppleFilePickerClosedNoOverlay(t *testing.T) {
	st := NewAppleFilePickerState(t.TempDir(), FileOptions{})
	fp := bindPicker(st, scene.Props{"state": st})
	root := fp.Root()
	if findByGxRole(root, "modal") != nil || findByGxRole(root, "scrim") != nil {
		t.Error("初始关闭不应有 modal/scrim 子树")
	}
}

func TestAppleFilePickerOpenStructure(t *testing.T) {
	dir := t.TempDir()
	st := NewAppleFilePickerState(dir, FileOptions{})
	st.Show()
	fp := bindPicker(st, scene.Props{
		"state": st, "title": "打开图片", "width": "800", "height": "520",
	})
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
	fp := bindPicker(st, scene.Props{"state": st})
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
	fp := bindPicker(st, scene.Props{
		"state": st,
		"onPick": BindPick(func(paths []string) { picked = paths }),
		"onCancel": scene.Handler(func(scene.EventContext) { cancelled = true }),
	})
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
	fp2 := bindPicker(st, scene.Props{
		"state": st,
		"onCancel": scene.Handler(func(scene.EventContext) { cancelled = true }),
	})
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
		{"src", true, "folder", "cyan"},
		{"Main.java", false, "file-java", "orange"},
		{"README.md", false, "file-md", "blue"},
		{"main.go", false, "file-go", "cyan"},
		{"app.py", false, "file-py", "yellow"},
		{"index.tsx", false, "file-ts", "blue"},
		{"data.json", false, "file-json", "orange"},
		{"style.css", false, "file-css", "blue"},
		{"photo.PNG", false, "file-img", "purple"}, // 大小写不敏感
		{"archive.tar.gz", false, "file-zip", "yellow"},
		{"paper.pdf", false, "file-pdf", "red"},
		{"notes.txt", false, "file-txt", "muted"},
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
