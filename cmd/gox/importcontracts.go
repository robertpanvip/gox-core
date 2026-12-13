package main

// importcontracts.go —— 单文件 build 时扫描「依赖包 .gx 组件契约」并注入编译。
//
// 背景：sample 的 app.gx 用 `<widgets.card>` / `<widgets.button>` 引用组件库。
// 组件库 widgets 的每个组件都有 .gx 源（如 widgets/card.gx 定义 CardProps 与
// `func Card(props CardProps)`）。编译器单文件模式只扫同目录兄弟 .gx，看不到
// 依赖包的契约，于是强类型组件退化成 `widgets.Card(scene.Props{...})`，类型不匹配
// 编译失败；此前靠外部 propsmigrate 手改产物绕过。本文件让编译器直接从 gx 反推：
//   1) 解析 app.gx 的 import，拿 {alias: path}；
//   2) 用 go.mod replace 把 path 映射到本地包目录；
//   3) 扫该目录 .gx 得契约快照；
//   4) QualifyImportedSnapshot 转成调用方视角（字段名大写 + 类型名加 alias 前缀）；
//   5) 与同包兄弟契约合并后注入编译。
//
// 纯增量：没有本地 replace / 没有依赖 .gx 时返回空，行为与之前完全一致。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// gxImport 是一条 GX/Go import：alias 为源码里的包名/别名，path 为 import 路径。
type gxImport struct {
	alias string
	path  string
}

// importLineRe 匹配单条 import：`alias "path"` 或 `"path"`。
var importLineRe = regexp.MustCompile(`^\s*(?:([A-Za-z_][A-Za-z0-9_]*)\s+)?"([^"]+)"\s*$`)

// parseGXImports 解析源码里的 import 声明，返回 {alias: path}。
// 支持 `import (...)` 块与 `import alias "path"` 单行；别名为空时取路径末段。
func parseGXImports(src string) []gxImport {
	var out []gxImport
	lines := strings.Split(src, "\n")
	inBlock := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		if line == "import (" || strings.HasPrefix(line, "import (") {
			inBlock = true
			continue
		}
		if inBlock && line == ")" {
			inBlock = false
			continue
		}
		body := ""
		if inBlock {
			body = line
		} else if strings.HasPrefix(line, "import ") {
			body = strings.TrimSpace(strings.TrimPrefix(line, "import "))
		} else {
			continue
		}
		m := importLineRe.FindStringSubmatch(body)
		if m == nil {
			continue
		}
		alias, path := m[1], m[2]
		if alias == "" {
			seg := path
			if i := strings.LastIndex(seg, "/"); i >= 0 {
				seg = seg[i+1:]
			}
			alias = seg
		}
		out = append(out, gxImport{alias: alias, path: path})
	}
	return out
}

// scanImportContracts 扫描依赖包的 .gx 组件契约并转成调用方视角。
// 只处理有本地 replace（同机可扫描）的依赖包。
func scanImportContracts(file, src string) *syntaxapi.ContractSnapshot {
	modPath := findGoMod(file)
	if modPath == "" {
		return nil
	}
	info := parseGoMod(modPath)
	if len(info.replaces) == 0 {
		return nil
	}

	out := &syntaxapi.ContractSnapshot{
		Comps:     map[string]string{},
		Structs:   map[string]*syntaxapi.ContractStruct{},
		SigFields: map[string]map[string]string{},
		AllFields: map[string]map[string]string{},
		Defaults:  map[string]map[string]syntaxapi.ContractFieldDefault{},
	}
	found := false
	for _, imp := range parseGXImports(src) {
		dir := localPkgDir(imp.path, info.replaces)
		if dir == "" {
			continue
		}
		sources := map[string]string{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".gx") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			sources[e.Name()] = string(b)
		}
		if len(sources) == 0 {
			continue
		}
		snap := compiler.ScanPackageContracts(sources)
		if snap == nil || snap.IsEmpty() {
			continue
		}
		qualified := compiler.QualifyImportedSnapshot(snap, imp.alias)
		mergeContractSnapshots(out, qualified)
		found = true
	}
	if !found {
		return nil
	}
	return out
}

// localPkgDir 把 import path 按 replace 前缀映射到本地目录。
// 取最长匹配前缀（含子包：`github.com/x/core/widgets` 命中 replace `github.com/x/core`）。
func localPkgDir(impPath string, replaces map[string]string) string {
	best := ""
	bestTarget := ""
	for mod, target := range replaces {
		if impPath == mod || strings.HasPrefix(impPath, mod+"/") {
			if len(mod) > len(best) {
				best = mod
				bestTarget = target
			}
		}
	}
	if best == "" {
		return ""
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(impPath, best), "/")
	dir := bestTarget
	if rel != "" {
		dir = filepath.Join(bestTarget, filepath.FromSlash(rel))
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}

// mergeContractSnapshots 把 src 的各契约表并入 dst（同 key 已有项优先）。
//
// key 语义（P0-B）：Comps 的 key 是完整组件身份 `alias.组件名`（如 widgetsA.Card），
// 不同依赖包的同名组件 key 不同，合并不再互相覆盖；Structs/SigFields/AllFields/
// Defaults 的 key 是限定类型名（alias.类型名），同理。扫描/合并顺序不影响结果。
func mergeContractSnapshots(dst, src *syntaxapi.ContractSnapshot) {
	if src == nil {
		return
	}
	for k, v := range src.Comps {
		if _, ok := dst.Comps[k]; !ok {
			dst.Comps[k] = v
		}
	}
	for k, v := range src.Structs {
		if _, ok := dst.Structs[k]; !ok {
			dst.Structs[k] = v
		}
	}
	for k, v := range src.SigFields {
		if _, ok := dst.SigFields[k]; !ok {
			dst.SigFields[k] = v
		}
	}
	for k, v := range src.AllFields {
		if _, ok := dst.AllFields[k]; !ok {
			dst.AllFields[k] = v
		}
	}
	for k, v := range src.Defaults {
		if _, ok := dst.Defaults[k]; !ok {
			dst.Defaults[k] = v
		}
	}
}
