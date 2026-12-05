// Package buildcheck 用真实 go build 对转译后的 Go 源码做语法/类型检查，
// 并解析诊断。支持 context 取消与 LRU 缓存（LSP 场景反复触发）。
package buildcheck

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Diagnostic 是一条 go build 诊断（位置为生成 Go 源码的行列）。
type Diagnostic struct {
	Line    int
	Col     int
	Message string
	File    string
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%d:%d: %s", d.Line, d.Col, d.Message)
}

// Checker 执行构建检查并缓存结果。并发安全。
type Checker struct {
	mu       sync.Mutex
	cache    map[string]*list.Element // key -> order 中的元素
	order    *list.List               // 最近使用在前，Element.Value = *cacheEntry
	capacity int

	// 进程内类型检查快路径：import 集合 -> 导出数据文件表
	// （pkgPath -> go list -export 给出的导出文件路径）。
	// 稳态单次检查 ~3ms（对比 go build 子进程 ~270ms），import 集合
	// 变化时重跑一次 go list（~250ms），由 LRU 缓存的 key 空间独立。
	exports map[string]map[string]string

	// toolchain 用于 go 命令（默认 "go"；测试可注入）。
	toolchain string
	extraEnv  []string
	// replaces 是 go.mod 的 replace 指令（module 路径 -> 本地目录），
	// 用于让生成的 Go 代码能解析到本地运行时（vdom/list）。
	replaces map[string]string
	// modulePath 用于临时 go.mod 的 module 声明。默认 "buildcheck"；
	// GX 项目模式下设为真实项目 module 路径，使本地包 import 可解析。
	modulePath string
}

type cacheEntry struct {
	key   string
	diags []Diagnostic
}

// New 创建 Checker，capacity 为 LRU 容量。
func New(capacity int) *Checker {
	if capacity <= 0 {
		capacity = 64
	}
	return &Checker{
		cache:      map[string]*list.Element{},
		order:      list.New(),
		capacity:   capacity,
		exports:    map[string]map[string]string{},
		toolchain:  "go",
		replaces:   map[string]string{},
		modulePath: "buildcheck",
	}
}

// SetToolchain 注入 go 命令路径与额外环境变量（如 GOTOOLCHAIN=go1.27.4）。
// 工具链变更会使缓存失效，因此在锁内清空缓存。
func (c *Checker) SetToolchain(bin string, env ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.toolchain = bin
	c.extraEnv = append([]string(nil), env...)
	c.cache = map[string]*list.Element{}
	c.order.Init()
	c.exports = map[string]map[string]string{}
}

// AddReplace 添加一条 go.mod replace 指令（module 路径 -> 本地目录），
// 并在替换变更时清空缓存（缓存键未包含 replace 内容）。
func (c *Checker) AddReplace(modulePath, localDir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replaces[modulePath] = localDir
	c.cache = map[string]*list.Element{}
	c.order.Init()
	c.exports = map[string]map[string]string{}
}

// SetModulePath 设置临时 go.mod 的 module 声明（GX 项目模式下为项目 module 路径），
// 使本地包 import（如 example.com/proj/util）可被解析。变更会使缓存失效。
func (c *Checker) SetModulePath(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if path == "" {
		path = "buildcheck"
	}
	c.modulePath = path
	c.cache = map[string]*list.Element{}
	c.order.Init()
	c.exports = map[string]map[string]string{}
}

// buildConfig 是一次构建所用配置的一致快照。build 只读取快照，
// 绝不在锁外访问 Checker 的共享字段，从而消除并发数据竞争。
type buildConfig struct {
	toolchain  string
	extraEnv   []string
	replaces   map[string]string
	modulePath string
}

// snapshot 在锁内复制当前配置。
func (c *Checker) snapshot() buildConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	env := append([]string(nil), c.extraEnv...)
	rep := make(map[string]string, len(c.replaces))
	for k, v := range c.replaces {
		rep[k] = v
	}
	return buildConfig{toolchain: c.toolchain, extraEnv: env, replaces: rep, modulePath: c.modulePath}
}

// cacheKey 把源码与构建配置一起哈希：不同 toolchain/replace/env 的检查结果
// 不会互相命中旧缓存。
func cacheKey(goSrc string, cfg buildConfig) string {
	h := sha256.New()
	h.Write([]byte(goSrc))
	h.Write([]byte{0})
	h.Write([]byte(cfg.toolchain))
	h.Write([]byte{0})
	h.Write([]byte(cfg.modulePath))
	for _, e := range cfg.extraEnv {
		h.Write([]byte{0})
		h.Write([]byte(e))
	}
	// map 迭代无序，按 key 排序保证 key 稳定。
	keys := make([]string, 0, len(cfg.replaces))
	for k := range cfg.replaces {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte{0})
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(cfg.replaces[k]))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// cacheKeyFiles 把多文件源码与构建配置一起哈希。文件按 Name 排序保证稳定。
func cacheKeyFiles(files []SourceFile, cfg buildConfig) string {
	h := sha256.New()
	sorted := append([]SourceFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, f := range sorted {
		h.Write([]byte{0})
		h.Write([]byte(f.Name))
		h.Write([]byte{0})
		h.Write([]byte(f.Source))
	}
	h.Write([]byte{0})
	h.Write([]byte(cfg.toolchain))
	h.Write([]byte{0})
	h.Write([]byte(cfg.modulePath))
	for _, e := range cfg.extraEnv {
		h.Write([]byte{0})
		h.Write([]byte(e))
	}
	keys := make([]string, 0, len(cfg.replaces))
	for k := range cfg.replaces {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte{0})
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(cfg.replaces[k]))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Check 对单文件 goSrc 执行构建检查。结果被缓存；ctx 取消时返回 ctx.Err()。
func (c *Checker) Check(ctx context.Context, goSrc string) ([]Diagnostic, error) {
	return c.CheckFiles(ctx, []SourceFile{{Name: "main.go", Source: goSrc}})
}

// SourceFile 是多文件构建中的一份 Go 源文件；Name 为相对构建根的路径
// （如 "main.go"、"util/math.go"），Source 为其内容。
type SourceFile struct {
	Name   string
	Source string
}

// CheckFiles 对一组 Go 源文件执行构建检查，诊断的 File 字段是 SourceFile.Name。
// 供 GX 项目模式使用：多份 .gx 转译产物需一起 go build 才能解析跨包引用。
func (c *Checker) CheckFiles(ctx context.Context, files []SourceFile) ([]Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return nil, err // 快路径零 import 时可能不触碰 ctx，入口先显式检查
	}
	cfg := c.snapshot()
	key := cacheKeyFiles(files, cfg)

	c.mu.Lock()
	if ent, ok := c.cache[key]; ok {
		c.order.MoveToFront(ent)
		diags := append([]Diagnostic{}, ent.Value.(*cacheEntry).diags...)
		c.mu.Unlock()
		return diags, nil
	}
	c.mu.Unlock()

	// 快路径：单文件进程内类型检查（零 go build 子进程，稳态 ~3ms）。
	// 内部失败（多文件 / import 解析不了 / 其他内部错误）回退 go build。
	diags, ok := c.fastCheck(ctx, files, cfg)
	if !ok {
		var err error
		diags, err = c.buildFiles(ctx, files, cfg)
		if err != nil {
			return nil, err
		}
	}

	c.mu.Lock()
	// 双检：并发期间可能已有相同 key 的构建完成，避免插入重复 LRU 节点。
	if ent, ok := c.cache[key]; ok {
		c.order.MoveToFront(ent)
		c.mu.Unlock()
		return append([]Diagnostic{}, ent.Value.(*cacheEntry).diags...), nil
	}
	ent := c.order.PushFront(&cacheEntry{key: key, diags: diags})
	c.cache[key] = ent
	for c.order.Len() > c.capacity {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.order.Remove(back)
		delete(c.cache, back.Value.(*cacheEntry).key)
	}
	c.mu.Unlock()

	return append([]Diagnostic{}, diags...), nil
}

// mergedEnv 返回 base 环境加上 extra 的副本；extra 中的同名变量覆盖 base，
// 避免 exec 收到重复键（Windows 上可能出现首个值胜出）。
func mergedEnv(extra []string) []string {
	if len(extra) == 0 {
		return os.Environ()
	}
	keys := make(map[string]bool, len(extra))
	for _, e := range extra {
		if i := strings.IndexByte(e, '='); i > 0 {
			keys[strings.ToLower(e[:i])] = true
		}
	}
	base := os.Environ()
	env := make([]string, 0, len(base)+len(extra))
	for _, e := range base {
		key := e
		if i := strings.IndexByte(e, '='); i > 0 {
			key = e[:i]
		}
		if keys[strings.ToLower(key)] {
			continue
		}
		env = append(env, e)
	}
	return append(env, extra...)
}

var diagRe = regexp.MustCompile(`^(.*?):(\d+):(\d+):\s*(.+)$`)

// checkPkgName 是临时构建模块里 package main 被改写后的包名。
const checkPkgName = "gxcheck"

// demoteMain 把文件头部真正的 package 子句从 main 改写为普通库包。
//
// go build ./... 对非 main 包只编译归档、不做链接；package main 则一定
// 链接出可执行文件——实测 Windows 上链接一个 hello world 就要 ~2s，
// 占热缓存检查总耗时的 80%+，而 buildcheck 只需要类型检查。改写后单次
// 检查从 ~2.7s 降到 ~0.4s。
//
// 改写保留行号与文件名：package 子句在第一行，替换串等长语义不变，
// 诊断的行列号与 sourcemap 回投完全不受影响。只匹配文件头部（允许
// BOM / 空行 / // 注释先行）的 package main；源码字符串字面量里出现
// 的 "package main" 不受影响。块注释开头保守起见不改写（生成的 Go
// 头部只有 // 注释，实际不会命中）。
func demoteMain(src string) string {
	s := strings.TrimPrefix(src, "\ufeff") // 容忍 BOM
	off := 0                               // 相对 s 的扫描偏移
	for off < len(s) {
		line := s[off:]
		if nl := strings.IndexByte(s[off:], '\n'); nl >= 0 {
			line = s[off : off+nl]
		}
		t := strings.TrimSpace(line)
		switch {
		case t == "" || strings.HasPrefix(t, "//"):
			off += len(line) + 1
			continue
		case strings.HasPrefix(t, "/*"):
			return src // 块注释：保守不改写
		}
		if t == "package main" || strings.HasPrefix(t, "package main ") ||
			strings.HasPrefix(t, "package main\t") {
			newLine := strings.Replace(line, "package main", "package "+checkPkgName, 1)
			return src[:len(src)-len(s)+off] + newLine + s[off+len(line):]
		}
		break // 第一个非注释行不是 package main：无需改写
	}
	return src
}

// goModContent 生成临时模块的 go.mod（go build 检查与导出数据收集共用）。
func goModContent(cfg buildConfig) string {
	var gomod strings.Builder
	fmt.Fprintf(&gomod, "module %s\n\ngo 1.27\n", cfg.modulePath)
	if len(cfg.replaces) > 0 {
		gomod.WriteString("\n")
		// 排序使 go.mod 内容稳定（确定性构建）
		mods := make([]string, 0, len(cfg.replaces))
		for mod := range cfg.replaces {
			mods = append(mods, mod)
		}
		sort.Strings(mods)
		for _, mod := range mods {
			fmt.Fprintf(&gomod, "require %s v0.0.0\n", mod)
		}
		gomod.WriteString("\n")
		for _, mod := range mods {
			fmt.Fprintf(&gomod, "replace %s => %s\n", mod, cfg.replaces[mod])
		}
	}
	return gomod.String()
}

// fastCheck 单文件进程内类型检查（零 go build 子进程，稳态 ~3ms）。
//
// go build 子进程每次调用有 ~270ms 固定开销（进程启动 + 包图加载），而
// parser + go/types 读 GOCACHE 里的 gc 导出数据只要 ~3ms。直接 import 的
// 包若解析不到导出数据（模块无法定位，如 demo 模式缺 replace），返回
// ok=false 回退 go build 路径——那里的 go build 会给出模块解析类诊断。
// 多文件项目模式同样回退（跨包类型检查需要按依赖序逐包检查，暂不做）。
func (c *Checker) fastCheck(ctx context.Context, files []SourceFile, cfg buildConfig) (diags []Diagnostic, ok bool) {
	if len(files) != 1 {
		return nil, false
	}
	name := files[0].Name
	src := files[0].Source

	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, name, src, parser.AllErrors)
	if err != nil {
		// 语法错误本身就是高质量诊断（位置精确），直接产出。
		if list, isList := err.(scanner.ErrorList); isList && len(list) > 0 {
			for _, e := range list {
				diags = append(diags, Diagnostic{
					Line: e.Pos.Line, Col: e.Pos.Column,
					Message: e.Msg, File: filepath.ToSlash(e.Pos.Filename),
				})
			}
			return diags, true
		}
		return nil, false
	}

	var imports []string
	for _, imp := range af.Imports {
		path, uerr := strconv.Unquote(imp.Path.Value)
		if uerr != nil {
			return nil, false
		}
		imports = append(imports, path)
	}
	exports, err := c.exportData(ctx, imports, cfg)
	if err != nil {
		return nil, false // 模块解析/环境问题交给 go build 路径
	}
	for _, p := range imports {
		if _, found := exports[p]; !found {
			return nil, false // 无法定位的 import：回退 go build 保留模块级诊断
		}
	}
	lookup := func(path string) (io.ReadCloser, error) {
		fp, found := exports[path]
		if !found {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(fp)
	}
	imp := importer.ForCompiler(fset, "gc", lookup)
	conf := &types.Config{
		Importer:  imp,
		GoVersion: "go1.27",
		Error: func(err error) {
			if te, isErr := err.(types.Error); isErr {
				pos := te.Fset.Position(te.Pos)
				diags = append(diags, Diagnostic{
					Line: pos.Line, Col: pos.Column,
					Message: te.Msg, File: filepath.ToSlash(pos.Filename),
				})
				return
			}
			diags = append(diags, Diagnostic{Line: 1, Col: 1, Message: err.Error(), File: name})
		},
	}
	_, _ = conf.Check("gxcheck", fset, []*ast.File{af}, nil) // 错误已经 Error 回调收集
	return diags, true
}

// exportData 返回 imports 及其全部传递依赖的 gc 导出数据文件表，
// 按「import 集合 + 构建配置」缓存：首次见到某集合跑一次
// go list -export -deps（热 GOCACHE ~250ms，由 gox-lsp 预热兜底），
// 之后命中缓存零开销——这是快路径里唯一的子进程调用。
func (c *Checker) exportData(ctx context.Context, imports []string, cfg buildConfig) (map[string]string, error) {
	if len(imports) == 0 {
		return map[string]string{}, nil
	}
	sorted := append([]string(nil), imports...)
	sort.Strings(sorted)
	h := sha256.New()
	for _, p := range sorted {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	h.Write([]byte(cfg.toolchain))
	h.Write([]byte{0})
	h.Write([]byte(cfg.modulePath))
	for _, e := range cfg.extraEnv {
		h.Write([]byte{0})
		h.Write([]byte(e))
	}
	keys := make([]string, 0, len(cfg.replaces))
	for k := range cfg.replaces {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte{0})
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(cfg.replaces[k]))
	}
	ek := hex.EncodeToString(h.Sum(nil))

	c.mu.Lock()
	if m, found := c.exports[ek]; found {
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()

	dir, err := os.MkdirTemp("", "gox-exports-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goModContent(cfg)), 0644); err != nil {
		return nil, err
	}
	args := []string{"list", "-export", "-deps", "-f",
		"{{if .Export}}{{.ImportPath}}={{.Export}}{{end}}"}
	args = append(args, sorted...)
	cmd := exec.CommandContext(ctx, cfg.toolchain, args...)
	cmd.Dir = dir
	// 与 buildFiles 一致：extraEnv 覆盖而非追加（Windows 同键首值胜出问题）。
	cmd.Env = mergedEnv(cfg.extraEnv)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("go list -export: %w", err)
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.IndexByte(line, '='); i > 0 {
			m[line[:i]] = line[i+1:]
		}
	}
	c.mu.Lock()
	c.exports[ek] = m
	c.mu.Unlock()
	return m, nil
}

func (c *Checker) buildFiles(ctx context.Context, files []SourceFile, cfg buildConfig) ([]Diagnostic, error) {
	dir, err := os.MkdirTemp("", "gox-buildcheck-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goModContent(cfg)), 0644); err != nil {
		return nil, err
	}
	// 逐份写入源码，保留相对路径（含子目录），使跨包引用可解析、
	// 诊断 File 字段能回投到对应的 .gx sourcemap。
	for _, f := range files {
		name := filepath.Clean(f.Name)
		if name == "." || filepath.IsAbs(name) || strings.HasPrefix(name, "..") {
			name = "main.go" // 防御：非法相对路径回退
		}
		dst := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return nil, err
		}
		// package main → 普通库包：go build 只编译不链接（链接 ~2s 与类型检查无关）。
		if err := os.WriteFile(dst, []byte(demoteMain(f.Source)), 0644); err != nil {
			return nil, err
		}
	}

	cmd := exec.CommandContext(ctx, cfg.toolchain, "build", "./...")
	cmd.Dir = dir
	// extraEnv 必须“覆盖”而不是“追加”：Windows 下同键环境变量保留首个值时，
	// os.Environ() 里已有的 GOTOOLCHAIN=auto 会在后面追加 go1.27.4 时胜出，
	// 导致每次检查都走一次 toolchain 探测（实测 3s vs 0.2s）。
	cmd.Env = mergedEnv(cfg.extraEnv)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil {
		return nil, nil
	}

	var diags []Diagnostic
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "# ") {
			continue
		}
		m := diagRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ln, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		file := filepath.ToSlash(filepath.Clean(m[1]))
		diags = append(diags, Diagnostic{
			Line: ln, Col: col, Message: m[4], File: file,
		})
	}
	if len(diags) == 0 && len(out) > 0 {
		// 没有结构化位置信息时，兜底一条 1:1 诊断
		diags = append(diags, Diagnostic{Line: 1, Col: 1, Message: strings.TrimSpace(string(out))})
	}
	return diags, nil
}

// Stats 返回缓存使用统计（供测试/观测）。
func (c *Checker) Stats() (entries int, capacity int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cacheLen(), c.capacity
}

func (c *Checker) cacheLen() int { return c.order.Len() }

// Clear 清空缓存。
func (c *Checker) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache = map[string]*list.Element{}
	c.order.Init()
	c.exports = map[string]map[string]string{}
}
