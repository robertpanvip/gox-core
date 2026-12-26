package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/module"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// distOriginFile 是每个 dist 备份目录内的归属元数据文件，记录备份对应的原始 out
// 绝对路径。崩溃恢复时据此只处理归属于当前 out 的备份，避免误删/误恢复同父目录下
// 其他输出目录（如 build/dist-a 与 build/dist-b）的备份。
const distOriginFile = ".gox-dist-origin"

const (
	distOldPrefix = ".gox-dist-old-"
	distTmpPrefix = ".gox-dist-tmp-"
)

// distKey 返回 out 绝对路径的短哈希，写进备份/临时目录名，作为归属的第一层区分。
func distKey(outAbs string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(outAbs)))
	return hex.EncodeToString(sum[:4])
}

// readDistOrigin 读备份目录的归属元数据；无元数据返回空串。
func readDistOrigin(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, distOriginFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// writeDistOrigin 把归属元数据写入备份目录。
func writeDistOrigin(dir, outAbs string) error {
	return os.WriteFile(filepath.Join(dir, distOriginFile), []byte(filepath.Clean(outAbs)), 0644)
}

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

	// 写盘前先定位 go.mod：这是写盘阶段的必要输入，提前到创建临时目录之前，
	// 失败时连临时目录都不必建。
	srcMod := findGoMod(rootAbs)
	if srcMod == "" {
		return fmt.Errorf("源码根 %s 下找不到 go.mod", rootAbs)
	}

	// 到这里：项目扫描、GX 转译、语义检查全部通过。
	// 采用「同级临时目录 + 原子替换」提交，彻底保证数据安全：
	//  - 在 out 的同级建唯一临时目录，所有写盘都落在它里面；
	//  - 可选校验也在临时目录内跑；
	//  - 全部通过后，旧 out 挪到备份、临时目录扶正为 out，最后删备份。
	// 任一步失败都不触碰旧产物：扫描/转译/语义阶段本就没写盘；写盘/校验阶段在
	// 临时目录进行；提交阶段有备份回滚。这覆盖了此前「写盘后才跑 -check，
	// 失败时旧产物已被替换」的遗留边界。
	parent := filepath.Dir(outAbs)
	// 必须先建父目录：MkdirTemp 不会创建父目录，若 out 形如 ./build/dist 且
	// ./build 尚不存在，直接在 parent 建临时目录会失败。
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	// 崩溃恢复：上次进程若在「旧 out→备份」与「临时目录→out」之间崩溃，会留下
	// 一个 .gox-dist-old-* 备份且 out 可能不存在。先恢复/清理它们，避免旧产物
	// 永久丢失、也避免本次提交后再残留垃圾备份。
	if err := recoverDistBackups(parent, outAbs, stderr); err != nil {
		return err
	}
	// 临时目录名带 out 归属哈希，崩溃残留时 recover 只清理归属自己的 tmp。
	tmpDir, err := os.MkdirTemp(parent, distTmpPrefix+distKey(outAbs)+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir) // 提交成功后 tmpDir 已不存在，RemoveAll 幂等。

	// 所有产物写入 tmpDir。go.mod 的相对 replace 目标按最终 outAbs 计算；
	// tmpDir 与 outAbs 同级，相对路径一致，故临时目录内的 -check 也能正确解析。
	if err := writeDistTree(rootAbs, tmpDir, outAbs, files, srcMod, stdout); err != nil {
		return err
	}

	// 可选：在临时目录里用真实 go build 校验（GOWORK=off 避免上层 workspace 干扰）。
	// 此时若失败，旧 out 完全未被动过。
	if f.check {
		cmd := exec.Command("go", "build", "./...")
		cmd.Dir = tmpDir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if o, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("dist 构建检查失败：%v\n%s", err, o)
		}
		fmt.Fprintln(stdout, "dist 构建检查通过")
	}

	// 原子提交：旧 out → 备份，临时目录 → out，删备份；失败即回滚。
	backup := ""
	if _, statErr := os.Stat(outAbs); statErr == nil {
		backup, err = os.MkdirTemp(parent, distOldPrefix+distKey(outAbs)+"-")
		if err != nil {
			return err
		}
		if err := os.Remove(backup); err != nil { // 变成不存在的路径，供 rename 占用
			return err
		}
		if err := os.Rename(outAbs, backup); err != nil {
			_ = os.RemoveAll(backup)
			return fmt.Errorf("备份旧 dist 失败: %w", err)
		}
		// 写入归属元数据：rename 后 backup 是目录，写元数据记录它属于哪个 out。
		if err := writeDistOrigin(backup, outAbs); err != nil {
			// 元数据写失败：回滚（把旧产物扶正），绝不带着不确定归属提交。
			if rbErr := os.Rename(backup, outAbs); rbErr != nil {
				return fmt.Errorf("写备份归属元数据失败: %v；且回滚旧 dist 失败（旧产物在 %s）: %w", err, backup, rbErr)
			}
			return fmt.Errorf("写备份归属元数据失败: %w", err)
		}
	}
	if err := os.Rename(tmpDir, outAbs); err != nil {
		if backup != "" {
			// 回滚失败必须显式报告：否则旧产物滞留在备份目录、out 路径缺失，
			// 用户既拿不到新产物也找不到旧产物。
			if rbErr := os.Rename(backup, outAbs); rbErr != nil {
				return fmt.Errorf("提交新 dist 失败: %v；且回滚旧 dist 失败（旧产物在 %s）: %w", err, backup, rbErr)
			}
		}
		return fmt.Errorf("提交新 dist 失败: %w", err)
	}
	if backup != "" {
		if err := os.RemoveAll(backup); err != nil {
			// 新产物已就位；备份删除失败仅留垃圾，不影响正确性。
			fmt.Fprintf(stderr, "警告：旧 dist 备份 %s 删除失败: %v\n", backup, err)
		}
	}
	fmt.Fprintf(stdout, "dist 已生成到 %s（%d 个 .gx 产物）\n", filepath.ToSlash(f.out), len(files))
	return nil
}

// recoverDistBackups 处理上次进程崩溃遗留的备份与临时目录。
//
// 归属隔离：同一父目录可能容纳多个输出目录（build/dist-a 与 build/dist-b）。
// 只对「归属当前 outAbs」的备份做恢复/清理——归属由备份内的 origin 元数据与目录名
// 哈希双重判定。归属其他目录或无归属（旧格式/外部伪造）的备份一律保守跳过，绝不
// 删除、绝不恢复，避免数据破坏。
//
// 崩溃窗口在「旧 out→备份」与「临时目录→out」之间：备份目录存在，out 可能不存在。
//   - 若 out 不存在且有归属备份：把最新备份扶正为 out（恢复旧产物，绝不丢失）；
//   - 其余归属备份（out 已存在时的残留）：删除，避免垃圾累积；
//   - 归属当前 out 的崩溃临时目录：内容未提交，安全清理，避免长期累积。
//
// 时间顺序用目录修改时间近似；同一秒内的多个备份按名字排序取最后一个。
func recoverDistBackups(parent, outAbs string, stderr io.Writer) error {
	outKey := filepath.Clean(outAbs)
	keyPrefix := distOldPrefix + distKey(outAbs) + "-"
	tmpPrefix := distTmpPrefix + distKey(outAbs) + "-"
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	var backups []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		// 归属当前 out 的崩溃临时目录：直接清理。
		if strings.HasPrefix(name, tmpPrefix) {
			if err := os.RemoveAll(filepath.Join(parent, name)); err != nil {
				fmt.Fprintf(stderr, "警告：清理崩溃遗留临时目录 %s 失败: %v\n", name, err)
			}
			continue
		}
		if !strings.HasPrefix(name, distOldPrefix) {
			continue
		}
		path := filepath.Join(parent, name)
		// 归属判定：origin 元数据精确匹配；无元数据时退化为名字哈希前缀匹配。
		origin := readDistOrigin(path)
		belongs := origin == outKey || (origin == "" && strings.HasPrefix(name, keyPrefix))
		if !belongs {
			// 其他目录或无归属备份：保守跳过，不删不恢复。
			continue
		}
		backups = append(backups, path)
	}
	if len(backups) == 0 {
		return nil
	}
	// 按修改时间升序，取最新者作恢复候选。
	sort.Slice(backups, func(i, j int) bool {
		fi, ei := os.Stat(backups[i])
		fj, ej := os.Stat(backups[j])
		if ei == nil && ej == nil {
			return fi.ModTime().Before(fj.ModTime())
		}
		return backups[i] < backups[j]
	})
	if _, statErr := os.Stat(outAbs); os.IsNotExist(statErr) {
		latest := backups[len(backups)-1]
		if err := os.Rename(latest, outAbs); err != nil {
			// 恢复失败：保守起见不删除任何备份，让旧产物仍可从备份找回。
			return fmt.Errorf("恢复崩溃遗留的 dist 备份 %s 失败（备份已保留）: %w", latest, err)
		}
		fmt.Fprintf(stderr, "已从崩溃遗留备份恢复旧 dist：%s\n", filepath.ToSlash(outAbs))
		backups = backups[:len(backups)-1]
	}
	for _, b := range backups {
		if err := os.RemoveAll(b); err != nil {
			fmt.Fprintf(stderr, "警告：清理崩溃遗留 dist 备份 %s 失败: %v\n", b, err)
		}
	}
	return nil
}

// writeDistTree 把 dist 产物写入 dir（调用方保证 dir 是 out 的同级临时目录）。
// finalOut 是最终的 out 路径，用于计算 go.mod 相对 replace 目标——dir 与 finalOut
// 同级，故相对路径在临时目录与最终 out 中一致。
func writeDistTree(rootAbs, dir, finalOut string, files []*module.CompiledFile, srcMod string, stdout io.Writer) error {
	// 1) 镜像手写 .go（非 _test.go）。排除临时目录自身（dir）与旧 out（finalOut），
	//    避免把旧产物或正在写的临时内容当作手写源码复制。
	if err := mirrorHandwrittenGo(rootAbs, dir, finalOut); err != nil {
		return err
	}
	// 2) 写入编译产物，覆盖源码树里可能残留的同名旧 .go。
	//    产物带禁改声明头（DO NOT EDIT），与 build 模式同口径；镜像的手写 .go 不加。
	for _, cf := range files {
		rel, _ := filepath.Rel(rootAbs, cf.SourcePath)
		goRel := strings.TrimSuffix(rel, ".gx") + ".go"
		goSrc := prependGeneratedHeader(cf.GoSource, cf.SourcePath, cf.SourceMap)
		if err := atomicWrite(filepath.Join(dir, goRel), []byte(goSrc)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "已生成 %s\n", filepath.ToSlash(goRel))
	}
	// 3) go.mod / go.sum：相对 replace 目标改写为相对 finalOut 的路径。
	modData, err := rewriteGoModForDist(srcMod, finalOut)
	if err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(dir, "go.mod"), modData); err != nil {
		return err
	}
	if sum := filepath.Join(filepath.Dir(srcMod), "go.sum"); fileExists(sum) {
		if data, err := os.ReadFile(sum); err == nil {
			if err := atomicWrite(filepath.Join(dir, "go.sum"), data); err != nil {
				return err
			}
		}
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
// excludes 中的目录（如旧 out、临时目录）会被跳过，不参与镜像。
func mirrorHandwrittenGo(root, out string, excludes ...string) error {
	return filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if fi.IsDir() {
			b := fi.Name()
			if b == ".git" || b == "vendor" || b == "node_modules" {
				return filepath.SkipDir
			}
			clean := filepath.Clean(path)
			if clean == filepath.Clean(out) {
				return filepath.SkipDir
			}
			for _, ex := range excludes {
				if clean == filepath.Clean(ex) {
					return filepath.SkipDir
				}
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
