package lsp

// LSP 项目级诊断：打开 go.mod 项目内的 .gx 文件时，整个项目的转译产物
// 一起检查（buildcheck 进程内快路径），诊断经 sourcemap 按文件回投发布。
// 复用 pkg/module 的项目加载与转译；无 go.mod 的散文件走原单文件路径。

import (
	"bufio"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/module"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
)

// replacesEqual 判断两个 replace 集合内容是否一致（buildcheck 也用同名
// 语义，这里独立实现避免引 internal 包）。
func replacesEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// gxProjectCfg 是一次项目检查的配置快照（根目录 / module / replace）。
type gxProjectCfg struct {
	root       string
	modulePath string
	replaces   map[string]string
}

// findGXProject 从 dir 向上逐层找带 module 声明的 go.mod 确定项目根；
// 找不到返回 nil（散文件走单文件诊断路径）。
func findGXProject(dir string) *gxProjectCfg {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	for {
		gomod := filepath.Join(abs, "go.mod")
		if mod, replaces, perr := parseGoModMinimal(gomod); perr == nil && mod != "" {
			return &gxProjectCfg{root: abs, modulePath: mod, replaces: replaces}
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return nil // 卷根
		}
		abs = parent
	}
}

// parseGoModMinimal 解析 go.mod 的 module 与 replace 指令（支持单行与块形式）。
// 相对 replace 目标按 go.mod 所在目录解析为绝对路径。
func parseGoModMinimal(path string) (mod string, replaces map[string]string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	inBlock := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "replace (") {
			inBlock = true
			continue
		}
		if inBlock {
			if line == ")" {
				inBlock = false
				continue
			}
		}
		if strings.HasPrefix(line, "module ") && mod == "" {
			mod = strings.TrimSpace(strings.TrimPrefix(line, "module "))
			continue
		}
		var rl string
		if inBlock {
			rl = line
		} else if strings.HasPrefix(line, "replace ") {
			rl = strings.TrimSpace(strings.TrimPrefix(line, "replace "))
		} else {
			continue
		}
		if i := strings.Index(rl, "=>"); i > 0 {
			from := strings.Fields(strings.TrimSpace(rl[:i]))
			to := strings.TrimSpace(rl[i+2:])
			// 去掉目标上的版本尾巴（dir v1.2.3 形式仅用于远程；本地目录可能带引号）
			to = strings.Trim(to, `"'`)
			if from != nil && to != "" && !filepath.IsAbs(to) {
				to = filepath.Join(filepath.Dir(path), to)
			}
			if from != nil && to != "" {
				if replaces == nil {
					replaces = map[string]string{}
				}
				replaces[from[0]] = to
			}
		}
	}
	return mod, replaces, nil
}

// projFileDiags 是一个源 .gx 文件的诊断集合（GX 坐标 0 基）与其源文本。
type projFileDiags struct {
	uri   string
	text  string
	diags []Diagnostic
}

var buildErrFileRe = regexp.MustCompile(`([A-Za-z]:[\\/][^\r\n]+?\.gx)`)

// projectCheck 转译并检查整个项目，返回按源文件归集的诊断。
// 返回 nil 表示无法进行项目检查（调用方回退单文件路径）。
func (s *Server) projectCheck(ctx context.Context, proj *gxProjectCfg, entryPath string) map[string]*projFileDiags {
	s.configureCheckerForProject(proj)

	mp, err := module.LoadProjectLenient(proj.root, proj.modulePath, module.PreferGX)
	if err != nil {
		return nil
	}
	// 运行时 import 路径（runtime/scene 等）永远在 gox 自己的 module 下。
	mp.RuntimeModule = compiler.DefaultModule
	compiled, err := mp.Build(entryPath)
	if err != nil {
		// 入口片段没有 package 声明等场景：交给单文件路径。
		if strings.Contains(err.Error(), "不在项目内") {
			return nil
		}
		return projectBuildErrorResult(proj, entryPath, err)
	}

	var srcFiles []buildcheck.SourceFile
	smByGo := map[string]*sourcemap.SourceMap{}
	goToSrc := map[string]string{}
	type gxFileDiag struct {
		relSrc            string
		line, col         int
		code, message     string
	}
	var gxFileDiags []gxFileDiag
	for _, cf := range compiled {
		if cf.InvalidGo {
			continue // Build 已对 InvalidGo 硬失败，防御性跳过
		}
		relGo, relErr := filepath.Rel(proj.root, cf.GoPath)
		if relErr != nil {
			return nil
		}
		relGo = filepath.ToSlash(relGo)
		relSrc, _ := filepath.Rel(proj.root, cf.SourcePath)
		relSrc = filepath.ToSlash(relSrc)
		srcFiles = append(srcFiles, buildcheck.SourceFile{Name: relGo, Source: cf.GoSource})
		smByGo[relGo] = cf.SourceMap
		goToSrc[relGo] = relSrc
		if cf.Analysis != nil {
			for _, d := range cf.Analysis.Diagnostics() {
				gxFileDiags = append(gxFileDiags, gxFileDiag{
					relSrc: relSrc, line: d.Pos.Line, col: d.Pos.Col,
					code: d.Code, message: d.Message,
				})
			}
		}
	}
	if len(srcFiles) == 0 {
		return nil
	}

	goDiags, err := s.checker.CheckFiles(ctx, srcFiles)
	if err != nil {
		return nil
	}

	result := map[string]*projFileDiags{}
	fileOf := func(relSrc string) *projFileDiags {
		pf, ok := result[relSrc]
		if !ok {
			pf = &projFileDiags{}
			result[relSrc] = pf
		}
		return pf
	}
	// 每个编译文件都建条目（空诊断也要发布），上一轮的旧波浪线才能被清掉。
	for _, relSrc := range goToSrc {
		fileOf(relSrc)
	}
	// 第一路：go build / 进程内类型检查诊断（Go 坐标 → sourcemap 回投）。
	for _, d := range goDiags {
		sm := smByGo[d.File]
		relSrc := goToSrc[d.File]
		if sm == nil || relSrc == "" {
			continue
		}
		pf := fileOf(relSrc)
		pf.diags = append(pf.diags, toDiagnostics(sm, []buildcheck.Diagnostic{d})...)
	}
	// 第二路：GX 语义层诊断（已是 GX 坐标）。
	for _, d := range gxFileDiags {
		pf := fileOf(d.relSrc)
		pf.diags = append(pf.diags, toGxDiagnostics([]check.Diagnostic{{
			Line: d.line, Col: d.col, Code: d.code, Message: d.message,
		}})...)
	}
	return result
}

// projectBuildErrorResult 把项目转译失败（如某文件语法闸门不过）收敛为
// 出错文件上的一条诊断；解析不出路径时贴到入口文件。
func projectBuildErrorResult(proj *gxProjectCfg, entryPath string, err error) map[string]*projFileDiags {
	msg := err.Error()
	target := entryPath
	if m := buildErrFileRe.FindStringSubmatch(msg); m != nil {
		if _, perr := os.Stat(m[1]); perr == nil {
			target = m[1]
		}
	}
	relSrc, rerr := filepath.Rel(proj.root, target)
	if rerr != nil {
		relSrc = target
	}
	return map[string]*projFileDiags{
		filepath.ToSlash(relSrc): {
			diags: []Diagnostic{{
				Range:    Range{Start: Position{}, End: Position{}},
				Severity: 1, Source: "gox", Message: msg,
			}},
		},
	}
}

// configureCheckerForProject 把 checker 切到项目配置；仅变更时重配，
// 避免每轮清空缓存（SetModulePath/SetReplaces 都会使缓存失效）。
func (s *Server) configureCheckerForProject(proj *gxProjectCfg) {
	s.projCfgMu.Lock()
	defer s.projCfgMu.Unlock()
	if s.projModule != proj.modulePath {
		s.checker.SetModulePath(proj.modulePath)
		s.projModule = proj.modulePath
	}
	if !replacesEqual(s.projReplaces, proj.replaces) {
		s.checker.SetReplaces(proj.replaces)
		s.projReplaces = copyReplaces(proj.replaces)
	}
}

func copyReplaces(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ---- 路径 / URI 换算 ----

// uriToPath 把 file:// URI 转成本地路径（Windows 盘符样式）。非 file URI 返回 false。
func uriToPath(uri string) (string, bool) {
	if !strings.HasPrefix(uri, "file://") {
		return "", false
	}
	u, err := url.Parse(uri)
	if err != nil {
		return "", false
	}
	p := strings.TrimPrefix(u.Path, "/")
	if p == "" {
		return "", false
	}
	return filepath.FromSlash(p), true
}

// pathToURI 把本地路径转成 file:// URI。
func pathToURI(path string) string {
	u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
	return u.String()
}

// deepCheckProject 尝试项目级 deep 检查：job.uri 属于某个 go.mod 项目时，
// 转译整个项目一起检查，并按文件发布诊断。处理成功返回 true；文件不在
// 项目内（散文件/片段）等场景返回 false，调用方回退单文件路径。
func (s *Server) deepCheckProject(ctx context.Context, job diagJob, w *bufio.Writer) bool {
	path, ok := uriToPath(job.uri)
	if !ok || !strings.EqualFold(filepath.Ext(path), ".gx") {
		return false
	}
	proj := findGXProject(filepath.Dir(path))
	if proj == nil {
		return false
	}
	bySrc := s.projectCheck(ctx, proj, path)
	if bySrc == nil {
		return false
	}

	// 打开的文档快照：发布用客户端的 URI 键；buffer 与磁盘不一致的文件
	// 跳过发布——磁盘版诊断对未保存 buffer 是过期的，快路径已兜底。
	type openDoc struct{ uri, text string }
	docsByPath := map[string]openDoc{}
	s.docsMu.Lock()
	for uri, d := range s.docs {
		if p, pok := uriToPath(uri); pok {
			docsByPath[strings.ToLower(filepath.ToSlash(p))] = openDoc{uri: uri, text: d.Text}
		}
	}
	s.docsMu.Unlock()

	for relSrc, pf := range bySrc {
		absSrc := filepath.Join(proj.root, filepath.FromSlash(relSrc))
		diskText := pf.text
		if diskText == "" {
			if b, err := os.ReadFile(absSrc); err == nil {
				diskText = string(b)
			}
		}
		uri := pathToURI(absSrc)
		if od, isOpen := docsByPath[strings.ToLower(filepath.ToSlash(absSrc))]; isOpen {
			uri = od.uri
			if od.text != diskText {
				continue // 编辑器里未保存的 buffer：不发布磁盘版诊断
			}
		}
		if pf.diags == nil {
			pf.diags = []Diagnostic{} // JSON 序列化为 [] 而非 null
		}
		s.publishDiagnosticsSnapshot(uri, diskText, pf.diags, nil, w)
	}
	return true
}
