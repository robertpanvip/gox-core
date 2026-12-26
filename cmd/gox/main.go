// gox 是 GX 语言的命令行工具：转译、单步调试、sourcemap 查询与 LSP 启动。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/internal/lsp"
	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/module"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "build":
		err = cmdBuild(args)
	case "dist":
		err = cmdDist(args)
	case "init":
		err = cmdInit(args)
	case "run":
		err = cmdRun(args)
	case "mod":
		err = cmdMod(args)
	case "version":
		err = cmdVersion(args)
	case "check":
		err = cmdCheck(args)
	case "verify":
		err = cmdVerify(args)
	case "union", "typeguard", "jsx", "pub", "enum", "collections", "external", "all":
		err = cmdStage(cmd, args)
	case "fmt":
		err = cmdFmt(args)
	case "sourcemap":
		err = cmdSourcemap(args)
	case "map-lookup":
		err = cmdMapLookup(args)
	case "lsp-map":
		err = cmdLspMap(args)
	case "lsp":
		// LSP 长驻进程：调高 GC 目标，降低编辑期高频编译的中止延迟；
		// 用户显式设 GOGC 时不覆盖（只对 lsp 子命令生效，不影响 build/run 等）。
		lsp.TuneGCForLSP()
		err = lsp.NewServer(os.Stdin, os.Stdout, nil).Run()
	case "test":
		err = cmdSelfTest(args)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`gox — GX（编译到 Go）命令行工具

用法:
  gox dist <root> -out <dir> [-module path] [-prefer gx|go] [-check] [-replace old=new]
       把整个 GX 项目转译并与手写 .go 依赖、go.mod 一起镜像到 -out 目录；
       源码树保持纯净（只有 .gx 和你维护的手写 .go），产物不混在源码旁。
       -out   输出目录（必需，不能等于源码根或其祖先；已存在则清空重建）
       -check 转译后在 -out 里跑真实 go build 校验（GOWORK=off）
       -prefer 本地 .gx 与 Go 包同名时的来源裁决：gx（默认）/ go
       说明：module path 与相对结构不变，import 无需重写；go.mod 里相对 replace
       目标会改写为相对 -out 的路径，保证 -out 可独立构建。手写 _test.go 不镜像。
  gox init [dir] [-module path] [-runtime version] [-replace dir] [-force]
       初始化项目骨架（go.mod + main.gx），go.mod 自动声明自有运行时依赖
  gox run <file.gx> [args...] [-root dir] [-module path] [-prefer gx|go]
       转译并直接 go run；产物放临时目录，不污染源码树
  gox verify <file.gx|dir> ...
       产物一致性校验：对每个 .gx 重新转译（加禁改声明头）并与同名 .go 逐字节比对，
       漂移/缺失/编译失败以非零退出。供 CI 与 pre-commit 拦截手改 .go。
  gox verify <file.gx|dir> ...
       产物一致性校验：对每个 .gx 重新转译（加禁改声明头）并与同名 .go 逐字节比对，
       漂移/缺失/编译失败以非零退出。供 CI 与 pre-commit 拦截手改 .go。
  gox mod init [dir] [-module path] [-version vX.Y.Z] [-force]
       仅生成 go.mod（已有 .gx 源码的项目）
  gox mod upgrade [version] [-dir dir] [-no-tidy]
       更新 go.mod 中 gox-core 的运行时版本；第三方依赖请用 go get
  gox version                                    输出版本号
  gox build <file.gx> [-o out.go] [-module path] [-check] [-replace old=new] [-root dir] [-prefer gx|go]
       -module   集合/JSX 运行时的 module 路径（默认 github.com/robertpanvip/gox-core）
       -check    转译后执行真实 go build（含类型检查），把错误回投 .gx；通过后产物才落盘并打印「已生成」
       -replace  go.mod replace 指令，可重复（module=本地目录）；另会自动读取源文件 go.mod 的 replace
       -root     项目根目录（默认取入口文件所在目录）；启用跨文件 .gx 模块模式（此模式不支持 -o）
       -prefer   本地 .gx 与 Go 包同名时的来源裁决：gx（默认，本地优先）/ go
       说明：转译/检查失败时旧产物会失效；-o 的父目录自动创建；语法闸门仅做语法校验，类型错误请用 -check
  gox union|typeguard|jsx|jsxscene|pub|enum|collections|external|all <file.gx>   单步 / 全管线调试
  gox check <file.gx> [-root dir] [-prefer gx|go]        GX 语义层类型检查（AST + side table，含跨文件大小写诊断）
       -root   项目根目录；启用跨文件 GX 模块检查（大小写错误由检查器直接报出）
  gox fmt [-w|-check] <file.gx>|<dir>...  格式化 GX 源码（JSX 区域按统一规则排版，Go 部分原样保留）
       默认输出到 stdout；-w 写回文件；-check 仅检查是否已格式化（需要格式化时返回非零）
  gox sourcemap <file.gx> [-o map.json]                 输出 GX↔Go 位置映射 JSON
  gox map-lookup [-to-go] <map.json> <line> <col>        位置反查（默认 Go→GX）
  gox lsp-map <dir-or-file>                              项目符号映射 JSON
  gox lsp                                                启动 LSP server（stdio）
  gox test                                               运行内置转译自检`)
}

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// scanSiblingContracts 扫描 file 同目录的所有其他 .gx 源文件，汇总同包组件契约。
// 逐文件 build（如组件库 Makefile 的 gxbuild）据此让跨文件 <Popover/> 调用命中
// struct props 契约，生成 Popover(PopoverProps{...}) 而非退化的 scene.Props map。
// 读取失败的文件被忽略（诊断交给各自 build），保证扫描本身不阻断转译。
func scanSiblingContracts(file string) *syntaxapi.ContractSnapshot {
	dir := filepath.Dir(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	self, _ := filepath.Abs(file)
	sources := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".gx") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		abs, _ := filepath.Abs(p)
		if abs == self {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		sources[p] = string(b)
	}
	if len(sources) == 0 {
		return nil
	}
	return compiler.ScanPackageContracts(sources)
}

// buildFlags 解析 build 子命令参数。
type buildFlags struct {
	file        string
	out         string
	outExplicit bool // -o 是否由用户显式传入（GOX-4：与 -root 冲突时拒绝）
	module      string
	check       bool
	replaces    []string
	root        string // 项目根目录；非空则启用跨文件模块模式
	prefer      string // gx / go
}

func parseBuildFlags(args []string) (*buildFlags, error) {
	f := &buildFlags{module: "github.com/robertpanvip/gox-core", prefer: "gx"}
	if len(args) == 0 {
		return nil, fmt.Errorf("build: 需要 <file.gx>")
	}
	f.file = args[0]
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-o":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-o 缺少参数")
			}
			i++
			f.out = args[i]
			f.outExplicit = true
		case "-module":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-module 缺少参数")
			}
			i++
			f.module = args[i]
		case "-check":
			f.check = true
		case "-replace":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-replace 缺少参数")
			}
			i++
			f.replaces = append(f.replaces, args[i])
		case "-root":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-root 缺少参数")
			}
			i++
			f.root = args[i]
		case "-prefer":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("-prefer 缺少参数")
			}
			i++
			f.prefer = args[i]
		default:
			return nil, fmt.Errorf("未知参数 %q", args[i])
		}
	}
	if f.prefer != "gx" && f.prefer != "go" {
		return nil, fmt.Errorf("-prefer 只支持 gx 或 go，得到 %q", f.prefer)
	}
	if f.out == "" {
		f.out = f.file + ".go"
	}
	return f, nil
}

// readProjectModule 从 go.mod 的 `module xxx` 行读取项目 module 路径。
// 找不到 go.mod 或无 module 行时返回空串，调用方回退到 -module。
func readProjectModule(root string) string {
	b, err := os.ReadFile(root + string(os.PathSeparator) + "go.mod")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "module"))
			rest = strings.Trim(rest, "\"`")
			if rest != "" {
				return rest
			}
		}
	}
	return ""
}

// goModInfo 是从 go.mod 解析出的模块信息，供 -check 在独立临时目录内重建依赖环境。
type goModInfo struct {
	module   string
	requires map[string]string // module -> version（仅用于生成 require 行）
	replaces map[string]string // module -> 目标（相对路径已转为绝对路径）
	dir      string            // go.mod 所在目录
}

// findGoMod 从 start 目录向上查找最近的 go.mod，返回其路径；找不到返回空串。
func findGoMod(start string) string {
	dir, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	info, err := os.Stat(dir)
	if err == nil && !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	for {
		p := filepath.Join(dir, "go.mod")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// parseGoMod 解析 go.mod 的 module / require / replace 指令。
// replace 的相对目标（以 . 开头）按 go.mod 所在目录解析为绝对路径——
// 因为 -check 在独立临时目录里重建 go.mod，相对路径相对临时目录会失效。
func parseGoMod(path string) goModInfo {
	info := goModInfo{
		requires: map[string]string{},
		replaces: map[string]string{},
		dir:      filepath.Dir(path),
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return info
	}
	block := "" // "require" / "replace"，解析 (...) 块内的行
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		if line == ")" {
			block = ""
			continue
		}
		if line == "require (" || line == "replace (" {
			block = strings.TrimSuffix(strings.Fields(line)[0], "(")
			continue
		}
		if strings.HasPrefix(line, "module ") {
			info.module = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "module ")), "\"`")
			continue
		}
		if block == "replace" {
			parseReplaceLine(line, info.dir, info.replaces)
			continue
		}
		if block == "require" {
			if f := strings.Fields(line); len(f) >= 2 {
				info.requires[f[0]] = f[1]
			}
			continue
		}
		// 单行指令
		if strings.HasPrefix(line, "require ") {
			if f := strings.Fields(strings.TrimPrefix(line, "require ")); len(f) >= 2 {
				info.requires[f[0]] = f[1]
			}
		} else if strings.HasPrefix(line, "replace ") {
			parseReplaceLine(strings.TrimPrefix(line, "replace "), info.dir, info.replaces)
		}
	}
	return info
}

// parseReplaceLine 解析形如 "old [v] => new [v]" 的 replace 行，相对目标转绝对路径。
func parseReplaceLine(body, modDir string, dst map[string]string) {
	parts := strings.SplitN(body, "=>", 2)
	if len(parts) != 2 {
		return
	}
	old := strings.Fields(parts[0])
	target := strings.Fields(parts[1])
	if len(old) < 1 || len(target) < 1 {
		return
	}
	t := target[0]
	if strings.HasPrefix(t, ".") {
		if abs, err := filepath.Abs(filepath.Join(modDir, t)); err == nil {
			t = abs
		}
	}
	dst[old[0]] = t
}

// generatedHeaderLines 是生成文件头部声明（DO NOT EDIT 头）的行数。
// 头部插入在 GoSource 最前，生成代码整体下移，SourceMap 需同步平移。
const generatedHeaderLines = 3

// prependGeneratedHeader 在转译产物最前插入禁改声明，并同步平移 sourcemap。
// 头部内容确定性（无时间戳）：同一 .gx 恒产出逐字节相同的 .go，这是
// `gox verify` 逐字节比对与 CI 产物一致性闸门的前提。
func prependGeneratedHeader(goSource, gxPath string, sm *sourcemap.SourceMap) string {
	base := filepath.Base(gxPath)
	header := "// Code generated by gox from " + base + ". DO NOT EDIT.\n" +
		"// 本文件由 GX 源码自动转译生成；请修改同名 .gx 源码后运行 `gox build` 重新生成。\n" +
		"// 手工改动会在下次生成时丢失，并会被 `gox verify` 判定为产物不一致。\n\n"
	if sm != nil {
		sm.ShiftGeneratedLines(generatedHeaderLines)
	}
	return header + goSource
}

// atomicWrite 先把内容写到 out 同目录的临时文件，成功后原子 rename。
// 失败时移除临时文件；调用方在整体失败路径上负责清理旧产物。
func atomicWrite(out string, data []byte) error {
	dir := filepath.Dir(out)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gox-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, out)
}

func cmdBuild(args []string) error {
	f, err := parseBuildFlags(args)
	if err != nil {
		return err
	}

	// GOX-4：-root 项目模式下产物按项目结构逐文件落盘，不能指定 -o；
	// 静默忽略会覆写项目里的 main.go，必须显式拒绝。
	if f.root != "" {
		if f.outExplicit {
			return fmt.Errorf("-root 项目模式不支持 -o（产物按项目结构写到各源文件旁）：-o=%q 被拒绝，避免覆写现有 .go 文件", f.out)
		}
		return cmdBuildProject(f)
	}

	// 单文件模式（默认，零回归）。扫描同目录兄弟 .gx 的组件契约并注入，
	// 使跨文件组件调用命中 struct props（无兄弟契约时等价于 CompileWithModule）。
	src, err := readFile(f.file)
	if err != nil {
		return err
	}
	contracts := scanSiblingContracts(f.file)
	// 跨包组件契约：扫描 import 依赖包（如 widgets）的 .gx，让 <widgets.card>
	// 一步生成 widgets.Card(widgets.CardProps{...})，不再靠 propsmigrate 手改产物。
	importContracts := scanImportContracts(f.file, src)
	if contracts == nil {
		contracts = importContracts
	} else if importContracts != nil {
		mergeContractSnapshots(contracts, importContracts)
	}
	var res *compiler.CompileResult
	if contracts == nil || contracts.IsEmpty() {
		res, err = compiler.CompileWithModule(f.file, src, f.module)
	} else {
		res, err = compiler.CompileWithContracts(f.file, src, f.module, contracts)
	}
	if err != nil {
		return err
	}
	// 第十三轮 P2-B：单文件模式此前从不消费 Analysis 诊断，导致同一份 .gx
	// 「单文件构建通过、项目模式阻断」的结论分叉。与 cmdBuildProject 对齐：
	// 语义诊断（signal-field-index-unknown / for-not-list / 大小写等）统一打印，
	// 非空即阻断。诊断已是 GX 坐标，直接复用项目模式的打印格式。
	var gxDiags []gxFileDiagnostic
	if res.Analysis != nil {
		for _, d := range res.Analysis.Diagnostics() {
			gxDiags = append(gxDiags, gxFileDiagnostic{
				File: filepath.ToSlash(f.file), Line: d.Pos.Line, Col: d.Pos.Col,
				Code: d.Code, Message: d.Message,
			})
		}
	}
	// GOX-1/7/8：编译器闸门失败（InvalidGo，产出非法 Go）时，不能只打印一句
	// 笼统结论。用与 `gox check` 相同的 check.CheckAll 收集 parse + GX 诊断
	// （经 sourcemap 回投 GX 坐标）并逐条打印，同时明确失败阶段与产物处理。
	if res.InvalidGo {
		invalidateArtifact(f.out) // GOX-2：失败即让旧产物失效
		reportGateFailure(f.file, res, gxDiags)
		return fmt.Errorf("转译失败（阶段：parse / 语法闸门）：产物未写出，旧产物已失效")
	}
	if err := res.Validate(); err != nil {
		invalidateArtifact(f.out)
		return fmt.Errorf("转译失败（阶段：语法校验）：%w（产物未写出，旧产物已失效）", err)
	}

	// GOX-2/6：原子写入（写临时文件 + rename），父目录自动创建；失败清理旧产物。
	// 产物带禁改声明头（DO NOT EDIT），sourcemap 同步平移。
	res.GoSource = prependGeneratedHeader(res.GoSource, f.file, res.SourceMap)
	if err := atomicWrite(f.out, []byte(res.GoSource)); err != nil {
		invalidateArtifact(f.out)
		return err
	}

	// GOX-1/7：GX 语义诊断非空即阻断，产物失效（与项目模式一致，避免残留可疑代码）。
	if len(gxDiags) > 0 {
		printGxDiagnostics(gxDiags)
		invalidateArtifact(f.out)
		return fmt.Errorf("GX 语义检查未通过：产物已失效，请修复后重新 build")
	}

	// GOX-5：-check 通过后才打印「已生成」，避免「已生成」与「检查未通过」自相矛盾。
	if f.check {
		if err := runCheck(res.GoSource, res.SourceMap, f.replaces, f.file); err != nil {
			invalidateArtifact(f.out) // 检查失败：产物失效，不留可疑文件
			return err
		}
	}
	fmt.Printf("已生成 %s （%d 字节，%d 条映射）\n", f.out, len(res.GoSource), res.SourceMap.Len())
	return nil
}

// invalidateArtifact 在转译/检查失败时让输出文件失效（GOX-2）：
// 直接删除旧产物，确保下游不会静默编译过期代码。
func invalidateArtifact(out string) {
	if err := os.Remove(out); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "警告：无法移除旧产物 %s: %v\n", out, err)
	}
}

// reportGateFailure 打印编译器闸门失败的完整诊断与分层提示（GOX-1/7/8）。
// parse/语法诊断经 check.CheckAll 回投 GX 坐标；gxDiags 是 Analysis 层诊断。
func reportGateFailure(file string, res *compiler.CompileResult, gxDiags []gxFileDiagnostic) {
	// 用与 cmdCheck 相同的检查器拿到 parse 诊断（经 sourcemap 回投 GX 坐标）。
	// GoSource 在 InvalidGo 时保留（见 pipeline.go），CheckAll 能正常解析出语法错误。
	var parseDiags []check.Diagnostic
	if c := check.New(res.SourceMap, res.Analysis); c != nil {
		if ds, err := c.CheckAll(res.GoSource); err == nil {
			parseDiags = ds
		}
	}
	total := len(parseDiags) + len(gxDiags)
	if total > 0 {
		fmt.Fprintf(os.Stderr, "转译失败（阶段：parse / 语法闸门），共 %d 条诊断:\n", total)
		for _, d := range parseDiags {
			fmt.Fprintf(os.Stderr, "  %d:%d: %s: %s\n", d.Line, d.Col, d.Code, d.Message)
		}
		for _, d := range gxDiags {
			fmt.Fprintf(os.Stderr, "  %s:%d:%d: %s: %s\n", d.File, d.Line, d.Col, d.Code, d.Message)
		}
	} else {
		fmt.Fprintf(os.Stderr, "转译失败（阶段：parse / 语法闸门）：生成代码语法非法，但未取得具体诊断\n")
	}
	fmt.Fprintf(os.Stderr, "提示：运行 `gox check %s` 查看完整诊断\n", file)
	fmt.Fprintf(os.Stderr, "说明：闸门仅做 Go 语法校验（不含类型检查）；产物未写出，旧产物已删除\n")
}

// cmdBuildProject 在跨文件项目模式下转译整个 GX 项目并落盘。
func cmdBuildProject(f *buildFlags) error {
	projModule := readProjectModule(f.root)
	if projModule == "" {
		projModule = f.module
	}
	var prefer module.Prefer
	if f.prefer == "go" {
		prefer = module.PreferGo
	} else {
		prefer = module.PreferGX
	}
	proj, err := module.LoadProject(f.root, projModule, prefer)
	if err != nil {
		return err
	}
	// runtime 包（runtime/scene 等）永远在 gox module 下，与项目 module 无关。
	// -module 是用户覆盖 runtime module 的入口（如 fork gox），默认已是 gox 官方路径。
	proj.RuntimeModule = f.module
	files, err := proj.Build(f.file)
	if err != nil {
		return err
	}
	var srcFiles []buildcheck.SourceFile
	smByGoPath := map[string]*sourcemap.SourceMap{}
	var gxDiags []gxFileDiagnostic
	var written []string // GOX-2：记录本次写盘文件，失败时统一失效
	for _, cf := range files {
		// 产物带禁改声明头（DO NOT EDIT），sourcemap 同步平移。
		cf.GoSource = prependGeneratedHeader(cf.GoSource, cf.SourcePath, cf.SourceMap)
		// GOX-2/6：原子写入（父目录自动创建）。写失败则让已写文件全部失效。
		if err := atomicWrite(cf.GoPath, []byte(cf.GoSource)); err != nil {
			for _, w := range written {
				invalidateArtifact(w)
			}
			return err
		}
		written = append(written, cf.GoPath)
		relGo, _ := filepath.Rel(proj.Root, cf.GoPath)
		relSrc, _ := filepath.Rel(proj.Root, cf.SourcePath)
		srcFiles = append(srcFiles, buildcheck.SourceFile{Name: filepath.ToSlash(relGo), Source: cf.GoSource})
		smByGoPath[filepath.ToSlash(relGo)] = cf.SourceMap
		// GX 语义层诊断（含跨文件大小写错误）已是 GX 坐标，按源文件归集。
		if cf.Analysis != nil {
			for _, d := range cf.Analysis.Diagnostics() {
				gxDiags = append(gxDiags, gxFileDiagnostic{
					File: filepath.ToSlash(relSrc), Line: d.Pos.Line, Col: d.Pos.Col,
					Code: d.Code, Message: d.Message,
				})
			}
		}
	}
	// GOX-1/7：未开 -check 时若有 GX 语义诊断，块外仍可见——这是检查器的直接产出。
	fail := func(err error) error {
		for _, w := range written {
			invalidateArtifact(w)
		}
		return err
	}

	if f.check {
		if err := runCheckProject(srcFiles, smByGoPath, gxDiags, f.replaces, projModule, proj.Root); err != nil {
			return fail(err) // 检查失败：产物全部失效
		}
	} else if len(gxDiags) > 0 {
		printGxDiagnostics(gxDiags)
		return fail(fmt.Errorf("GX 语义检查未通过：产物已失效"))
	}

	// GOX-5：检查全部通过后才打印「已生成」，避免与失败结论矛盾。
	for _, cf := range files {
		relGo, _ := filepath.Rel(proj.Root, cf.GoPath)
		fmt.Printf("已生成 %s （%d 字节，%d 条映射）\n", filepath.ToSlash(relGo), len(cf.GoSource), cf.SourceMap.Len())
	}
	return nil
}

// gxFileDiagnostic 是一条带源文件相对路径的 GX 语义诊断（已是 GX 坐标）。
type gxFileDiagnostic struct {
	File, Code, Message string
	Line, Col           int
}

func printGxDiagnostics(diags []gxFileDiagnostic) {
	fmt.Fprintf(os.Stderr, "GX 语义检查发现 %d 条问题:\n", len(diags))
	for _, d := range diags {
		fmt.Fprintf(os.Stderr, "  %s:%d:%d: %s: %s\n", d.File, d.Line, d.Col, d.Code, d.Message)
	}
}

// runCheckProject 对多文件产物执行 go build，并把诊断按 File 回投到对应 .gx sourcemap。
// gxDiags 是 GX 语义层（大小写等）诊断，已是 GX 坐标，与 go build 诊断一并输出。
func runCheckProject(srcFiles []buildcheck.SourceFile, smByPath map[string]*sourcemap.SourceMap, gxDiags []gxFileDiagnostic, replaces []string, projectModule, root string) error {
	checker := buildcheck.New(64)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	checker.SetModulePath(projectModule)
	// GOX-3：注入项目 go.mod 的 replace（相对目标解析为绝对路径），命令行 -replace 覆盖。
	if p := findGoMod(root); p != "" {
		for m, dir := range parseGoMod(p).replaces {
			checker.AddReplace(m, dir)
		}
	}
	for _, r := range replaces {
		parts := strings.SplitN(r, "=", 2)
		if len(parts) != 2 {
			return fmt.Errorf("-replace 格式应为 module=dir，得到 %q", r)
		}
		checker.AddReplace(parts[0], parts[1])
	}
	diags, err := checker.CheckFiles(context.Background(), srcFiles)
	if err != nil {
		return fmt.Errorf("编译检查失败: %w", err)
	}
	if len(diags) == 0 && len(gxDiags) == 0 {
		fmt.Println("编译检查通过：无错误")
		return nil
	}
	if len(gxDiags) > 0 {
		printGxDiagnostics(gxDiags)
	}
	if len(diags) > 0 {
		fmt.Fprintf(os.Stderr, "Go 编译检查发现 %d 条错误（已回投到 .gx）:\n", len(diags))
		for _, d := range diags {
			sm := smByPath[d.File]
			if sm != nil {
				if pos, ok := sm.GoToGx(d.Line, d.Col); ok {
					// 用相对项目根的路径，避免多个包有同名 .gx 时产生歧义。
					rel := sm.File
					if r, err := filepath.Rel(root, sm.File); err == nil {
						rel = filepath.ToSlash(r)
					}
					fmt.Fprintf(os.Stderr, "  %s:%d:%d: %s\n", rel, pos.Line, pos.Column, d.Message)
					continue
				}
			}
			fmt.Fprintf(os.Stderr, "  %s:%d:%d: %s\n", d.File, d.Line, d.Col, d.Message)
		}
	}
	return fmt.Errorf("编译检查未通过")
}

// runCheck 执行真实 go build，并把诊断从 Go 位置经 sourcemap 回投到 .gx。
// srcFile 用于就近解析项目 go.mod 的 replace（GOX-3）：带本地 replace 的项目
// 在同目录 go build 正常，但 -check 在临时目录构建，必须显式注入这些 replace
// 且把相对目标解析为绝对路径，否则会误报「缺模块」。
func runCheck(goSrc string, sm *sourcemap.SourceMap, replaces []string, srcFile string) error {
	checker := buildcheck.New(64)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	// 命令行显式 -replace 优先（后者覆盖 go.mod 解析值）。
	if p := findGoMod(srcFile); p != "" {
		mod := parseGoMod(p)
		if mod.module != "" {
			checker.SetModulePath(mod.module)
		}
		for m, dir := range mod.replaces {
			checker.AddReplace(m, dir)
		}
	}
	for _, r := range replaces {
		parts := strings.SplitN(r, "=", 2)
		if len(parts) != 2 {
			return fmt.Errorf("-replace 格式应为 module=dir，得到 %q", r)
		}
		checker.AddReplace(parts[0], parts[1])
	}

	diags, err := checker.Check(context.Background(), goSrc)
	if err != nil {
		return fmt.Errorf("编译检查失败: %w", err)
	}
	if len(diags) == 0 {
		fmt.Println("编译检查通过：无错误")
		return nil
	}
	fmt.Fprintf(os.Stderr, "编译检查发现 %d 条错误（已回投到 .gx）:\n", len(diags))
	for _, d := range diags {
		pos, ok := sm.GoToGx(d.Line, d.Col)
		if !ok {
			fmt.Fprintf(os.Stderr, "  %d:%d: %s\n", d.Line, d.Col, d.Message)
			continue
		}
		fmt.Fprintf(os.Stderr, "  %d:%d: %s\n", pos.Line, pos.Column, d.Message)
	}
	return fmt.Errorf("编译检查未通过")
}

// cmdCheck 用 GX 语义层检查器分析 .gx：降级为 Go 后用 go/parser 拿 AST，
// 坐标映射回 GX 后查 side table，产出 GX 原生诊断（联合赋值等规则）。
// 带 -root 时走跨文件项目模式，额外纳入大小写等跨文件语义诊断。
func cmdCheck(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("check: 需要 <file.gx>")
	}
	file := args[0]
	var root, prefer string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-root":
			if i+1 >= len(args) {
				return fmt.Errorf("-root 缺少参数")
			}
			i++
			root = args[i]
		case "-prefer":
			if i+1 >= len(args) {
				return fmt.Errorf("-prefer 缺少参数")
			}
			i++
			prefer = args[i]
		default:
			return fmt.Errorf("check: 未知参数 %q", args[i])
		}
	}

	// 项目模式：加载整个项目，逐文件跑 GX 语义检查（含跨文件大小写诊断）。
	if root != "" {
		return cmdCheckProject(file, root, prefer)
	}

	src, err := readFile(file)
	if err != nil {
		return err
	}
	res, err := compiler.Compile(file, src)
	if err != nil {
		return err
	}
	c := check.New(res.SourceMap, res.Analysis)
	diags, err := c.CheckAll(res.GoSource)
	if err != nil {
		return err
	}
	if len(diags) == 0 {
		fmt.Println("GX 语义检查通过：无错误")
		return nil
	}
	fmt.Fprintf(os.Stderr, "GX 语义检查发现 %d 条问题:\n", len(diags))
	for _, d := range diags {
		fmt.Fprintf(os.Stderr, "  %d:%d: %s: %s\n", d.Line, d.Col, d.Code, d.Message)
	}
	return fmt.Errorf("GX 语义检查未通过")
}

// cmdCheckProject 在项目模式下逐文件跑 GX 语义检查，诊断按源文件相对路径输出。
func cmdCheckProject(file, root, prefer string) error {
	projModule := readProjectModule(root)
	if projModule == "" {
		projModule = "github.com/robertpanvip/gox-core"
	}
	p := module.PreferGX
	if prefer == "go" {
		p = module.PreferGo
	}
	proj, err := module.LoadProject(root, projModule, p)
	if err != nil {
		return err
	}
	files, err := proj.Build(file)
	if err != nil {
		return err
	}
	var all []gxFileDiagnostic
	for _, cf := range files {
		if cf.Analysis == nil {
			continue
		}
		// CheckAll 合并 AST 规则与 Analysis 诊断（含大小写），统一为 GX 坐标。
		c := check.New(cf.SourceMap, cf.Analysis)
		diags, err := c.CheckAll(cf.GoSource)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(proj.Root, cf.SourcePath)
		for _, d := range diags {
			all = append(all, gxFileDiagnostic{
				File: filepath.ToSlash(rel), Line: d.Line, Col: d.Col,
				Code: d.Code, Message: d.Message,
			})
		}
	}
	if len(all) == 0 {
		fmt.Println("GX 语义检查通过：无错误")
		return nil
	}
	printGxDiagnostics(all)
	return fmt.Errorf("GX 语义检查未通过")
}

// cmdFmt 格式化 GX 源码。默认打印到 stdout；-w 写回；-check 只检查不改文件。
// 目录参数会递归收集其中的 .gx 文件。
func cmdFmt(args []string) error {
	var write, check bool
	var paths []string
	for _, a := range args {
		switch a {
		case "-w":
			write = true
		case "-check":
			check = true
		default:
			paths = append(paths, a)
		}
	}
	if write && check {
		return fmt.Errorf("fmt: -w 与 -check 不能同时使用")
	}
	if len(paths) == 0 {
		return fmt.Errorf("fmt: 需要 <file.gx> 或 <dir>")
	}

	var files []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			err = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.IsDir() && strings.HasSuffix(path, ".gx") {
					files = append(files, path)
				}
				return nil
			})
			if err != nil {
				return err
			}
			continue
		}
		if !strings.HasSuffix(p, ".gx") {
			return fmt.Errorf("fmt: %s 不是 .gx 文件", p)
		}
		files = append(files, p)
	}
	if len(files) == 0 {
		return fmt.Errorf("fmt: 未找到 .gx 文件")
	}

	changed := 0
	for _, f := range files {
		src, err := readFile(f)
		if err != nil {
			return err
		}
		out := syntaxapi.Format(src)
		same := src == out
		switch {
		case write:
			if !same {
				if err := os.WriteFile(f, []byte(out), 0644); err != nil {
					return err
				}
				fmt.Printf("已格式化 %s\n", f)
				changed++
			}
		case check:
			if !same {
				fmt.Printf("需要格式化: %s\n", f)
				changed++
			}
		default:
			if len(files) > 1 {
				fmt.Printf("--- %s ---\n", f)
			}
			fmt.Print(out)
		}
	}
	if check && changed > 0 {
		return fmt.Errorf("fmt: %d 个文件需要格式化", changed)
	}
	return nil
}

func cmdStage(stage string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s: 需要 <file.gx>", stage)
	}
	src, err := readFile(args[0])
	if err != nil {
		return err
	}
	// 阶段 D 起生产编译全面走 compiler AST，旧 token desugar 管线已移除。
	// stage 调试命令改为展示 AST 结构与最终 Go 产物（对 AST 前端调试更有意义）。
	root := compiler.Parse(src)
	var b strings.Builder
	b.WriteString("=== AST ===\n")
	dumpFrontAST(&b, root, 0)
	b.WriteString("\n=== Go ===\n")
	b.WriteString(compiler.GenerateGoFromTree(root))
	fmt.Print(b.String())
	return nil
}

func dumpFrontAST(b *strings.Builder, n *compiler.Node, depth int) {
	if n == nil {
		return
	}
	b.WriteString(strings.Repeat("  ", depth))
	b.WriteString(n.Kind.String())
	label := n.Name
	if label == "" && n.Tok.Text != "" {
		label = n.Tok.Text
	}
	if label != "" {
		b.WriteString(" ")
		b.WriteString(strconv.Quote(label))
	}
	b.WriteString("\n")
	for _, c := range n.Children {
		dumpFrontAST(b, c, depth+1)
	}
}

func cmdSourcemap(args []string) error {
	var outPath string
	var fileArgs []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-o" && i+1 < len(args) {
			i++
			outPath = args[i]
		} else {
			fileArgs = append(fileArgs, args[i])
		}
	}
	if len(fileArgs) == 0 {
		return fmt.Errorf("sourcemap: 需要 <file.gx>")
	}
	src, err := readFile(fileArgs[0])
	if err != nil {
		return err
	}
	res, err := compiler.Compile(fileArgs[0], src)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(res.SourceMap, "", "  ")
	if err != nil {
		return err
	}
	if outPath != "" {
		if err := os.WriteFile(outPath, data, 0644); err != nil {
			return err
		}
		fmt.Printf("已生成 %s\n", outPath)
		return nil
	}
	fmt.Println(string(data))
	return nil
}

func cmdMapLookup(args []string) error {
	toGo := false
	if len(args) > 0 && args[0] == "-to-go" {
		toGo = true
		args = args[1:]
	}
	if len(args) < 3 {
		return fmt.Errorf("map-lookup: 需要 [-to-go] <map.json> <line> <col>")
	}
	data, err := readFile(args[0])
	if err != nil {
		return err
	}
	var sm sourcemap.SourceMap
	if err := json.Unmarshal([]byte(data), &sm); err != nil {
		return err
	}
	line, err := strconv.Atoi(args[1])
	if err != nil {
		return err
	}
	col, err := strconv.Atoi(args[2])
	if err != nil {
		return err
	}
	if toGo {
		pos, ok := sm.GxToGo(line, col)
		if !ok {
			return fmt.Errorf("映射为空")
		}
		fmt.Printf("gx %d:%d → go %d:%d\n", line, col, pos.Line, pos.Column)
		return nil
	}
	pos, ok := sm.GoToGx(line, col)
	if !ok {
		return fmt.Errorf("映射为空")
	}
	fmt.Printf("go %d:%d → gx %d:%d\n", line, col, pos.Line, pos.Column)
	return nil
}

func cmdLspMap(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("lsp-map: 需要 <file.gx> 或 <dir>")
	}
	// 目录：合并目录下所有 .gx 的符号
	info, err := os.Stat(args[0])
	if err != nil {
		return err
	}
	all := map[string]any{}
	if info.IsDir() {
		entries, err := os.ReadDir(args[0])
		if err != nil {
			return err
		}
		files := map[string]any{}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".gx") {
				continue
			}
			p := args[0] + "/" + e.Name()
			src, err := readFile(p)
			if err != nil {
				continue
			}
			sm := lsp.BuildSymbolMap(src)
			files[p] = sm.Symbols
		}
		all["files"] = files
	} else {
		src, err := readFile(args[0])
		if err != nil {
			return err
		}
		res, err := compiler.Compile(args[0], src)
		if err != nil {
			return err
		}
		sm := lsp.BuildSymbolMap(src)
		all["file"] = args[0]
		all["symbols"] = sm.Symbols
		all["mapCount"] = res.SourceMap.Len()
	}
	data, _ := json.MarshalIndent(all, "", "  ")
	fmt.Println(string(data))
	return nil
}
