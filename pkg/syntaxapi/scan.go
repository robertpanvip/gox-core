package syntaxapi

// scan.go — 轻量源码扫描工具（从 pkg/syntax 迁入，删 syntax 阶段 E-3）。
// 只依赖 lexer 与标准库，不碰 desugar/emit 管线。行为逐字对齐原 syntax 实现。

import (
	"regexp"
	"strconv"
	"strings"
)

var scanVersionSuffix = regexp.MustCompile(`^(.+)\.v[0-9]+$`)

// scanPkgNameFromPath 从 import 路径字面量推断默认包名（末段，去版本后缀）。
func scanPkgNameFromPath(lit string) string {
	s, err := strconv.Unquote(lit)
	if err != nil {
		s = strings.Trim(lit, "\"`")
	}
	base := s
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if m := scanVersionSuffix.FindStringSubmatch(base); m != nil {
		base = m[1]
	}
	return base
}

func scanStringsTrim(s, cutset string) string {
	return strings.Trim(s, cutset)
}

type scanImportSpec struct {
	alias string
	path  string
	pkg   string
}

// collectScanImportSpecs 解析 import 声明，拿到别名、路径与实际包名。
func collectScanImportSpecs(toks []Token) []scanImportSpec {
	var specs []scanImportSpec
	add := func(alias, lit string) {
		realPath, err := strconv.Unquote(lit)
		if err != nil {
			realPath = scanStringsTrim(lit, "\"`")
		}
		pkg := alias
		if pkg == "" {
			pkg = scanPkgNameFromPath(lit)
		}
		if realPath == "" || pkg == "_" || pkg == "." {
			return
		}
		specs = append(specs, scanImportSpec{alias: alias, path: realPath, pkg: pkg})
	}
	for i := 0; i < len(toks); i++ {
		if !toks[i].Is("import") {
			continue
		}
		j := i + 1
		for j < len(toks) {
			k := toks[j].Kind
			if k == Space || k == Newline || k == Comment {
				j++
				continue
			}
			break
		}
		if j < len(toks) && toks[j].Text == "(" {
			j++
			alias := ""
			for j < len(toks) && toks[j].Text != ")" {
				t := toks[j]
				switch {
				case t.Kind == Newline:
					j++
					continue
				case t.Kind == Ident && alias == "":
					alias = t.Text
				case t.Kind == String:
					add(alias, t.Text)
					alias = ""
				}
				j++
			}
			continue
		}
		alias := ""
		for j < len(toks) && toks[j].Kind != Newline && !toks[j].Is("import") {
			t := toks[j]
			if t.Kind == Ident && alias == "" {
				alias = t.Text
			}
			if t.Kind == String {
				add(alias, t.Text)
				break
			}
			j++
		}
	}
	return specs
}

// ScanPackageName 返回源码的 package 声明名；找不到返回空串。
func ScanPackageName(src string) string {
	toks := New(src).AllTokens()
	for i := 0; i < len(toks); i++ {
		if !toks[i].Is("package") {
			continue
		}
		j := i + 1
		for j < len(toks) && (toks[j].Kind == Space || toks[j].Kind == Newline || toks[j].Kind == Comment) {
			j++
		}
		if j < len(toks) && toks[j].Kind == Ident {
			return toks[j].Text
		}
	}
	return ""
}

// ImportSpec 是一条 import 的解析结果（带别名，供跨包契约按 alias 限定身份）。
type ImportSpec struct {
	Alias string // 源码显式别名；未指定时为空
	Path  string // import 路径（未加引号）
	Pkg   string // 引用包名：显式别名，否则取路径末段（与 Go 引用语义一致）
}

// ScanImportSpecs 返回源码中所有 import 的别名/路径/包名（跳过 _/. import）。
// ScanImports 是它的只取路径简化版。
func ScanImportSpecs(src string) []ImportSpec {
	specs := collectScanImportSpecs(New(src).AllTokens())
	out := make([]ImportSpec, 0, len(specs))
	for _, sp := range specs {
		out = append(out, ImportSpec{Alias: sp.alias, Path: sp.path, Pkg: sp.pkg})
	}
	return out
}

// ScanImports 返回源码中所有 import 路径（未加引号、跳过 _/. import）。
func ScanImports(src string) []string {
	specs := collectScanImportSpecs(New(src).AllTokens())
	out := make([]string, 0, len(specs))
	for _, sp := range specs {
		out = append(out, sp.path)
	}
	return out
}
