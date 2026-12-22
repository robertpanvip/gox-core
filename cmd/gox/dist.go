package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/module"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// dist.go — gox dist：把 GX 项目转译并与手写 Go 依赖整体外迁到独立目录。
//
// 与 `gox build -root` 的区别：
//   - build -root：产物写在各 .gx 旁（app.gx → app.go），与手写 .go 同包共存；
//   - dist：把「全部编译产物 + 同目录手写 .go 依赖 + go.mod/go.sum」镜像到 -out 目录，
//     源码树保持纯净（只有 .gx 和你自己维护的手写 .go）。
//
// 为什么能整体外迁而不破坏引用：Go 以「目录=包」组织，手写 .go 反向引用 .gx 产物
// （如 editor_compat.go 用 app.gx 里的 editorState）要求二者同包同目录。dist 把
// 源码树结构原样镜像到 out，.gx 换成编译产物 .go、手写 .go 原样复制，二者在 out
// 里仍同目录同包，互引不断。module path 不变、相对路径结构不变，故 import 无需重写；
// go.mod 里相对 replace 目标改用相对 out 的路径，保证 out 可独立 go build。

type distFlags struct {
	root     string // 源码根目录
	out      string // 输出目录（必需）
	module   string // runtime module 路径
	prefer   string // gx / go
	check    bool   // 转译后在 out 里跑 go build 校验
	replaces []string
}

func parseDistFlags(args []string) (*distFlags, error) {
	f := &distFlags{root: ".", module: "github.com/robertpanvip/gox-core", prefer: "gx"}
	positional := 0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-root":
			// -root 是 <root> 位置参数的别名，兼容 build 的用法。
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-root 缺少参数")
			}
			i++
			f.root = args[i]
			positional++
		case "-out":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-out 缺少参数")
			}
			i++
			f.out = args[i]
		case "-module":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-module 缺少参数")
			}
			i++
			f.module = args[i]
		case "-prefer":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-prefer 缺少参数")
			}
			i++
			f.prefer = args[i]
		case "-check":
			f.check = true
		case "-replace":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-replace 缺少参数")
			}
			i++
			f.replaces = append(f.replaces, args[i])
		default:
			// 第一个位置参数作为源码根（<root>）。
			if strings.HasPrefix(args[i], "-") || positional > 0 {
				return nil, fmt.Errorf("未知参数 %q", args[i])
			}
			f.root = args[i]
			positional++
		}
	}
	if f.out == "" {
		return nil, fmt.Errorf("dist: 需要 -out <dir>")
	}
	if f.prefer != "gx" && f.prefer != "go" {
		return nil, fmt.Errorf("-prefer 只支持 gx 或 go，得到 %q", f.prefer)
	}
	return f, nil
}

func cmdDist(args []string) error {
	f, err := parseDistFlags(args)
	if err != nil {
		return err
	}
	return runDist(f, os.Stdout, os.Stderr)
}

// runDist 是 dist 的核心逻辑，stdout/stderr 可注入便于测试。
func runDist(f *distFlags, stdout, stderr io.Writer) error {
	rootAbs, err := filepath.Abs(f.root)
	if err != nil {
		return err
	}
	outAbs, err := filepath.Abs(f.out)
	if err != nil {
		return err
	}
	// 安全闸门：out 不能等于源码根或是其祖先，否则清空 out 会删掉源码。
	if err := checkDistOut(rootAbs, outAbs); err != nil {
		return err
	}

	// 不提前清空 out：out 常是 root 的子目录（如项目根的 gxdist/），上次构建残留的
	// .gx 不能当成本次源码扫入。改用 LoadProjectLenientExcluding 在扫描阶段排除 out
	// 子树，而不是靠删除——这样任一后续失败（语义检查/编译错误/模块错误）都不会
	// 破坏上一次成功构建的有效产物。真正的清空推迟到全部校验通过、写盘之前。
	projModule := readProjectModule(rootAbs)
	if projModule == "" {
		projModule = f.module
	}
	prefer := module.PreferGX
	if f.prefer == "go" {
		prefer = module.PreferGo
	}
	// 用宽松版：跳过 samples/ 等目录下的无 package 声明 GX 片段（展示素材，
	// 不参与编译），否则真实项目会被这些素材阻断。
	proj, err := module.LoadProjectLenientExcluding(rootAbs, projModule, prefer, outAbs)
	if err != nil {
		return err
	}
	proj.RuntimeModule = f.module

	// 收集所有 .gx（排除 git/vendor/node_modules 与 out 子树），取第一个作入口。
	gxFiles, err := collectGXFiles(rootAbs, outAbs)
	if err != nil {
		return err
	}
	if len(gxFiles) == 0 {
		return fmt.Errorf("源码根 %s 下没有 .gx 文件", rootAbs)
	}
	files, err := proj.Build(gxFiles[0])
	if err != nil {
		return err
	}

	// 诊断：编译闸门与 GX 语义错误在写盘前阻断。
	var gxDiags []gxFileDiagnostic
	for _, cf := range files {
		if cf.InvalidGo {
			return fmt.Errorf("转译失败：%s 生成非法 Go（运行 gox check 查看完整诊断）", cf.SourcePath)
		}
		if cf.Analysis != nil {
			rel, _ := filepath.Rel(rootAbs, cf.SourcePath)
			for _, d := range cf.Analysis.Diagnostics() {
				gxDiags = append(gxDiags, gxFileDiagnostic{
					File: filepath.ToSlash(rel), Line: d.Pos.Line, Col: d.Pos.Col,
					Code: d.Code, Message: d.Message,
				})
			}
		}
	}
	if len(gxDiags) > 0 {
		for _, d := range gxDiags {
			fmt.Fprintf(stderr, "  %s:%d:%d: %s: %s\n", d.File, d.Line, d.Col, d.Code, d.Message)
		}
		return fmt.Errorf("GX 语义检查未通过：未生成 dist")
	}

	// 到这里：项目扫描、GX 转译、语义检查全部通过，才清空 out 写盘。
	// 此前任何失败都不会触碰旧产物（数据安全）。
	if err := os.RemoveAll(outAbs); err != nil {
		return err
	}
	if err := os.MkdirAll(outAbs, 0755); err != nil {
		return err
	}

	// 按源码树结构重建 out。
	// 1) 先镜像手写 .go（非 _test.go）——产物随后覆盖同名文件。
	if err := mirrorHandwrittenGo(rootAbs, outAbs); err != nil {
		return err
	}
	// 2) 写入编译产物，覆盖源码树里可能残留的同名旧 .go。
	for _, cf := range files {
		rel, _ := filepath.Rel(rootAbs, cf.SourcePath)
		goRel := strings.TrimSuffix(rel, ".gx") + ".go"
		if err := atomicWrite(filepath.Join(outAbs, goRel), []byte(cf.GoSource)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "已生成 %s\n", filepath.ToSlash(goRel))
	}
	// 3) go.mod / go.sum：相对 replace 目标改写为相对 out 的路径。
	srcMod := findGoMod(rootAbs)
	if srcMod == "" {
		return fmt.Errorf("源码根 %s 下找不到 go.mod", rootAbs)
	}
	modData, err := rewriteGoModForDist(srcMod, outAbs)
	if err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(outAbs, "go.mod"), modData); err != nil {
		return err
	}
	if sum := filepath.Join(filepath.Dir(srcMod), "go.sum"); fileExists(sum) {
		if data, err := os.ReadFile(sum); err == nil {
			if err := atomicWrite(filepath.Join(outAbs, "go.sum"), data); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(stdout, "dist 已生成到 %s（%d 个 .gx 产物）\n", filepath.ToSlash(f.out), len(files))

	// 可选：在 out 里用真实 go build 校验（GOWORK=off 避免上层 workspace 干扰）。
	if f.check {
		cmd := exec.Command("go", "build", "./...")
		cmd.Dir = outAbs
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if o, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("dist 构建检查失败：%v\n%s", err, o)
		}
		fmt.Fprintln(stdout, "dist 构建检查通过")
	}
	return nil
}

// checkDistOut 拒绝 out == root 或 out 为 root 的祖先（清空 out 会删源码）。
// 用 Rel(out, root)：只有当 root 位于 out 内部（含相等）时才危险；
// out 是 root 的子目录或兄弟目录都安全。
func checkDistOut(root, out string) error {
	rel, err := filepath.Rel(out, root)
	if err != nil {
		return err
	}
	safe := rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
	if !safe {
		return fmt.Errorf("-out 不能等于源码根目录或是其祖先（会删除源码）：%s", out)
	}
	return nil
}

// collectGXFiles 收集 root 下所有 .gx，跳过 .git/vendor/node_modules 与 out 子树。
func collectGXFiles(root, out string) ([]string, error) {
	var outFiles []string
	err := filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if fi.IsDir() {
			b := fi.Name()
			if b == ".git" || b == "vendor" || b == "node_modules" {
				return filepath.SkipDir
			}
			if filepath.Clean(path) == filepath.Clean(out) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".gx") {
			// 与 LoadProjectLenient 一致：跳过无 package 声明的 GX 片段，
			// 避免把展示素材误选为转译入口。
			src, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			if syntaxapi.ScanPackageName(string(src)) == "" {
				return nil
			}
			outFiles = append(outFiles, path)
		}
		return nil
	})
	sortStrings(outFiles)
	return outFiles, err
}

// mirrorHandwrittenGo 把 root 下的手写 .go（非 _test.go）按相对路径复制到 out。
func mirrorHandwrittenGo(root, out string) error {
	return filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if fi.IsDir() {
			b := fi.Name()
			if b == ".git" || b == "vendor" || b == "node_modules" {
				return filepath.SkipDir
			}
			if filepath.Clean(path) == filepath.Clean(out) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		return atomicWrite(filepath.Join(out, rel), data)
	})
}

// rewriteGoModForDist 读源 go.mod，把相对路径的 replace 目标改写为相对 outDir 的路径，
// 其余指令原样保留。这样 out/go.mod 可独立解析所有本地依赖。
func rewriteGoModForDist(srcPath, outDir string) ([]byte, error) {
	b, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	srcDir := filepath.Dir(srcPath)
	lines := strings.Split(string(b), "\n")
	inBlock := false
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		if t == "replace (" {
			inBlock = true
			continue
		}
		if inBlock && t == ")" {
			inBlock = false
			continue
		}
		if !inBlock && !strings.HasPrefix(t, "replace ") {
			continue
		}
		if rewritten, ok := rewriteReplaceTarget(raw, srcDir, outDir, inBlock); ok {
			lines[i] = rewritten
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// rewriteReplaceTarget 把单条 replace 行的相对目标改为相对 outDir 的路径。
func rewriteReplaceTarget(line, srcDir, outDir string, inBlock bool) (string, bool) {
	body := strings.TrimSpace(line)
	prefix := ""
	if inBlock {
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		prefix = indent
	} else {
		prefix = "replace "
		body = strings.TrimSpace(strings.TrimPrefix(body, "replace "))
	}
	// 保留行尾注释。
	comment := ""
	if idx := strings.Index(body, "//"); idx >= 0 {
		comment = " " + strings.TrimSpace(body[idx:])
		body = strings.TrimSpace(body[:idx])
	}
	parts := strings.SplitN(body, "=>", 2)
	if len(parts) != 2 {
		return line, false
	}
	targetFields := strings.Fields(parts[1])
	if len(targetFields) == 0 || !strings.HasPrefix(targetFields[0], ".") {
		return line, false // 绝对路径或 module path，无需改写
	}
	abs := filepath.Join(srcDir, targetFields[0])
	rel, err := filepath.Rel(outDir, abs)
	if err != nil {
		return line, false
	}
	newTarget := filepath.ToSlash(rel)
	if !strings.HasPrefix(newTarget, ".") {
		newTarget = "./" + newTarget
	}
	newBody := strings.TrimSpace(parts[0]) + " => " + newTarget
	if len(targetFields) > 1 {
		newBody += " " + strings.Join(targetFields[1:], " ")
	}
	return prefix + newBody + comment, true
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}
